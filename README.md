# ProxyPath

Универсальный HTTP Reverse Proxy на Go с веб-интерфейсом для управления маршрутами.

Создаёте в панели правило `/github → https://api.github.com` — и запросы к
`/github/users/octocat` немедленно, без перезапуска приложения, уходят на
`https://api.github.com/users/octocat`.

## Возможности

- **Прозрачное проксирование** на `httputil.ReverseProxy`: сохраняются HTTP-метод,
  путь, query-параметры, заголовки, `Authorization`, cookies, multipart, бинарное
  и JSON-тело, а также статус, заголовки и тело ответа. Содержимое запросов и
  ответов не модифицируется.
- **Горячее применение правил.** Активные маршруты держатся в памяти
  (`atomic.Pointer` — чтение без блокировок) и перезагружаются после каждого
  изменения в админке. Перезапуск не нужен.
- **Все HTTP-методы**: `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `OPTIONS`, `HEAD`.
  Поддерживаются стриминг, SSE и WebSocket (Upgrade).
- **Longest prefix match**: при правилах `/api` и `/api/v2` запрос `/api/v2/users`
  уйдёт по более специфичному правилу.
- **Веб-интерфейс** — чистые HTML + CSS, светлая и тёмная темы, без React/Vue
  и без внешних CDN.
- **Безопасность**: cookie-сессии с подписью HMAC-SHA256, `HttpOnly` + `Secure` +
  `SameSite=Lax`, CSRF-защита форм, ограничение попыток входа, CSP,
  защита от directory traversal и open redirect.
- **Один бинарник**: шаблоны, статика и миграции встроены через `go:embed`,
  SQLite-драйвер на чистом Go (без CGO).

## Технологии

Только Go и стандартная библиотека, кроме двух небольших зависимостей:

| Библиотека | Зачем |
|---|---|
| `modernc.org/sqlite` | SQLite без CGO |
| `github.com/joho/godotenv` | чтение `.env` |

Роутинг — стандартный `http.ServeMux` (Go 1.22+), шаблоны — `html/template`,
логи — `log/slog`.

Требуется **Go 1.25+** (проект собран и протестирован на Go 1.26).

## Быстрый старт

```bash
make env          # создаст .env из .env.example
make secret       # сгенерирует значение для SESSION_SECRET
```

Отредактируйте `.env` — задайте `ADMIN_LOGIN`, `ADMIN_PASSWORD` и `SESSION_SECRET`,
затем:

```bash
make dev
```

Панель управления: <http://localhost:8080/admin>

## Конфигурация

Все параметры читаются из окружения; если рядом с бинарником есть `.env`, он
загружается автоматически. Переменные, уже заданные в окружении, имеют приоритет
над `.env` — это важно для Docker и systemd.

### Обязательные

| Переменная | Описание |
|---|---|
| `ADMIN_LOGIN` | Логин администратора |
| `ADMIN_PASSWORD` | Пароль администратора (минимум 8 символов) |
| `SESSION_SECRET` | Ключ подписи cookie, минимум 32 символа (`openssl rand -hex 32`) |

### Остальные

| Переменная | По умолчанию | Описание |
|---|---|---|
| `HOST` | `0.0.0.0` | Адрес прослушивания |
| `PORT` | `8080` | Порт |
| `DATABASE_PATH` | `data/data.db` | Файл SQLite (каталог создаётся автоматически) |
| `SESSION_TTL` | `24h` | Время жизни сессии |
| `SESSION_COOKIE_SECURE` | `auto` | `auto` \| `true` \| `false` — флаг `Secure` у cookie |
| `SHUTDOWN_TIMEOUT` | `15s` | Время на корректное завершение |
| `LOG_LEVEL` | `info` | `debug` \| `info` \| `warn` \| `error` |
| `LOG_FORMAT` | `text` | `text` \| `json` |
| `PROXY_X_FORWARDED` | `true` | Добавлять `X-Forwarded-For/Host/Proto` |
| `PROXY_DIAL_TIMEOUT` | `10s` | Таймаут TCP-соединения с upstream |
| `PROXY_IDLE_CONN_TIMEOUT` | `90s` | Время жизни idle-соединения в пуле |
| `PROXY_MAX_IDLE_CONNS` | `100` | Размер пула keep-alive соединений |
| `PROXY_TLS_SKIP_VERIFY` | `false` | Не проверять TLS-сертификат upstream |
| `ENV_FILE` | `.env` | Путь к файлу с переменными |

Приложение не знает и не требует собственного домена: оно слушает `0.0.0.0` и
восстанавливает внешний адрес из заголовков запроса (`Host`, `X-Forwarded-Proto`,
`X-Forwarded-Host`). TLS и домен навешиваются снаружи — nginx, traefik, Caddy.

`SESSION_COOKIE_SECURE=auto` — рекомендуемое значение: за HTTPS-прокси флаг
`Secure` выставится сам (по `X-Forwarded-Proto`), а при локальной разработке по
`http://localhost` вход не сломается.

