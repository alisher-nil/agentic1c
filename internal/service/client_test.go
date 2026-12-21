package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAssertLocal(t *testing.T) {
	for _, u := range []string{"http://localhost/b/hs/agentic1c", "http://127.0.0.1:8080/x", "https://[::1]/x", "http://LOCALHOST/x"} {
		if err := AssertLocal(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"http://example.com/x", "ftp://localhost/x", "localhost/x", "http://10.0.0.1/x", "http://localhost.example.com/x"} {
		if err := AssertLocal(u); !errors.Is(err, ErrNotLocal) {
			t.Errorf("%s принят", u)
		}
	}
}

func TestWithPort(t *testing.T) {
	for raw, want := range map[string]string{
		"http://localhost/b/hs/agentic1c":      "http://localhost:8000/b/hs/agentic1c",
		"http://127.0.0.1:8080/b/hs/agentic1c": "http://127.0.0.1:8000/b/hs/agentic1c",
		"https://[::1]/b":                      "https://[::1]:8000/b",
	} {
		if got, err := WithPort(raw, 8000); err != nil || got != want {
			t.Errorf("%s: %q %v", raw, got, err)
		}
	}
	for _, port := range []int{-1, 0, 65536} {
		if _, err := WithPort("http://localhost/b", port); !errors.Is(err, ErrBadPort) {
			t.Errorf("порт %d принят: %v", port, err)
		}
	}
}

func TestCall(t *testing.T) {
	var path, body, user, pass, ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ctype = r.URL.Path, r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		user, pass, _ = r.BasicAuth()
		io.WriteString(w, `{"big":12345678901234567890,"text":"Проверка"}`)
	}))
	defer srv.Close()

	c, err := New(srv.URL+"/base/hs/agentic1c/", "Проверка", "учебный")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := c.call(context.Background(), "query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out); err != nil {
		t.Fatal(err)
	}
	if path != "/base/hs/agentic1c/query" || user != "Проверка" || pass != "учебный" || !strings.HasPrefix(ctype, "application/json") {
		t.Fatalf("путь %s, вход %s:%s, тип %s", path, user, pass, ctype)
	}
	if body != `{"query":"ВЫБРАТЬ 1"}` {
		t.Fatalf("тело %s", body)
	}
	if out["big"] != json.Number("12345678901234567890") || out["text"] != "Проверка" {
		t.Fatalf("ответ %v", out)
	}
}

// Методы протокола шлют свои пути и тела и разбирают ответы. Имена полей — как в модуле ag_Сервис.
func TestProtocol(t *testing.T) {
	var path, body string
	reply := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")
	ctx := context.Background()

	reply = `{"columns":["А"],"rows":[[1]],"truncated":true,"limited":true,"duration_ms":7}`
	q, err := c.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1", Limit: 5, Parameters: map[string]any{"П": json.Number("12345678901234567890")}})
	if err != nil || path != "/query" || body != `{"query":"ВЫБРАТЬ 1","limit":5,"parameters":{"П":12345678901234567890}}` {
		t.Fatalf("query: %s %s %v", path, body, err)
	}
	if len(q.Rows) != 1 || q.Rows[0][0] != json.Number("1") || !q.Truncated || !q.Limited || q.DurationMs != 7 {
		t.Fatalf("query: %+v", q)
	}

	reply = `{"success":true,"type":"Число","result":2,"rolledBack":true,"unfinishedTransaction":true,"messages":["м"],"duration_ms":3}`
	ev, err := c.Eval(ctx, EvalRequest{Expression: "1+1"})
	if err != nil || path != "/code" || body != `{"expression":"1+1","commit":false}` {
		t.Fatalf("eval: %s %s %v", path, body, err)
	}
	if !ev.Success || ev.Type != "Число" || ev.Result != json.Number("2") || !ev.RolledBack || !ev.UnfinishedTransaction || ev.Messages[0] != "м" || ev.DurationMs != 3 {
		t.Fatalf("eval: %+v", ev)
	}
	if _, err := c.Eval(ctx, EvalRequest{Code: "А = 1", Commit: true}); err != nil || body != `{"code":"А = 1","commit":true}` {
		t.Fatalf("eval commit: %s %v", body, err)
	}

	reply = `{"valid":false,"error":"ошибка"}`
	if r, err := c.CheckQuery(ctx, "ВЫБРАТЬ"); err != nil || path != "/check-query" || body != `{"query":"ВЫБРАТЬ"}` || r.Valid || r.Error != "ошибка" {
		t.Fatalf("check-query: %s %s %+v %v", path, body, r, err)
	}
	if r, err := c.CheckCode(ctx, "А ="); err != nil || path != "/check-code" || body != `{"code":"А ="}` || r.Valid {
		t.Fatalf("check-code: %s %s %+v %v", path, body, r, err)
	}

	reply = `{"service":"agentic1c","version":"0.1.0","api":1,"user":"Проверка","safeMode":true}`
	if v, err := c.Version(ctx); err != nil || path != "/version" || body != "" || v.API != 1 || !v.SafeMode || v.User != "Проверка" {
		t.Fatalf("version: %s %+v %v", path, v, err)
	}
}

func TestErrors(t *testing.T) {
	status, reply := 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")

	for code, want := range map[int]error{401: ErrUnauthorized, 403: ErrForbidden, 404: ErrNotFound} {
		status, reply = code, "x"
		_, err := c.Version(context.Background())
		if !errors.Is(err, want) || errors.Is(err, ErrTimeout) {
			t.Errorf("%d: %v", code, err)
		}
	}
	status, reply = 400, "x"
	if _, err := c.Version(context.Background()); errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrNotFound) {
		t.Errorf("400 опознан как известный ответ: %v", err)
	}
	status, reply = 400, `{"error":"Поле \"Ъ\" не найдено"}`
	if err := c.call(context.Background(), "query", map[string]any{}, nil); err == nil || err.Error() != `сервис ответил 400: Поле "Ъ" не найдено` {
		t.Errorf("ошибка расширения: %v", err)
	}
	status, reply = 500, "Ошибка сервера\n"
	if err := c.call(context.Background(), "query", map[string]any{}, nil); err == nil || err.Error() != "сервис ответил 500: Ошибка сервера" {
		t.Errorf("ошибка платформы: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := c.call(ctx, "version", nil, nil); !errors.Is(err, ErrTimeout) {
		t.Fatalf("ожидался тайм-аут: %v", err)
	}
}

func TestCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	err := c.call(ctx, "version", nil, nil)
	if !errors.Is(err, ErrCanceled) || !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "нет связи") {
		t.Fatalf("ожидалась отмена: %v", err)
	}
}

func TestTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("x", 1<<20))
		for i := 0; i <= MaxResponse>>20; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")
	if err := c.call(context.Background(), "version", nil, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ожидалась ошибка размера: %v", err)
	}
}

func TestNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/", http.StatusFound)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")
	var herr *HTTPError
	if err := c.call(context.Background(), "version", nil, nil); !errors.As(err, &herr) || herr.Status != http.StatusFound {
		t.Fatalf("перенаправление выполнено: %v", err)
	}
}
