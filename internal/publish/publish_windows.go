//go:build windows

package publish

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/alisher-nil/agentic1c/internal/service"
)

// Run создаёт или снимает публикацию, проверяет настройки Apache и перезапускает службу.
// При ошибке возвращает прежний httpd.conf. Возвращает сообщение для пользователя.
func Run(o Options) (string, error) {
	if o.Server == "" {
		o.Server = "localhost"
	}
	if o.ServiceName == "" {
		o.ServiceName = "Apache2.4"
	}
	if !o.NoRestart && !windows.GetCurrentProcessToken().IsElevated() {
		return "", errors.New("нужны права администратора: команда перезапускает службу Apache")
	}

	if o.ApacheRoot == "" {
		found, err := FindApacheRoot(o.ServiceName)
		if err != nil {
			return "", err
		}
		o.ApacheRoot = found
	}
	root, err := filepath.Abs(o.ApacheRoot)
	if err != nil {
		return "", err
	}
	httpd := filepath.Join(root, "bin", "httpd.exe")
	mainConf := filepath.Join(root, "conf", "httpd.conf")
	site := filepath.Join(root, "conf", "extra", "1c-"+o.Base+".conf")
	pubDir := filepath.Join(root, "1c", o.Base)
	include := "Include conf/extra/1c-" + o.Base + ".conf"

	originalBytes, err := os.ReadFile(mainConf)
	if err != nil {
		return "", fmt.Errorf("не прочитан httpd.conf: %w", err)
	}
	original := string(originalBytes)
	includeLine := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(include) + `[ \t]*\r?\n?`)

	vrdPath := filepath.Join(pubDir, "default.vrd")
	// Прежние файл базы и описание публикации: при ошибке они возвращаются вместе с httpd.conf.
	prevSite, prevVrd := snapshot(site), snapshot(vrdPath)

	text := original
	if o.Remove {
		text = includeLine.ReplaceAllString(original, "")
	} else {
		bin := o.PlatformBin
		if bin == "" {
			if bin, err = FindPlatformBin(); err != nil {
				return "", err
			}
		}
		module := filepath.Join(bin, "wsap24.dll")
		if _, err := os.Stat(module); err != nil {
			return "", fmt.Errorf("не найден %s: установите модули расширения веб-сервера 1С", module)
		}
		if err := os.MkdirAll(pubDir, 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(vrdPath, []byte(vrd(o.Base, o.Server)), 0o644); err != nil {
			prevVrd.restore(vrdPath)
			return "", err
		}
		if err := os.WriteFile(site, []byte(siteConf(o.Base, module, pubDir)), 0o644); err != nil {
			prevVrd.restore(vrdPath)
			prevSite.restore(site)
			return "", err
		}
		if !includeLine.MatchString(original) {
			if !strings.HasSuffix(text, "\n") {
				text += "\r\n"
			}
			text += include + "\r\n"
		}
	}

	restore := func() {
		os.WriteFile(mainConf, originalBytes, 0o644)
		prevSite.restore(site)
		prevVrd.restore(vrdPath)
	}
	if text != original {
		// Копия делается один раз: она хранит httpd.conf, каким он был до первой публикации этой базы.
		backup := mainConf + ".before-1c-" + o.Base
		if _, err := os.Stat(backup); errors.Is(err, fs.ErrNotExist) {
			if err := os.WriteFile(backup, originalBytes, 0o644); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(mainConf, []byte(text), 0o644); err != nil {
			restore()
			return "", err
		}
	}

	if out, err := exec.Command(httpd, "-t").CombinedOutput(); err != nil {
		restore()
		return "", fmt.Errorf("настройки не приняты Apache, httpd.conf возвращён в прежнее состояние:\n%s", out)
	}
	if o.NoRestart {
		return "Настройки записаны и проверены, Apache не перезапущен.", nil
	}
	if err := restartService(o.ServiceName); err != nil {
		restore()
		_ = startService(o.ServiceName)
		return "", fmt.Errorf("служба Apache не запустилась с новыми настройками, httpd.conf возвращён в прежнее состояние: %w", err)
	}

	if o.Remove {
		os.Remove(site)
		os.Remove(vrdPath)
		return "Публикация " + o.Base + " снята.", nil
	}
	return probe(o.Base), nil
}

// httpdPath выделяет каталог Apache из пути к программе службы.
var httpdPath = regexp.MustCompile(`(?i)^"?(.+?)\\bin\\httpd\.exe`)

// FindApacheRoot находит каталог Apache по пути к программе его службы.
func FindApacheRoot(serviceName string) (string, error) {
	if serviceName == "" {
		serviceName = "Apache2.4"
	}
	m, err := mgr.Connect()
	if err != nil {
		return "", fmt.Errorf("службы Windows: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return "", fmt.Errorf("служба %s не найдена: укажите каталог Apache явно: %w", serviceName, err)
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return "", err
	}
	m2 := httpdPath.FindStringSubmatch(cfg.BinaryPathName)
	if m2 == nil {
		return "", fmt.Errorf("служба %s запускает не httpd.exe (%s): укажите каталог Apache явно", serviceName, cfg.BinaryPathName)
	}
	return m2[1], nil
}

// RunElevated выполняет Run с правами администратора. Если их нет — запускает себя же через UAC
// (окно подтверждения видит пользователь) и возвращает результат той копии.
func RunElevated(o Options) (string, error) {
	if o.NoRestart || windows.GetCurrentProcessToken().IsElevated() {
		return Run(o)
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	result, err := os.CreateTemp("", "agentic1c-publish-*.txt")
	if err != nil {
		return "", err
	}
	result.Close()
	defer os.Remove(result.Name())

	args := []string{"publish", o.Base, "--result-file", result.Name()}
	if o.ApacheRoot != "" {
		args = append(args, "--apache-root", o.ApacheRoot)
	}
	if o.Server != "" {
		args = append(args, "--server", o.Server)
	}
	if o.PlatformBin != "" {
		args = append(args, "--platform-bin", o.PlatformBin)
	}
	if o.ServiceName != "" {
		args = append(args, "--service", o.ServiceName)
	}
	if o.Remove {
		args = append(args, "--remove")
	}
	code, err := runAsAdmin(self, args)
	if err != nil {
		return "", err
	}
	data, _ := os.ReadFile(result.Name())
	text := strings.TrimSpace(string(data))
	if code != 0 {
		if text == "" {
			text = fmt.Sprintf("код %d", code)
		}
		return "", errors.New(text)
	}
	return text, nil
}

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     windows.Handle
}

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

func runAsAdmin(file string, args []string) (uint32, error) {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = windows.EscapeArg(a)
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	filePtr, _ := windows.UTF16PtrFromString(file)
	params, _ := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	const seeMaskNoCloseProcess, seeMaskNoAsync = 0x40, 0x100
	info := shellExecuteInfo{fMask: seeMaskNoCloseProcess | seeMaskNoAsync, lpVerb: verb, lpFile: filePtr,
		lpParameters: params, nShow: windows.SW_HIDE}
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, errors.New("пользователь не подтвердил запуск от администратора")
		}
		return 0, fmt.Errorf("запуск от администратора: %w", err)
	}
	defer windows.CloseHandle(info.hProcess)
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return 0, err
	}
	return code, nil
}

func probe(base string) string {
	client := &http.Client{Timeout: 120 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(service.DefaultURL(base) + "/version")
	if err != nil {
		return fmt.Sprintf("Публикация %s создана, но сервис не ответил: %v", base, err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Sprintf("Публикация %s работает: сервис просит пароль.", base)
	case http.StatusOK:
		return fmt.Sprintf("Публикация %s работает, но сервис отвечает без пароля. Проверьте пользователей базы.", base)
	}
	return fmt.Sprintf("Публикация %s создана, но сервис ответил кодом %d.", base, resp.StatusCode)
}

func restartService(name string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return fmt.Errorf("служба %s: %w", name, err)
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		if _, err := s.Control(svc.Stop); err != nil {
			return fmt.Errorf("служба %s не остановлена: %w", name, err)
		}
		if err := waitState(s, svc.Stopped); err != nil {
			return err
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("служба %s не запущена: %w", name, err)
	}
	return waitState(s, svc.Running)
}

func startService(name string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Start()
}

func waitState(s *mgr.Service, want svc.State) error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("служба не перешла в нужное состояние за 60 с")
}
