package version

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Версия программы и расширения одна, источник — файл VERSION. Тест не даёт им разойтись.
func TestVersionsMatch(t *testing.T) {
	data, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(data))
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(want) {
		t.Fatalf("VERSION: %q", want)
	}

	mdo, err := os.ReadFile("../../extension/Agentic1C/src/Configuration/Configuration.mdo")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`<version>([^<]*)</version>`).FindSubmatch(mdo); m == nil || string(m[1]) != want {
		t.Errorf("версия в свойствах расширения: %q, в VERSION: %s", m, want)
	}

	bsl, err := os.ReadFile("../../extension/Agentic1C/src/CommonModules/ag_Сервис/Module.bsl")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`Вставить\("version", "([^"]*)"\)`).FindSubmatch(bsl); m == nil || string(m[1]) != want {
		t.Errorf("версия в ответе /version: %q, в VERSION: %s", m, want)
	}
	if m := regexp.MustCompile(`Вставить\("api", (\d+)\)`).FindSubmatch(bsl); m == nil || string(m[1]) != strconv.Itoa(API) {
		t.Errorf("протокол в расширении: %q, в программе: %d", m, API)
	}
}
