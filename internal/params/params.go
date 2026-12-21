// Package params проверяет параметры запроса перед отправкой в базу.
package params

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Values — параметры запроса из аргументов инструмента. Числа разбираются как json.Number:
// разбор в float64 исказил бы целые больше 2^53 (коды, номера) и дробные суммы.
type Values map[string]any

// UnmarshalJSON разбирает объект параметров, сохраняя числа без потери точности.
func (v *Values) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return err
	}
	*v = m
	return nil
}

// Normalize проверяет параметры. Допустимы строка, число, булево, null, массив и структура {type, value}:
// дата — {"type": "Дата", "value": "2025-01-31T00:00:00"}, ссылка — как пришла в ответе (text отбрасывается).
func Normalize(in map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(in))
	for name, v := range in {
		norm, err := value(v)
		if err != nil {
			return nil, fmt.Errorf("параметр %s: %w", name, err)
		}
		out[name] = norm
	}
	return out, nil
}

func value(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool, float64, json.Number:
		return x, nil
	case int, int64:
		return x, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			norm, err := value(item)
			if err != nil {
				return nil, err
			}
			out[i] = norm
		}
		return out, nil
	case map[string]any:
		t, ok := x["type"].(string)
		val, has := x["value"]
		if !ok || t == "" || !has || val == nil {
			return nil, errors.New("структура должна содержать type и value")
		}
		return map[string]any{"type": t, "value": val}, nil
	}
	return nil, fmt.Errorf("тип %T не поддерживается", v)
}
