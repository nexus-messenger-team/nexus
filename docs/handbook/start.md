# Первый запуск

## Сервер

Нужны Git, Go 1.26.8, make и C-компилятор для race-детектора. Для локального PostgreSQL и Redis используется Docker Compose. Команды make выполняются из корня репозитория.

```bash
git clone https://github.com/nexus-messenger-team/nexus.git
cd nexus
git config core.hooksPath .githooks
```

Настрой `deploy/.env` и `backend/.env` по [инструкции подключения PostgreSQL](../../README.md#локальный-запуск-postgresql-и-redis). PostgreSQL обязателен: сервер проверяет подключение до открытия HTTP-порта. Redis пока не используется бэкендом.

На macOS/Linux после настройки файлов:

```sh
make up
docker compose -f deploy/docker-compose.yml ps
set -a
. ./backend/.env
set +a
make migrate-up && make run
```

Перед запуском сервера дождись состояния `healthy` у PostgreSQL. Файл `backend/.env` не загружается приложением автоматически: команды `set -a` и `.` экспортируют его переменные в текущий терминал. Для PowerShell команды загрузки приведены в корневом README.

Оставь сервер в первом терминале. Во втором проверь три маршрута.

```bash
curl -i http://localhost:8080/livez
curl -i http://localhost:8080/readyz
curl -i http://localhost:8080/api/v1/me
curl -i http://localhost:8080/api/v1/chats
```

| Запрос | Что увидишь | Что это проверяет |
| --- | --- | --- |
| GET /livez | 200, статус ok | Процесс отвечает на HTTP |
| GET /readyz | 200 после старта, 503 при снятой готовности | Можно ли направлять запросы на этот экземпляр |
| GET /api/v1/me и GET /api/v1/chats | 401 и заголовок WWW-Authenticate: Bearer | Без токена сервер закрывает доступ к профилю и списку чатов |

Если порт занят, проверь, не остался ли сервер в соседнем терминале. Остановка — Ctrl+C. Если сервер сообщает `connect postgres`, проверь состояние контейнера, пароль и порт в `DATABASE_URL`. Команда `make down` останавливает окружение, сохраняя данные БД.

## Локальные проверки

```bash
make help
make fmt
make check
```

Форматтер может изменить файлы. Посмотри git diff перед коммитом. При первом запуске make скачает закреплённую версию golangci-lint в backend/bin. Общая проверка собирает Go-пакеты, запускает vet, линтер и тесты с race-детектором. В логе тестов видны отдельные RUN, PASS и FAIL. Для быстрой проверки одной правки удобно запускать нужный пакет напрямую.

```bash
cd backend
go test -v -race -count=1 ./internal/identity
```

Тесты сериализации передают неподдерживаемые значения специально. Строка ERROR encode response внутри такого теста ожидаема. Результат прогона смотри по PASS или FAIL и коду завершения команды.

