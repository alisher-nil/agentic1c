package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alisher-nil/agentic1c/internal/params"
	"github.com/alisher-nil/agentic1c/internal/service"
)

// QueryRequest — запрос на языке запросов 1С.
type QueryRequest struct {
	Base       string         // пусто — единственное подключение
	Query      string         // текст; в пакете возвращается результат последнего запроса
	Parameters map[string]any // значения параметров, см. params.Normalize
	Limit      int            // 1..MaxLimit; ноль — DefaultLimit
	Timeout    time.Duration  // ноль — ожидание по умолчанию
}

// QueryResult — строки запроса, личные данные в них скрыты метками.
type QueryResult struct {
	service.QueryResult
	// Limit — лимит строк, с которым выполнен запрос.
	Limit int
	// Masked — личные данные скрыты метками.
	Masked bool
}

// Query выполняет запрос. Данные не меняются.
func (a *App) Query(ctx context.Context, req QueryRequest) (QueryResult, error) {
	if strings.TrimSpace(req.Query) == "" {
		return QueryResult{}, errors.New("текст запроса пуст")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		return QueryResult{}, fmt.Errorf("limit — не больше %d строк", MaxLimit)
	}
	values, err := params.Normalize(req.Parameters)
	if err != nil {
		return QueryResult{}, err
	}
	c, err := a.open(req.Base)
	if err != nil {
		return QueryResult{}, err
	}
	r, err := call(ctx, c, a.timeoutOr(req.Timeout), func(ctx context.Context) (service.QueryResult, error) {
		return c.client.Query(ctx, service.QueryRequest{Query: req.Query, Limit: limit, Parameters: values})
	})
	if err != nil {
		return QueryResult{}, err
	}

	out := QueryResult{QueryResult: r, Limit: limit, Masked: c.mask.Enabled()}
	if out.Columns == nil {
		out.Columns = []string{}
	}
	out.Rows = make([][]any, 0, len(r.Rows))
	for _, row := range r.Rows {
		line := make([]any, len(row))
		for i, v := range row {
			name := ""
			if i < len(r.Columns) {
				name = r.Columns[i]
			}
			line[i] = c.mask.Value(v, name)
		}
		out.Rows = append(out.Rows, line)
	}
	return out, nil
}

// EvalRequest — код или выражение на встроенном языке 1С. Задаётся одно из Code и Expression.
type EvalRequest struct {
	Base       string
	Code       string
	Expression string
	// Commit оставляет изменения данных в базе; без него они откатываются.
	Commit  bool
	Timeout time.Duration
}

// EvalResult — итог кода, личные данные скрыты метками.
type EvalResult struct {
	service.EvalResult
	// Committed — вызов с записью, и изменения оставлены в базе.
	Committed bool
}

// Eval выполняет операторы или вычисляет выражение на сервере базы.
func (a *App) Eval(ctx context.Context, req EvalRequest) (EvalResult, error) {
	hasCode, hasExpr := strings.TrimSpace(req.Code) != "", strings.TrimSpace(req.Expression) != ""
	if hasCode == hasExpr {
		return EvalResult{}, errors.New("укажите code или expression, одно из двух")
	}
	c, err := a.open(req.Base)
	if err != nil {
		return EvalResult{}, err
	}
	sreq := service.EvalRequest{Commit: req.Commit}
	if hasExpr {
		sreq.Expression = req.Expression
	} else {
		sreq.Code = req.Code
	}
	r, err := call(ctx, c, a.timeoutOr(req.Timeout), func(ctx context.Context) (service.EvalResult, error) {
		return c.client.Eval(ctx, sreq)
	})
	if err != nil {
		return EvalResult{}, err
	}

	r.Result = c.mask.Value(r.Result, "")
	r.Context = c.mask.Value(r.Context, "")
	r.Error = c.mask.Text(r.Error)
	messages := make([]string, 0, len(r.Messages))
	for _, m := range r.Messages {
		messages = append(messages, c.mask.Text(m))
	}
	r.Messages = messages
	return EvalResult{EvalResult: r, Committed: req.Commit && !r.RolledBack}, nil
}

// CheckQuery проверяет текст запроса, не выполняя его.
func (a *App) CheckQuery(ctx context.Context, base, query string) (service.CheckResult, error) {
	return a.check(ctx, base, (*service.Client).CheckQuery, query)
}

// CheckCode проверяет синтаксис операторов, не выполняя их.
func (a *App) CheckCode(ctx context.Context, base, code string) (service.CheckResult, error) {
	return a.check(ctx, base, (*service.Client).CheckCode, code)
}

// checkMethod — метод проверки клиента: (*service.Client).CheckQuery или CheckCode.
type checkMethod func(*service.Client, context.Context, string) (service.CheckResult, error)

func (a *App) check(ctx context.Context, base string, method checkMethod, text string) (service.CheckResult, error) {
	c, err := a.open(base)
	if err != nil {
		return service.CheckResult{}, err
	}
	r, err := call(ctx, c, a.timeout, func(ctx context.Context) (service.CheckResult, error) {
		return method(c.client, ctx, text)
	})
	if err != nil {
		return service.CheckResult{}, err
	}
	r.Error = c.mask.Text(r.Error)
	return r, nil
}
