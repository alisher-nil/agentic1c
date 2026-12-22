package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
)

func TestSplitBase(t *testing.T) {
	for _, args := range [][]string{{"b", "--user", "u"}, {"--user", "u", "b"}} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		user := fs.String("user", "", "")
		base, err := splitBase(fs, args)
		if err != nil || base != "b" || *user != "u" {
			t.Errorf("%v: база %q, пользователь %q, %v", args, base, *user, err)
		}
	}
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	user, url := fs.String("user", "", ""), fs.String("url", "", "")
	if base, err := splitBase(fs, []string{"--user", "u", "b", "--url", "x"}); err != nil || base != "b" || *user != "u" || *url != "x" {
		t.Errorf("ключи по обе стороны: %q %q %q %v", base, *user, *url, err)
	}
	for _, args := range [][]string{{}, {"--user", "u"}, {"../b"}, {"b", "c"}, {"--user", "u", "b", "c"}} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.String("user", "", "")
		if _, err := splitBase(fs, args); err == nil {
			t.Errorf("%v принят", args)
		}
	}
}

func TestExplain(t *testing.T) {
	wrapped := fmt.Errorf("подключение не сохранено: %w", &service.HTTPError{Status: 401})
	if got := explain(wrapped); !strings.Contains(got, "agentic1c login") || !strings.HasPrefix(got, "подключение не сохранено") {
		t.Errorf("401: %s", got)
	}
	if got := explain(&service.HTTPError{Status: 403}); !strings.Contains(got, "ag_ЧтениеДанных") {
		t.Errorf("403: %s", got)
	}
	if got := explain(&service.HTTPError{Status: 404}); !strings.Contains(got, "Подготовка базы") || strings.Contains(got, "publish") {
		t.Errorf("404: %s", got)
	}
	if got := explain(&store.NotConfiguredError{Base: "b"}); got != "подключение b не настроено: выполните agentic1c login b" {
		t.Errorf("не настроено: %s", got)
	}
	if got := explain(errors.New("другое")); got != "другое" {
		t.Errorf("прочее: %s", got)
	}
}

func TestNewLogger(t *testing.T) {
	ctx := context.Background()
	for level, want := range map[string]slog.Level{"": slog.LevelInfo, "debug": slog.LevelDebug, "WARN": slog.LevelWarn, "error": slog.LevelError} {
		l, err := newLogger(level)
		if err != nil || !l.Enabled(ctx, want) || l.Enabled(ctx, want-1) {
			t.Errorf("%q: %v", level, err)
		}
	}
	if l, err := newLogger("off"); err != nil || l.Enabled(ctx, slog.LevelError) {
		t.Errorf("off: %v", err)
	}
	if l, err := newLogger("громко"); err == nil || !strings.Contains(err.Error(), "AGENTIC1C_LOG") || l == nil || !l.Enabled(ctx, slog.LevelInfo) {
		t.Errorf("неверный уровень: %v", err)
	}
}
