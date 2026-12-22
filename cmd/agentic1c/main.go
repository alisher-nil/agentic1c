// Команда agentic1c — сервер MCP для запросов к базе 1С и выполнения кода в ней,
// а также настройка подключения к базе.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/credprompt"
	"github.com/alisher-nil/agentic1c/internal/mcpserver"
	"github.com/alisher-nil/agentic1c/internal/service"
	"github.com/alisher-nil/agentic1c/internal/store"
	"github.com/alisher-nil/agentic1c/internal/store/dpapi"
	"github.com/alisher-nil/agentic1c/internal/version"
)

const usage = `agentic1c %s — запросы к базе 1С и выполнение кода в ней для агента разработки.

Команды:
  serve                     сервер MCP на stdin/stdout (его запускает Claude Code)
  login <база> [--url URL] [--user ИМЯ] [--console]
                            сохранить имя и пароль пользователя 1С; спрашивает в окне Windows,
                            с --console — в терминале
  check <база>              проверить подключение и расширение Agentic1C
  version                   версия программы

Подключения хранятся в %%USERPROFILE%%\.agentic1c (или в AGENTIC1C_HOME).
AGENTIC1C_NO_MASK=1 у сервера показывает данные без меток.
AGENTIC1C_LOG — журнал сервера в stderr: debug, info (по умолчанию), warn, error, off.
`

func main() {
	log.SetFlags(0)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		// Без команды в терминале — подсказка, из Claude Code (stdin не терминал) — сервер.
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintf(os.Stderr, usage, version.Version)
			return 2
		}
		return report(serve())
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return report(serve())
	case "login":
		return report(login(rest))
	case "check":
		return report(check(rest))
	case "version", "--version", "-v":
		fmt.Println(version.Version)
		return 0
	case "help", "--help", "-h":
		fmt.Printf(usage, version.Version)
		return 0
	}
	fmt.Fprintf(os.Stderr, "неизвестная команда %q\n\n"+usage, cmd, version.Version)
	return 2
}

func report(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", explain(err))
		return 1
	}
	return 0
}

// explain добавляет к ошибке сервиса или хранилища, что делать человеку в терминале.
// Подсказки агенту — в пакете server: у него свои инструменты.
func explain(err error) string {
	var (
		nc *store.NotConfiguredError
		mk *app.NoMaskKeyError
	)
	switch {
	case errors.As(err, &mk):
		return err.Error() + ": выполните agentic1c login " + mk.Base
	case errors.As(err, &nc):
		return err.Error() + ": выполните agentic1c login " + nc.Base
	case errors.Is(err, service.ErrUnauthorized):
		return err.Error() + ": проверьте имя и пароль — agentic1c login <база>"
	case errors.Is(err, service.ErrForbidden):
		return err.Error() + ": назначьте пользователю 1С роли ag_ЧтениеДанных и ag_ВыполнениеКода"
	case errors.Is(err, service.ErrNotFound):
		return err.Error() + ": база не опубликована на веб-сервере или расширение Agentic1C не загружено (README, «Подготовка базы»)"
	}
	return err.Error()
}

// warnExtension предупреждает человека о расширении, с которым маскировка неполная.
func warnExtension(v string) {
	if version.ExtensionOutdated(v) {
		fmt.Printf("Внимание: расширение %s старше %s, имена в ключах Соответствия не скрываются от агента. Обновите расширение.\n", v, version.MinExtension)
	}
}

// splitBase отделяет имя базы от ключей: оно может стоять и до, и после них.
func splitBase(fs *flag.FlagSet, args []string) (string, error) {
	base := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		base, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if base == "" && fs.NArg() > 0 {
		// Разбор останавливается на имени базы: ключи после него разбираются отдельно.
		base = fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return "", err
		}
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("лишние аргументы: %s", strings.Join(fs.Args(), " "))
	}
	if base == "" {
		return "", errors.New("не указано имя базы")
	}
	return base, store.ValidateBase(base)
}

