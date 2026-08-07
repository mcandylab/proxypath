-- Таблица правил проксирования.
CREATE TABLE IF NOT EXISTS proxy_routes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    path       TEXT    NOT NULL UNIQUE,
    target_url TEXT    NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

-- Прокси при перезагрузке снапшота выбирает только включённые маршруты.
CREATE INDEX IF NOT EXISTS idx_proxy_routes_enabled ON proxy_routes (enabled);
