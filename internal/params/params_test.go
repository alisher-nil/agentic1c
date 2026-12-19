package params

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	in := map[string]any{
		"Дата":   map[string]any{"type": "Дата", "value": "2025-01-02T03:04:05"},
		"Список": []any{1.0, 2.0},
		"Даты":   []any{map[string]any{"type": "Дата", "value": "2025-01-01T00:00:00"}},
		"Ссылка": map[string]any{"type": "CatalogRef.Организации", "value": "11111111-1111-1111-1111-111111111111", "text": "Имя"},
		"Да":     true,
		"Пусто":  nil,
		"Число":  json.Number("12345678901234567890"),
	}
	got, err := Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Дата":   map[string]any{"type": "Дата", "value": "2025-01-02T03:04:05"},
		"Список": []any{1.0, 2.0},
		"Даты":   []any{map[string]any{"type": "Дата", "value": "2025-01-01T00:00:00"}},
		"Ссылка": map[string]any{"type": "CatalogRef.Организации", "value": "11111111-1111-1111-1111-111111111111"},
		"Да":     true,
		"Пусто":  nil,
		"Число":  json.Number("12345678901234567890"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("получено %v\nожидалось %v", got, want)
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, v := range []any{map[string]any{"x": 1}, map[string]any{"type": "Дата"}, map[string]any{"type": "", "value": 1}, []any{map[string]any{}}} {
		_, err := Normalize(map[string]any{"А": v})
		if err == nil || !strings.Contains(err.Error(), "type и value") {
			t.Errorf("%v: %v", v, err)
		}
	}
}
