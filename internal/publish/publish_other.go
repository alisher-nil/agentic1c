//go:build !windows

package publish

import "errors"

var errUnsupported = errors.New("публикация на этой ОС пока не поддерживается")

// Run на других ОС пока не реализован: пути, модули Apache и службы там устроены иначе.
func Run(Options) (string, error) { return "", errUnsupported }

// RunElevated на других ОС пока не реализован.
func RunElevated(Options) (string, error) { return "", errUnsupported }

// FindApacheRoot на других ОС пока не реализован.
func FindApacheRoot(string) (string, error) { return "", errUnsupported }
