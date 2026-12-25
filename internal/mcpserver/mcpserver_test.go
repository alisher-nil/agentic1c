package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/store/storetest"
	"github.com/alisher-nil/agentic1c/internal/version"
)

// fake1C отвечает вместо расширения в базе. Все данные вымышлены.
type fake1C struct {
	mu     sync.Mutex
	status int
	reply  string
	delay  time.Duration
	path   string
	body   string
	user   string
	pass   string
}

func (f *fake1C) set(reply string, status int, delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply, f.status, f.delay = reply, status, delay
}

func (f *fake1C) last() (path string, body map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	json.Unmarshal([]byte(f.body), &body)
	return f.path, body
}

func (f *fake1C) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.path, f.body = r.URL.Path, string(b)
	f.user, f.pass, _ = r.BasicAuth()
	status, reply, delay := f.status, f.reply, f.delay
	f.mu.Unlock()
	time.Sleep(delay)
	w.WriteHeader(status)
	io.WriteString(w, reply)
}

type env struct {
	t     *testing.T
	fake  *fake1C
	store *storetest.Memory
	cs    *mcp.ClientSession
}

func newEnv(t *testing.T, noMask bool) *env {
	t.Helper()
	f := &fake1C{status: 200, reply: "{}"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	st := storetest.New()
	st.Save(store.Connection{Base: "mock", URL: srv.URL + "/base/hs/agentic1c", User: "Проверка", Password: "учебный", MaskKey: []byte("учебный ключ")})

	ctx := context.Background()
	ct, sTransport := mcp.NewInMemoryTransports()
	ss, err := New(Options{App: app.New(app.Options{Store: st, NoMask: noMask})}).Connect(ctx, sTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Close() })
	return &env{t: t, fake: f, store: st, cs: cs}
}

// call вызывает инструмент; при успехе разбирает структурированный ответ в out, иначе возвращает текст ошибки.
func (e *env) call(name string, args map[string]any, out any) string {
	e.t.Helper()
	res, err := e.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, tc.Text)
			}
		}
		return strings.Join(texts, "\n")
	}
	if out != nil {
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s: ответ %s: %v", name, data, err)
		}
	}
	return ""
}

func (e *env) mustCall(name string, args map[string]any, out any) {
	e.t.Helper()
	if msg := e.call(name, args, out); msg != "" {
		e.t.Fatalf("%s: %s", name, msg)
	}
}

func (e *env) mustFail(name string, args map[string]any, pattern string) {
	e.t.Helper()
	msg := e.call(name, args, nil)
	if msg == "" {
		e.t.Fatalf("%s: ошибки не было", name)
	}
	if !regexp.MustCompile(pattern).MatchString(msg) {
		e.t.Fatalf("%s: «%s» не подходит под «%s»", name, msg, pattern)
	}
}

func TestTools(t *testing.T) {
	e := newEnv(t, false)
	tools, err := e.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "bases,check_code,check_query,eval,eval_commit,login,query" {
		t.Fatalf("инструменты: %v", names)
	}
}

func TestQueryRequest(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"columns":["А"],"rows":[[1]],"truncated":false,"limited":true,"duration_ms":3}`, 200, 0)
	var out QueryOutput
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1 КАК А", "limit": 5}, &out)
	path, body := e.fake.last()
	if path != "/base/hs/agentic1c/query" || e.fake.user != "Проверка" || e.fake.pass != "учебный" {
		t.Fatalf("путь %s, вход %s:%s", path, e.fake.user, e.fake.pass)
	}
	if body["limit"] != 5.0 || body["query"] != "ВЫБРАТЬ 1 КАК А" {
		t.Fatalf("тело %v", body)
	}
	if len(out.Rows) != 1 || out.Rows[0][0] != 1.0 || out.Columns[0] != "А" || !out.Masked || out.DurationMs != 3 {
		t.Fatalf("ответ %+v", out)
	}
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	if _, body = e.fake.last(); body["limit"] != 100.0 {
		t.Fatalf("лимит по умолчанию: %v", body["limit"])
	}
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "limit": 5000}, "не больше 1000")
	e.mustFail("query", map[string]any{"query": "  "}, "пуст")
}

func TestQueryParameters(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"columns":[],"rows":[],"truncated":false,"limited":true}`, 200, 0)
	ref := map[string]any{"type": "CatalogRef.Организации", "value": "11111111-1111-1111-1111-111111111111", "text": "Имя"}
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1", "parameters": map[string]any{
		"Дата": map[string]any{"type": "Дата", "value": "2025-01-02T03:04:05"}, "Список": []any{1, 2}, "Ссылка": ref, "Да": true,
	}}, nil)
	_, body := e.fake.last()
	p := body["parameters"].(map[string]any)
	got, _ := json.Marshal(p)
	want := `{"Да":true,"Дата":{"type":"Дата","value":"2025-01-02T03:04:05"},"Список":[1,2],"Ссылка":{"type":"CatalogRef.Организации","value":"11111111-1111-1111-1111-111111111111"}}`
	if string(got) != want {
		t.Fatalf("параметры %s", got)
	}
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "parameters": map[string]any{"А": map[string]any{"x": 1}}}, "type и value")
}

