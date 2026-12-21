// Package server — сервер MCP: инструменты для запросов к базе 1С и выполнения кода в ней.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/alisher-nil/agentic1c/internal/account"
	"github.com/alisher-nil/agentic1c/internal/mask"
	"github.com/alisher-nil/agentic1c/internal/params"
	"github.com/alisher-nil/agentic1c/internal/publish"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/version"
)

// Options — настройки сервера.
type Options struct {
	Store account.Store
	// NoMask показывает данные без меток. Включает только пользователь, в настройках запуска.
	NoMask bool
	// Timeout — ожидание ответа базы по умолчанию.
	Timeout time.Duration
	// Login спрашивает имя и пароль у пользователя и сохраняет подключение. По умолчанию — окно Windows.
	Login func(ctx context.Context, st account.Store, base, url, user string) (service.Info, error)
	// Publish публикует базу в Apache. По умолчанию — с запросом прав администратора через UAC.
	Publish func(o publish.Options) (string, error)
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
	if opts.Timeout <= 0 {
		opts.Timeout = 120 * time.Second
	}
	if opts.Login == nil {
		opts.Login = account.PromptAndSave
	}
	if opts.Publish == nil {
		opts.Publish = publish.RunElevated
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

// session — подключение и маскировщик для одного вызова.
type session struct {
	conn   store.Connection
	client *service.Client
	mask   *mask.Masker
}

func (h *handlers) open(base string) (*session, error) {
	if base == "" {
		names, err := h.opts.Store.List()
		if err != nil {
			return nil, err
		}
		switch len(names) {
		case 0:
			return nil, errors.New("нет ни одного подключения: пользователь выполняет в своём терминале agentic1c login <база>")
		case 1:
			base = names[0]
		default:
			return nil, fmt.Errorf("подключений несколько, укажите base: %s", strings.Join(names, ", "))
		}
	}
	conn, err := h.opts.Store.Load(base)
	if err != nil {
		return nil, errors.New(explain(err))
	}
	client, err := service.New(conn.URL, conn.User, conn.Password)
	if err != nil {
		return nil, err
	}
	key := conn.MaskKey
	if h.opts.NoMask {
		key = nil
	}
	return &session{conn: conn, client: client, mask: mask.New(key)}, nil
}

func (h *handlers) timeout(sec int) time.Duration {
	if sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return h.opts.Timeout
}

// call вызывает метод сервиса с таймаутом и переводит ошибку в понятный агенту текст без личных данных.
func call[T any](ctx context.Context, s *session, timeout time.Duration, onTimeout string,
	method func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := method(ctx)
	if errors.Is(err, service.ErrTimeout) {
		return r, fmt.Errorf("ответа нет %d с. %s", int(timeout.Seconds()), onTimeout)
	}
	if err != nil {
		return r, errors.New(s.mask.Text(explain(err)))
	}
	return r, nil
}

// explain добавляет к ошибке сервиса или хранилища, что делать агенту.
func explain(err error) string {
	var nc *store.NotConfiguredError
	switch {
	case errors.As(err, &nc):
		return err.Error() + ": вход — инструмент login (пользователь вводит пароль в окне) или agentic1c login " + nc.Base + " в терминале пользователя"
	case errors.Is(err, service.ErrUnauthorized):
		return err.Error() + ": вход заново — login (пользователь вводит пароль в окне) или agentic1c login в его терминале"
	case errors.Is(err, service.ErrForbidden):
		return err.Error() + ": пользователю 1С не назначена роль ag_ЧтениеДанных или ag_ВыполнениеКода — сказать пользователю"
	case errors.Is(err, service.ErrNotFound):
		return err.Error() + ": база не опубликована (publish) или расширение Agentic1C не загружено"
	}
	return err.Error()
}

const (
	queryTimeoutHint = "Запрос продолжает работать на сервере: не повторять его, а сузить отбор."
	codeTimeoutHint  = "Код мог продолжить работу на сервере: не повторять, сначала проверить результат."
)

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
	names, err := h.opts.Store.List()
	if err != nil {
		return nil, out, err
	}
	for _, name := range names {
		info := BaseInfo{Name: name}
		s, err := h.open(name)
		if err == nil {
			info.URL, info.User = s.conn.URL, s.conn.User
			var v service.Info
			v, err = call(ctx, s, 15*time.Second, "", s.client.Version)
			info.Extension, info.API, info.SafeMode = v.Version, v.API, v.SafeMode
			info.Compatible = err == nil && v.API == version.API
			if err == nil && v.User != "" {
				info.User = v.User
			}
		}
		if err != nil {
			info.Error = err.Error()
		} else if !info.Compatible {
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
	// Адрес агент не задаёт: иначе он мог бы направить введённый пароль на свой локальный порт.
	// Берётся прежний адрес подключения или адрес по умолчанию; другой задаёт пользователь командой agentic1c login --url.
	info, err := h.opts.Login(ctx, h.opts.Store, in.Base, "", in.User)
	if err != nil {
		return nil, out, err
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
	if err := store.ValidateBase(in.Base); err != nil {
		return nil, PublishOutput{}, err
	}
	// Каталог Apache агент не задаёт: из него от имени администратора запускается bin\httpd.exe.
	// Он берётся по службе Apache; другой задаёт пользователь командой agentic1c publish --apache-root.
	msg, err := h.opts.Publish(publish.Options{Base: in.Base, Server: in.Server, Remove: in.Remove})
	return nil, PublishOutput{Message: msg}, err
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
	var out QueryOutput
	if strings.TrimSpace(in.Query) == "" {
		return nil, out, errors.New("текст запроса пуст")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		return nil, out, errors.New("limit — не больше 1000 строк")
	}
	values, err := params.Normalize(in.Parameters)
	if err != nil {
		return nil, out, err
	}
	s, err := h.open(in.Base)
	if err != nil {
		return nil, out, err
	}
	a, err := call(ctx, s, h.timeout(in.TimeoutSec), queryTimeoutHint, func(ctx context.Context) (service.QueryResult, error) {
		return s.client.Query(ctx, service.QueryRequest{Query: in.Query, Limit: limit, Parameters: values})
	})
	if err != nil {
		return nil, out, err
	}

	out = QueryOutput{Columns: a.Columns, Rows: make([][]any, 0, len(a.Rows)), Truncated: a.Truncated,
		Limited: a.Limited, Masked: s.mask.Enabled(), DurationMs: a.DurationMs}
	if out.Columns == nil {
		out.Columns = []string{}
	}
	for _, row := range a.Rows {
		line := make([]any, len(row))
		for i, v := range row {
			name := ""
			if i < len(a.Columns) {
				name = a.Columns[i]
			}
			line[i] = s.mask.Value(v, name)
		}
		out.Rows = append(out.Rows, line)
	}
	if a.Truncated {
		out.Note = fmt.Sprintf("Показаны первые %d строк, в базе есть ещё.", limit)
		if !a.Limited {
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
	return h.check(ctx, in.Base, (*service.Client).CheckQuery, in.Query)
}

func (h *handlers) checkCode(ctx context.Context, _ *mcp.CallToolRequest, in CheckCodeInput) (*mcp.CallToolResult, CheckOutput, error) {
	return h.check(ctx, in.Base, (*service.Client).CheckCode, in.Code)
}

// checkMethod — метод проверки клиента: (*service.Client).CheckQuery или CheckCode.
type checkMethod func(*service.Client, context.Context, string) (service.CheckResult, error)

func (h *handlers) check(ctx context.Context, base string, method checkMethod, text string) (*mcp.CallToolResult, CheckOutput, error) {
	var out CheckOutput
	s, err := h.open(base)
	if err != nil {
		return nil, out, err
	}
	a, err := call(ctx, s, h.opts.Timeout, "", func(ctx context.Context) (service.CheckResult, error) {
		return method(s.client, ctx, text)
	})
	if err != nil {
		return nil, out, err
	}
	return nil, CheckOutput{Valid: a.Valid, Error: s.mask.Text(a.Error)}, nil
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
	var out EvalOutput
	hasCode, hasExpr := strings.TrimSpace(in.Code) != "", strings.TrimSpace(in.Expression) != ""
	if hasCode == hasExpr {
		return nil, out, errors.New("укажите code или expression, одно из двух")
	}
	s, err := h.open(in.Base)
	if err != nil {
		return nil, out, err
	}
	req := service.EvalRequest{Commit: commit}
	if hasExpr {
		req.Expression = in.Expression
	} else {
		req.Code = in.Code
	}
	a, err := call(ctx, s, h.timeout(in.TimeoutSec), codeTimeoutHint, func(ctx context.Context) (service.EvalResult, error) {
		return s.client.Eval(ctx, req)
	})
	if err != nil {
		return nil, out, err
	}

	out = EvalOutput{
		Success:    a.Success,
		Type:       a.Type,
		Result:     s.mask.Value(a.Result, ""),
		Context:    s.mask.Value(a.Context, ""),
		Error:      s.mask.Text(a.Error),
		RolledBack: a.RolledBack,
		Committed:  commit && !a.RolledBack,
		Messages:   make([]string, 0, len(a.Messages)),
		DurationMs: a.DurationMs,
	}
	for _, m := range a.Messages {
		out.Messages = append(out.Messages, s.mask.Text(m))
	}
	if !commit && !a.RolledBack {
		out.Warnings = append(out.Warnings, "Код сам завершил транзакцию, отката не было: изменения могли остаться в базе.")
	}
	if a.UnfinishedTransaction {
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
