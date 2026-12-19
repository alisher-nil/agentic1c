//go:build !windows

package credprompt

import "errors"

// Supported сообщает, есть ли системное окно на этой ОС.
func Supported() bool { return false }

// Prompt на других ОС пока не реализован: имя и пароль вводятся в терминале.
func Prompt(caption, message, user string) (Credentials, error) {
	return Credentials{}, errors.New("системное окно ввода на этой ОС пока не поддерживается: agentic1c login --console")
}
