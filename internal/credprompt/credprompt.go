// Package credprompt спрашивает имя и пароль в системном окне ОС: пароль попадает прямо в программу,
// минуя терминал и агента.
package credprompt

import "errors"

// ErrCancelled — пользователь закрыл окно без ввода.
var ErrCancelled = errors.New("ввод отменён")

// Credentials — введённые имя и пароль.
type Credentials struct {
	User     string
	Password string
}