// Большие целые и дробные числа в параметрах доходят до базы без потери точности.
func TestQueryParameterPrecision(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"columns":[],"rows":[],"truncated":false,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1", "parameters": map[string]any{
		"Код": json.Number("12345678901234567890"), "Сумма": json.Number("0.1"), "Список": []any{json.Number("9007199254740993")},
	}}, nil)
	e.fake.mu.Lock()
	body := e.fake.body
	e.fake.mu.Unlock()
	for _, want := range []string{`"Код":12345678901234567890`, `"Сумма":0.1`, `"Список":[9007199254740993]`} {
		if !strings.Contains(body, want) {
			t.Errorf("нет %s в %s", want, body)
		}
	}
}

func TestQueryValues(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"columns":["А","Б","В"],"rows":[[null,"",12345678901234567890]],"truncated":false,"limited":true}`, 200, 0)
	res, err := e.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "query", Arguments: map[string]any{"query": "ВЫБРАТЬ 1"}})
	if err != nil || res.IsError {
		t.Fatal(err, res)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `[null,"",12345678901234567890]`) {
		t.Fatalf("NULL, пустая строка или большое число искажены: %s", text)
	}
}

func TestQueryTruncated(t *testing.T) {
	e := newEnv(t, false)
	var out QueryOutput
	e.fake.set(`{"columns":["А"],"rows":[[1]],"truncated":true,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1", "limit": 1}, &out)
	if !strings.Contains(out.Note, "первые 1 строк") || strings.Contains(out.Note, "Сервер выбрал") {
		t.Fatalf("примечание %q", out.Note)
	}
	e.fake.set(`{"columns":["А"],"rows":[[1]],"truncated":true,"limited":false}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1", "limit": 1}, &out)
	if !strings.Contains(out.Note, "Сервер выбрал их все") {
		t.Fatalf("примечание %q", out.Note)
	}
}

func TestCheckQuery(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"valid":false,"error":"Синтаксическая ошибка \"ИЗ\""}`, 200, 0)
	var out CheckOutput
	e.mustCall("check_query", map[string]any{"query": "ВЫБРАТЬ ИЗ"}, &out)
	if path, _ := e.fake.last(); path != "/base/hs/agentic1c/check-query" || out.Valid || !strings.Contains(out.Error, `"ИЗ"`) {
		t.Fatalf("%s %+v", path, out)
	}
}

