package version

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var semver = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Версия программы и плагина — файл VERSION. Расширение версионируется отдельно:
// оно меняется реже, а совместимость с программой задаёт номер протокола (API).
func TestVersionsMatch(t *testing.T) {
	data, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	program := strings.TrimSpace(string(data))
	if !semver.MatchString(program) {
		t.Fatalf("VERSION: %q", program)
	}

	var plugin struct {
		Version string `json:"version"`
	}
	data, err = os.ReadFile("../../.claude-plugin/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &plugin); err != nil {
		t.Fatal(err)
	}
	if plugin.Version != program {
		t.Errorf("версия плагина %q, в VERSION %s", plugin.Version, program)
	}

	mdo, err := os.ReadFile("../../extension/Agentic1C/src/Configuration/Configuration.mdo")
	if err != nil {
		t.Fatal(err)
	}
	bsl, err := os.ReadFile("../../extension/Agentic1C/src/CommonModules/ag_Сервис/Module.bsl")
	if err != nil {
		t.Fatal(err)
	}
	inMdo := regexp.MustCompile(`<version>([^<]*)</version>`).FindSubmatch(mdo)
	inBsl := regexp.MustCompile(`Вставить\("version", "([^"]*)"\)`).FindSubmatch(bsl)
	if inMdo == nil || inBsl == nil || string(inMdo[1]) != string(inBsl[1]) || !semver.Match(inMdo[1]) {
		t.Errorf("версия расширения в свойствах %q и в ответе /version %q должны совпадать", inMdo, inBsl)
	}
	if inMdo != nil && ExtensionOutdated(string(inMdo[1])) {
		t.Errorf("расширение %s старше MinExtension %s", inMdo[1], MinExtension)
	}
	if m := regexp.MustCompile(`Вставить\("api", (\d+)\)`).FindSubmatch(bsl); m == nil || string(m[1]) != strconv.Itoa(API) {
		t.Errorf("протокол в расширении: %q, в программе: %d", m, API)
	}
}

func TestExtensionOutdated(t *testing.T) {
	for v, want := range map[string]bool{"0.1.1": true, "0.1.2": false, "0.1.10": false, "0.2.0": false, "1.0.0": false, "": true, "0.1": true, "x.y.z": true} {
		if got := ExtensionOutdated(v); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}
