package service

import "context"

// Протокол HTTP-сервиса расширения Agentic1C (номер — version.API). Имена полей JSON здесь должны
// совпадать с модулем ag_Сервис расширения: менять их можно только вместе с номером протокола.

// Пути методов сервиса относительно адреса подключения.
const (
	pathVersion    = "version"
	pathQuery      = "query"
	pathCheckQuery = "check-query"
	pathCode       = "code"
	pathCheckCode  = "check-code"
)

// Info — ответ /version.
type Info struct {
	Service  string `json:"service"`
	Version  string `json:"version"`
	API      int    `json:"api"`
	User     string `json:"user"`
	SafeMode bool   `json:"safeMode"`
}

// QueryRequest — тело /query.
type QueryRequest struct {
	Query string `json:"query"`
	// Limit — наибольшее число строк; расширение ставит его в сам запрос, где это не меняет результат.
	Limit int `json:"limit"`
	// Parameters — значения параметров: строка, число, булево, массив или {type, value}.
	Parameters map[string]any `json:"parameters"`
}

// QueryResult — ответ /query. Числа приходят как json.Number, ссылки — как {type, value, text}.
type QueryResult struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
	// Truncated — строк больше лимита.
	Truncated bool `json:"truncated"`
	// Limited — лимит поставлен в сам запрос, лишние строки сервер не выбирал.
	Limited    bool  `json:"limited"`
	DurationMs int64 `json:"duration_ms"`
}

// EvalRequest — тело /code. Задаётся одно из Code и Expression: расширение смотрит, какое поле есть.
type EvalRequest struct {
	Code       string `json:"code,omitempty"`
	Expression string `json:"expression,omitempty"`
	// Commit оставляет изменения данных в базе; без него они откатываются.
	Commit bool `json:"commit"`
}

// EvalResult — ответ /code.
type EvalResult struct {
	Success bool `json:"success"`
	// Type и Result — тип и значение выражения.
	Type   string `json:"type"`
	Result any    `json:"result"`
	// Context — что код положил в Контекст.
	Context any    `json:"context"`
	Error   string `json:"error"`
	// RolledBack — транзакция была активна после кода и отменена.
	RolledBack bool `json:"rolledBack"`
	// UnfinishedTransaction — код с записью оставил открытую транзакцию, она отменена.
	UnfinishedTransaction bool     `json:"unfinishedTransaction"`
	Messages              []string `json:"messages"`
	DurationMs            int64    `json:"duration_ms"`
}

// CheckResult — ответ /check-query и /check-code.
type CheckResult struct {
	Valid bool   `json:"valid"`
	Error string `json:"error"`
}

type checkQueryRequest struct {
	Query string `json:"query"`
}

type checkCodeRequest struct {
	Code string `json:"code"`
}

// Version спрашивает версию расширения и пользователя, под которым идёт работа.
func (c *Client) Version(ctx context.Context) (Info, error) {
	var r Info
	err := c.call(ctx, pathVersion, nil, &r)
	return r, err
}

// Query выполняет запрос на языке запросов 1С.
func (c *Client) Query(ctx context.Context, req QueryRequest) (QueryResult, error) {
	var r QueryResult
	err := c.call(ctx, pathQuery, req, &r)
	return r, err
}

// CheckQuery проверяет текст запроса, не выполняя его.
func (c *Client) CheckQuery(ctx context.Context, query string) (CheckResult, error) {
	var r CheckResult
	err := c.call(ctx, pathCheckQuery, checkQueryRequest{Query: query}, &r)
	return r, err
}

// Eval выполняет операторы или вычисляет выражение на сервере базы.
func (c *Client) Eval(ctx context.Context, req EvalRequest) (EvalResult, error) {
	var r EvalResult
	err := c.call(ctx, pathCode, req, &r)
	return r, err
}

// CheckCode проверяет синтаксис операторов, не выполняя их.
func (c *Client) CheckCode(ctx context.Context, code string) (CheckResult, error) {
	var r CheckResult
	err := c.call(ctx, pathCheckCode, checkCodeRequest{Code: code}, &r)
	return r, err
}
