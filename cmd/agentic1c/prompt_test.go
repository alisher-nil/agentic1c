package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/service"
)

// piped — ввод из канала, как agentic1c login --console < файл.
func piped(input string, askUser bool) *consolePrompter {
	return &consolePrompter{in: bufio.NewReader(strings.NewReader(input)), out: io.Discard, askUser: askUser}
}

func TestConsolePrompter(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		input   string
		askUser bool
		req     app.PromptRequest
		want    app.Credentials
	}{
		{"имя и пароль", "Проверка\nучебный\n", true, app.PromptRequest{Base: "b"}, app.Credentials{User: "Проверка", Password: "учебный"}},
		{"прежнее имя по Enter", "\nучебный\r\n", true, app.PromptRequest{Base: "b", User: "Прежний"}, app.Credentials{User: "Прежний", Password: "учебный"}},
		{"другое имя вместо прежнего", "Новый\nучебный", true, app.PromptRequest{Base: "b", User: "Прежний"}, app.Credentials{User: "Новый", Password: "учебный"}},
		{"имя из --user не спрашивается", "учебный\n", false, app.PromptRequest{Base: "b", User: "Ключ"}, app.Credentials{User: "Ключ", Password: "учебный"}},
	}
	for _, c := range cases {
		got, err := piped(c.input, c.askUser).Prompt(ctx, c.req)
		if err != nil || got != c.want {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}

	if _, err := piped("\n\n", true).Prompt(ctx, app.PromptRequest{Base: "b"}); err == nil {
		t.Error("принято пустое имя")
	}
	// Из канала после отказа переспрашивать нечего: иначе вход крутился бы на пустом пароле.
	if _, err := piped("Проверка\nучебный\n", true).Prompt(ctx, app.PromptRequest{Base: "b", Retry: true}); !errors.Is(err, service.ErrUnauthorized) {
		t.Errorf("повтор из канала: %v", err)
	}
}

// В окне виден адрес, куда уйдёт пароль, а при смене — и прежний.
func TestPromptMessage(t *testing.T) {
	r := app.PromptRequest{Base: "b", URL: "http://localhost:8000/b/hs/agentic1c"}
	if m := promptMessage(r); !strings.Contains(m, r.URL) || strings.Contains(m, "прежний") {
		t.Errorf("%q", m)
	}
	r.PrevURL, r.Retry = "http://localhost/b/hs/agentic1c", true
	if m := promptMessage(r); !strings.Contains(m, r.URL) || !strings.Contains(m, "прежний: "+r.PrevURL) || !strings.Contains(m, "не принял") {
		t.Errorf("%q", m)
	}
}
