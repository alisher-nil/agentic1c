// Package version хранит версию программы и номер протокола расширения Agentic1C.
package version

import (
	"strconv"
	"strings"
)

// Version подставляется при сборке из файла VERSION:
//
//	go build -ldflags "-X github.com/alisher-nil/agentic1c/internal/version.Version=0.1.0" ./cmd/agentic1c
var Version = "dev"

// API — номер протокола HTTP-сервиса расширения, с которым работает программа.
// Расширение сообщает свой номер в ответе /version.
const API = 1

// MinExtension — расширение, с которого ключи Соответствия приходят отдельно от имён свойств. С более старым
// протокол совместим, но программа не отличает имя контрагента в ключе от имени свойства и не скрывает его.
const MinExtension = "0.1.2"

// ExtensionOutdated сообщает, что расширение старше MinExtension. Неразобранная версия считается старой.
func ExtensionOutdated(v string) bool {
	have, ok := parse(v)
	if !ok {
		return true
	}
	need, _ := parse(MinExtension)
	for i := range need {
		if have[i] != need[i] {
			return have[i] < need[i]
		}
	}
	return false
}

func parse(v string) (out [3]int, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != len(out) {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
