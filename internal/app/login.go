package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
)

// LoginTimeout — ожидание /version при проверке имени и пароля.
const LoginTimeout = 60 * time.Second

// Credentials — имя и пароль пользователя 1С.
type Credentials struct {
	User     string
	Password string
}

// PromptRequest — что показать пользователю, спрашивая имя и пароль.
type PromptRequest struct {
	Base string
	// User — имя по умолчанию: из запроса или прежнего подключения.
	User string
	// Retry — предыдущая попытка отклонена сервисом (401).
	Retry bool
}

// Prompter спрашивает имя и пароль у пользователя: окно ОС, терминал. Пароль не проходит через агента.
// Ошибка завершает вход: окно закрыто, ввод прерван или переспросить нельзя.
type Prompter interface {
	Prompt(ctx context.Context, r PromptRequest) (Credentials, error)
}

// LoginRequest — вход в базу.
type LoginRequest struct {
	Base string
	// URL — адрес сервиса. Задаёт только пользователь в CLI: агент мог бы направить пароль на свой локальный порт.
	// Пусто — адрес прежнего подключения, а если его нет — service.DefaultURL.
	URL string
	// User — имя по умолчанию; пусто — из прежнего подключения.
	User string
}

// Login спрашивает имя и пароль, проверяет их вызовом /version и сохраняет подключение.
// Если сервис не принял пароль, спрашивает снова с тем же именем — пока Prompter не вернёт ошибку.
func (a *App) Login(ctx context.Context, req LoginRequest, p Prompter) (service.Info, error) {
	if err := store.ValidateBase(req.Base); err != nil {
		return service.Info{}, err
	}
	// Неверный адрес — до того, как пользователь введёт пароль.
	if req.URL != "" {
		if err := service.AssertLocal(req.URL); err != nil {
			return service.Info{}, err
		}
	}
	user := req.User
	if old, err := a.store.Load(req.Base); err == nil && user == "" {
		user = old.User
	}
	for retry := false; ; retry = true {
		cred, err := p.Prompt(ctx, PromptRequest{Base: req.Base, User: user, Retry: retry})
		if err != nil {
			return service.Info{}, err
		}
		info, err := a.save(ctx, req.Base, req.URL, cred)
		if errors.Is(err, service.ErrUnauthorized) {
			user = cred.User
			continue
		}
		return info, err
	}
}

// save проверяет имя и пароль и сохраняет подключение.
// Ключ меток сохраняется при смене пароля, чтобы метки остались прежними.
func (a *App) save(ctx context.Context, base, url string, cred Credentials) (service.Info, error) {
	old, err := a.store.Load(base)
	hasOld := err == nil
	if url == "" && hasOld {
		url = old.URL
	}
	if url == "" {
		url = service.DefaultURL(base)
	}
	client, err := service.New(url, cred.User, cred.Password)
	if err != nil {
		return service.Info{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, LoginTimeout)
	defer cancel()
	info, err := client.Version(ctx)
	if errors.Is(err, service.ErrTimeout) {
		return info, fmt.Errorf("подключение не сохранено: сервис не ответил за %d с: %w", int(LoginTimeout.Seconds()), err)
	}
	if err != nil {
		return info, fmt.Errorf("подключение не сохранено: %w", err)
	}

	key := old.MaskKey
	if !hasOld || len(key) == 0 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return info, err
		}
	}
	if err := a.store.Save(store.Connection{Base: base, URL: url, User: cred.User, Password: cred.Password, MaskKey: key}); err != nil {
		return info, err
	}
	return info, nil
}
