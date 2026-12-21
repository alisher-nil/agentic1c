// Package app — сценарии работы с базами 1С: выбор подключения, запросы, код, проверка связи, вход, публикация.
//
// Пакет не знает ни про MCP, ни про Windows: их подключает вызывающий. Ошибки он отдаёт типизированными
// и без личных данных, а что с ними делать, подсказывает верхний слой — агенту и человеку по-разному.
package app

import (
	"context"
	"errors"
	"time"

	"github.com/alisher-nil/agentic1c/internal/mask"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
)

// Store — хранилище подключений: store.FileStore или storetest.Memory.
type Store interface {
	Save(store.Connection) error
	Load(base string) (store.Connection, error)
	List() ([]string, error)
}

const (
	// DefaultTimeout — ожидание ответа на запрос, код и проверку, если вызывающий не задал своё.
	DefaultTimeout = 120 * time.Second
	// StatusTimeout — ожидание /version при проверке связи с базой по умолчанию (bases).
	StatusTimeout = 15 * time.Second
	// DefaultLimit и MaxLimit — число строк запроса по умолчанию и наибольшее.
	DefaultLimit = 100
	MaxLimit     = 1000
)

// Options — настройки приложения.
type Options struct {
	Store Store
	// NoMask показывает данные без меток. Включает только пользователь, в настройках запуска.
	NoMask bool
	// Timeout — ожидание ответа базы по умолчанию; ноль — DefaultTimeout.
	Timeout time.Duration
	// Publish публикует базу; nil — публикация недоступна.
	Publish Publisher
}

// App выполняет сценарии над подключениями из хранилища.
type App struct {
	store   Store
	noMask  bool
	timeout time.Duration
	publish Publisher
}

// New создаёт приложение.
func New(o Options) *App {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	return &App{store: o.Store, noMask: o.NoMask, timeout: o.Timeout, publish: o.Publish}
}

// Connections возвращает имена сохранённых подключений по алфавиту.
func (a *App) Connections() ([]string, error) {
	return a.store.List()
}

// connection — подключение, клиент и маскировщик для одного вызова.
type connection struct {
	store.Connection
	client *service.Client
	mask   *mask.Masker
}

// open выбирает подключение. Пустое имя — единственное сохранённое подключение.
func (a *App) open(base string) (*connection, error) {
	if base == "" {
		names, err := a.store.List()
		if err != nil {
			return nil, err
		}
		switch len(names) {
		case 0:
			return nil, ErrNoConnections
		case 1:
			base = names[0]
		default:
			return nil, &MultipleBasesError{Names: names}
		}
	}
	conn, err := a.store.Load(base)
	if err != nil {
		return nil, err
	}
	client, err := service.New(conn.URL, conn.User, conn.Password)
	if err != nil {
		return nil, err
	}
	key := conn.MaskKey
	if a.noMask {
		key = nil
	}
	return &connection{Connection: conn, client: client, mask: mask.New(key)}, nil
}

// timeoutOr — заданное ожидание или ожидание по умолчанию.
func (a *App) timeoutOr(t time.Duration) time.Duration {
	if t > 0 {
		return t
	}
	return a.timeout
}

// call вызывает метод сервиса с таймаутом. Таймаут становится *TimeoutError, прочие ошибки —
// текстом без личных данных, который по-прежнему распознаётся через errors.Is/As.
func call[T any](ctx context.Context, c *connection, timeout time.Duration, method func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := method(ctx)
	switch {
	case err == nil:
		return r, nil
	case errors.Is(err, service.ErrTimeout):
		return r, &TimeoutError{After: timeout}
	default:
		return r, &maskedError{text: c.mask.Text(err.Error()), err: err}
	}
}
