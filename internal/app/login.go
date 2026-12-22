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
	// URL — куда уйдёт пароль. Показывается человеку до ввода: адрес мог предложить агент (Port).
	URL string
	// PrevURL — прежний адрес подключения, если вход его меняет; иначе пусто.
	PrevURL string
}

// Prompter спрашивает имя и пароль у пользователя: окно ОС, терминал. Пароль не проходит через агента.
// Ошибка завершает вход: окно закрыто, ввод прерван или переспросить нельзя.
type Prompter interface {
	Prompt(ctx context.Context, r PromptRequest) (Credentials, error)
}

// LoginRequest — вход в базу.
type LoginRequest struct {
	Base string
	// URL — адрес сервиса. Задаёт только пользователь в CLI: агент мог бы направить пароль на чужой адрес.
	// Пусто — адрес прежнего подключения, а если его нет — service.DefaultURL.
	URL string
	// Port — тот же адрес (прежний или service.DefaultURL) на другом порту. Его может задать агент:
	// хост остаётся прежним и локальным, а пароль вводит человек, видя в окне адрес, куда он уйдёт
	// (PromptRequest.URL и PrevURL). Вместе с URL не задаётся. 0 — порт адреса.
	Port int
	// User — имя по умолчанию; пусто — из прежнего подключения.
	User string
}

// Login спрашивает имя и пароль, проверяет их вызовом /version и сохраняет подключение.
// Если сервис не принял пароль, спрашивает снова с тем же именем — пока Prompter не вернёт ошибку.
func (a *App) Login(ctx context.Context, req LoginRequest, p Prompter) (service.Info, error) {
	if err := store.ValidateBase(req.Base); err != nil {
		return service.Info{}, err
	}
	old, hasOld, err := a.previous(req.Base)
	if err != nil {
		return service.Info{}, err
	}
	// Адрес выбирается и проверяется до того, как пользователь введёт пароль.
	url, err := loginURL(req, old.URL)
	if err != nil {
		return service.Info{}, err
	}
	prev := ""
	if hasOld && old.URL != url {
		prev = old.URL
	}
	user := req.User
	if hasOld && user == "" {
		user = old.User
	}
	for retry := false; ; retry = true {
		cred, err := p.Prompt(ctx, PromptRequest{Base: req.Base, User: user, Retry: retry, URL: url, PrevURL: prev})
		if err != nil {
			return service.Info{}, err
		}
		info, err := a.save(ctx, req.Base, url, cred)
		if errors.Is(err, service.ErrUnauthorized) {
			user = cred.User
			continue
		}
		return info, err
	}
}

// previous — прежнее подключение, если оно есть. Если не расшифрованы секреты, адрес и имя всё равно известны.
// Прочие ошибки чтения прерывают вход: иначе он молча сменил бы адрес и ключ меток.
func (a *App) previous(base string) (store.Connection, bool, error) {
	conn, err := a.store.Load(base)
	var (
		nc *store.NotConfiguredError
		se *store.SecretError
	)
	switch {
	case err == nil || errors.As(err, &se):
		return conn, true, nil
	case errors.As(err, &nc):
		return store.Connection{}, false, nil
	}
	return store.Connection{}, false, fmt.Errorf("прежнее подключение не прочитано (исправьте или удалите его файл): %w", err)
}

// loginURL — адрес входа: явный, прежний или по умолчанию, при необходимости на другом порту. Только локальный.
func loginURL(req LoginRequest, oldURL string) (string, error) {
	if req.URL != "" && req.Port != 0 {
		return "", errors.New("укажите адрес или порт, не оба")
	}
	url := req.URL
	if url == "" {
		url = oldURL
	}
	if url == "" {
		url = service.DefaultURL(req.Base)
	}
	if req.Port != 0 {
		var err error
		if url, err = service.WithPort(url, req.Port); err != nil {
			return "", err
		}
	}
	if err := service.AssertLocal(url); err != nil {
		return "", err
	}
	return url, nil
}

// save проверяет имя и пароль и сохраняет подключение на адрес url.
// Ключ меток сохраняется при смене пароля, чтобы метки остались прежними.
func (a *App) save(ctx context.Context, base, url string, cred Credentials) (service.Info, error) {
	old, _, err := a.previous(base)
	if err != nil {
		return service.Info{}, err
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
	if len(key) == 0 {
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
