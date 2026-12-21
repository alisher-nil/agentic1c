// Команда agentic1c — сервер MCP для запросов к базе 1С и выполнения кода в ней,
// а также настройка подключения и публикация базы.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"

	"github.com/alisher-nil/agentic1c/internal/account"
	"github.com/alisher-nil/agentic1c/internal/credprompt"
	"github.com/alisher-nil/agentic1c/internal/publish"
	"github.com/alisher-nil/agentic1c/internal/server"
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
  publish <база> [--apache-root КАТАЛОГ] [--server ИМЯ] [--platform-bin КАТАЛОГ]
          [--service ИМЯ] [--no-restart] [--remove]
                            опубликовать HTTP-сервисы расширений в Apache 2.4; права администратора
                            запрашиваются через UAC
  version                   версия программы

Подключения хранятся в %%USERPROFILE%%\.agentic1c (или в AGENTIC1C_HOME).
AGENTIC1C_NO_MASK=1 у сервера показывает данные без меток.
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
	case "publish":
		return publishCmd(rest)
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
	var nc *store.NotConfiguredError
	switch {
	case errors.As(err, &nc):
		return err.Error() + ": выполните agentic1c login " + nc.Base
	case errors.Is(err, service.ErrUnauthorized):
		return err.Error() + ": проверьте имя и пароль — agentic1c login <база>"
	case errors.Is(err, service.ErrForbidden):
		return err.Error() + ": назначьте пользователю 1С роли ag_ЧтениеДанных и ag_ВыполнениеКода"
	case errors.Is(err, service.ErrNotFound):
		return err.Error() + ": опубликуйте базу (agentic1c publish <база>) и загрузите расширение Agentic1C"
	}
	return err.Error()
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
	if base == "" {
		base = fs.Arg(0)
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

func serve() error {
	st, err := defaultStore()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := server.New(server.Options{Store: st, NoMask: os.Getenv("AGENTIC1C_NO_MASK") == "1"})
	return srv.Run(ctx, &mcp.StdioTransport{})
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
	if *url != "" {
		if err := service.AssertLocal(*url); err != nil {
			return err
		}
	}
	st, err := defaultStore()
	if err != nil {
		return err
	}

	var info service.Info
	if !*console && credprompt.Supported() {
		info, err = account.PromptAndSave(context.Background(), st, base, *url, *user)
	} else {
		info, err = consoleLogin(st, base, *url, *user)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Подключение %s сохранено: расширение %s, пользователь %s.\n", base, info.Version, info.User)
	if info.API != version.API {
		fmt.Printf("Внимание: протокол расширения %d, программа ждёт %d. Обновите расширение или программу.\n", info.API, version.API)
	}
	return nil
}

func consoleLogin(st account.Store, base, url, user string) (service.Info, error) {
	in := bufio.NewReader(os.Stdin)
	if user == "" {
		fmt.Fprintf(os.Stderr, "Пользователь 1С базы %s: ", base)
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return service.Info{}, err
		}
		user = strings.TrimSpace(line)
	}
	if user == "" {
		return service.Info{}, errors.New("имя пользователя не введено")
	}
	fmt.Fprint(os.Stderr, "Пароль: ")
	password, err := readPassword(in)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return service.Info{}, err
	}
	return account.Save(context.Background(), st, base, url, user, password)
}

// readPassword читает пароль, показывая звёздочку на каждый символ; если stdin не терминал — строкой.
func readPassword(in *bufio.Reader) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, state)

	var password []rune
	for {
		r, _, err := in.ReadRune()
		if err != nil {
			return "", err
		}
		switch {
		case r == '\r' || r == '\n':
			return string(password), nil
		case r == 3: // Ctrl+C
			return "", errors.New("ввод прерван")
		case r == 8 || r == 127: // Backspace
			if len(password) > 0 {
				password = password[:len(password)-1]
				fmt.Fprint(os.Stderr, "\b \b")
			}
		case r >= ' ':
			password = append(password, r)
			fmt.Fprint(os.Stderr, "*")
		}
	}
}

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
	conn, err := st.Load(base)
	if err != nil {
		return err
	}
	client, err := service.New(conn.URL, conn.User, conn.Password)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := client.Version(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Адрес:        %s\nПользователь: %s\nРасширение:   %s %s (протокол %d)\nПрограмма:    %s (протокол %d)\nБезопасный режим расширения: %v\n",
		conn.URL, info.User, info.Service, info.Version, info.API, version.Version, version.API, info.SafeMode)
	if info.API != version.API {
		return errors.New("протоколы не совпадают: обновите расширение или программу")
	}
	return nil
}

// publishCmd публикует базу. Копия, запущенная через UAC, пишет итог в --result-file:
// её окно скрыто, и родитель читает итог оттуда.
func publishCmd(args []string) int {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	var o publish.Options
	fs.StringVar(&o.ApacheRoot, "apache-root", "", "каталог Apache 2.4, по умолчанию — по службе")
	fs.StringVar(&o.Server, "server", "localhost", "сервер 1С")
	fs.StringVar(&o.PlatformBin, "platform-bin", "", "каталог bin платформы с wsap24.dll")
	fs.StringVar(&o.ServiceName, "service", "Apache2.4", "служба Apache")
	fs.BoolVar(&o.NoRestart, "no-restart", false, "записать и проверить настройки, службу не трогать")
	fs.BoolVar(&o.Remove, "remove", false, "снять публикацию")
	resultFile := fs.String("result-file", "", "куда записать итог (для копии, запущенной через UAC)")
	base, err := splitBase(fs, args)
	if err != nil {
		return report(err)
	}
	o.Base = base

	if *resultFile != "" {
		msg, err := publish.Run(o)
		if err != nil {
			msg = err.Error()
		}
		if werr := os.WriteFile(*resultFile, []byte(msg), 0o600); werr != nil {
			// Родитель не узнает итог: пусть хотя бы код выхода скажет, что что-то не так.
			fmt.Fprintln(os.Stderr, "итог публикации не записан:", werr)
			if err == nil {
				return 1
			}
		}
		return report(err)
	}
	msg, err := publish.RunElevated(o)
	if err != nil {
		return report(err)
	}
	fmt.Println(msg)
	return 0
}
