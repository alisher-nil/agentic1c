package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/store/storetest"
)

// fake отвечает вместо расширения в базе. Все данные вымышлены.
type fake struct {
	mu     sync.Mutex
	status int
	reply  string
	delay  time.Duration
	body   map[string]any
}

func (f *fake) set(status int, reply string, delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.reply, f.delay = status, reply, delay
}

func (f *fake) lastBody() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.body
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.body = nil
	json.Unmarshal(data, &f.body)
	status, reply, delay := f.status, f.reply, f.delay
	f.mu.Unlock()
	time.Sleep(delay)
	w.WriteHeader(status)
	io.WriteString(w, reply)
}

// newFake поднимает фейк и сохраняет подключение base к нему.
func newFake(t *testing.T, st *storetest.Memory, base string) *fake {
	t.Helper()
	f := &fake{status: 200, reply: "{}"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	if err := st.Save(store.Connection{Base: base, URL: srv.URL + "/" + base + "/hs/agentic1c", User: "Проверка",
		Password: "учебный", MaskKey: []byte("учебный ключ")}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOpen(t *testing.T) {
	st := storetest.New()
	a := New(Options{Store: st})
	ctx := context.Background()

	if _, err := a.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); !errors.Is(err, ErrNoConnections) {
		t.Fatalf("без подключений: %v", err)
	}
	f := newFake(t, st, "one")
	f.set(200, `{"columns":["А"],"rows":[[1]]}`, 0)
	if r, err := a.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); err != nil || len(r.Rows) != 1 {
		t.Fatalf("единственное подключение: %+v %v", r, err)
	}
	newFake(t, st, "two")
	var mb *MultipleBasesError
	if _, err := a.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); !errors.As(err, &mb) || strings.Join(mb.Names, ",") != "one,two" {
		t.Fatalf("несколько подключений: %v", err)
	}
	var nc *store.NotConfiguredError
	if _, err := a.Query(ctx, QueryRequest{Base: "none", Query: "ВЫБРАТЬ 1"}); !errors.As(err, &nc) {
		t.Fatalf("нет подключения: %v", err)
	}
}

func TestQuery(t *testing.T) {
	st := storetest.New()
	f := newFake(t, st, "b")
	ctx := context.Background()
	f.set(200, `{"columns":["Контрагент","Сумма"],"rows":[["ТОО Ромашка",10]],"truncated":true,"limited":true,"duration_ms":4}`, 0)

	r, err := New(Options{Store: st}).Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1", Parameters: map[string]any{"Код": json.Number("12345678901234567890")}})
	if err != nil {
		t.Fatal(err)
	}
	name, _ := r.Rows[0][0].(string)
	if !strings.HasPrefix(name, "Имя#") || r.Rows[0][1] != json.Number("10") || !r.Masked || !r.Truncated || r.Limit != DefaultLimit || r.DurationMs != 4 {
		t.Fatalf("%+v", r)
	}
	body := f.lastBody()
	if body["limit"] != float64(DefaultLimit) || body["query"] != "ВЫБРАТЬ 1" {
		t.Fatalf("тело %v", body)
	}

	raw, err := New(Options{Store: st, NoMask: true}).Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"})
	if err != nil || raw.Rows[0][0] != "ТОО Ромашка" || raw.Masked {
		t.Fatalf("без меток: %+v %v", raw, err)
	}

	a := New(Options{Store: st})
	for _, req := range []QueryRequest{{Query: " "}, {Query: "ВЫБРАТЬ 1", Limit: MaxLimit + 1}, {Query: "ВЫБРАТЬ 1", Parameters: map[string]any{"П": map[string]any{"x": 1}}}} {
		if _, err := a.Query(ctx, req); err == nil {
			t.Errorf("принят %+v", req)
		}
	}
}

func TestErrorsMaskedButRecognized(t *testing.T) {
	st := storetest.New()
	f := newFake(t, st, "b")
	a := New(Options{Store: st})
	ctx := context.Background()

	f.set(400, `{"error":"Поле \"БИН 000000000000\" не найдено"}`, 0)
	_, err := a.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"})
	var herr *service.HTTPError
	if err == nil || strings.Contains(err.Error(), "000000000000") || !strings.Contains(err.Error(), "Номер#") || !errors.As(err, &herr) || herr.Status != 400 {
		t.Fatalf("400: %v", err)
	}

	for status, want := range map[int]error{401: service.ErrUnauthorized, 403: service.ErrForbidden, 404: service.ErrNotFound} {
		f.set(status, "x", 0)
		if _, err := a.Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); !errors.Is(err, want) {
			t.Errorf("%d: %v", status, err)
		}
	}

	f.set(200, "{}", 500*time.Millisecond)
	_, err = a.Eval(ctx, EvalRequest{Code: "А = 1", Timeout: 100 * time.Millisecond})
	var te *TimeoutError
	if !errors.As(err, &te) || te.After != 100*time.Millisecond || !errors.Is(err, service.ErrTimeout) {
		t.Fatalf("тайм-аут: %v", err)
	}
}

