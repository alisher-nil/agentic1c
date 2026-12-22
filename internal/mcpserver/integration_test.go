package mcpserver

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/store/dpapi"
)

// Проверка на настоящей базе. Запускается, только если задано имя подключения:
//
//	$env:AGENTIC1C_TEST_BASE = 'kelun_dev'; go test ./internal/mcpserver -run Integration -v
//
// Данных в базе не оставляет: запись проверяется на новом элементе справочника Валюты, который откатывается.
func TestIntegration(t *testing.T) {
	base := os.Getenv("AGENTIC1C_TEST_BASE")
	if base == "" {
		t.Skip("AGENTIC1C_TEST_BASE не задана")
	}
	// Как в программе: каталог по умолчанию и DPAPI.
	dir, err := store.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewFileStore(dir, dpapi.New())
	ctx := context.Background()
	ct, sTransport := mcp.NewInMemoryTransports()
	ss, err := New(Options{App: app.New(app.Options{Store: st})}).Connect(ctx, sTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cs.Close(); ss.Close() }()
	e := &env{t: t, cs: cs}

	query := func(t *testing.T, text string, args map[string]any) QueryOutput {
		t.Helper()
		if args == nil {
			args = map[string]any{}
		}
		args["base"], args["query"] = base, text
		var out QueryOutput
		e.t = t
		e.mustCall("query", args, &out)
		return out
	}
	code := func(t *testing.T, tool string, args map[string]any) EvalOutput {
		t.Helper()
		args["base"] = base
		var out EvalOutput
		e.t = t
		e.mustCall(tool, args, &out)
		return out
	}
	check := func(t *testing.T, text string) CheckOutput {
		t.Helper()
		var out CheckOutput
		e.t = t
		e.mustCall("check_code", map[string]any{"base": base, "code": text}, &out)
		return out
	}

	t.Run("версия и совместимость", func(t *testing.T) {
		var out BasesOutput
		e.t = t
		e.mustCall("bases", nil, &out)
		for _, b := range out.Bases {
			if b.Name == base && (!b.Compatible || b.Error != "") {
				t.Fatalf("%+v", b)
			}
		}
	})
	t.Run("значения: NULL, дата, булево", func(t *testing.T) {
		r := query(t, `ВЫБРАТЬ NULL КАК А, "" КАК Б, ДАТАВРЕМЯ(2025, 1, 2) КАК Д, ИСТИНА КАК Г`, nil).Rows[0]
		if r[0] != nil || r[1] != "" || !strings.HasPrefix(fmt.Sprint(r[2]), "2025-01-02T00:00:00") || r[3] != true {
			t.Fatalf("%v", r)
		}
	})
	t.Run("параметры с типами", func(t *testing.T) {
		r := query(t, "ВЫБРАТЬ &Д = ДАТАВРЕМЯ(2025, 1, 2) КАК Дата, 2 В (&С) КАК Список", map[string]any{"parameters": map[string]any{
			"Д": map[string]any{"type": "Дата", "value": "2025-01-02T00:00:00"}, "С": []any{1, 2},
		}}).Rows[0]
		if r[0] != true || r[1] != true {
			t.Fatalf("%v", r)
		}
	})
	t.Run("ссылка из ответа подходит параметром", func(t *testing.T) {
		ref := query(t, "ВЫБРАТЬ ПЕРВЫЕ 1 Ссылка ИЗ Справочник.Валюты", nil).Rows[0][0].(map[string]any)
		if ref["type"] != "CatalogRef.Валюты" {
			t.Fatalf("%v", ref)
		}
		r := query(t, "ВЫБРАТЬ КОЛИЧЕСТВО(*) КАК К ИЗ Справочник.Валюты ГДЕ Ссылка = &С", map[string]any{"parameters": map[string]any{"С": ref}})
		if r.Rows[0][0] != 1.0 {
			t.Fatalf("%v", r.Rows)
		}
	})
	t.Run("лимит действует в самом запросе", func(t *testing.T) {
		// Десять в седьмой степени строк: без лимита в запросе ответ занял бы заметное время.
		digits := "ВЫБРАТЬ 0 КАК Ц ПОМЕСТИТЬ ВТ"
		for i := 1; i <= 9; i++ {
			digits += fmt.Sprintf(" ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ %d", i)
		}
		big := digits + "; ВЫБРАТЬ А.Ц КАК Ц ИЗ ВТ КАК А, ВТ КАК Б, ВТ КАК Г, ВТ КАК Д, ВТ КАК Е, ВТ КАК Ж, ВТ КАК З"
		start := time.Now()
		r := query(t, big, map[string]any{"limit": 10, "timeoutSec": 60})
		if len(r.Rows) != 10 || !r.Truncated || !r.Limited || time.Since(start) > 5*time.Second {
			t.Fatalf("строк %d, усечено %v, ограничено %v, %v", len(r.Rows), r.Truncated, r.Limited, time.Since(start))
		}
	})
	t.Run("лимит не портит итоги и объединение", func(t *testing.T) {
		totals := "ВЫБРАТЬ 1 КАК А ПОМЕСТИТЬ ВТ ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ 2 ОБЪЕДИНИТЬ ВСЕ ВЫБРАТЬ 3; ВЫБРАТЬ ВТ.А КАК А ИЗ ВТ КАК ВТ ИТОГИ СУММА(А) ПО ОБЩИЕ"
		if r := query(t, totals, map[string]any{"limit": 1}); r.Rows[0][0] != 6.0 {
			t.Fatalf("итоги: %v", r.Rows)
		}
		union := "ВЫБРАТЬ 3 КАК А ОБЪЕДИНИТЬ ВЫБРАТЬ 1 ОБЪЕДИНИТЬ ВЫБРАТЬ 3 УПОРЯДОЧИТЬ ПО А"
		if r := query(t, union, nil); len(r.Rows) != 2 || r.Rows[0][0] != 1.0 || r.Rows[1][0] != 3.0 {
			t.Fatalf("объединение: %v", r.Rows)
		}
	})
	t.Run("ошибка запроса понятна", func(t *testing.T) {
		e.t = t
		e.mustFail("query", map[string]any{"base": base, "query": "ВЫБРАТЬ Ъ ИЗ Справочник.Валюты"}, "400: .*Ъ")
		var out CheckOutput
		e.mustCall("check_query", map[string]any{"base": base, "query": "ВЫБРАТЬ ИЗ"}, &out)
		if out.Valid {
			t.Fatal("неверный запрос признан верным")
		}
	})
	t.Run("код возвращает значения и таблицы", func(t *testing.T) {
		r := code(t, "eval", map[string]any{"code": `Т = Новый ТаблицаЗначений; Т.Колонки.Добавить("А"); Т.Добавить().А = 5; Контекст.Вставить("Т", Т); Сообщить("готово");`})
		rows, _ := r.Context.(map[string]any)["Т"].([]any)
		if !r.Success || len(rows) != 1 || rows[0].(map[string]any)["А"] != 5.0 || len(r.Messages) != 1 || r.Messages[0] != "готово" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("соответствие приходит парами, структура — объектом", func(t *testing.T) {
		r := code(t, "eval", map[string]any{"code": `С = Новый Соответствие; С.Вставить("К", 1); С.Вставить(2, 3); Контекст.Вставить("С", С); Контекст.Вставить("П", Новый Структура("А", 5));`})
		c := r.Context.(map[string]any)
		pairs, _ := c["С"].([]any)
		if !r.Success || len(pairs) != 2 || c["П"].(map[string]any)["А"] != 5.0 {
			t.Fatalf("%+v", r)
		}
		if _, ok := pairs[0].(map[string]any)["key"]; !ok {
			t.Fatalf("нет ключа: %v", pairs)
		}
	})
	t.Run("после фиксации откат не обещается", func(t *testing.T) {
		if r := code(t, "eval", map[string]any{"code": "ЗафиксироватьТранзакцию(); НачатьТранзакцию();"}); !r.Success || r.RolledBack {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("запись откатывается", func(t *testing.T) {
		b := make([]byte, 16)
		rand.Read(b)
		id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		r := code(t, "eval", map[string]any{"code": fmt.Sprintf(`Э = Справочники.Валюты.СоздатьЭлемент(); Э.УстановитьСсылкуНового(Справочники.Валюты.ПолучитьСсылку(Новый УникальныйИдентификатор("%s"))); Э.Наименование = "ТЕСТ"; Э.ОбменДанными.Загрузка = Истина; Э.Записать(); Контекст.Вставить("Есть", ЗначениеЗаполнено(Э.Ссылка.ВерсияДанных));`, id)})
		if !r.Success || r.Context.(map[string]any)["Есть"] != true || !r.RolledBack || r.Committed {
			t.Fatalf("%+v", r)
		}
		n := query(t, "ВЫБРАТЬ КОЛИЧЕСТВО(*) КАК К ИЗ Справочник.Валюты ГДЕ Ссылка = &С", map[string]any{"parameters": map[string]any{
			"С": map[string]any{"type": "СправочникСсылка.Валюты", "value": id},
		}})
		if n.Rows[0][0] != 0.0 {
			t.Fatalf("элемент остался: %v", n.Rows)
		}
	})
	t.Run("потерянный откат замечен", func(t *testing.T) {
		r := code(t, "eval", map[string]any{"code": "ОтменитьТранзакцию();"})
		if len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "отката не было") {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("ошибка в коде и проверка синтаксиса", func(t *testing.T) {
		r := code(t, "eval", map[string]any{"code": `ВызватьИсключение "проба";`})
		if r.Success || !strings.Contains(r.Error, "проба") {
			t.Fatalf("%+v", r)
		}
		if !check(t, `Контекст.Вставить("А", 1);`).Valid || check(t, "А = ;").Valid {
			t.Fatal("проверка синтаксиса")
		}
	})
	t.Run("проверка синтаксиса не выполняет код", func(t *testing.T) {
		if !check(t, `ВызватьИсключение "КОД_ВЫПОЛНЕН";`).Valid {
			t.Fatal("верный код признан неверным")
		}
		if r := check(t, `КонецЕсли; ВызватьИсключение "КОД_ВЫПОЛНЕН"; Если Ложь Тогда`); strings.Contains(r.Error, "КОД_ВЫПОЛНЕН") {
			t.Fatal("код выполнился при проверке")
		}
		if r := check(t, "А = 1;\nБ = ;"); !strings.Contains(r.Error, "(2,") {
			t.Fatalf("номер строки: %s", r.Error)
		}
	})
}
