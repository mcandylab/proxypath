// Package service содержит бизнес-логику работы с маршрутами:
// валидацию, сохранение и перезагрузку снапшота reverse proxy.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"proxypath/internal/domain"
	"proxypath/internal/repository"
)

// RouteRepository — контракт хранилища маршрутов (интерфейс объявлен
// на стороне потребителя, как принято в Go).
type RouteRepository interface {
	List(ctx context.Context) ([]domain.Route, error)
	ListEnabled(ctx context.Context) ([]domain.Route, error)
	Get(ctx context.Context, id int64) (domain.Route, error)
	ExistsByPath(ctx context.Context, path string, excludeID int64) (bool, error)
	Create(ctx context.Context, route *domain.Route) error
	Update(ctx context.Context, route *domain.Route) error
	Delete(ctx context.Context, id int64) error
}

// RouteApplier — приёмник актуального набора маршрутов (reverse proxy).
type RouteApplier interface {
	Apply(routes []domain.Route)
}

// RouteInput — данные формы создания/редактирования маршрута.
type RouteInput struct {
	Path      string
	TargetURL string
	Enabled   bool
}

// RouteService — сценарии работы с маршрутами.
type RouteService struct {
	repo    RouteRepository
	applier RouteApplier
	logger  *slog.Logger
}

// NewRouteService связывает хранилище с реестром прокси.
func NewRouteService(repo RouteRepository, applier RouteApplier, logger *slog.Logger) *RouteService {
	return &RouteService{repo: repo, applier: applier, logger: logger}
}

// ErrNotFound — маршрут не найден.
var ErrNotFound = repository.ErrNotFound

// List возвращает все маршруты для админки.
func (s *RouteService) List(ctx context.Context) ([]domain.Route, error) {
	return s.repo.List(ctx)
}

// Get возвращает один маршрут.
func (s *RouteService) Get(ctx context.Context, id int64) (domain.Route, error) {
	return s.repo.Get(ctx, id)
}

// Create валидирует и сохраняет новый маршрут, после чего сразу применяет
// изменения к reverse proxy.
func (s *RouteService) Create(ctx context.Context, in RouteInput) (domain.Route, error) {
	in.Path = NormalizePath(in.Path)
	in.TargetURL = NormalizeTargetURL(in.TargetURL)

	if err := s.validate(ctx, in, 0); err != nil {
		return domain.Route{}, err
	}

	route := domain.Route{Path: in.Path, TargetURL: in.TargetURL, Enabled: in.Enabled}
	if err := s.repo.Create(ctx, &route); err != nil {
		if errors.Is(err, repository.ErrPathConflict) {
			return domain.Route{}, pathConflict()
		}
		return domain.Route{}, fmt.Errorf("create route: %w", err)
	}

	s.Reload(ctx)
	return route, nil
}

// Update валидирует и сохраняет изменения маршрута.
func (s *RouteService) Update(ctx context.Context, id int64, in RouteInput) (domain.Route, error) {
	in.Path = NormalizePath(in.Path)
	in.TargetURL = NormalizeTargetURL(in.TargetURL)

	existing, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Route{}, err
	}
	if err := s.validate(ctx, in, id); err != nil {
		return domain.Route{}, err
	}

	existing.Path = in.Path
	existing.TargetURL = in.TargetURL
	existing.Enabled = in.Enabled

	if err := s.repo.Update(ctx, &existing); err != nil {
		if errors.Is(err, repository.ErrPathConflict) {
			return domain.Route{}, pathConflict()
		}
		return domain.Route{}, fmt.Errorf("update route: %w", err)
	}

	s.Reload(ctx)
	return existing, nil
}

// Toggle переключает флаг enabled маршрута.
func (s *RouteService) Toggle(ctx context.Context, id int64) (domain.Route, error) {
	route, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Route{}, err
	}
	route.Enabled = !route.Enabled
	if err := s.repo.Update(ctx, &route); err != nil {
		return domain.Route{}, fmt.Errorf("toggle route: %w", err)
	}

	s.Reload(ctx)
	return route, nil
}

// Delete удаляет маршрут.
func (s *RouteService) Delete(ctx context.Context, id int64) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	s.Reload(ctx)
	return nil
}

// Reload перечитывает включённые маршруты и передаёт их в reverse proxy.
// Вызывается при старте приложения и после каждого изменения.
func (s *RouteService) Reload(ctx context.Context) {
	routes, err := s.repo.ListEnabled(ctx)
	if err != nil {
		// Ошибка перезагрузки не должна ронять запрос пользователя:
		// прокси продолжит работать на предыдущем снапшоте.
		s.logger.ErrorContext(ctx, "failed to reload proxy routes", slog.String("error", err.Error()))
		return
	}
	s.applier.Apply(routes)
}

func (s *RouteService) validate(ctx context.Context, in RouteInput, excludeID int64) error {
	verr := newValidationError()

	if msg := validatePath(in.Path); msg != "" {
		verr.add("path", msg)
	}
	if msg := validateTargetURL(in.TargetURL); msg != "" {
		verr.add("target_url", msg)
	}

	if _, taken := verr.Fields["path"]; !taken {
		exists, err := s.repo.ExistsByPath(ctx, in.Path, excludeID)
		if err != nil {
			return fmt.Errorf("check path uniqueness: %w", err)
		}
		if exists {
			verr.add("path", "Такой путь уже используется другим маршрутом")
		}
	}

	if verr.empty() {
		return nil
	}
	return verr
}

// pathConflict формирует ошибку на случай гонки: путь заняли между
// проверкой уникальности и вставкой.
func pathConflict() error {
	verr := newValidationError()
	verr.add("path", "Такой путь уже используется другим маршрутом")
	return verr
}
