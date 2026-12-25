package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// xorProtector — проверочное «шифрование», чтобы тест не зависел от ОС.
type xorProtector struct{}

func (xorProtector) Protect(b []byte) ([]byte, error) { return xor(b), nil }
func (xorProtector) Unprotect(b []byte) ([]byte, error) {
	return xor(b), nil
}

func xor(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x5a
	}
	return out
}

// testStores — хранилища под проверкой. storetest.Memory проверяется в своём пакете:
// отсюда его не импортировать, будет цикл импорта.
func testStores(t *testing.T) map[string]*FileStore {
	return map[string]*FileStore{
		"file": NewFileStore(t.TempDir(), xorProtector{}),
	}
}

func TestRoundTrip(t *testing.T) {
	for name, s := range testStores(t) {
		c := Connection{Base: "kelun_dev", URL: "http://localhost/kelun_dev/hs/agentic1c", User: "Проверка", Password: "учебный", MaskKey: []byte("ключ")}
		if err := s.Save(c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := s.Load("kelun_dev")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.URL != c.URL || got.User != c.User || got.Password != c.Password || !bytes.Equal(got.MaskKey, c.MaskKey) {
			t.Fatalf("%s: %+v", name, got)
		}
		names, _ := s.List()
		if len(names) != 1 || names[0] != "kelun_dev" {
			t.Fatalf("%s: список %v", name, names)
		}
	}
}

func TestErrors(t *testing.T) {
	for name, s := range testStores(t) {
		var nc *NotConfiguredError
		if _, err := s.Load("none"); !errors.As(err, &nc) || nc.Base != "none" {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := s.Load("нет"); err == nil || !strings.Contains(err.Error(), "недопустимое имя") {
			t.Errorf("%s: %v", name, err)
		}
		if err := s.Save(Connection{Base: "../x"}); err == nil {
			t.Errorf("%s: сохранено с путём в имени", name)
		}
	}
}

func TestFileHasNoPlainPassword(t *testing.T) {
	dir := t.TempDir()
	s := NewFileStore(dir, xorProtector{})
	if err := s.Save(Connection{Base: "b", URL: "http://localhost/b", User: "u", Password: "секретный-пароль"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "b.json"))
	if strings.Contains(string(data), "секретный-пароль") {
		t.Fatal("пароль в файле открытым текстом")
	}
}

// Одновременные записи одного подключения не портят файл и не оставляют временных файлов.
// На Windows замена файла, который в этот момент заменяет другая запись, может получить отказ доступа:
// такая запись возвращает ошибку, и это допустимо.
func TestConcurrentSave(t *testing.T) {
	dir := t.TempDir()
	s := NewFileStore(dir, xorProtector{})
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			errs <- s.Save(Connection{Base: "b", URL: "http://localhost/b", User: fmt.Sprint("u", i), Password: "p"})
		})
	}
	wg.Wait()
	close(errs)
	saved := 0
	for err := range errs {
		if err == nil {
			saved++
		} else if runtime.GOOS != "windows" {
			t.Error(err)
		}
	}
	if saved == 0 {
		t.Fatal("ни одна запись не удалась")
	}
	if _, err := s.Load("b"); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("в каталоге лишние файлы: %v", entries)
	}
}

// brokenProtector не расшифровывает: файл сохранён другим пользователем Windows.
type brokenProtector struct{ xorProtector }

func (brokenProtector) Unprotect([]byte) ([]byte, error) {
	return nil, errors.New("чужой ключ")
}

// Адрес и имя лежат открыто: без расшифровки они всё равно возвращаются.
func TestSecretErrorKeepsAddress(t *testing.T) {
	s := NewFileStore(t.TempDir(), brokenProtector{})
	if err := s.Save(Connection{Base: "b", URL: "http://localhost:8080/b", User: "u", Password: "p", MaskKey: []byte("k")}); err != nil {
		t.Fatal(err)
	}
	c, err := s.Load("b")
	var se *SecretError
	if !errors.As(err, &se) || c.URL != "http://localhost:8080/b" || c.User != "u" || c.Password != "" || c.MaskKey != nil {
		t.Fatalf("%+v %v", c, err)
	}
}
