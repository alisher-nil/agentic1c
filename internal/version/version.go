// Package version хранит версию программы и номер протокола расширения Agentic1C.
package version

// Version подставляется при сборке из файла VERSION:
//
//	go build -ldflags "-X github.com/alisher-nil/agentic1c/internal/version.Version=0.1.0" ./cmd/agentic1c
var Version = "dev"

// API — номер протокола HTTP-сервиса расширения, с которым работает программа.
// Расширение сообщает свой номер в ответе /version.
const API = 1