## Примеры маршрутов

В админке (`/admin/routes/new`) заполняются три поля: **Path**, **Target URL**,
**Enabled**.

| Path | Target URL |
|---|---|
| `/github` | `https://api.github.com` |
| `/stripe` | `https://api.stripe.com` |
| `/openai` | `https://api.openai.com` |
| `/internal-billing` | `http://billing.internal:8080` |

Что происходит после сохранения (`https://proxy.example.com` — ваш домен):

```
POST https://proxy.example.com/stripe/v1/charges
  -> POST https://api.stripe.com/v1/charges

GET  https://proxy.example.com/github/users/octocat?per_page=10
  -> GET  https://api.github.com/users/octocat?per_page=10

GET  https://proxy.example.com/github
  -> GET  https://api.github.com/
```

Проверить можно сразу:

```bash
curl -i http://localhost:8080/github/users/octocat
```

### Правила валидации

**Path** — начинается с `/`, уникален, без пробелов, только латиница, цифры и
`- _ . ~`; сегменты `.` и `..` запрещены. Пути `/admin`, `/health`, `/static`
зарезервированы приложением.

**Target URL** — абсолютный адрес со схемой `http` или `https` и хостом.
Допустим базовый путь: для `https://api.example.com/v2` запрос `/svc/users`
уйдёт на `https://api.example.com/v2/users`.

### Что передаётся в upstream

`Host` исходящего запроса подставляется из Target URL — этого ожидает
практически любой внешний API (маршрутизация на стороне провайдера и TLS SNI).
Исходный хост передаётся в `X-Forwarded-Host`.

Входящие заголовки `X-Forwarded-*` от клиента всегда перезаписываются
приложением, подделать их нельзя. Hop-by-hop заголовки (`Connection`,
`Keep-Alive`, `Transfer-Encoding` и т. д.) удаляются согласно RFC 7230 — так
работает любой корректный прокси. Все остальные заголовки, включая
`Authorization` и `Cookie`, проходят без изменений.

## Страницы

| Адрес | Назначение |
|---|---|
| `GET /admin/login` | Форма входа |
| `GET /admin` | Список маршрутов |
| `GET /admin/routes/new` | Создание маршрута |
| `GET /admin/routes/{id}/edit` | Редактирование |
| `GET /health` | Healthcheck, отвечает `OK` |
| `/*` | Проксирование по правилам |

## Запуск

### Локально

```bash
make dev
```

### Сборка бинарника

```bash
make build
./bin/proxypath
```

Бинарник самодостаточен: шаблоны, статика и миграции внутри. Для деплоя
достаточно скопировать `bin/proxypath` и `.env`.

### Docker

```bash
cp .env.example .env   # задайте ADMIN_PASSWORD и SESSION_SECRET
make docker-up
```

Compose поднимает контейнер, публикует порт на `127.0.0.1:8080` и хранит базу в
именованном томе `proxypath-data`. Чтобы открыть порт наружу, замените в
`docker-compose.yml` проброс на `"8080:8080"` — но безопаснее оставить localhost
и опубликовать сервис через nginx/traefik.

```bash
make docker-logs   # логи
make docker-down   # остановить
```

### systemd

```ini
# /etc/systemd/system/proxypath.service
[Unit]
Description=ProxyPath reverse proxy
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=proxypath
Group=proxypath
WorkingDirectory=/opt/proxypath
EnvironmentFile=/opt/proxypath/.env
ExecStart=/opt/proxypath/bin/proxypath
Restart=always
RestartSec=5

# Ограничения прав
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/opt/proxypath/data

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now proxypath
```

### nginx

```nginx
server {
    listen 443 ssl http2;
    server_name proxy.example.com;

    ssl_certificate     /etc/letsencrypt/live/proxy.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/proxy.example.com/privkey.pem;

    # Через прокси может идти загрузка файлов.
    client_max_body_size 0;

    location / {
        proxy_pass http://127.0.0.1:8080;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host  $host;

        # Стриминг и WebSocket.
        proxy_http_version 1.1;
        proxy_set_header Upgrade    $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 300s;
    }
}
```

Для `$connection_upgrade` добавьте в секцию `http`:

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}
```

### traefik (labels для docker-compose)

```yaml
labels:
  - "traefik.enable=true"
  - "traefik.http.routers.proxypath.rule=Host(`proxy.example.com`)"
  - "traefik.http.routers.proxypath.entrypoints=websecure"
  - "traefik.http.routers.proxypath.tls.certresolver=letsencrypt"
  - "traefik.http.services.proxypath.loadbalancer.server.port=8080"
