package app

import (
	"context"
	"sync"

	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/version"
)

// BaseStatus — состояние подключения: связь с сервисом, версия расширения, совместимость протокола.
type BaseStatus struct {
	Name string
	URL  string
	// User — пользователь, под которым принят вход; до ответа сервиса — сохранённый в подключении.
	User string
	// Info — ответ /version; пуст, если связи нет.
	Info service.Info
	// Compatible — связь есть и протокол расширения совпадает с version.API.
	Compatible bool
	// Err — подключение не открыто или сервис не ответил. Несовпадение протокола ошибкой не считается.
	Err error
}

// Status проверяет связь с одной базой за StatusTimeout.
func (a *App) Status(ctx context.Context, base string) BaseStatus {
	st := BaseStatus{Name: base}
	c, err := a.open(base)
	if err != nil {
		st.Err = err
		return st
	}
	st.Name, st.URL, st.User = c.Base, c.URL, c.User
	info, err := call(ctx, c, StatusTimeout, c.client.Version)
	if err != nil {
		st.Err = err
		return st
	}
	st.Info = info
	st.Compatible = info.API == version.API
	if info.User != "" {
		st.User = info.User
	}
	return st
}

// Bases проверяет все подключения одновременно: недоступная база не задерживает остальные
// дольше StatusTimeout. Порядок — по имени подключения.
func (a *App) Bases(ctx context.Context) ([]BaseStatus, error) {
	names, err := a.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]BaseStatus, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { out[i] = a.Status(ctx, name) })
	}
	wg.Wait()
	return out, nil
}
