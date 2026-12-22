// Package store хранит подключения к базам: адрес сервиса, имя и пароль пользователя 1С, ключ меток.
// Пароль и ключ шифрует Protector, остальное лежит открыто. Пакет не зависит от ОС: провайдера секретов
// (например, store/dpapi) выбирает и передаёт программа.
package store

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Connection — подключение к одной базе.
type Connection struct {
	Base     string
	URL      string
	User     string
	Password string
	// MaskKey — ключ меток скрытых значений. Сохраняется при смене пароля, чтобы метки не менялись.
	MaskKey []byte
}

// Protector шифрует секреты подключения: пароль и ключ меток. Реализации — отдельные пакеты (store/dpapi).
type Protector interface {
	Protect(data []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)
}

// NotConfiguredError — подключения с таким именем нет. Как его настроить, подсказывает вызывающий.
type NotConfiguredError struct{ Base string }

func (e *NotConfiguredError) Error() string {
	return fmt.Sprintf("подключение %s не настроено", e.Base)
}

// SecretError — пароль или ключ меток не расшифрован. Load возвращает её вместе с адресом и именем пользователя:
// они лежат открыто и нужны для повторного входа.
type SecretError struct {
	text string
	err  error
}

func (e *SecretError) Error() string { return e.text + ": " + e.err.Error() }
func (e *SecretError) Unwrap() error { return e.err }

var baseName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidateBase проверяет имя подключения: оно становится именем файла.
func ValidateBase(base string) error {
	if !baseName.MatchString(base) {
		return fmt.Errorf("недопустимое имя подключения %q: только латиница, цифры, _ и -", base)
	}
	return nil
}

// DefaultDir — каталог подключений: AGENTIC1C_HOME или ~/.agentic1c.
func DefaultDir() (string, error) {
	if dir := os.Getenv("AGENTIC1C_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("не найден домашний каталог: %w", err)
	}
	return filepath.Join(home, ".agentic1c"), nil
}

// FileStore хранит каждое подключение в файле <каталог>/<база>.json.
type FileStore struct {
	dir       string
	protector Protector
}

// NewFileStore создаёт хранилище в каталоге dir.
func NewFileStore(dir string, p Protector) *FileStore {
	return &FileStore{dir: dir, protector: p}
}

type fileFormat struct {
	URL      string `json:"url"`
	User     string `json:"user"`
	Password string `json:"password"`
	MaskKey  string `json:"maskKey"`
}

func (s *FileStore) path(base string) string {
	return filepath.Join(s.dir, base+".json")
}

// Save сохраняет подключение. Файл доступен только владельцу.
func (s *FileStore) Save(c Connection) error {
	if err := ValidateBase(c.Base); err != nil {
		return err
	}
	password, err := s.seal([]byte(c.Password))
	if err != nil {
		return err
	}
	key, err := s.seal(c.MaskKey)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(fileFormat{URL: c.URL, User: c.User, Password: password, MaskKey: key}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("каталог подключений: %w", err)
	}
	// Своё имя временного файла у каждой записи: login из терминала и из агента не мешают друг другу.
	// CreateTemp создаёт файл с правами 0600.
	tmp, err := os.CreateTemp(s.dir, c.Base+".*.tmp")
	if err != nil {
		return fmt.Errorf("запись подключения: %w", err)
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path(c.Base))
	}
	if err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("запись подключения: %w", err)
	}
	return nil
}

// Load читает подключение. При *SecretError заполнено всё, что удалось прочитать.
func (s *FileStore) Load(base string) (Connection, error) {
	if err := ValidateBase(base); err != nil {
		return Connection{}, err
	}
	data, err := os.ReadFile(s.path(base))
	if errors.Is(err, os.ErrNotExist) {
		return Connection{}, &NotConfiguredError{Base: base}
	}
	if err != nil {
		return Connection{}, fmt.Errorf("чтение подключения %s: %w", base, err)
	}
	var f fileFormat
	if err := json.Unmarshal(data, &f); err != nil {
		return Connection{}, fmt.Errorf("подключение %s повреждено: %w", base, err)
	}
	password, passwordErr := s.open(f.Password)
	key, keyErr := s.open(f.MaskKey)
	c := Connection{Base: base, URL: f.URL, User: f.User, Password: string(password), MaskKey: key}
	if passwordErr != nil {
		return c, &SecretError{text: fmt.Sprintf("подключение %s: пароль не расшифрован (сохранён другим пользователем Windows?), нужен повторный вход", base), err: passwordErr}
	}
	if keyErr != nil {
		return c, &SecretError{text: fmt.Sprintf("подключение %s: ключ меток не расшифрован, нужен повторный вход", base), err: keyErr}
	}
	return c, nil
}

// List возвращает имена сохранённых подключений по алфавиту.
func (s *FileStore) List() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("каталог подключений: %w", err)
	}
	var names []string
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if ok && !e.IsDir() && ValidateBase(name) == nil {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

func (s *FileStore) seal(data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	sealed, err := s.protector.Protect(data)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *FileStore) open(text string) ([]byte, error) {
	if text == "" {
		return nil, nil
	}
	sealed, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	return s.protector.Unprotect(sealed)
}
