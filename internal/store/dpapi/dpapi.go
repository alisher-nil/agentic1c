// Package dpapi шифрует секреты подключений средствами Windows (DPAPI): расшифровать их может только
// тот же пользователь Windows на том же компьютере. На других ОС Protect и Unprotect отвечают ошибкой.
//
// Protector подходит под store.Protector. Какой провайдер секретов использовать, решает программа (cmd).
package dpapi

// Protector шифрует ключом текущего пользователя Windows.
type Protector struct{}

// New возвращает шифровальщик DPAPI.
func New() Protector { return Protector{} }
