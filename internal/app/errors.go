package app

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alisher-nil/agentic1c/internal/service"
)

// ErrNoConnections — не сохранено ни одного подключения, а имя базы не указано.
var ErrNoConnections = errors.New("нет ни одного подключения")

// NoMaskKeyError — в подключении нет ключа меток: без него личные данные ушли бы открытыми. Новый создаёт вход.
type NoMaskKeyError struct{ Base string }

func (e *NoMaskKeyError) Error() string {
	return fmt.Sprintf("в подключении %s нет ключа меток, нужен повторный вход", e.Base)
}

// MultipleBasesError — подключений несколько, а имя базы не указано.
type MultipleBasesError struct {
	Names []string
}

func (e *MultipleBasesError) Error() string {
	return "подключений несколько: " + strings.Join(e.Names, ", ")
}

// TimeoutError — база не ответила за отведённое время. Работа на сервере при этом может продолжаться.
type TimeoutError struct {
	After time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("ответа нет %d с", int(e.After.Seconds()))
}

// Unwrap позволяет проверять errors.Is(err, service.ErrTimeout).
func (e *TimeoutError) Unwrap() error { return service.ErrTimeout }

// maskedError — ошибка сервиса, в тексте которой личные данные заменены метками.
// Исходная ошибка доступна errors.Is/As, но её текст наружу не попадает.
type maskedError struct {
	text string
	err  error
}

func (e *maskedError) Error() string { return e.text }
func (e *maskedError) Unwrap() error { return e.err }
