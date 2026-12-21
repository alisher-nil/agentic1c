package account

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alisher-nil/agentic1c/internal/store"
)

// fakeService отвечает на /version вместо расширения: принимает только пароль «учебный».
func fakeService(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != "учебный" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"service":"agentic1c","version":"0.1.0","api":1,"user":"Проверка"}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSaveKeepsURLAndMaskKey(t *testing.T) {
	srv := fakeService(t)
	st := store.NewMemoryStore()
	ctx := context.Background()
	url := srv.URL + "/b/hs/agentic1c"

	if _, err := Save(ctx, st, "b", url, "Проверка", "учебный"); err != nil {
		t.Fatal(err)
	}
	first, err := st.Load("b")
	if err != nil {
		t.Fatal(err)
	}
	if first.URL != url || len(first.MaskKey) != 32 {
		t.Fatalf("сохранено %q, ключ %d байт", first.URL, len(first.MaskKey))
	}

	// Повторный вход без адреса (login --console, смена пароля) идёт на прежний адрес и не меняет метки.
	if _, err := Save(ctx, st, "b", "", "Другой", "учебный"); err != nil {
		t.Fatal(err)
	}
	second, _ := st.Load("b")
	if second.URL != url || !bytes.Equal(second.MaskKey, first.MaskKey) || second.User != "Другой" {
		t.Fatalf("после повторного входа: %q, ключ сохранён %v, пользователь %q",
			second.URL, bytes.Equal(second.MaskKey, first.MaskKey), second.User)
	}
}

func TestSaveRejects(t *testing.T) {
	srv := fakeService(t)
	st := store.NewMemoryStore()
	ctx := context.Background()

	if _, err := Save(ctx, st, "b", srv.URL, "Проверка", "неверный"); err == nil {
		t.Fatal("сохранено с неверным паролем")
	}
	if _, err := Save(ctx, st, "b", "http://example.com/b", "Проверка", "учебный"); err == nil {
		t.Fatal("сохранено с нелокальным адресом")
	}
	if _, err := Save(ctx, st, "../b", srv.URL, "Проверка", "учебный"); err == nil {
		t.Fatal("сохранено с путём в имени")
	}
	if names, _ := st.List(); len(names) != 0 {
		t.Fatalf("сохранены %v", names)
	}
}
