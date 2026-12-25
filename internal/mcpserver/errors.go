package mcpserver

import (
	"errors"
	"fmt"
	"strings"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/version"
)

// Подсказки при таймауте: запрос или код могут продолжать работать на сервере.
const (
	queryTimeoutHint = "Запрос продолжает работать на сервере: не повторять его, а сузить отбор."
	codeTimeoutHint  = "Код мог выполниться или ещё работает на сервере: не повторять, сначала проверить результат."
)

// errNoPrompter — программа не передала окно ввода пароля.
var errNoPrompter = errors.New("вход из агента недоступен: пользователь выполняет agentic1c login <база> в своём терминале")

// loginHint — как пользователю войти: пароль агент не спрашивает и не видит.
const loginHint = "вход — инструмент login (пользователь вводит пароль в окне) или agentic1c login %s в терминале пользователя"

// explain добавляет к ошибке сценария, что делать агенту. Все подсказки агенту — здесь;
// подсказки человеку в терминале — в cmd/agentic1c. onTimeout — подсказка инструмента при таймауте.
// Текст ошибки уже без личных данных: их скрывает app.
func explain(err error, onTimeout string) string {
	var (
		nc *store.NotConfiguredError
		mb *app.MultipleBasesError
		te *app.TimeoutError
		mk *app.NoMaskKeyError
	)
	switch {
	case errors.As(err, &mk):
		return err.Error() + ": " + fmt.Sprintf(loginHint, mk.Base)
	case errors.As(err, &te):
		return strings.TrimSpace(err.Error() + ". " + onTimeout)
	case errors.As(err, &nc):
		return err.Error() + ": " + fmt.Sprintf(loginHint, nc.Base)
	case errors.Is(err, app.ErrNoConnections):
		return err.Error() + ": " + fmt.Sprintf(loginHint, "<база>")
	case errors.As(err, &mb):
		return "подключений несколько, укажите base: " + strings.Join(mb.Names, ", ")
	case errors.Is(err, service.ErrUnauthorized):
		return err.Error() + ": вход заново — login (пользователь вводит пароль в окне) или agentic1c login в его терминале"
	case errors.Is(err, service.ErrForbidden):
		return err.Error() + ": пользователю 1С не назначена роль ag_ЧтениеДанных или ag_ВыполнениеКода — сказать пользователю"
	case errors.Is(err, service.ErrNotFound):
		return err.Error() + ": база не опубликована на веб-сервере или расширение Agentic1C не загружено — готовит пользователь, README плагина, «Подготовка базы»"
	}
	return err.Error()
}

// extensionWarning — предупреждение о расширении, с которым маскировка неполная; пусто, если расширение подходит.
func extensionWarning(v string) string {
	if !version.ExtensionOutdated(v) {
		return ""
	}
	return fmt.Sprintf("расширение %s старше %s: имена в ключах Соответствия из eval не скрываются — сказать пользователю, чтобы обновил расширение", v, version.MinExtension)
}

// explainCode — explain для eval и eval_commit: если код мог выполниться, агент не должен его повторять.
func explainCode(err error) string {
	text := explain(err, codeTimeoutHint)
	if te := (*app.TimeoutError)(nil); !errors.As(err, &te) && codeMayHaveRun(err) {
		text += ". " + codeTimeoutHint
	}
	return text
}

// codeMayHaveRun — ошибка возникла после отправки запроса. 401, 403 и 404 отдаются до выполнения кода.
func codeMayHaveRun(err error) bool {
	if errors.Is(err, service.ErrUnauthorized) || errors.Is(err, service.ErrForbidden) || errors.Is(err, service.ErrNotFound) {
		return false
	}
	var (
		lost *service.LostResponseError
		he   *service.HTTPError
	)
	return errors.Is(err, service.ErrTooLarge) || errors.Is(err, service.ErrCanceled) || errors.As(err, &lost) || errors.As(err, &he)
}

// errorKind — вид ошибки для журнала: по нему видно, что случилось, без текста, в котором бывают данные.
func errorKind(err error) string {
	var (
		nc *store.NotConfiguredError
		mb *app.MultipleBasesError
		te *app.TimeoutError
		mk *app.NoMaskKeyError
	)
	switch {
	case errors.As(err, &te):
		return "timeout"
	case errors.As(err, &mk):
		return "no_mask_key"
	case errors.Is(err, service.ErrCanceled):
		return "canceled"
	case errors.As(err, &nc):
		return "not_configured"
	case errors.Is(err, app.ErrNoConnections):
		return "no_connections"
	case errors.As(err, &mb):
		return "multiple_bases"
	case errors.Is(err, errNoPrompter):
		return "login_unavailable"
	case errors.Is(err, service.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, service.ErrForbidden):
		return "forbidden"
	case errors.Is(err, service.ErrNotFound):
		return "not_found"
	case errors.Is(err, service.ErrNotLocal):
		return "not_local"
	case errors.Is(err, service.ErrBadPort):
		return "bad_port"
	case errors.Is(err, service.ErrTooLarge):
		return "too_large"
	}
	var he *service.HTTPError
	if errors.As(err, &he) {
		return fmt.Sprintf("http_%d", he.Status)
	}
	return "other"
}
