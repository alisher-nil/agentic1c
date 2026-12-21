// Package mcpserver — сервер MCP: инструменты для запросов к базе 1С и выполнения кода в ней.
//
// Пакет только переводит вызовы MCP в сценарии app и обратно: описания и схемы инструментов, лимит ответа,
// предупреждения и подсказки агенту. Работу с базой, маскировку и вход выполняет app.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/params"
	"github.com/alisher-nil/agentic1c/internal/version"
)

// Options — настройки сервера.
type Options struct {
	// App выполняет сценарии. Обязателен.
	App *app.App
	// Prompter спрашивает имя и пароль у пользователя для инструмента login (окно ОС). nil — вход недоступен.
	Prompter app.Prompter
}

const instructions = `Инструменты работают с базой 1С через расширение Agentic1C.
- query — запрос на языке запросов 1С. Ссылка в ответе — {type, value, text}; её можно передать параметром следующего запроса как есть. Дата в параметре — {"type":"Дата","value":"2025-01-31T00:00:00"}.
- eval — код или выражение на сервере базы. Изменения данных откатываются. Вернуть данные из кода — Контекст.Вставить("Имя", Значение).
- eval_commit — то же, но изменения остаются в базе. Только по просьбе пользователя.
- Откат не отменяет файлы, обращения к другим системам и фоновые задания.
- Личные данные скрыты метками «Вид#…»: одинаковые значения — одинаковые метки.
- Нет ответа вовремя — не повторять: запрос или код может продолжать работать на сервере.
- Нет подключения — login: пользователь вводит пароль в окне Windows, агент его не видит. Пароль у пользователя не спрашивать.
- Сервис не найден (404) — база не опубликована или расширение не загружено: publish публикует базу (пользователь подтверждает права администратора).`

// New создаёт сервер с инструментами.
func New(opts Options) *mcp.Server {
	if opts.App == nil {
		panic("mcpserver: не задан Options.App")
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "agentic1c", Title: "Agentic 1C", Version: version.Version},
		&mcp.ServerOptions{Instructions: instructions})
	h := &handlers{opts: opts}

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "bases",
		Title:       "Базы 1С",
		Description: "Список подключений: адрес, пользователь, версия расширения Agentic1C. Проверяет связь с каждой базой.",
		Annotations: readOnly,
	}, h.bases)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "query",
		Title:       "Запрос к базе 1С",
		Description: "Выполняет запрос на языке запросов 1С и возвращает строки. Данные не меняет. Лимит ставится в сам запрос, кроме запросов с итогами и объединением с порядком или без дублей.",
		Annotations: readOnly,
	}, h.query)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "check_query",
		Title:       "Проверка запроса 1С",
		Description: "Проверяет текст запроса, не выполняя его.",
		Annotations: readOnly,
	}, h.checkQuery)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "eval",
		Title:       "Код в базе 1С (с откатом)",
		Description: "Выполняет операторы (code) или вычисляет выражение (expression) на сервере базы. Изменения данных откатываются. Вернуть данные из кода: Контекст.Вставить(\"Имя\", Значение).",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(true)},
	}, h.eval)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "check_code",
		Title:       "Проверка кода 1С",
		Description: "Проверяет синтаксис операторов, не выполняя их.",
		Annotations: readOnly,
	}, h.checkCode)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "eval_commit",
		Title:       "Код в базе 1С (с записью)",
		Description: "Выполняет операторы или выражение, изменения данных остаются в базе. Только по просьбе пользователя.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true), OpenWorldHint: new(true)},
	}, h.evalCommit)
	mcp.AddTool(s, &mcp.Tool{
		Name:  "login",
		Title: "Вход в базу 1С",
		Description: "Открывает пользователю окно Windows для ввода имени и пароля 1С и сохраняет подключение. " +
			"Пароль не проходит через агента. Нужен один раз на базу и при смене пароля.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)},
	}, h.login)
	mcp.AddTool(s, &mcp.Tool{
		Name:  "publish",
		Title: "Публикация базы 1С в Apache",
		Description: "Публикует HTTP-сервисы расширений базы в Apache 2.4 (доступ только с этого компьютера) или снимает публикацию. " +
			"Меняет настройки Apache и перезапускает службу; права администратора пользователь подтверждает в окне UAC.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true), OpenWorldHint: new(false)},
	}, h.publish)
	return s
}

type handlers struct {
	opts Options
}