func TestMasking(t *testing.T) {
	e := newEnv(t, false)
	var out QueryOutput
	e.fake.set(`{"columns":["Контрагент","БИН"],"rows":[["Ромашка","000000000000"],["Ромашка ","1"]],"truncated":false,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	if !regexp.MustCompile(`^Имя#[0-9a-f]{10}$`).MatchString(out.Rows[0][0].(string)) || !strings.HasPrefix(out.Rows[0][1].(string), "Номер#") {
		t.Fatalf("метки по имени колонки: %v", out.Rows)
	}
	if out.Rows[1][0] != out.Rows[0][0] {
		t.Fatalf("одинаковые значения — разные метки: %v", out.Rows)
	}

	e.fake.set(`{"columns":["Комментарий"],"rows":[["номер 000000000000, почта a@example.com, +7 700 000 00 00"]],"truncated":false,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	if text := out.Rows[0][0].(string); regexp.MustCompile(`000000000000|example|700`).MatchString(text) {
		t.Fatalf("метки по виду значения: %s", text)
	}

	cell := `{"type":"CatalogRef.Контрагенты","value":"11111111-1111-1111-1111-111111111111","text":"Ромашка"}`
	e.fake.set(`{"columns":["А"],"rows":[[`+cell+`]],"truncated":false,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	ref := out.Rows[0][0].(map[string]any)
	if !strings.HasPrefix(ref["text"].(string), "Имя#") || ref["value"] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("ссылка под псевдонимом: %v", ref)
	}

	cell = `{"type":"CatalogRef.Склады","value":"1","text":"Основной"}`
	e.fake.set(`{"columns":["А","Б"],"rows":[[`+cell+`,5]],"truncated":false,"limited":true}`, 200, 0)
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	if out.Rows[0][0].(map[string]any)["text"] != "Основной" || out.Rows[0][1] != 5.0 {
		t.Fatalf("обычные значения скрыты: %v", out.Rows)
	}
}

func TestNoMask(t *testing.T) {
	e := newEnv(t, true)
	e.fake.set(`{"columns":["Контрагент"],"rows":[["Ромашка"]],"truncated":false,"limited":true}`, 200, 0)
	var out QueryOutput
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out)
	if out.Rows[0][0] != "Ромашка" || out.Masked {
		t.Fatalf("%+v", out)
	}
}

func TestEval(t *testing.T) {
	e := newEnv(t, false)
	var out EvalOutput
	e.fake.set(`{"success":true,"rolledBack":true,"context":{"Итог":7,"Контрагент":"Ромашка"},"messages":["готово"],"duration_ms":2}`, 200, 0)
	e.mustCall("eval", map[string]any{"code": `Контекст.Вставить("Итог", 7)`}, &out)
	path, body := e.fake.last()
	if path != "/base/hs/agentic1c/code" || body["commit"] != false || body["code"] == nil {
		t.Fatalf("%s %v", path, body)
	}
	ctx := out.Context.(map[string]any)
	if ctx["Итог"] != 7.0 || !strings.HasPrefix(ctx["Контрагент"].(string), "Имя#") || len(out.Warnings) != 0 || out.Committed || out.Messages[0] != "готово" {
		t.Fatalf("%+v", out)
	}

	e.fake.set(`{"success":true,"rolledBack":false,"unfinishedTransaction":false,"messages":[]}`, 200, 0)
	e.mustCall("eval_commit", map[string]any{"code": "А = 1"}, &out)
	if _, body = e.fake.last(); body["commit"] != true || !out.Committed || len(out.Warnings) != 0 {
		t.Fatalf("запись: %v %+v", body, out)
	}

	e.fake.set(`{"success":true,"type":"Число","result":2,"rolledBack":true,"messages":[]}`, 200, 0)
	e.mustCall("eval", map[string]any{"expression": "1 + 1"}, &out)
	if _, body = e.fake.last(); body["expression"] != "1 + 1" || out.Result != 2.0 || out.Type != "Число" {
		t.Fatalf("выражение: %v %+v", body, out)
	}

	e.mustFail("eval", map[string]any{"code": "А = 1", "expression": "1"}, "одно из двух")
	e.mustFail("eval", map[string]any{}, "одно из двух")
}

func TestEvalWarnings(t *testing.T) {
	e := newEnv(t, false)
	var out EvalOutput
	e.fake.set(`{"success":true,"rolledBack":false,"messages":[]}`, 200, 0)
	e.mustCall("eval", map[string]any{"code": "А = 1"}, &out)
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "отката не было") {
		t.Fatalf("%+v", out)
	}
	e.fake.set(`{"success":true,"rolledBack":true,"unfinishedTransaction":true,"messages":[]}`, 200, 0)
	e.mustCall("eval_commit", map[string]any{"code": "А = 1"}, &out)
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "не завершил свою транзакцию") || out.Committed {
		t.Fatalf("%+v", out)
	}
}

