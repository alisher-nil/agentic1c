package mask

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// Все значения вымышлены.
var key = []byte("учебный ключ")

func TestTokenStable(t *testing.T) {
	m := New(key)
	a, b := m.Token("Имя", "Ромашка"), m.Token("Имя", "Ромашка ")
	if a != b {
		t.Fatalf("пробелы по краям меняют метку: %s и %s", a, b)
	}
	if !regexp.MustCompile(`^Имя#[0-9a-f]{10}$`).MatchString(a) {
		t.Fatalf("вид метки: %s", a)
	}
	if New([]byte("другой")).Token("Имя", "Ромашка") == a {
		t.Fatal("метка не зависит от ключа")
	}
}

func TestValueByColumnName(t *testing.T) {
	m := New(key)
	cases := map[string]string{
		"Контрагент":         "Имя#",
		"ФИО":                "Имя#",
		"ФИО Сотрудника":     "Имя#",
		"ФИОДиректора":       "Имя#",
		"ФиоВодителя":        "Имя#",
		"Фиолетовый":         "",
		"БИН":                "Номер#",
		"ИННПокупателя":      "Номер#",
		"КодМаркировки":      "Код#",
		"Телефон":            "Контакт#",
		"АдресДоставки":      "Контакт#",
		"ДатаРождения":       "Имя#",
		"Наименование":       "",
		"ДлинныйКомментарий": "",
	}
	for name, prefix := range cases {
		got, _ := m.Value("значение", name).(string)
		if prefix == "" {
			if got != "значение" {
				t.Errorf("%s: скрыто без причины: %s", name, got)
			}
			continue
		}
		if !strings.HasPrefix(got, prefix) {
			t.Errorf("%s: %s, ожидалось %s…", name, got, prefix)
		}
	}
}

func TestTextByValueKind(t *testing.T) {
	m := New(key)
	got := m.Text("номер 000000000000, почта a@example.com, тел. +7 700 000 00 00, код 0104600000000000215abc!")
	for _, leak := range []string{"000000000000", "example", "700 000", "0104600000000000215abc"} {
		if strings.Contains(got, leak) {
			t.Errorf("не скрыто %q: %s", leak, got)
		}
	}
	for _, kind := range []string{"Номер#", "Контакт#", "Код#"} {
		if !strings.Contains(got, kind) {
			t.Errorf("нет метки %s: %s", kind, got)
		}
	}
}

func TestTextBoundaries(t *testing.T) {
	m := New(key)
	// 13 и 11 цифр — не ИИН и не БИН; дата и номер версии — не телефон.
	for _, s := range []string{"1234567890123", "12345678901", "заказ 2025-01-02", "версия 8.3.27.1859"} {
		if got := m.Text(s); got != s {
			t.Errorf("%q изменено: %s", s, got)
		}
	}
	// Перед номером буква — это не телефон.
	if got := m.Text("х87001234567"); strings.Contains(got, "Контакт#") {
		t.Errorf("телефон после буквы: %s", got)
	}
	// За «телефоном» ещё цифра: это 12-значный номер.
	if got := m.Text("870012345678"); !strings.HasPrefix(got, "Номер#") {
		t.Errorf("12 цифр с 8 в начале: %s", got)
	}
	if got := m.Text("тел 8 (700) 123-45-67."); !strings.Contains(got, "Контакт#") || strings.Contains(got, "123-45") {
		t.Errorf("телефон со скобками: %s", got)
	}
	if got := m.Text("почта иван@пример.рф"); strings.Contains(got, "иван") {
		t.Errorf("почта кириллицей: %s", got)
	}
}

// Число на 8 перед телефоном не мешает его найти.
func TestPhoneAfterEight(t *testing.T) {
	m := New(key)
	for _, s := range []string{"от 05.11.2018 87011234567", "кв 8 87011234567"} {
		if got := m.Text(s); strings.Contains(got, "87011234567") || !strings.Contains(got, "Контакт#") {
			t.Errorf("%q: %s", s, got)
		}
	}
}

