package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// logCalls пишет в журнал каждый вызов инструмента: имя, база, длительность, итог.
//
// Тексты запросов и кода, параметры и данные ответа в журнал не попадают: в них бывают личные данные,
// а журнал Claude Code хранит без меток. Текста ошибки тоже нет: ошибки 1С цитируют строку запроса или кода
// и значения из неё, а маскировка ловит только узнаваемые виды данных (ИИН, телефоны, почту). Вместо текста —
// вид ошибки (errorKind). Текст пишется только на уровне debug, который пользователь включает сам.
func logCalls(log *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if method != "tools/call" || !ok {
				return next(ctx, method, req)
			}
			start := time.Now()
			call := &callNote{}
			res, err := next(context.WithValue(ctx, callKey{}, call), method, req)
			attrs := []any{slog.String("tool", p.Name), slog.Duration("duration", time.Since(start).Round(time.Millisecond))}
			if base := baseArg(p.Arguments); base != "" {
				attrs = append(attrs, slog.String("base", base))
			}
			switch r, _ := res.(*mcp.CallToolResult); {
			case err != nil:
				// Ошибка протокола, а не инструмента: аргументов и данных в ней нет.
				log.Error("вызов не выполнен", append(attrs, slog.String("error", err.Error()))...)
			case r != nil && r.IsError:
				kind := call.kind
				if kind == "" {
					kind = "other" // ошибка не из сценария: разбор аргументов, размер ответа
				}
				log.Warn("вызов с ошибкой", append(attrs, slog.String("kind", kind))...)
				log.Debug("текст ошибки", append(attrs, slog.String("error", resultText(r)))...)
			default:
				log.Info("вызов", attrs...)
			}
			return res, err
		}
	}
}

// callNote — что обработчик сообщил о вызове для журнала.
type callNote struct{ kind string }

type callKey struct{}

// noteError отмечает вид ошибки вызова; вне журнала (без logCalls) ничего не делает.
func noteError(ctx context.Context, err error) {
	if c, ok := ctx.Value(callKey{}).(*callNote); ok {
		c.kind = errorKind(err)
	}
}

// baseArg достаёт из аргументов только имя базы: остальное (запрос, код, параметры) в журнал не идёт.
func baseArg(raw json.RawMessage) string {
	var a struct {
		Base string `json:"base"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	return a.Base
}

// resultText — текст ошибки из ответа инструмента.
func resultText(r *mcp.CallToolResult) string {
	var parts []string
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, " ")
}
