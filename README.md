# Nexus
Nexus - корпоративный мессенджер

[Начать работу в Nexus](docs/handbook/README.md) — первый запуск, устройство проекта, правила ревью, веб-клиент и отчёты команды.

## Требования
Необходимо установить для работы проекта:
- `go`: 1.26.8
- `make`
- `gcc` для работы `-race`
- Docker Compose для локального запуска PostgreSQL и Redis.

## Локальный запуск PostgreSQL и Redis

Выполняйте команды из корня репозитория. На Windows сначала запустите Docker Desktop.

### Настройка при первом запуске

Создайте файл `deploy/.env` рядом с `docker-compose.yml` с двумя строками:

```dotenv
POSTGRES_PASSWORD=YOUR_LOCAL_PASSWORD
POSTGRES_HOST_PORT=5432
```

Замените `YOUR_LOCAL_PASSWORD` своим локальным паролем. Случайный пароль можно сгенерировать в PowerShell командой `[guid]::NewGuid().ToString('N')`. Сохраните его в `deploy/.env` и используйте при последующих запусках: PostgreSQL задаёт пароль при первом создании базы. Если порт `5432` занят, укажите `5433`. Для Redis используется порт `6379`. Оба сервиса доступны только через `127.0.0.1`.

### Запуск и проверка

```sh
docker compose -f deploy/docker-compose.yml config --quiet
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps
```

Первая команда проверяет конфигурацию. При первом запуске Docker скачает образы. Когда сервисы будут готовы, `ps` покажет `(healthy)` для `postgres` и `redis`. Если видите `starting`, повторите `ps` через несколько секунд.

Для запуска также можно использовать `make up`, для остановки — `make down`. Обе команды используют `deploy/docker-compose.yml`.

### Подключение бэкенда

Бэкенд запускается отдельно. Образец переменной `DATABASE_URL` находится в `backend/.env.example`. Для локальной настройки скопируйте шаблон в `backend/.env`, подставьте пароль из `deploy/.env` и тот же порт PostgreSQL.

Приложение читает переменные окружения, а не файл `.env` автоматически. Перед `make run` загрузите их в текущий терминал.

На macOS/Linux из корня репозитория:

```sh
set -a
. ./backend/.env
set +a
make migrate-up && make run
```

В PowerShell:

```powershell
$dbLine = Get-Content -LiteralPath .\backend\.env |
    Where-Object { $_ -match '^DATABASE_URL=.+' } |
    Select-Object -First 1
if (-not $dbLine) { throw 'Заполните DATABASE_URL в backend/.env' }
$env:DATABASE_URL = $dbLine.Substring('DATABASE_URL='.Length)

Push-Location .\backend
try {
    go run ./cmd/migrate up
    if ($LASTEXITCODE -ne 0) { throw 'Не удалось применить миграции' }
    go run ./cmd/server
} finally { Pop-Location }
```

Пользователь и база данных — `nexus`. Подключение бэкенда к Redis на этом этапе не требуется. Оба локальных файла `.env` игнорируются Git.

Для регистрации нужна таблица `users` из миграции `000002_create_users.sql`. Команды выше применяют миграции перед запуском. Формат запроса и правила валидации описаны в [контракте регистрации](docs/api-mvp.md#регистрация).

### Логи и остановка

```sh
docker compose -f deploy/docker-compose.yml logs --tail=50 postgres redis
docker compose -f deploy/docker-compose.yml down
```

Обычный `down` удаляет контейнеры, но сохраняет именованные тома. После следующего `up -d` данные PostgreSQL снова доступны.

### Полное удаление локальных данных

Только если вы хотите стереть локальную базу PostgreSQL и данные Redis, выполните отдельную команду:

```sh
docker compose -f deploy/docker-compose.yml down --volumes
```

## Миграции базы данных

Файлы миграций находятся в `backend/migrations` и называются `NNNNNN_description.sql`. Номер должен быть уникальным и согласованным с владельцами соседних миграций. Каждый файл содержит секции `-- +goose Up` и `-- +goose Down`: первая применяет изменение, вторая отменяет его. Уже применённые миграции не редактируйте — добавляйте новую.

При загруженном `DATABASE_URL` используйте `make migrate-up` и `make migrate-status`. `make migrate-down` отменяет последнюю миграцию; запускайте его только на тестовой базе.

Для репозиториев и миграций нужны две отдельные базы. Для HTTP-тестов можно указать третью.

- `TEST_DATABASE_URL` — база для интеграционных тестов репозиториев.
- `TEST_MIGRATIONS_DATABASE_URL` — отдельная база для проверки
  применения и отката миграций. Начальная версия Goose должна быть `0`.
- `TEST_HTTP_DATABASE_URL` — необязательная отдельная пустая база для
  `TestRegistrationWithPostgres`. Если переменная задана, тест использует
  существующий PostgreSQL, самостоятельно применяет миграции и оставляет
  тестовые данные в этой базе. Без переменной тест создаёт контейнер PostgreSQL.
  Не указывайте здесь базу приложения или другие тестовые базы.

Эти переменные должны указывать на разные базы. Тест миграций выполняет
откат до версии `0`; не направляйте его на базу приложения или базу
тестов репозиториев.

Запуск из каталога `backend`:

```bash
go test -tags=integration -race -count=2 -v ./cmd/migrate
```

Для проверки регистрации, входа, профиля, личных чатов, сообщений и выхода через HTTP можно
указать DSN отдельной пустой базы в `TEST_HTTP_DATABASE_URL` и выполнить
из каталога `backend`:

```bash
go test -tags=integration -race -count=1 -v -run '^TestRegistrationWithPostgres$' ./cmd/server
```

Сценарий [личных чатов и сообщений](docs/api-mvp.md) можно запустить отдельно. Он проверяет открытие общего чата с двух сторон, отправку и чтение сообщений, порядок чатов после отправки и запрет доступа третьему пользователю. Вложенный тест `messages` также проверяет запись в PostgreSQL, конкурентную отправку и чтение нескольких страниц без пропусков и дублей.

```bash
go test -tags=integration -race -count=1 -v -run '^TestRegistrationWithPostgres$/^direct_chats$' ./cmd/server
```

Если задана `TEST_HTTP_DATABASE_URL`, перед повторным запуском подготовьте новую пустую базу.

В CI отдельная база миграций создаётся автоматически.

## Линтер
Линтер устанавливается самостоятельно благодаря `make tools`
- установка происходит в директорию: `backend/bin/`
- версия линтера задана в `Makefile` в `GOLANGCI_LINT_VERSION`

## Правила запуска
Для запуска проверки команда `make check`
- для ознакомления с возможностями использовать `make help`
- проверка содержит в себе `build -> vet -> lint -> go test -race`
- также перед `make check` необходимо запустить `make fmt` без этого `make check` упадёт в случае ошибок оформления кода

## Проверка работающего сервера

Для проверки нужны `sh`, `curl` и `jq`. Запустите бэкенд, затем выполните `make smoke-health` из корня проекта.

По умолчанию проверяется `http://localhost:8080`. Другой адрес можно передать аргументом (`sh scripts/smoke-health.sh http://localhost:9090`) или через переменную `BASE_URL` (`make smoke-health BASE_URL=http://localhost:9090`). Аргумент имеет приоритет.

Оба запроса должны вернуть HTTP 200. Для `/livez` ожидается `{"status":"ok"}`, для `/readyz` — `{"status":"ready"}`. Если обе проверки прошли, код выхода — 0. При ошибке скрипт укажет ручку и причину и завершится с ненулевым кодом.
