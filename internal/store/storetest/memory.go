// Package storetest — хранилище подключений в памяти для тестов.
package storetest

import (
	"slices"
	"sync"

	"github.com/alisher-nil/agentic1c/internal/store"
)

// Memory хранит подключения в памяти. Проверяет имена так же, как store.FileStore.
type Memory struct {
	mu    sync.Mutex
	items map[string]store.Connection
}

// New создаёт пустое хранилище.
func New() *Memory {
	return &Memory{items: map[string]store.Connection{}}
}

// Save сохраняет подключение.
func (m *Memory) Save(c store.Connection) error {
	if err := store.ValidateBase(c.Base); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[c.Base] = c
	return nil
}

// Load читает подключение; нет такого — *store.NotConfiguredError.
func (m *Memory) Load(base string) (store.Connection, error) {
	if err := store.ValidateBase(base); err != nil {
		return store.Connection{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.items[base]
	if !ok {
		return store.Connection{}, &store.NotConfiguredError{Base: base}
	}
	return c, nil
}

// List возвращает имена подключений по алфавиту.
func (m *Memory) List() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.items))
	for name := range m.items {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}
