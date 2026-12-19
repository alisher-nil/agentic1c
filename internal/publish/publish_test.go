package publish

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionOrder(t *testing.T) {
	cases := [][2]string{{"8.3.9.1", "8.3.27.1859"}, {"8.3.27.1", "8.3.27.10"}, {"8.3.27.1859", "8.5.1.1"}}
	for _, c := range cases {
		if !less(parseVersion(c[0]), parseVersion(c[1])) || less(parseVersion(c[1]), parseVersion(c[0])) {
			t.Errorf("%s < %s", c[0], c[1])
		}
	}
}

func TestSnapshotRestore(t *testing.T) {
	dir := t.TempDir()
	existing, missing := filepath.Join(dir, "1c-b.conf"), filepath.Join(dir, "default.vrd")
	os.WriteFile(existing, []byte("прежний"), 0o644)
	prevExisting, prevMissing := snapshot(existing), snapshot(missing)
	os.WriteFile(existing, []byte("новый"), 0o644)
	os.WriteFile(missing, []byte("новый"), 0o644)
	prevExisting.restore(existing)
	prevMissing.restore(missing)
	if data, _ := os.ReadFile(existing); string(data) != "прежний" {
		t.Fatalf("прежнее содержимое не вернулось: %q", data)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("файл, которого не было, не удалён")
	}
}

func TestVrd(t *testing.T) {
	v := vrd("kelun_dev", "localhost")
	for _, want := range []string{`base="/kelun_dev"`, `ib="Srvr=&quot;localhost&quot;;Ref=&quot;kelun_dev&quot;;"`,
		`<httpServices publishByDefault="false" publishExtensionsByDefault="true"/>`, `<standardOdata enable="false"/>`, `<ws enable="false"`} {
		if !strings.Contains(v, want) {
			t.Errorf("нет %s в\n%s", want, v)
		}
	}
}

func TestSiteConf(t *testing.T) {
	c := siteConf("kelun_dev", `C:\Program Files\1cv8\8.3.27.1859\bin\wsap24.dll`, `C:\Apache24\1c\kelun_dev`)
	for _, want := range []string{`LoadModule _1cws_module "C:/Program Files/1cv8/8.3.27.1859/bin/wsap24.dll"`,
		`Alias "/kelun_dev" "C:/Apache24/1c/kelun_dev/"`, "Require local", `ManagedApplicationDescriptor "C:/Apache24/1c/kelun_dev/default.vrd"`} {
		if !strings.Contains(c, want) {
			t.Errorf("нет %s в\n%s", want, c)
		}
	}
}
