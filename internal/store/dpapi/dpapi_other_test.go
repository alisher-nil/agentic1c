//go:build !windows

package dpapi

import (
	"strings"
	"testing"
)

// Вне Windows секреты не «шифруются» молча: и запись, и чтение отвечают ошибкой.
func TestUnsupported(t *testing.T) {
	p := New()
	if out, err := p.Protect([]byte("учебный пароль")); err == nil || out != nil || !strings.Contains(err.Error(), "Windows") {
		t.Fatalf("Protect: %q %v", out, err)
	}
	if out, err := p.Unprotect([]byte("x")); err == nil || out != nil {
		t.Fatalf("Unprotect: %q %v", out, err)
	}
}
