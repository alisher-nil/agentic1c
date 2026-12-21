package dpapi

import "github.com/alisher-nil/agentic1c/internal/store"

// Protector подходит под store.Protector на любой ОС.
var _ store.Protector = Protector{}
