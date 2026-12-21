package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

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

func TestPublish(t *testing.T) {
	var got PublishRequest
	a := New(Options{Store: storetest.New(), Publish: func(r PublishRequest) (string, error) {
		got = r
		return "готово", nil
	}})
	if msg, err := a.Publish(PublishRequest{Base: "b", Remove: true}); err != nil || msg != "готово" || got.Base != "b" || !got.Remove {
		t.Fatalf("%q %v %+v", msg, err, got)
	}
	if _, err := a.Publish(PublishRequest{Base: "../x"}); err == nil {
		t.Fatal("принято имя с путём")
	}
	if _, err := New(Options{Store: storetest.New()}).Publish(PublishRequest{Base: "b"}); !errors.Is(err, ErrPublishUnavailable) {
		t.Fatalf("без Publisher: %v", err)
	}
}
