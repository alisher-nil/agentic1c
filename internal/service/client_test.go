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
	if err := c.Call(context.Background(), "query", map[string]any{"query": "ВЫБРАТЬ 1"}, &out); err != nil {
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

func TestErrors(t *testing.T) {
	status, reply := 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "u", "p")

	for code, want := range map[int]string{401: "agentic1c login", 403: "ag_ЧтениеДанных", 404: "Agentic1C не загружено"} {
		status, reply = code, "x"
		err := c.Call(context.Background(), "version", nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v", code, err)
		}
	}
	status, reply = 400, `{"error":"Поле \"Ъ\" не найдено"}`
	if err := c.Call(context.Background(), "query", map[string]any{}, nil); err == nil || err.Error() != `сервис ответил 400: Поле "Ъ" не найдено` {
		t.Errorf("ошибка расширения: %v", err)
	}
	status, reply = 500, "Ошибка сервера\n"
	if err := c.Call(context.Background(), "query", map[string]any{}, nil); err == nil || err.Error() != "сервис ответил 500: Ошибка сервера" {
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
	if err := c.Call(ctx, "version", nil, nil); !errors.Is(err, ErrTimeout) {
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
	err := c.Call(ctx, "version", nil, nil)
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
	if err := c.Call(context.Background(), "version", nil, nil); !errors.Is(err, ErrTooLarge) {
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
	if err := c.Call(context.Background(), "version", nil, nil); !errors.As(err, &herr) || herr.Status != http.StatusFound {
		t.Fatalf("перенаправление выполнено: %v", err)
	}
}
