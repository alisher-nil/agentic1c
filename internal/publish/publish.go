// Package publish публикует HTTP-сервисы расширений базы 1С в Apache 2.4. Доступ — только с этого компьютера.
package publish

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Options — параметры публикации.
type Options struct {
	Base        string
	ApacheRoot  string
	Server      string // сервер 1С, по умолчанию localhost
	PlatformBin string // каталог bin платформы с wsap24.dll; по умолчанию — новейшая установленная
	ServiceName string // служба Apache, по умолчанию Apache2.4
	NoRestart   bool   // записать и проверить настройки, службу не трогать
	Remove      bool   // снять публикацию
}

var platformDir = regexp.MustCompile(`^\d+(\.\d+){3}$`)

// FindPlatformBin ищет новейшую платформу 1С с модулем веб-сервера для Apache 2.4.
func FindPlatformBin() (string, error) {
	root := filepath.Join(os.Getenv("ProgramFiles"), "1cv8")
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("не найден каталог платформы %s: %w", root, err)
	}
	best, bestVer := "", []int(nil)
	for _, e := range entries {
		if !e.IsDir() || !platformDir.MatchString(e.Name()) {
			continue
		}
		bin := filepath.Join(root, e.Name(), "bin")
		if _, err := os.Stat(filepath.Join(bin, "wsap24.dll")); err != nil {
			continue
		}
		ver := parseVersion(e.Name())
		if bestVer == nil || less(bestVer, ver) {
			best, bestVer = bin, ver
		}
	}
	if best == "" {
		return "", errors.New("не найден wsap24.dll: установите модули расширения веб-сервера 1С")
	}
	return best, nil
}

func parseVersion(s string) []int {
	parts := strings.Split(s, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

func less(a, b []int) bool {
	for i := range a {
		if i >= len(b) || a[i] != b[i] {
			return i < len(b) && a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// fileState — содержимое файла до изменения; existed = false, если файла не было.
type fileState struct {
	data    []byte
	existed bool
}

func snapshot(path string) fileState {
	data, err := os.ReadFile(path)
	return fileState{data: data, existed: err == nil}
}

// restore возвращает файл в прежнее состояние: прежнее содержимое или отсутствие файла.
func (s fileState) restore(path string) {
	if s.existed {
		os.WriteFile(path, s.data, 0o644)
	} else {
		os.Remove(path)
	}
}

func xmlAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// vrd — описание публикации: только HTTP-сервисы расширений, без клиентского доступа, OData и веб-сервисов.
func vrd(base, server string) string {
	ib := xmlAttr(fmt.Sprintf(`Srvr="%s";Ref="%s";`, server, base))
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<point xmlns="http://v8.1c.ru/8.2/virtual-resource-system"
       xmlns:xs="http://www.w3.org/2001/XMLSchema"
       xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
       base="/%s" ib="%s" enable="false">
  <ws enable="false" pointEnableCommon="false" publishExtensionsByDefault="false"/>
  <httpServices publishByDefault="false" publishExtensionsByDefault="true"/>
  <standardOdata enable="false"/>
</point>
`, base, ib)
}

func siteConf(base, module, pubDir string) string {
	return fmt.Sprintf(`# Создано agentic1c publish. Публикация базы %[1]s, доступ только с этого компьютера.
<IfModule !_1cws_module>
    LoadModule _1cws_module "%[2]s"
</IfModule>
Alias "/%[1]s" "%[3]s/"
<Directory "%[3]s/">
    AllowOverride None
    Options None
    Require local
    SetHandler 1c-application
    ManagedApplicationDescriptor "%[3]s/default.vrd"
</Directory>
`, base, apachePath(module), apachePath(pubDir))
}

// apachePath записывает путь Windows с прямыми косыми, как принято в httpd.conf.
// Не filepath.ToSlash: тот меняет только разделитель текущей ОС, и на других ОС тесты видели бы обратные косые.
func apachePath(p string) string {
	return strings.ReplaceAll(p, `\`, "/")
}
