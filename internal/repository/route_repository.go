package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"proxypath/internal/domain"
)

// timeLayout — формат хранения времени в SQLite (TEXT).
// RFC3339 в UTC сортируется лексикографически и однозначно парсится.
const timeLayout = time.RFC3339Nano

// RouteRepository — доступ к таблице proxy_routes.
type RouteRepository struct {
	db *sql.DB
}

// NewRouteRepository создаёт репозиторий маршрутов.
func NewRouteRepository(db *sql.DB) *RouteRepository {
	return &RouteRepository{db: db}
}

const routeColumns = `id, path, target_url, enabled, created_at, updated_at`

// List возвращает все маршруты, отсортированные по пути.
func (r *RouteRepository) List(ctx context.Context) ([]domain.Route, error) {
	return r.query(ctx, `SELECT `+routeColumns+` FROM proxy_routes ORDER BY path`)
}

// ListEnabled возвращает только включённые маршруты — из них строится
// снапшот для reverse proxy.
func (r *RouteRepository) ListEnabled(ctx context.Context) ([]domain.Route, error) {
	return r.query(ctx, `SELECT `+routeColumns+` FROM proxy_routes WHERE enabled = 1 ORDER BY path`)
}

// Get возвращает маршрут по ID. Если маршрута нет — ErrNotFound.
func (r *RouteRepository) Get(ctx context.Context, id int64) (domain.Route, error) {
	row := r.db.QueryRowContext(ctx, `SELECT `+routeColumns+` FROM proxy_routes WHERE id = ?`, id)
	route, err := scanRoute(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Route{}, ErrNotFound
	}
	if err != nil {
		return domain.Route{}, fmt.Errorf("get route: %w", err)
	}
	return route, nil
}

// ExistsByPath проверяет занятость пути, игнорируя маршрут с excludeID
// (нужно при редактировании, когда путь не меняется).
func (r *RouteRepository) ExistsByPath(ctx context.Context, path string, excludeID int64) (bool, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM proxy_routes WHERE path = ? AND id != ?`, path, excludeID).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check path: %w", err)
	}
	return count > 0, nil
}

// Create сохраняет новый маршрут и заполняет ID/временные метки.
func (r *RouteRepository) Create(ctx context.Context, route *domain.Route) error {
	now := time.Now().UTC()
	route.CreatedAt = now
	route.UpdatedAt = now

	res, err := r.db.ExecContext(ctx,
		`INSERT INTO proxy_routes (path, target_url, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		route.Path, route.TargetURL, boolToInt(route.Enabled),
		now.Format(timeLayout), now.Format(timeLayout),
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrPathConflict
		}
		return fmt.Errorf("insert route: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("last insert id: %w", err)
	}
	route.ID = id
	return nil
}

// Update обновляет маршрут и его updated_at.
func (r *RouteRepository) Update(ctx context.Context, route *domain.Route) error {
	now := time.Now().UTC()

	res, err := r.db.ExecContext(ctx,
		`UPDATE proxy_routes SET path = ?, target_url = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		route.Path, route.TargetURL, boolToInt(route.Enabled), now.Format(timeLayout), route.ID,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrPathConflict
		}
		return fmt.Errorf("update route: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	route.UpdatedAt = now
	return nil
}

// Delete удаляет маршрут по ID.
func (r *RouteRepository) Delete(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM proxy_routes WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete route: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *RouteRepository) query(ctx context.Context, q string, args ...any) ([]domain.Route, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query routes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	routes := make([]domain.Route, 0, 16)
	for rows.Next() {
		route, err := scanRoute(rows)
		if err != nil {
			return nil, fmt.Errorf("scan route: %w", err)
		}
		routes = append(routes, route)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate routes: %w", err)
	}
	return routes, nil
}

// scanner объединяет *sql.Row и *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

func scanRoute(s scanner) (domain.Route, error) {
	var (
		route              domain.Route
		enabled            int
		createdAt, updated string
	)
	if err := s.Scan(&route.ID, &route.Path, &route.TargetURL, &enabled, &createdAt, &updated); err != nil {
		return domain.Route{}, err
	}
	route.Enabled = enabled != 0
	route.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	route.UpdatedAt, _ = time.Parse(timeLayout, updated)
	return route, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
