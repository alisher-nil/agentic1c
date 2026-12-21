//go:build !windows

package dpapi

import "errors"

var errUnsupported = errors.New("DPAPI есть только в Windows: хранение пароля на этой ОС пока не поддерживается")

// Protect вне Windows не поддерживается: подключение не сохраняется.
func (Protector) Protect([]byte) ([]byte, error) { return nil, errUnsupported }

// Unprotect вне Windows не поддерживается: подключение не читается.
func (Protector) Unprotect([]byte) ([]byte, error) { return nil, errUnsupported }
