package core

import (
	"time"

	"go.laravel.com/model"
)

// CspReport is a row of the tenant database's csp_reports table: an
// aggregated Content Security Policy violation report (ADR 0044). One row
// per directive, blocked host and page path; no full URLs and no query
// strings are kept. The Go port of Ulams\Core\Models\CspReport.
//
// The PHP model sets $timestamps = false, so the row carries no created_at
// or updated_at: the two timestamps are first_seen_at and last_seen_at,
// written by the CSP report collector.
type CspReport struct {
	model.Model

	ID          int64     `json:"id"`
	Directive   string    `json:"directive"`
	BlockedHost string    `json:"blocked_host"`
	DocumentPath string   `json:"document_path"`
	Count       int64     `json:"count"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

// TableName is the PHP table name; the convention would infer "csp_reports"
// anyway, and the explicit name keeps the pair with the migration obvious.
func (CspReport) TableName() string { return "csp_reports" }