// defaultStore — хранилище подключений в каталоге по умолчанию. Единственное место, где выбирается
// провайдер секретов: сейчас DPAPI (только Windows).
func defaultStore() (*store.FileStore, error) {
	dir, err := store.DefaultDir()
	if err != nil {
		return nil, err
	}
	return store.NewFileStore(dir, dpapi.New()), nil
}

// newLogger — журнал сервера в stderr: его сохраняет Claude Code. level — AGENTIC1C_LOG:
// debug, info (по умолчанию), warn, error или off. При неверном уровне — журнал info и ошибка.
func newLogger(level string) (*slog.Logger, error) {
	var l slog.Level
	switch strings.ToLower(level) {
	case "off":
		return slog.New(slog.DiscardHandler), nil
	case "":
		l = slog.LevelInfo
	default:
		if err := l.UnmarshalText([]byte(level)); err != nil {
			return slog.New(slog.NewTextHandler(os.Stderr, nil)), fmt.Errorf("AGENTIC1C_LOG=%s: ждём debug, info, warn, error или off", level)
		}
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l})), nil
}

// newApp — приложение над хранилищем.
func newApp(st app.Store) *app.App {
	return app.New(app.Options{Store: st, NoMask: os.Getenv("AGENTIC1C_NO_MASK") == "1"})
}

func serve() error {
	st, err := defaultStore()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// Опечатка в уровне журнала не должна мешать работе: сервер запускается с info и предупреждает.
	logger, logErr := newLogger(os.Getenv("AGENTIC1C_LOG"))
	if logErr != nil {
		logger.Warn(logErr.Error() + "; журнал — с уровнем info")
	}
	a := newApp(st)
	names, _ := a.Connections()
	logger.Info("сервер MCP запущен", "version", version.Version, "connections", len(names))
	if os.Getenv("AGENTIC1C_NO_MASK") == "1" {
		logger.Warn("метки выключены (AGENTIC1C_NO_MASK=1): личные данные идут агенту как есть")
	}
	opts := mcpserver.Options{App: a, Log: logger}
	if credprompt.Supported() {
		opts.Prompter = windowPrompter{}
	}
	return mcpserver.New(opts).Run(ctx, &mcp.StdioTransport{})
}

func login(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	url := fs.String("url", "", "адрес сервиса, по умолчанию http://localhost/<база>/hs/agentic1c")
	user := fs.String("user", "", "имя пользователя 1С")
	console := fs.Bool("console", false, "спросить имя и пароль в терминале, а не в окне Windows")
	base, err := splitBase(fs, args)
	if err != nil {
		return err
	}
	st, err := defaultStore()
	if err != nil {
		return err
	}

	var p app.Prompter = windowPrompter{}
	if *console || !credprompt.Supported() {
		p = newConsolePrompter(*user == "")
	}
	info, err := newApp(st).Login(context.Background(), app.LoginRequest{Base: base, URL: *url, User: *user}, p)
	if err != nil {
		return err
	}
	fmt.Printf("Подключение %s сохранено: расширение %s, пользователь %s.\n", base, info.Version, info.User)
	if info.API != version.API {
		fmt.Printf("Внимание: протокол расширения %d, программа ждёт %d. Обновите расширение или программу.\n", info.API, version.API)
	} else {
		warnExtension(info.Version)
	}
	return nil
}

// checkTimeout — сколько check ждёт ответа базы. Больше, чем bases у агента: первый вызов после
// перезапуска 1С бывает долгим, а человек в терминале готов подождать.
const checkTimeout = 60 * time.Second

func check(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	base, err := splitBase(fs, args)
	if err != nil {
		return err
	}
	st, err := defaultStore()
	if err != nil {
		return err
	}
	status := newApp(st).Status(context.Background(), base, checkTimeout)
	if status.Err != nil {
		return status.Err
	}
	info := status.Info
	fmt.Printf("Адрес:        %s\nПользователь: %s\nРасширение:   %s %s (протокол %d)\nПрограмма:    %s (протокол %d)\nБезопасный режим расширения: %v\n",
		status.URL, status.User, info.Service, info.Version, info.API, version.Version, version.API, info.SafeMode)
	if !status.Compatible {
		return errors.New("протоколы не совпадают: обновите расширение или программу")
	}
	warnExtension(info.Version)
	return nil
}
