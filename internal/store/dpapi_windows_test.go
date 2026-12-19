//go:build windows

package store

import (
	"bytes"
	"testing"
)

func TestDPAPI(t *testing.T) {
	p := platformProtector()
	secret := []byte("учебный пароль")
	sealed, err := p.Protect(secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("не зашифровано")
	}
	opened, err := p.Unprotect(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(opened, secret) {
		t.Fatalf("расшифровано %q", opened)
	}
	if _, err := p.Unprotect([]byte("мусор")); err == nil {
		t.Fatal("мусор расшифрован")
	}
}
