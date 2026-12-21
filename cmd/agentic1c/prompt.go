package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/alisher-nil/agentic1c/internal/app"
	"github.com/alisher-nil/agentic1c/internal/credprompt"
	"github.com/alisher-nil/agentic1c/internal/service"
)

// windowPrompter спрашивает имя и пароль в системном окне: пароль попадает прямо в программу,
// минуя терминал и агента. Им пользуются инструмент login и agentic1c login без --console.
type windowPrompter struct{}

func (windowPrompter) Prompt(_ context.Context, r app.PromptRequest) (app.Credentials, error) {
	c, err := credprompt.Prompt("agentic1c: вход в базу "+r.Base, promptMessage(r), r.User)
	if err != nil {
		return app.Credentials{}, err
	}
	return app.Credentials{User: c.User, Password: c.Password}, nil
}

// promptMessage — текст окна входа. Адрес, куда уйдёт пароль, виден всегда: его мог предложить агент.
func promptMessage(r app.PromptRequest) string {
	message := fmt.Sprintf("Пользователь 1С базы %s. Пароль будет отправлен на %s и сохранится зашифрованным, доступен только вам.", r.Base, r.URL)
	if r.Retry {
		message = fmt.Sprintf("Сервис %s не принял имя или пароль. Попробуйте ещё раз.", r.URL)
	}
	if r.PrevURL != "" {
		message += fmt.Sprintf(" Адрес подключения меняется, прежний: %s.", r.PrevURL)
	}
	return message
}

// consolePrompter спрашивает имя и пароль в терминале (agentic1c login --console).
type consolePrompter struct {
	in  *bufio.Reader
	out io.Writer
	// fd и interactive — терминал ли stdin: тогда пароль вводится со звёздочками, а после отказа
	// сервиса спрашивается снова. Из канала второй попытки нет: там нечего переспрашивать.
	fd          int
	interactive bool
	// askUser — имя не задано ключом --user: спросить, предложив прежнее.
	askUser bool
}

func newConsolePrompter(askUser bool) *consolePrompter {
	fd := int(os.Stdin.Fd())
	return &consolePrompter{in: bufio.NewReader(os.Stdin), out: os.Stderr, fd: fd, interactive: term.IsTerminal(fd), askUser: askUser}
}

func (p *consolePrompter) Prompt(_ context.Context, r app.PromptRequest) (app.Credentials, error) {
	if r.Retry {
		if !p.interactive {
			return app.Credentials{}, service.ErrUnauthorized
		}
		fmt.Fprintln(p.out, "Сервис не принял имя или пароль. Попробуйте ещё раз.")
	} else {
		fmt.Fprintf(p.out, "Сервис: %s\n", r.URL)
		if r.PrevURL != "" {
			fmt.Fprintf(p.out, "Адрес подключения меняется, прежний: %s\n", r.PrevURL)
		}
	}
	user := r.User
	if p.askUser || user == "" {
		if user != "" {
			fmt.Fprintf(p.out, "Пользователь 1С базы %s [%s]: ", r.Base, user)
		} else {
			fmt.Fprintf(p.out, "Пользователь 1С базы %s: ", r.Base)
		}
		line, err := p.readLine()
		if err != nil {
			return app.Credentials{}, err
		}
		if typed := strings.TrimSpace(line); typed != "" {
			user = typed
		}
	}
	if user == "" {
		return app.Credentials{}, errors.New("имя пользователя не введено")
	}
	fmt.Fprint(p.out, "Пароль: ")
	password, err := p.readPassword()
	fmt.Fprintln(p.out)
	if err != nil {
		return app.Credentials{}, err
	}
	return app.Credentials{User: user, Password: password}, nil
}

func (p *consolePrompter) readLine() (string, error) {
	line, err := p.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// readPassword читает пароль, показывая звёздочку на каждый символ; если stdin не терминал — строкой.
func (p *consolePrompter) readPassword() (string, error) {
	if !p.interactive {
		return p.readLine()
	}
	state, err := term.MakeRaw(p.fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(p.fd, state)

	var password []rune
	for {
		r, _, err := p.in.ReadRune()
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
				fmt.Fprint(p.out, "\b \b")
			}
		case r >= ' ':
			password = append(password, r)
			fmt.Fprint(p.out, "*")
		}
	}
}
