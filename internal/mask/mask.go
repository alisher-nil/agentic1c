// Package mask скрывает личные и коммерческие данные в ответах базы.
//
// Значение заменяется меткой «Вид#xxxxxxxxxx»: одинаковые значения получают одинаковые метки,
// их можно сравнивать и считать, не видя самих данных. Числа, даты и булево не скрываются.
package mask

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Masker скрывает данные ключом. Без ключа ничего не скрывает.
type Masker struct {
	key []byte
}

// New создаёт маскировщик с ключом меток. Пустой ключ выключает маскировку.
func New(key []byte) *Masker {
	return &Masker{key: key}
}

// Enabled сообщает, скрываются ли данные.
func (m *Masker) Enabled() bool {
	return m != nil && len(m.key) > 0
}

// Token — метка значения.
func (m *Masker) Token(kind, value string) string {
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte(strings.TrimSpace(value)))
	return kind + "#" + hex.EncodeToString(h.Sum(nil)[:5])
}

type rule struct {
	kind string
	re   *regexp.Regexp
}

// Имена колонок и типов ссылок с личными и коммерческими данными.
// Сокращения — только прописными: «длинный» не должен совпасть с ИНН.
var nameRules = []rule{
	{"Номер", regexp.MustCompile(`ИИН|БИН|ИНН|РНН|[Ии]дентификационныйНомер`)},
	{"Код", regexp.MustCompile(`КодМаркировки|КодИдентификации|[Шш]трихкод`)},
	{"Контакт", regexp.MustCompile(`(?i)телефон|почт|email|адрес`)},
	{"Имя", regexp.MustCompile(`(?i)фио(?:[^а-яё]|$)|фамили|отчеств|физ(?:ическое)?лиц|физическиелица|сотрудник|контрагент|владел(?:ец|ьц)|получател|покупател|поставщик|отправител|пользовател|паспорт|рождени`)},
}

var (
	markingCode = regexp.MustCompile(`01\d{14}21[^\s"]+`)
	email       = regexp.MustCompile(`[\p{L}\p{N}_.%+-]+@[\p{L}\p{N}_.-]+\.[\p{L}\p{N}_]{2,}`)
	phone       = regexp.MustCompile(`(?:\+7|8)[\s\-()]*\d{3}[\s\-()]*\d{3}[\s\-()]*\d{2}[\s\-()]*\d{2}`)
	digits      = regexp.MustCompile(`\d+`)
)

// Text скрывает в тексте значения по их виду: коды маркировки, почту, телефоны, 12-значные номера (ИИН, БИН).
func (m *Masker) Text(s string) string {
	if !m.Enabled() {
		return s
	}
	s = markingCode.ReplaceAllStringFunc(s, func(v string) string { return m.Token("Код", v) })
	s = email.ReplaceAllStringFunc(s, func(v string) string { return m.Token("Контакт", v) })
	s = replaceBounded(s, phone, func(v string) string { return m.Token("Контакт", v) })
	s = digits.ReplaceAllStringFunc(s, func(v string) string {
		if len(v) == 12 {
			return m.Token("Номер", v)
		}
		return v
	})
	return s
}

// replaceBounded заменяет совпадения, перед которыми нет буквы или цифры, а после — цифры.
// В RE2 нет просмотра назад, поэтому границы проверяются здесь.
func replaceBounded(s string, re *regexp.Regexp, f func(string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range re.FindAllStringIndex(s, -1) {
		start, end := loc[0], loc[1]
		if start > 0 {
			if r, _ := utf8.DecodeLastRuneInString(s[:start]); unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
				continue
			}
		}
		if end < len(s) {
			if r, _ := utf8.DecodeRuneInString(s[end:]); unicode.IsDigit(r) {
				continue
			}
		}
		b.WriteString(s[last:start])
		b.WriteString(f(s[start:end]))
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// Value скрывает данные в значении из ответа сервиса. name — имя колонки или свойства.
// Ссылка {type, value, text} сохраняет type и value, а text проверяется и по имени типа:
// псевдоним колонки не раскрывает контрагента или сотрудника.
func (m *Masker) Value(v any, name string) any {
	if !m.Enabled() {
		return v
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" {
			return x
		}
		for _, r := range nameRules {
			if r.re.MatchString(name) {
				return m.Token(r.kind, x)
			}
		}
		return m.Text(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		if t, ok := x["type"].(string); ok && strings.Contains(strings.ToLower(t), "ref.") {
			if text, ok := x["text"]; ok && text != nil {
				for k, val := range x {
					out[k] = val
				}
				out["text"] = m.Value(text, name+" "+t)
				return out
			}
		}
		for k, val := range x {
			out[k] = m.Value(val, k)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = m.Value(val, name)
		}
		return out
	}
	return v
}