// fail переводит ошибку сценария в текст для агента.
func fail(err error, onTimeout string) error {
	return errors.New(explain(err, onTimeout))
}

// seconds — ожидание из аргумента timeoutSec; ноль — по умолчанию app.
func seconds(sec int) time.Duration {
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// --- bases ---

type BasesInput struct{}

type BaseInfo struct {
	Name       string `json:"name"`
	URL        string `json:"url,omitempty"`
	User       string `json:"user,omitempty"`
	Extension  string `json:"extension,omitempty" jsonschema:"Версия расширения Agentic1C в базе"`
	API        int    `json:"api,omitempty"`
	Compatible bool   `json:"compatible"`
	SafeMode   bool   `json:"safeMode"`
	Error      string `json:"error,omitempty"`
}

type BasesOutput struct {
	Program string     `json:"program" jsonschema:"Версия программы agentic1c"`
	Bases   []BaseInfo `json:"bases"`
}

func (h *handlers) bases(ctx context.Context, _ *mcp.CallToolRequest, _ BasesInput) (*mcp.CallToolResult, BasesOutput, error) {
	out := BasesOutput{Program: version.Version, Bases: []BaseInfo{}}
	statuses, err := h.opts.App.Bases(ctx)
	if err != nil {
		return nil, out, fail(err, "")
	}
	for _, st := range statuses {
		info := BaseInfo{Name: st.Name, URL: st.URL, User: st.User, Extension: st.Info.Version, API: st.Info.API,
			Compatible: st.Compatible, SafeMode: st.Info.SafeMode}
		switch {
		case st.Err != nil:
			info.Error = explain(st.Err, "")
		case !st.Compatible:
			info.Error = fmt.Sprintf("протокол расширения %d, программа ждёт %d: обновите расширение или программу", info.API, version.API)
		}
		out.Bases = append(out.Bases, info)
	}
	return nil, out, nil
}

// --- login, publish ---

type LoginInput struct {
	Base string `json:"base" jsonschema:"Имя подключения: латиница, цифры, _ и -. Обычно совпадает с именем базы в публикации."`
	User string `json:"user,omitempty" jsonschema:"Имя пользователя 1С, которое подставить в окно."`
}

type LoginOutput struct {
	Base       string `json:"base"`
	User       string `json:"user" jsonschema:"Пользователь, под которым сервис принял вход."`
	Extension  string `json:"extension" jsonschema:"Версия расширения Agentic1C в базе."`
	API        int    `json:"api"`
	Compatible bool   `json:"compatible"`
	SafeMode   bool   `json:"safeMode"`
}

func (h *handlers) login(ctx context.Context, _ *mcp.CallToolRequest, in LoginInput) (*mcp.CallToolResult, LoginOutput, error) {
	var out LoginOutput
	if h.opts.Prompter == nil {
		return nil, out, errNoPrompter
	}
	// Адреса во входе нет: его задаёт только пользователь (agentic1c login --url), см. app.LoginRequest.
	info, err := h.opts.App.Login(ctx, app.LoginRequest{Base: in.Base, User: in.User}, h.opts.Prompter)
	if err != nil {
		return nil, out, fail(err, "")
	}
	return nil, LoginOutput{Base: in.Base, User: info.User, Extension: info.Version, API: info.API,
		Compatible: info.API == version.API, SafeMode: info.SafeMode}, nil
}

type PublishInput struct {
	Base   string `json:"base" jsonschema:"Имя базы на сервере 1С; оно же станет адресом /<base>."`
	Server string `json:"server,omitempty" jsonschema:"Сервер 1С, по умолчанию localhost."`
	Remove bool   `json:"remove,omitempty" jsonschema:"Снять публикацию."`
}

type PublishOutput struct {
	Message string `json:"message"`
}

func (h *handlers) publish(_ context.Context, _ *mcp.CallToolRequest, in PublishInput) (*mcp.CallToolResult, PublishOutput, error) {
	// Каталога Apache в запросе нет: его задаёт только пользователь (agentic1c publish --apache-root),
	// см. app.PublishRequest.
	msg, err := h.opts.App.Publish(app.PublishRequest{Base: in.Base, Server: in.Server, Remove: in.Remove})
	if err != nil {
		return nil, PublishOutput{}, fail(err, "")
	}
	return nil, PublishOutput{Message: msg}, nil
}

// --- query ---

type QueryInput struct {
	Base       string        `json:"base,omitempty" jsonschema:"Имя подключения. Можно не указывать, если подключение одно."`
	Query      string        `json:"query" jsonschema:"Текст запроса на языке запросов 1С. В пакете возвращается результат последнего запроса."`
	Parameters params.Values `json:"parameters,omitempty" jsonschema:"Параметры запроса: строка, число, булево, массив или структура {type, value}. Дата: {\"type\":\"Дата\",\"value\":\"2025-01-31T00:00:00\"}. Ссылка: как пришла в ответе."`
	Limit      int           `json:"limit,omitempty" jsonschema:"Наибольшее число строк, от 1 до 1000, по умолчанию 100."`
	TimeoutSec int           `json:"timeoutSec,omitempty" jsonschema:"Сколько секунд ждать ответа, по умолчанию 120."`
}

type QueryOutput struct {
	Columns    []string `json:"columns"`
	Rows       [][]any  `json:"rows" jsonschema:"Строки в порядке колонок. Ссылка: {type, value, text}."`
	Truncated  bool     `json:"truncated" jsonschema:"В базе есть ещё строки сверх лимита."`
	Limited    bool     `json:"limited" jsonschema:"Лимит поставлен в сам запрос: лишние строки сервер не выбирал."`
	Masked     bool     `json:"masked" jsonschema:"Личные данные скрыты метками."`
	DurationMs int64    `json:"durationMs"`
	Note       string   `json:"note,omitempty"`
}

func (h *handlers) query(ctx context.Context, _ *mcp.CallToolRequest, in QueryInput) (*mcp.CallToolResult, QueryOutput, error) {
	r, err := h.opts.App.Query(ctx, app.QueryRequest{Base: in.Base, Query: in.Query, Parameters: in.Parameters,
		Limit: in.Limit, Timeout: seconds(in.TimeoutSec)})
	if err != nil {
		return nil, QueryOutput{}, fail(err, queryTimeoutHint)
	}

	out := QueryOutput{Columns: r.Columns, Rows: r.Rows, Truncated: r.Truncated, Limited: r.Limited,
		Masked: r.Masked, DurationMs: r.DurationMs}
	if r.Truncated {
		out.Note = fmt.Sprintf("Показаны первые %d строк, в базе есть ещё.", r.Limit)
		if !r.Limited {
			out.Note += " Сервер выбрал их все: в запрос с итогами или объединением отбор и ПЕРВЫЕ ставить самому."
		}
	}
	// Ответ целиком попадает в разговор: лишние строки отбрасываются с конца.
	size, err := jsonSize(out)
	if err != nil {
		return nil, QueryOutput{}, err
	}
	if size > MaxOutput {
		total := len(out.Rows)
		for len(out.Rows) > 0 && size > MaxOutput {
			out.Rows = out.Rows[:len(out.Rows)*3/4]
			if size, err = jsonSize(out); err != nil {
				return nil, QueryOutput{}, err
			}
		}
		if len(out.Rows) == 0 {
			return nil, QueryOutput{}, fmt.Errorf("даже одна строка ответа больше %d КБ: выберите меньше колонок или обрежьте длинные строки в запросе (ПОДСТРОКА)", MaxOutput/1024)
		}
		out.Truncated = true
		out.Note = fmt.Sprintf("Ответ больше %d КБ: показаны %d строк из %d полученных. Выберите меньше колонок или строк.", MaxOutput/1024, len(out.Rows), total)
	}
	return nil, out, nil
}

// MaxOutput — наибольший ответ инструмента в байтах JSON: он целиком попадает в контекст агента.
const MaxOutput = 200 << 10

func jsonSize(v any) (int, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return 0, fmt.Errorf("ответ не записан в JSON: %w", err)
	}
	return len(data), nil
}

