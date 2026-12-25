// Package service — клиент HTTP-сервиса расширения Agentic1C.
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Client вызывает методы сервиса от имени пользователя 1С.
type Client struct {
	baseURL  string
	user     string
	password string
	http     *http.Client
}

// transport — общий для всех клиентов процесса: соединения переиспользуются, простаивающие закрываются
// по таймауту. Прокси не используется: сервис локальный, а через прокси ушёл бы пароль.
var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}()

// New создаёт клиента. Адрес должен быть локальным: пароль передаётся по HTTP.
func New(baseURL, user, password string) (*Client, error) {
	if err := AssertLocal(baseURL); err != nil {
		return nil, err
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		user:     user,
		password: password,
		http: &http.Client{
			// Перенаправление могло бы увести пароль на другой адрес.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     transport,
		},
	}, nil
}

// DefaultURL — адрес сервиса базы, опубликованной в Apache на этом компьютере под именем base.
func DefaultURL(base string) string {
	return "http://localhost/" + base + "/hs/agentic1c"
}

// ErrBadPort — порт вне 1–65535.
var ErrBadPort = errors.New("порт должен быть от 1 до 65535")

// WithPort — тот же адрес на другом порту. Хост и путь не меняются.
func WithPort(raw string, port int) (string, error) {
	if port < 1 || port > 65535 {
		return "", ErrBadPort
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", ErrNotLocal
	}
	u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	return u.String(), nil
}

// ErrNotLocal — адрес сервиса не на этом компьютере.
var ErrNotLocal = errors.New("адрес сервиса должен быть локальным: пароль передаётся по HTTP")

// AssertLocal проверяет, что адрес указывает на этот компьютер.
func AssertLocal(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
		return ErrNotLocal
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return ErrNotLocal
}

// Ответы сервиса, которые вызывающий различает: errors.Is(err, ErrUnauthorized) и т.д.
// Что с ними делать, решает вызывающий: подсказки агенту и человеку разные.
var (
	ErrUnauthorized = errors.New("сервис не принял имя или пароль (401)")
	ErrForbidden    = errors.New("нет прав на метод сервиса (403)")
	ErrNotFound     = errors.New("сервис не найден (404)")
)

// HTTPError — сервис ответил не 200. Detail может содержать данные базы: перед показом их скрывают.
type HTTPError struct {
	Status int
	Detail string
}

func (e *HTTPError) Error() string {
	if known := e.kind(); known != nil {
		return known.Error()
	}
	return fmt.Sprintf("сервис ответил %d: %s", e.Status, e.Detail)
}

// Is сопоставляет код ответа с ErrUnauthorized, ErrForbidden и ErrNotFound.
func (e *HTTPError) Is(target error) bool {
	known := e.kind()
	return known != nil && known == target
}

func (e *HTTPError) kind() error {
	switch e.Status {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	}
	return nil
}

// ErrTimeout — ответа нет за отведённое время. Работа на сервере при этом может продолжаться.
var ErrTimeout = errors.New("ответа нет вовремя")

// ErrCanceled — вызов отменён клиентом (например, агент прервал инструмент). Работа на сервере может продолжаться.
var ErrCanceled = fmt.Errorf("вызов отменён: %w", context.Canceled)

// LostResponseError — запрос мог дойти до сервиса, но ответ не получен или не разобран: работа могла быть выполнена.
type LostResponseError struct{ err error }

func (e *LostResponseError) Error() string { return e.err.Error() }
func (e *LostResponseError) Unwrap() error { return e.err }

const maxDetail = 2000

// MaxResponse — наибольший ответ сервиса, который программа читает.
const MaxResponse = 32 << 20

// ErrTooLarge — ответ больше MaxResponse.
var ErrTooLarge = errors.New("ответ сервиса больше 32 МБ: уменьшите выборку (меньше строк или колонок, без длинных текстов и хранилищ значений)")

// call вызывает метод path. body == nil — GET, иначе POST с телом JSON. Ответ 200 разбирается в out,
// числа без потери точности (json.Number).
func (c *Client) call(ctx context.Context, path string, body, out any) error {
	method, reader := http.MethodGet, io.Reader(nil)
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		method, reader = http.MethodPost, bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	req.SetBasicAuth(c.user, c.password)

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		if errors.Is(err, context.Canceled) {
			return ErrCanceled
		}
		err = fmt.Errorf("нет связи с сервисом: %w", err)
		// Соединение не установлено — запрос точно не ушёл.
		if op := (*net.OpError)(nil); errors.As(err, &op) && op.Op == "dial" {
			return err
		}
		return &LostResponseError{err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponse+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		if errors.Is(err, context.Canceled) {
			return ErrCanceled
		}
		return &LostResponseError{err: fmt.Errorf("ответ сервиса не прочитан: %w", err)}
	}
	if len(data) > MaxResponse {
		return ErrTooLarge
	}

	if resp.StatusCode == http.StatusOK {
		if out == nil {
			return nil
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return &LostResponseError{err: fmt.Errorf("ответ сервиса не разобран: %w", err)}
		}
		return nil
	}
	return &HTTPError{Status: resp.StatusCode, Detail: detail(data)}
}

// Ошибку оформляет расширение ({"error": ...}), а ошибку самой платформы — простым текстом.
func detail(data []byte) string {
	var e struct {
		Error *string `json:"error"`
	}
	text := string(data)
	if json.Unmarshal(data, &e) == nil && e.Error != nil {
		text = *e.Error
	}
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxDetail {
		text = string([]rune(text)[:maxDetail]) + "…"
	}
	return text
}
