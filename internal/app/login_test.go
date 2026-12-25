package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/alisher-nil/agentic1c/internal/store"

	"github.com/alisher-nil/agentic1c/internal/store/storetest"
)

// loginService отвечает на /version вместо расширения: принимает только пароль «учебный».
func loginService(t *testing.T) *httptest.Server {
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

// scripted — «пользователь», который вводит заданные ответы по очереди; ответы кончились — отказ.
type scripted struct {
	answers []Credentials
	asked   []PromptRequest
}

var errClosed = errors.New("окно закрыто")

func (s *scripted) Prompt(_ context.Context, r PromptRequest) (Credentials, error) {
	s.asked = append(s.asked, r)
	if len(s.answers) == 0 {
		return Credentials{}, errClosed
	}
	c := s.answers[0]
	s.answers = s.answers[1:]
	return c, nil
}

func TestLoginKeepsURLAndMaskKey(t *testing.T) {
	srv := loginService(t)
	st := storetest.New()
	a := New(Options{Store: st})
	ctx := context.Background()
	url := srv.URL + "/b/hs/agentic1c"

	p := &scripted{answers: []Credentials{{"Проверка", "учебный"}}}
	if info, err := a.Login(ctx, LoginRequest{Base: "b", URL: url}, p); err != nil || info.User != "Проверка" {
		t.Fatalf("%+v %v", info, err)
	}
	first, err := st.Load("b")
	if err != nil || first.URL != url || len(first.MaskKey) != 32 || first.Password != "учебный" {
		t.Fatalf("сохранено %+v %v", first, err)
	}

	// Повторный вход без адреса (смена пароля) идёт на прежний адрес, не меняет метки и предлагает прежнее имя.
	p = &scripted{answers: []Credentials{{"Другой", "учебный"}}}
	if _, err := a.Login(ctx, LoginRequest{Base: "b"}, p); err != nil {
		t.Fatal(err)
	}
	second, _ := st.Load("b")
	if second.URL != url || !bytes.Equal(second.MaskKey, first.MaskKey) || second.User != "Другой" {
		t.Fatalf("после повторного входа: %+v", second)
	}
	if p.asked[0].User != "Проверка" || p.asked[0].Retry {
		t.Fatalf("спрошено %+v", p.asked)
	}
}

func TestLoginRetriesAfter401(t *testing.T) {
	srv := loginService(t)
	st := storetest.New()
	a := New(Options{Store: st})
	url := srv.URL + "/b/hs/agentic1c"

	p := &scripted{answers: []Credentials{{"Проверка", "неверный"}, {"Проверка", "учебный"}}}
	if _, err := a.Login(context.Background(), LoginRequest{Base: "b", URL: url, User: "Подсказка"}, p); err != nil {
		t.Fatal(err)
	}
	if len(p.asked) != 2 || p.asked[0].User != "Подсказка" || p.asked[0].Retry || p.asked[1].User != "Проверка" || !p.asked[1].Retry {
		t.Fatalf("спрошено %+v", p.asked)
	}

	// Пользователь закрыл окно после отказа: подключение не сохраняется, ошибка — от источника.
	p = &scripted{answers: []Credentials{{"Проверка", "неверный"}}}
	if _, err := a.Login(context.Background(), LoginRequest{Base: "c", URL: url}, p); !errors.Is(err, errClosed) {
		t.Fatalf("ожидался отказ источника: %v", err)
	}
	if _, err := st.Load("c"); err == nil {
		t.Fatal("сохранено подключение с неверным паролем")
	}
}

func TestLoginRejects(t *testing.T) {
	srv := loginService(t)
	st := storetest.New()
	a := New(Options{Store: st})
	ctx := context.Background()

	for _, req := range []LoginRequest{
		{Base: "b", URL: "http://example.com/b"}, // пароль ушёл бы с компьютера
		{Base: "../b", URL: srv.URL},             // путь в имени
		{Base: "b", URL: srv.URL, Port: 8000},    // адрес и порт сразу
		{Base: "b", Port: 70000},                 // порт вне диапазона
	} {
		p := &scripted{answers: []Credentials{{"Проверка", "учебный"}}}
		if _, err := a.Login(ctx, req, p); err == nil {
			t.Errorf("принят %+v", req)
		}
		if len(p.asked) != 0 {
			t.Errorf("%+v: пароль спрошен до проверки адреса и имени", req)
		}
	}
	if names, _ := st.List(); len(names) != 0 {
		t.Fatalf("сохранены %v", names)
	}
}

// Порт меняет только порт прежнего адреса; пароль спрашивается с новым и прежним адресом на виду.
func TestLoginPort(t *testing.T) {
	srv := loginService(t)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	st := storetest.New()
	a := New(Options{Store: st})
	ctx := context.Background()

	oldURL := "http://127.0.0.1:1/b/hs/agentic1c"
	st.Save(store.Connection{Base: "b", URL: oldURL, User: "Прежний", Password: "старый", MaskKey: bytes.Repeat([]byte{7}, 32)})
	p := &scripted{answers: []Credentials{{"Проверка", "учебный"}}}
	if _, err := a.Login(ctx, LoginRequest{Base: "b", Port: port}, p); err != nil {
		t.Fatal(err)
	}
	newURL := srv.URL + "/b/hs/agentic1c"
	if len(p.asked) != 1 || p.asked[0].URL != newURL || p.asked[0].PrevURL != oldURL || p.asked[0].User != "Прежний" {
		t.Fatalf("спрошено %+v", p.asked)
	}
	conn, _ := st.Load("b")
	if conn.URL != newURL || conn.Password != "учебный" || conn.MaskKey[0] != 7 {
		t.Fatalf("сохранено %+v", conn)
	}

	// Тот же адрес — не смена: прежний адрес не показывается.
	p = &scripted{answers: []Credentials{{"Проверка", "учебный"}}}
	if _, err := a.Login(ctx, LoginRequest{Base: "b", Port: port}, p); err != nil || p.asked[0].PrevURL != "" {
		t.Fatalf("спрошено %+v %v", p.asked, err)
	}

	// Новое подключение: адрес по умолчанию на этом порту.
	p = &scripted{}
	if _, err := a.Login(ctx, LoginRequest{Base: "c", Port: 8000}, p); !errors.Is(err, errClosed) {
		t.Fatal(err)
	}
	if p.asked[0].URL != "http://localhost:8000/c/hs/agentic1c" || p.asked[0].PrevURL != "" {
		t.Fatalf("спрошено %+v", p.asked)
	}
}

// protector шифрует «как есть»; broken — расшифровка не удаётся, как после смены профиля Windows.
type protector struct{ broken bool }

func (protector) Protect(b []byte) ([]byte, error) { return b, nil }
func (p protector) Unprotect(b []byte) ([]byte, error) {
	if p.broken {
		return nil, errors.New("чужой ключ")
	}
	return b, nil
}

func TestLoginAfterSecretError(t *testing.T) {
	srv := loginService(t)
	dir, ctx := t.TempDir(), context.Background()
	url := srv.URL + "/pub/hs/agentic1c"
	good := store.NewFileStore(dir, protector{})
	if err := good.Save(store.Connection{Base: "b", URL: url, User: "Прежний", Password: "старый", MaskKey: []byte("ключ")}); err != nil {
		t.Fatal(err)
	}
	p := &scripted{answers: []Credentials{{"Прежний", "учебный"}}}
	if _, err := New(Options{Store: store.NewFileStore(dir, protector{broken: true})}).Login(ctx, LoginRequest{Base: "b"}, p); err != nil {
		t.Fatal(err)
	}
	if p.asked[0].URL != url || p.asked[0].User != "Прежний" {
		t.Errorf("в окне: %+v", p.asked[0])
	}
	if c, err := good.Load("b"); err != nil || c.URL != url || len(c.MaskKey) != 32 {
		t.Errorf("сохранено: %+v %v", c, err)
	}

	// Повреждённый файл вход не перезаписывает и пароль не спрашивает.
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	p = &scripted{}
	if _, err := New(Options{Store: good}).Login(ctx, LoginRequest{Base: "b"}, p); err == nil || len(p.asked) != 0 {
		t.Errorf("повреждённый файл: %v, спрошено %d", err, len(p.asked))
	}
}
