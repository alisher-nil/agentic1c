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
// а журнал Claude Code хранит без меток. Текст ошибки пишется: его уже очистил app (метки вместо данных).
func logCalls(log *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if method != "tools/call" || !ok {
				return next(ctx, method, req)
			}
			start := time.Now()
			res, err := next(ctx, method, req)
			attrs := []any{slog.String("tool", p.Name), slog.Duration("duration", time.Since(start).Round(time.Millisecond))}
			if base := baseArg(p.Arguments); base != "" {
				attrs = append(attrs, slog.String("base", base))
			}
			switch r, _ := res.(*mcp.CallToolResult); {
			case err != nil:
				log.Error("вызов не выполнен", append(attrs, slog.String("error", err.Error()))...)
			case r != nil && r.IsError:
				log.Warn("вызов с ошибкой", append(attrs, slog.String("error", resultText(r)))...)
			default:
				log.Info("вызов", attrs...)
			}
			return res, err
		}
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
