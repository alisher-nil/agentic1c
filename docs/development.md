# Разработка

## Коротко

```
go test ./...                                                     # тесты, любая ОС
go build -o dist/agentic1c.exe ./cmd/agentic1c                    # сборка; на macOS и Linux — с GOOS=windows
git tag -a vX.Y.Z -m "agentic1c X.Y.Z" && git push origin vX.Y.Z  # выпуск: CI соберёт релиз
```

Слои: `cmd → mcpserver → app → service/store`. Подсказки пишет только верхний слой, маскирует `app`.

## Подробно

### Устройство

```
Claude Code ──stdio, MCP──▶ agentic1c.exe ──HTTP Basic, loopback──▶ Apache + wsap24 ──▶ HTTP-сервис Agentic1C (BSL)
```

Программа на Go, слои — сверху вниз, зависимости только вниз:

```
cmd/agentic1c ─┬▶ mcpserver ─▶ app ─▶ service
               │                  └─▶ store, mask, params
               └▶ адаптеры: credprompt (окно Windows), store/dpapi (шифрование)
```

| Пакет | Что делает |
|---|---|
| `cmd/agentic1c` | команды, сборка зависимостей, подсказки человеку в терминале, ввод пароля (окно и консоль) |
| `internal/mcpserver` | инструменты MCP: схемы, описания, лимит ответа 200 КБ, подсказки агенту, журнал вызовов |
| `internal/app` | сценарии: выбор подключения, лимиты, таймауты, маскировка, вход, проверка связи. Не знает ни MCP, ни Windows |
| `internal/service` | HTTP-клиент протокола расширения: типы запросов и ответов, ошибки 401/403/404, только локальные адреса |
| `internal/store` | подключения в файлах `<база>.json`; секреты шифрует `Protector` |
| `internal/store/dpapi` | `Protector` на DPAPI (Windows) |
| `internal/store/storetest` | хранилище в памяти для тестов |
| `internal/mask` | метки вместо личных данных, см. [masking.md](masking.md) |
| `internal/params` | проверка параметров запроса, числа без потери точности |
| `internal/credprompt` | системное окно ввода имени и пароля (CredUI) |
| `internal/version` | версии программы и протокола |

Правила, которые держит код:

- **Подсказки «что делать» пишет только верхний слой**, агенту и человеку по-разному: `mcpserver/errors.go`
  и `explain` в `cmd/agentic1c`. Нижние слои отдают типизированные ошибки (`errors.Is/As`).
- **Ошибки сервиса маскируются в `app`**, но остаются распознаваемыми (`maskedError.Unwrap`).
- **Агент не задаёт адрес сервиса** — его нет в `app.LoginRequest`.
- **Числа — `json.Number`** на всём пути от аргументов до базы и обратно.

Расширение — проект EDT в `extension/Agentic1C`: HTTP-сервис `ag_API`, общий модуль `ag_Сервис`,
роли `ag_ЧтениеДанных` и `ag_ВыполнениеКода`. Протокол — [protocol.md](protocol.md).

### Сборка

Нужен Go из `go.mod` (сейчас 1.27).

```
go build -ldflags "-X github.com/alisher-nil/agentic1c/internal/version.Version=$(cat VERSION)" -o dist/agentic1c.exe ./cmd/agentic1c
```

На macOS и Linux — с `GOOS=windows`. Плагин с локальной сборкой вместо скачанной: `AGENTIC1C_EXE=<путь к exe>`.

### Тесты

```
go test ./...
```

Как в CI — с детектором гонок, форматированием и статическим анализом для обеих ОС:

```
go test -race -count=1 ./...
gofmt -l .
go vet ./... && GOOS=windows go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
```

Тесты идут на любой ОС, внешнее в них подменено:

- сервис 1С — `httptest`;
- хранилище — `storetest`;
- окно ввода пароля — фейком.

**Интеграционный тест** — на Windows с настоящей базой и сохранённым подключением; без переменной пропускается.
Данных не оставляет: запись проверяется на новом элементе справочника «Валюты» с откатом.

```powershell
$env:AGENTIC1C_TEST_BASE = '<база>'; go test ./internal/mcpserver -run Integration -v
```

### CI

`.github/workflows/release.yml` на каждый push в `main`, PR и тег:

- **test** — `windows-latest` и `ubuntu-latest`: `go vet`, тесты; на Linux ещё `gofmt`, `go vet` и `staticcheck`
  для Windows, `-race`;
- **build** — после тестов, на Windows: собирает `agentic1c.exe` и `SHA256SUMS`; на теге `vX.Y.Z` публикует релиз.

### Версии

- **Программа и плагин** — файл `VERSION` и `version` в `.claude-plugin/plugin.json`; тест следит, чтобы совпадали.
  Плагин скачивает программу своей версии из релиза, поэтому новая версия в `main` работает только после релиза.
- **Расширение** — `version` в `Configuration.mdo` и строка в `СведенияОСервисе` модуля `ag_Сервис`; тест следит,
  чтобы совпадали. Меняется, только когда меняется расширение.
- **Протокол** (`api`) — `version.API` в Go и `api` в `/version`. Меняется при несовместимых изменениях протокола.

### Выпуск

1. Поднимите версию в `VERSION` и `plugin.json`, оформите раздел в `CHANGELOG.md`; несовместимое — отдельным пунктом.
2. Слейте в `main` и дождитесь зелёного CI.
3. Поставьте тег на коммит в `main` и запушьте его — CI соберёт и опубликует релиз:

   ```
   git tag -a vX.Y.Z -m "agentic1c X.Y.Z" && git push origin vX.Y.Z
   ```

4. Если менялось расширение — выгрузите `.cfe` из базы разработки (EDT, `export_configuration_to_file`),
   приложите к релизу и допишите SHA-256 в описание:

   ```
   gh release upload vX.Y.Z Agentic1C-<версия расширения>.cfe
   ```

Пока релиза нет, плагин из `main` не запустится: ему нечего скачать.