func TestCheckCode(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"valid":true,"error":""}`, 200, 0)
	var out CheckOutput
	e.mustCall("check_code", map[string]any{"code": "А = 1"}, &out)
	if path, _ := e.fake.last(); path != "/base/hs/agentic1c/check-code" || !out.Valid {
		t.Fatalf("%s %+v", path, out)
	}
}

func TestFailures(t *testing.T) {
	e := newEnv(t, false)
	q := map[string]any{"query": "ВЫБРАТЬ 1"}
	for code, pattern := range map[int]string{401: "agentic1c login", 403: "роль", 404: "не загружено.*Подготовка базы"} {
		e.fake.set("x", code, 0)
		e.mustFail("query", q, pattern)
	}
	e.fake.set(`{"error":"Поле \"БИН 000000000000\" не найдено"}`, 400, 0)
	e.mustFail("query", q, `400: Поле "БИН Номер#[0-9a-f]+" не найдено`)
	e.fake.set("Ошибка сервера", 500, 0)
	e.mustFail("query", q, "500: Ошибка сервера")

	e.fake.set("{}", 200, 2500*time.Millisecond)
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "timeoutSec": 1}, "ответа нет 1 с.*сузить отбор")
	e.mustFail("eval", map[string]any{"code": "А = 1", "timeoutSec": 1}, "не повторять")
	e.fake.set("{}", 200, 0)

	e.store.Save(store.Connection{Base: "remote", URL: "http://example.com/base/hs/agentic1c", User: "u", Password: "p"})
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "base": "remote"}, "локальным")
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "base": "нет"}, "недопустимое имя")
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1", "base": "none"}, "подключение none не настроено: вход — инструмент login.*agentic1c login none")
	e.mustFail("query", q, "несколько, укажите base: mock, remote")
}

// fixedUser — «пользователь» в окне входа: всегда вводит Claude / учебный.
// Если сервис отказал, второй раз не вводит, чтобы вход не зациклился.
type fixedUser struct{}

func (fixedUser) Prompt(_ context.Context, r app.PromptRequest) (app.Credentials, error) {
	if r.Retry {
		return app.Credentials{}, service.ErrUnauthorized
	}
	return app.Credentials{User: "Claude", Password: "учебный"}, nil
}

func TestLogin(t *testing.T) {
	f := &fake1C{status: 200, reply: `{"service":"agentic1c","version":"0.1.0","api":1,"user":"Claude"}`}
	srv := httptest.NewServer(f)
	defer srv.Close()
	st := storetest.New()
	// Адрес агент не задаёт, поэтому подключения заранее смотрят на фейк: их адрес и возьмёт вход.
	for _, base := range []string{"mock", "other"} {
		st.Save(store.Connection{Base: base, URL: srv.URL + "/" + base + "/hs/agentic1c", User: "Прежний", Password: "старый"})
	}

	a := app.New(app.Options{Store: st})
	ctx := context.Background()
	ct, sTransport := mcp.NewInMemoryTransports()
	ss, _ := New(Options{App: a, Prompter: fixedUser{}}).Connect(ctx, sTransport, nil)
	cs, _ := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	defer func() { cs.Close(); ss.Close() }()
	e := &env{t: t, fake: f, store: st, cs: cs}

	var out LoginOutput
	e.mustCall("login", map[string]any{"base": "mock"}, &out)
	if out.User != "Claude" || out.Extension != "0.1.0" || !out.Compatible || out.Warning == "" {
		t.Fatalf("%+v", out)
	}
	conn, err := st.Load("mock")
	if err != nil || conn.Password != "учебный" || len(conn.MaskKey) != 32 {
		t.Fatalf("подключение не сохранено: %+v %v", conn, err)
	}
	key := conn.MaskKey
	e.mustCall("login", map[string]any{"base": "mock"}, &out)
	if conn, _ = st.Load("mock"); string(conn.MaskKey) != string(key) {
		t.Fatal("ключ меток сменился при повторном входе")
	}
	// Адрес из вызова не принимается: пароль уходит только на адрес подключения.
	e.mustFail("login", map[string]any{"base": "mock", "url": "http://localhost:9999/x"}, "url")

	// Порт — принимается: подключение, смотревшее на другой порт, переезжает на порт фейка.
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	st.Save(store.Connection{Base: "moved", URL: "http://127.0.0.1:1/moved/hs/agentic1c", User: "Прежний", Password: "старый"})
	e.mustCall("login", map[string]any{"base": "moved", "port": port}, &out)
	if conn, _ := st.Load("moved"); conn.URL != srv.URL+"/moved/hs/agentic1c" || conn.Password != "учебный" {
		t.Fatalf("после смены порта: %+v", conn)
	}
	e.mustFail("login", map[string]any{"base": "moved", "port": 70000}, "65535")

	f.set("x", 401, 0)
	e.mustFail("login", map[string]any{"base": "other"}, "401")
	if conn, _ := st.Load("other"); conn.Password != "старый" {
		t.Fatal("сохранён неверный пароль")
	}
}

func TestOutputLimit(t *testing.T) {
	e := newEnv(t, true)
	long := strings.Repeat("я", 1000)
	rows := make([]string, 1000)
	for i := range rows {
		rows[i] = `["` + long + `"]`
	}
	e.fake.set(`{"columns":["А"],"rows":[`+strings.Join(rows, ",")+`],"truncated":false,"limited":true}`, 200, 0)
	var out QueryOutput
	e.mustCall("query", map[string]any{"query": "ВЫБРАТЬ 1", "limit": 1000}, &out)
	size, err := jsonSize(out)
	if err != nil || len(out.Rows) == 0 || len(out.Rows) >= 1000 || !out.Truncated || !strings.Contains(out.Note, "КБ") || size > MaxOutput {
		t.Fatalf("строк %d, усечено %v, %q, размер %d (%v)", len(out.Rows), out.Truncated, out.Note, size, err)
	}

	huge := `"` + strings.Repeat("я", MaxOutput) + `"`
	e.fake.set(`{"columns":["А"],"rows":[[`+huge+`]],"truncated":false,"limited":true}`, 200, 0)
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1"}, "одна строка")

	e.fake.set(`{"success":true,"rolledBack":true,"context":{"Т":`+huge+`},"messages":["готово"]}`, 200, 0)
	var ev EvalOutput
	e.mustCall("eval", map[string]any{"code": "А = 1"}, &ev)
	if ev.Context != nil || len(ev.Warnings) == 0 || !strings.Contains(ev.Warnings[len(ev.Warnings)-1], "не показаны") || ev.Messages[0] != "готово" {
		t.Fatalf("%+v", ev.Warnings)
	}
}

func TestBases(t *testing.T) {
	e := newEnv(t, false)
	e.fake.set(`{"service":"agentic1c","version":"0.1.0","api":1,"user":"Claude","safeMode":false}`, 200, 0)
	var out BasesOutput
	e.mustCall("bases", nil, &out)
	if len(out.Bases) != 1 || !out.Bases[0].Compatible || out.Bases[0].User != "Claude" || out.Bases[0].Extension != "0.1.0" || out.Bases[0].Error != "" {
		t.Fatalf("%+v", out)
	}
	if !strings.Contains(out.Bases[0].Warning, "обновил расширение") {
		t.Fatalf("нет предупреждения о старом расширении: %+v", out.Bases[0])
	}
	e.fake.set(`{"service":"agentic1c","version":"`+version.MinExtension+`","api":1,"user":"Claude"}`, 200, 0)
	out = BasesOutput{}
	e.mustCall("bases", nil, &out)
	if out.Bases[0].Warning != "" {
		t.Fatalf("лишнее предупреждение: %+v", out.Bases[0])
	}
	e.fake.set(`{"service":"agentic1c","version":"9.0.0","api":9,"user":"Claude"}`, 200, 0)
	e.mustCall("bases", nil, &out)
	if out.Bases[0].Compatible || !strings.Contains(out.Bases[0].Error, "протокол") {
		t.Fatalf("%+v", out)
	}
}

// connect поднимает сервер с заданными настройками и клиента к нему.
func connect(t *testing.T, opts Options) *env {
	t.Helper()
	ctx := context.Background()
	ct, sTransport := mcp.NewInMemoryTransports()
	ss, err := New(opts).Connect(ctx, sTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Close() })
	return &env{t: t, cs: cs}
}

func TestHints(t *testing.T) {
	// Подключений нет, окна входа нет: агенту говорят, как войти, а пароль он не спрашивает.
	e := connect(t, Options{App: app.New(app.Options{Store: storetest.New()})})
	e.mustFail("query", map[string]any{"query": "ВЫБРАТЬ 1"}, "нет ни одного подключения: вход — инструмент login.*agentic1c login <база>")
	e.mustFail("login", map[string]any{"base": "b"}, "вход из агента недоступен.*agentic1c login")

	var out BasesOutput
	e.mustCall("bases", nil, &out)
	if out.Program == "" || out.Bases == nil || len(out.Bases) != 0 {
		t.Fatalf("%+v", out)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("сервер без App создан")
		}
	}()
	New(Options{})
}

// Журнал: какой инструмент, какая база, сколько шло, чем кончилось — и ничего из запроса и данных.
func TestLog(t *testing.T) {
	// run делает три вызова (успех, ошибка 1С с цитатой запроса, вход без окна) и возвращает журнал.
	run := func(t *testing.T, level slog.Level) string {
		f := &fake1C{status: 200, reply: `{"columns":["Наименование"],"rows":[["ТОО Ромашка"]]}`}
		srv := httptest.NewServer(f)
		defer srv.Close()
		st := storetest.New()
		st.Save(store.Connection{Base: "mock", URL: srv.URL + "/base/hs/agentic1c", User: "Проверка", Password: "учебный", MaskKey: []byte("ключ")})
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level}))
		e := connect(t, Options{App: app.New(app.Options{Store: st}), Log: log})
		e.fake = f

		q := map[string]any{"base": "mock", "query": "ВЫБРАТЬ \"СЕКРЕТНАЯ_СТРОКА\"", "parameters": map[string]any{"П": "СЕКРЕТНЫЙ_ПАРАМЕТР"}}
		var out QueryOutput
		e.mustCall("query", q, &out)
		// Ошибка 1С цитирует строку запроса и значения из неё: маскировка такие тексты не скрывает.
		f.set(`{"error":"{(1, 9)}: Синтаксическая ошибка <<?>>\"СЕКРЕТНАЯ_СТРОКА\" ТОО Ромашка"}`, 400, 0)
		e.mustFail("query", q, "Ромашка")
		e.mustFail("login", map[string]any{"base": "mock"}, "недоступен")
		return buf.String()
	}

	got := run(t, slog.LevelInfo)
	for _, want := range []string{
		`level=INFO msg=вызов tool=query`, `base=mock`, `duration=`,
		`level=WARN msg="вызов с ошибкой" tool=query`, `kind=http_400`,
		`tool=login`, `kind=login_unavailable`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("нет %q в журнале:\n%s", want, got)
		}
	}
	for _, secret := range []string{"СЕКРЕТНАЯ_СТРОКА", "СЕКРЕТНЫЙ_ПАРАМЕТР", "Ромашка", "учебный"} {
		if strings.Contains(got, secret) {
			t.Errorf("в журнале %q:\n%s", secret, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 3 {
		t.Errorf("строк в журнале %d, ждём 3 (по одной на вызов):\n%s", n, got)
	}

	// Текст ошибки — только на debug, который пользователь включает сам.
	if debug := run(t, slog.LevelDebug); !strings.Contains(debug, `level=DEBUG msg="текст ошибки" tool=query`) || !strings.Contains(debug, "Синтаксическая ошибка") {
		t.Errorf("на debug нет текста ошибки:\n%s", debug)
	}
}

// Ответ на код потерян, а код мог выполниться: агент не должен его повторять. До выполнения подсказка не нужна.
func TestEvalLostResponse(t *testing.T) {
	e := newEnv(t, false)
	args := map[string]any{"code": "А = 1"}
	e.fake.set("не JSON", 200, 0)
	e.mustFail("eval_commit", args, "не разобран.*не повторять")
	e.fake.set(strings.Repeat(" ", service.MaxResponse+1), 200, 0)
	e.mustFail("eval_commit", args, "32 МБ.*не повторять")
	e.fake.set("сбой", 500, 0)
	e.mustFail("eval", args, "500.*не повторять")

	e.fake.set("x", 403, 0)
	if msg := e.call("eval", args, nil); msg == "" || strings.Contains(msg, "не повторять") {
		t.Errorf("403: %q", msg)
	}
	c, _ := e.store.Load("mock")
	c.URL = "http://127.0.0.1:1/b"
	e.store.Save(c)
	if msg := e.call("eval", args, nil); !strings.Contains(msg, "нет связи") || strings.Contains(msg, "не повторять") {
		t.Errorf("нет соединения: %q", msg)
	}
}