func TestEval(t *testing.T) {
	st := storetest.New()
	f := newFake(t, st, "b")
	a := New(Options{Store: st})
	ctx := context.Background()

	f.set(200, `{"success":true,"rolledBack":true,"context":{"Телефон":"+7 701 111 22 33"},"messages":["ИИН 000000000000"]}`, 0)
	r, err := a.Eval(ctx, EvalRequest{Code: "А = 1"})
	if err != nil {
		t.Fatal(err)
	}
	phone, _ := r.Context.(map[string]any)["Телефон"].(string)
	if !strings.HasPrefix(phone, "Контакт#") || strings.Contains(r.Messages[0], "000000000000") || r.Committed {
		t.Fatalf("%+v", r)
	}
	if body := f.lastBody(); body["code"] != "А = 1" || body["commit"] != false || body["expression"] != nil {
		t.Fatalf("тело %v", body)
	}

	f.set(200, `{"success":true,"rolledBack":false}`, 0)
	if r, err := a.Eval(ctx, EvalRequest{Expression: "1", Commit: true}); err != nil || !r.Committed {
		t.Fatalf("с записью: %+v %v", r, err)
	}
	f.set(200, `{"success":true,"rolledBack":true}`, 0)
	if r, err := a.Eval(ctx, EvalRequest{Expression: "1", Commit: true}); err != nil || r.Committed {
		t.Fatalf("с записью, но откатилось: %+v %v", r, err)
	}
	for _, req := range []EvalRequest{{}, {Code: "А = 1", Expression: "1"}} {
		if _, err := a.Eval(ctx, req); err == nil {
			t.Errorf("принят %+v", req)
		}
	}
}

func TestCheck(t *testing.T) {
	st := storetest.New()
	f := newFake(t, st, "b")
	a := New(Options{Store: st})
	f.set(200, `{"valid":false,"error":"почта a@example.com"}`, 0)
	r, err := a.CheckCode(context.Background(), "b", "А =")
	if err != nil || r.Valid || strings.Contains(r.Error, "example.com") {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := a.CheckQuery(context.Background(), "", "ВЫБРАТЬ"); err != nil || r.Valid {
		t.Fatalf("%+v %v", r, err)
	}
	if body := f.lastBody(); body["query"] != "ВЫБРАТЬ" {
		t.Fatalf("тело %v", body)
	}
}

func TestBases(t *testing.T) {
	st := storetest.New()
	const delay = 300 * time.Millisecond
	newFake(t, st, "a_live").set(200, `{"service":"agentic1c","version":"0.1.0","api":1,"user":"Принят"}`, delay)
	newFake(t, st, "b_old").set(200, `{"version":"0.0.1","api":0}`, delay)
	// Подключение к остановленному сервису.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	st.Save(store.Connection{Base: "c_dead", URL: dead.URL + "/x", User: "u", Password: "p"})

	start := time.Now()
	bases, err := New(Options{Store: st}).Bases(context.Background())
	elapsed := time.Since(start)
	if err != nil || len(bases) != 3 {
		t.Fatalf("%+v %v", bases, err)
	}
	if elapsed >= 2*delay {
		t.Errorf("базы опрошены по очереди: %v", elapsed)
	}
	live, old, gone := bases[0], bases[1], bases[2]
	if live.Name != "a_live" || !live.Compatible || live.Err != nil || live.User != "Принят" || live.Info.Version != "0.1.0" || live.URL == "" {
		t.Errorf("живая: %+v", live)
	}
	if old.Name != "b_old" || old.Compatible || old.Err != nil || old.User != "Проверка" {
		t.Errorf("старый протокол: %+v", old)
	}
	if gone.Name != "c_dead" || gone.Compatible || gone.Err == nil {
		t.Errorf("недоступная: %+v", gone)
	}
}

// Status ждёт столько, сколько попросили: check в терминале — дольше, чем bases у агента.
func TestStatusTimeout(t *testing.T) {
	st := storetest.New()
	newFake(t, st, "slow").set(200, `{"version":"0.1.0","api":1}`, 300*time.Millisecond)
	a := New(Options{Store: st})
	ctx := context.Background()

	var te *TimeoutError
	if s := a.Status(ctx, "slow", 100*time.Millisecond); !errors.As(s.Err, &te) || te.After != 100*time.Millisecond || s.URL == "" {
		t.Fatalf("короткое ожидание: %+v", s)
	}
	if s := a.Status(ctx, "slow", time.Second); s.Err != nil || !s.Compatible {
		t.Fatalf("длинное ожидание: %+v", s)
	}
	if s := a.Status(ctx, "slow", 0); s.Err != nil {
		t.Fatalf("ожидание по умолчанию (%v): %+v", StatusTimeout, s)
	}
}

// Без ключа меток данные не отдаются открытыми, если пользователь сам не выключил метки.
func TestNoMaskKey(t *testing.T) {
	st := storetest.New()
	newFake(t, st, "b")
	c, _ := st.Load("b")
	c.MaskKey = nil
	st.Save(c)
	ctx := context.Background()
	var mk *NoMaskKeyError
	if _, err := New(Options{Store: st}).Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); !errors.As(err, &mk) {
		t.Fatalf("%v", err)
	}
	if _, err := New(Options{Store: st, NoMask: true}).Query(ctx, QueryRequest{Query: "ВЫБРАТЬ 1"}); err != nil {
		t.Fatal(err)
	}
}
