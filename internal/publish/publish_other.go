//go:build !windows

package publish

import "errors"

// Run на других ОС пока не реализован: пути, модули Apache и службы там устроены иначе.
func Run(Options) (string, error) {
	return "", errors.New("публикация на этой ОС пока не поддерживается")
}