// --- check_query, check_code ---

type CheckQueryInput struct {
	Base  string `json:"base,omitempty" jsonschema:"Имя подключения. Можно не указывать, если подключение одно."`
	Query string `json:"query" jsonschema:"Текст запроса на языке запросов 1С."`
}

type CheckCodeInput struct {
	Base string `json:"base,omitempty" jsonschema:"Имя подключения. Можно не указывать, если подключение одно."`
	Code string `json:"code" jsonschema:"Операторы на встроенном языке 1С."`
}

type CheckOutput struct {
	Valid bool   `json:"valid"`
	Error string `json:"error,omitempty"`
}

func (h *handlers) checkQuery(ctx context.Context, _ *mcp.CallToolRequest, in CheckQueryInput) (*mcp.CallToolResult, CheckOutput, error) {
	r, err := h.opts.App.CheckQuery(ctx, in.Base, in.Query)
	if err != nil {
		return nil, CheckOutput{}, fail(err, "")
	}
	return nil, CheckOutput{Valid: r.Valid, Error: r.Error}, nil
}

func (h *handlers) checkCode(ctx context.Context, _ *mcp.CallToolRequest, in CheckCodeInput) (*mcp.CallToolResult, CheckOutput, error) {
	r, err := h.opts.App.CheckCode(ctx, in.Base, in.Code)
	if err != nil {
		return nil, CheckOutput{}, fail(err, "")
	}
	return nil, CheckOutput{Valid: r.Valid, Error: r.Error}, nil
}

