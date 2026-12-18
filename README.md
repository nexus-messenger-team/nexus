# Nexus
Nexus - корпоративный мессенджер

[Начать работу в Nexus](docs/handbook/README.md) — первый запуск, устройство проекта, правила ревью, веб-клиент и отчёты команды.

## Локальный запуск Nexus в Docker

Для сборки и запуска всего приложения нужен Docker с Compose v2. Запустите Docker Desktop или Docker Engine и выполняйте команды из корня репозитория.

### Настройка при первом запуске

Создайте файл `deploy/.env` рядом с `docker-compose.yml` с двумя строками:

```dotenv
POSTGRES_PASSWORD=YOUR_LOCAL_PASSWORD
POSTGRES_HOST_PORT=5432
```

Замените `YOUR_LOCAL_PASSWORD` своим локальным паролем. Случайный пароль можно сгенерировать в PowerShell командой `[guid]::NewGuid().ToString('N')`. Сохраните его в `deploy/.env` и используйте при последующих запусках: PostgreSQL задаёт пароль при первом создании базы. Если порт `5432` занят, укажите `5433`. Для Redis используется порт `6379`. Оба сервиса доступны только через `127.0.0.1`.

### Сборка и запуск сайта и API

```sh
docker compose -f deploy/docker-compose.yml config --quiet
docker compose -f deploy/docker-compose.yml up -d --build --wait --wait-timeout 120
docker compose -f deploy/docker-compose.yml ps -a
```

После запуска откройте [вход](http://127.0.0.1:4173/login), [регистрацию](http://127.0.0.1:4173/register) или [демонстрацию чатов](http://127.0.0.1:4173/demo). Nginx передаёт запросы к `/api/`, `/livez` и `/readyz` в Go-сервис. [Проверка готовности API](http://127.0.0.1:8081/readyz) доступна и напрямую.

Сервис `migrate` применяет миграции перед стартом API и завершается с кодом 0. Для `postgres`, `redis`, `api` и `web` ожидается состояние `healthy`. После изменения кода повторите команду `up` с `--build`. Порты сайта и API можно изменить в `deploy/.env` через `WEB_HOST_PORT` (по умолчанию `4173`) и `API_HOST_PORT` (по умолчанию `8081`).

### Общие логи

```sh
docker compose -f deploy/docker-compose.yml logs -f --tail=50
```

Команда показывает последние 50 строк каждого контейнера и новые события с префиксом сервиса. Для просмотра только сайта и API добавьте в конец `web api`. Нажмите Ctrl+C, чтобы выйти из просмотра. Формат и уровень логов API задают `LOG_FORMAT` и `LOG_LEVEL` в `deploy/.env`. [Подробнее о логировании](docs/logging.md).

## Локальный запуск PostgreSQL и Redis

Для разработки с Go-сервером на хосте установите Go 1.26.8, make и C-компилятор для тестов с `-race`. [Настройте `deploy/.env`](#настройка-при-первом-запуске) и запустите только инфраструктуру командой `make up` или напрямую через Compose.

```sh
docker compose -f deploy/docker-compose.yml up -d --wait postgres redis
```

### Подключение бэкенда

Go-сервер на хосте слушает порт `8080`. Скопируйте шаблон `backend/.env.example` в `backend/.env` и подставьте в `DATABASE_URL` пароль и порт PostgreSQL из `deploy/.env`.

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

## Остановка локального окружения

```sh
docker compose -f deploy/docker-compose.yml down
```

Команда `down` или `make down` останавливает и удаляет контейнеры проекта. Данные PostgreSQL и Redis сохраняются в именованных томах и доступны при следующем запуске.

### Полное удаление локальных данных

Только если вы хотите стереть локальную базу PostgreSQL и данные Redis, выполните отдельную команду:

```sh
docker compose -f deploy/docker-compose.yml down --volumes
```

## Миграции базы данных

Файлы миграций находятся в `backend/migrations` и называются `NNNNNN_description.sql`. Номер должен быть уникальным и согласованным с владельцами соседних миграций. Каждый файл содержит секции `-- +goose Up` и `-- +goose Down`: первая применяет изменение, вторая отменяет его. Уже применённые миграции не редактируйте — добавляйте новую.

При загруженном `DATABASE_URL` используйте `make migrate-up` и `make migrate-status`. `make migrate-down` отменяет последнюю миграцию; запускайте его только на тестовой базе.

Для тестов используются две разные базы:

- `TEST_DATABASE_URL` — база для интеграционных тестов репозиториев.
- `TEST_MIGRATIONS_DATABASE_URL` — отдельная база для проверки
  применения и отката миграций. Начальная версия Goose должна быть `0`.

Эти переменные должны указывать на разные базы. Тест миграций выполняет
откат до версии `0`; не направляйте его на базу приложения или базу
тестов репозиториев.

Запуск из каталога `backend`:

```bash
go test -tags=integration -race -count=2 -v ./cmd/migrate
```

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

По умолчанию проверяется Go-сервер на хосте по адресу `http://localhost:8080`. Для API в Docker выполните `make smoke-health BASE_URL=http://127.0.0.1:8081`. Адрес можно передать аргументом скрипта (`sh scripts/smoke-health.sh http://127.0.0.1:8081`). Аргумент имеет приоритет над `BASE_URL`.

Оба запроса должны вернуть HTTP 200. Для `/livez` ожидается `{"status":"ok"}`, для `/readyz` — `{"status":"ready"}`. Если обе проверки прошли, код выхода — 0. При ошибке скрипт укажет ручку и причину и завершится с ненулевым кодом.
