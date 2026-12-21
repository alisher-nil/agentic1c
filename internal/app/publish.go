package app

import (
	"errors"

	"github.com/alisher-nil/agentic1c/internal/store"
)

// PublishRequest — публикация базы в веб-сервере. Каталога веб-сервера здесь нет намеренно:
// из него от имени администратора запускается программа, поэтому его задаёт только пользователь в CLI.
type PublishRequest struct {
	Base   string // имя базы на сервере 1С и адрес публикации
	Server string // сервер 1С; пусто — localhost
	Remove bool   // снять публикацию
}

// Publisher выполняет публикацию: на Windows — Apache с запросом прав администратора через UAC.
type Publisher func(PublishRequest) (string, error)

// ErrPublishUnavailable — программа не передала Publisher.
var ErrPublishUnavailable = errors.New("публикация недоступна")

// Publish проверяет имя базы и публикует её. Возвращает сообщение для пользователя.
func (a *App) Publish(req PublishRequest) (string, error) {
	if err := store.ValidateBase(req.Base); err != nil {
		return "", err
	}
	if a.publish == nil {
		return "", ErrPublishUnavailable
	}
	return a.publish(req)
}
