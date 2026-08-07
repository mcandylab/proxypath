// Package domain содержит доменные сущности приложения.
// Это самый внутренний слой: он не зависит ни от БД, ни от HTTP.
package domain

import "time"

// Route — правило проксирования: запросы, начинающиеся с Path,
// перенаправляются на TargetURL с сохранением остатка пути.
//
//	Path = /payments, TargetURL = https://api.example.com
//	POST /payments/v3/charges  ->  POST https://api.example.com/v3/charges
type Route struct {
	ID        int64
	Path      string
	TargetURL string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}
