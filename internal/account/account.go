// Package account сохраняет подключение к базе после проверки связи с сервисом.
package account

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/alisher-nil/agentic1c/internal/credprompt"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
)

// Store — хранилище подключений, которое нужно входу: store.FileStore или storetest.Memory.
type Store interface {
	Save(store.Connection) error
	Load(base string) (store.Connection, error)
	List() ([]string, error)
}

// Save проверяет имя и пароль вызовом /version и сохраняет подключение.
// Пустой url — адрес прежнего подключения, а если его нет — service.DefaultURL.
// Ключ меток сохраняется при смене пароля, чтобы метки остались прежними.
func Save(ctx context.Context, st Store, base, url, user, password string) (service.Info, error) {
	if err := store.ValidateBase(base); err != nil {
		return service.Info{}, err
	}
	old, err := st.Load(base)
	hasOld := err == nil
	if url == "" && hasOld {
		url = old.URL
	}
	if url == "" {
		url = service.DefaultURL(base)
	}
	client, err := service.New(url, user, password)
	if err != nil {
		return service.Info{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	info, err := client.Version(ctx)
	if errors.Is(err, service.ErrTimeout) {
		return info, errors.New("подключение не сохранено: сервис не ответил за 60 с")
	}
	if err != nil {
		return info, fmt.Errorf("подключение не сохранено: %w", err)
	}

	var key []byte
	if hasOld && len(old.MaskKey) > 0 {
		key = old.MaskKey
	} else {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return info, err
		}
	}
	if err := st.Save(store.Connection{Base: base, URL: url, User: user, Password: password, MaskKey: key}); err != nil {
		return info, err
	}
	return info, nil
}

// PromptAndSave спрашивает имя и пароль в системном окне и сохраняет подключение.
// Имя по умолчанию — из прежнего подключения. Пароль не покидает программу.
func PromptAndSave(ctx context.Context, st Store, base, url, user string) (service.Info, error) {
	if err := store.ValidateBase(base); err != nil {
		return service.Info{}, err
	}
	// Прежний адрес подставит Save.
	if old, err := st.Load(base); err == nil && user == "" {
		user = old.User
	}
	message := fmt.Sprintf("Пользователь 1С базы %s. Пароль сохранится зашифрованным и доступен только вам.", base)
	for {
		cred, err := credprompt.Prompt("agentic1c: вход в базу "+base, message, user)
		if err != nil {
			return service.Info{}, err
		}
		info, err := Save(ctx, st, base, url, cred.User, cred.Password)
		if errors.Is(err, service.ErrUnauthorized) {
			// Неверный пароль — спросить ещё раз, сохранив введённое имя.
			user = cred.User
			message = "Сервис не принял имя или пароль. Попробуйте ещё раз."
			continue
		}
		return info, err
	}
}