```

## Команды Makefile

```
make build        собрать бинарник в bin/
make run          собрать и запустить
make dev          запустить из исходников с debug-логами
make migrate      применить миграции и выйти
make test         прогнать тесты
make test-race    тесты с детектором гонок
make cover        отчёт о покрытии
make fmt          отформатировать код
make vet          статический анализ
make env          создать .env из .env.example
make secret       сгенерировать SESSION_SECRET
make docker-up    поднять через docker compose
make docker-down  остановить
make clean        удалить артефакты сборки
```

## Хранилище

SQLite, режим WAL. Схема применяется автоматически при старте и идемпотентна;
отдельно её можно накатить через `make migrate`.

```sql
CREATE TABLE proxy_routes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    path       TEXT    NOT NULL UNIQUE,
    target_url TEXT    NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);
```

Бэкап на живой базе:

```bash
sqlite3 data/data.db ".backup 'backup.db'"
```

## Логи

Структурированный вывод в stdout через `log/slog`. По каждому запросу
пишутся время, метод, путь, статус, длительность, объём ответа, IP и
`request_id`; для проксируемых запросов дополнительно — сработавшее правило
и upstream.

```
time=2026-08-07T12:00:01.123Z level=INFO msg="http request" method=POST path=/stripe/v1/charges status=200 duration=142.318ms bytes=1043 ip=10.0.0.7 request_id=Qk3n1sTf route=/stripe upstream=https://api.stripe.com
```

Тела запросов и ответов не логируются никогда — через прокси идут платёжные
данные, токены и персональная информация.

## Архитектура

```
cmd/server/            точка входа, сборка зависимостей, graceful shutdown
internal/
    auth/              проверка учётных данных, лимит попыток входа
    config/            загрузка и валидация конфигурации
    domain/            доменные сущности
    handlers/          HTTP-обработчики админки, healthcheck, роутер
    middleware/        recovery, logging, request id, сессии, авторизация, CSRF
    proxy/             реестр маршрутов и reverse proxy
    repository/        SQLite: подключение, миграции, доступ к данным
    service/           бизнес-логика и валидация
    session/           подписанные cookie-сессии и CSRF-токены
web/
    templates/         HTML-шаблоны (встраиваются в бинарник)
    static/            CSS, JS, иконка (встраиваются в бинарник)
migrations/            SQL-миграции (встраиваются в бинарник)
```

Зависимости направлены внутрь: `handlers → service → repository`, `domain` не
зависит ни от чего. Слой `proxy` знает только о `domain`.

### Горячий путь запроса

`RequestID → Recover → Logger → ServeMux → Registry → httputil.ReverseProxy`

Обращений к базе на этом пути нет: активные маршруты лежат в памяти и
обновляются целиком атомарной подменой снапшота.

## Безопасность

- Сессионные cookie подписаны HMAC-SHA256, флаги `HttpOnly`, `Secure`,
  `SameSite=Lax`; подпись проверяется за константное время.
- CSRF-защита всех административных форм (double submit cookie + `SameSite=Lax`).
- Логин и пароль сравниваются по SHA-256 за константное время; после 10 неудачных
  попыток с одного IP вход блокируется на 5 минут.
- Все страницы админки, кроме формы входа, требуют активной сессии.
- Пути нормализуются стандартным `http.ServeMux`, а сегменты `.` и `..`
  запрещены валидацией — directory traversal невозможен.
- Редиректы после входа ограничены относительными адресами внутри `/admin`
  (защита от open redirect).
- Заголовки безопасности (CSP, `X-Frame-Options`, `nosniff`, HSTS) ставятся
  только на страницы админки — ответы прокси доходят до клиента нетронутыми.
- Тело админских форм ограничено 64 KiB; на проксируемый трафик лимита нет.

Дополнительно на проде:

- закройте `/admin` по IP на стороне nginx/traefik, если панель нужна не всем;
- храните `.env` с правами `600`;
- помните, что администратор может направить маршрут на внутренний адрес
  (`http://10.0.0.5:8080`) — это штатная возможность, поэтому доступ к панели
  приравнивается к доступу во внутреннюю сеть.

## Тесты

```bash
make test
make test-race
```

Покрыты: прозрачность проксирования (метод, путь, query, заголовки, тело,
статус, ответ), все HTTP-методы, longest prefix match и границы сегментов,
склейка путей с percent-encoding, валидация, подпись и срок жизни сессий,
CSRF, защита админки и сквозной сценарий «создали маршрут в панели — он сразу
работает».