func TestMapKeys(t *testing.T) {
	m := New(key)
	got := m.Value(map[string]any{"850101300123": 2, "Итог": 1}, "").(map[string]any)
	if _, leak := got["850101300123"]; leak || len(got) != 2 || got["Итог"] != 1 {
		t.Errorf("ключи: %v", got)
	}
	pair := map[string]any{"key": map[string]any{"type": "CatalogRef.Контрагенты", "value": "1", "text": "Ромашка"}, "value": 5}
	ref := m.Value([]any{pair}, "").([]any)[0].(map[string]any)["key"].(map[string]any)
	if !strings.HasPrefix(ref["text"].(string), "Имя#") {
		t.Errorf("ключ-ссылка: %v", ref)
	}
}

// Соответствие с ключами не строками приходит парами {key, value}: значение проверяется по ключу и внешнему имени.
func TestPairValueByKey(t *testing.T) {
	m := New(key)
	ref := func(typ, text string) any { return map[string]any{"type": typ, "value": "1", "text": text} }
	cases := []struct {
		name   string
		key    any
		prefix string
	}{
		{"", ref("CatalogRef.ВидыКонтактнойИнформации", "Юридический адрес"), "Контакт#"},
		{"", "ФИО", "Имя#"},
		{"", ref("CatalogRef.Сотрудники", "Кассир"), "Имя#"},
		{"Телефоны", json.Number("1"), "Контакт#"},
		{"", ref("CatalogRef.Склады", "Основной"), ""},
	}
	for _, c := range cases {
		pairs := m.Value([]any{map[string]any{"key": c.key, "value": "значение"}}, c.name).([]any)
		got := pairs[0].(map[string]any)["value"].(string)
		if c.prefix == "" && got != "значение" || !strings.HasPrefix(got, c.prefix) {
			t.Errorf("%q, ключ %v: %s", c.name, c.key, got)
		}
	}
}

func TestRefAliasDoesNotLeak(t *testing.T) {
	m := New(key)
	ref := map[string]any{"type": "CatalogRef.Контрагенты", "value": "11111111-1111-1111-1111-111111111111", "text": "Ромашка"}
	got := m.Value(ref, "А").(map[string]any)
	if !strings.HasPrefix(got["text"].(string), "Имя#") {
		t.Fatalf("представление контрагента под псевдонимом: %v", got["text"])
	}
	if got["value"] != ref["value"] || got["type"] != ref["type"] {
		t.Fatalf("тип или значение ссылки изменены: %v", got)
	}
	if ref["text"] != "Ромашка" {
		t.Fatal("исходное значение изменено")
	}
}

func TestOrdinaryValuesKept(t *testing.T) {
	m := New(key)
	ref := map[string]any{"type": "CatalogRef.Склады", "value": "1", "text": "Основной"}
	if got := m.Value(ref, "А").(map[string]any)["text"]; got != "Основной" {
		t.Errorf("обычная ссылка скрыта: %v", got)
	}
	for _, v := range []any{5, 5.5, true, nil, ""} {
		if got := m.Value(v, "Контрагент"); got != v {
			t.Errorf("%v изменено: %v", v, got)
		}
	}
}

func TestNestedAndDisabled(t *testing.T) {
	m := New(key)
	v := map[string]any{"Таблица": []any{map[string]any{"Контрагент": "Ромашка", "Сумма": 1}}}
	row := m.Value(v, "").(map[string]any)["Таблица"].([]any)[0].(map[string]any)
	if !strings.HasPrefix(row["Контрагент"].(string), "Имя#") || row["Сумма"] != 1 {
		t.Fatalf("вложенная таблица: %v", row)
	}
	off := New(nil)
	if off.Enabled() || off.Value("Ромашка", "Контрагент") != "Ромашка" || off.Text("a@example.com") != "a@example.com" {
		t.Fatal("без ключа данные скрываются")
	}
}
