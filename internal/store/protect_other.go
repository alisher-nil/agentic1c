//go:build !windows

package store

import "errors"

// На других ОС хранилище секретов пока не реализовано: подключение не сохраняется и не читается.
type unsupported struct{}

func platformProtector() Protector { return unsupported{} }

var errUnsupported = errors.New("хранение пароля на этой ОС пока не поддерживается")

func (unsupported) Protect([]byte) ([]byte, error)   { return nil, errUnsupported }
func (unsupported) Unprotect([]byte) ([]byte, error) { return nil, errUnsupported }
