package storetest

import (
	"errors"
	"testing"

	"github.com/alisher-nil/agentic1c/internal/store"
)

func TestMemory(t *testing.T) {
	m := New()
	c := store.Connection{Base: "b", URL: "http://localhost/b", User: "u", Password: "p", MaskKey: []byte("k")}
	if err := m.Save(c); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Load("b"); err != nil || got.Password != "p" {
		t.Fatalf("%+v %v", got, err)
	}
	if names, _ := m.List(); len(names) != 1 || names[0] != "b" {
		t.Fatalf("%v", names)
	}
	var nc *store.NotConfiguredError
	if _, err := m.Load("none"); !errors.As(err, &nc) {
		t.Fatalf("%v", err)
	}
	if err := m.Save(store.Connection{Base: "../x"}); err == nil {
		t.Fatal("сохранено с путём в имени")
	}
}