// --- eval, eval_commit ---

type EvalInput struct {
	Base       string `json:"base,omitempty" jsonschema:"Имя подключения. Можно не указывать, если подключение одно."`
	Code       string `json:"code,omitempty" jsonschema:"Операторы на встроенном языке 1С. Вернуть данные: Контекст.Вставить(\"Имя\", Значение)."`
	Expression string `json:"expression,omitempty" jsonschema:"Одно выражение, его значение вернётся в result. Указывается вместо code."`
	TimeoutSec int    `json:"timeoutSec,omitempty" jsonschema:"Сколько секунд ждать ответа, по умолчанию 120."`
}

type EvalOutput struct {
	Success    bool     `json:"success"`
	Type       string   `json:"type,omitempty" jsonschema:"Тип значения выражения."`
	Result     any      `json:"result,omitempty" jsonschema:"Значение выражения."`
	Context    any      `json:"context,omitempty" jsonschema:"Что код положил в Контекст."`
	Error      string   `json:"error,omitempty"`
	RolledBack bool     `json:"rolledBack" jsonschema:"Изменения данных отменены."`
	Committed  bool     `json:"committed" jsonschema:"Вызов с записью: изменения оставлены в базе."`
	Messages   []string `json:"messages" jsonschema:"Сообщения пользователю (Сообщить)."`
	DurationMs int64    `json:"durationMs"`
	Warnings   []string `json:"warnings,omitempty"`
}

func (h *handlers) eval(ctx context.Context, _ *mcp.CallToolRequest, in EvalInput) (*mcp.CallToolResult, EvalOutput, error) {
	return h.run(ctx, in, false)
}

func (h *handlers) evalCommit(ctx context.Context, _ *mcp.CallToolRequest, in EvalInput) (*mcp.CallToolResult, EvalOutput, error) {
	return h.run(ctx, in, true)
}

func (h *handlers) run(ctx context.Context, in EvalInput, commit bool) (*mcp.CallToolResult, EvalOutput, error) {
	r, err := h.opts.App.Eval(ctx, app.EvalRequest{Base: in.Base, Code: in.Code, Expression: in.Expression,
		Commit: commit, Timeout: seconds(in.TimeoutSec)})
	if err != nil {
		return nil, EvalOutput{}, fail(err, codeTimeoutHint)
	}

	out := EvalOutput{
		Success:    r.Success,
		Type:       r.Type,
		Result:     r.Result,
		Context:    r.Context,
		Error:      r.Error,
		RolledBack: r.RolledBack,
		Committed:  r.Committed,
		Messages:   r.Messages,
		DurationMs: r.DurationMs,
	}
	if !commit && !r.RolledBack {
		out.Warnings = append(out.Warnings, "Код сам завершил транзакцию, отката не было: изменения могли остаться в базе.")
	}
	if r.UnfinishedTransaction {
		out.Warnings = append(out.Warnings, "Код не завершил свою транзакцию, она отменена: часть изменений не сохранена.")
	}
	// Код уже выполнен (а с записью — сохранён), поэтому вместо ошибки — ответ без больших частей.
	// Размер, который не удалось посчитать, считается слишком большим.
	if size, err := jsonSize(out); err != nil || size > MaxOutput {
		out.Result, out.Context = nil, nil
		out.Warnings = append(out.Warnings, fmt.Sprintf("Результат и Контекст больше %d КБ и не показаны: верните меньше данных (итоги, ПЕРВЫЕ, отдельные поля).", MaxOutput/1024))
		for len(out.Messages) > 0 {
			if size, err := jsonSize(out); err == nil && size <= MaxOutput {
				break
			}
			out.Messages = out.Messages[:len(out.Messages)/2]
		}
	}
	return nil, out, nil
}
