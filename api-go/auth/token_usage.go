package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// TokenUsage holds the daily request counters of scoped tokens and the usage
// summary the API serves, the Go port of Ulams\Auth\Support\TokenUsage
// (api/packages/auth/src/Support/TokenUsage.php). The counters are written
// after the response (the RecordAgentAudit terminate hook, task 101306), so
// counting never slows or fails a request.

// MaxUsageDays is the PHP TokenUsage::MAX_DAYS: the longest window the usage
// summary answers.
const MaxUsageDays = 90

// RecordUsage is the Go counterpart of TokenUsage::record(): it counts one
// request of the token with the given id against today's row of the
// api_token_usage_daily table. The row is updated in place when it exists;
// the first request of a day creates it, and a request that loses the create
// race (another request created today's row first, the unique
// token_id+day index refusing the insert) updates the row instead — the PHP
// update-then-insert-then-update sequence.
//
// A status of 400 or above counts as an error unless the request was refused
// by the token's own rate limit, which counts as rate_limited instead.
func RecordUsage(ctx context.Context, tokenID string, status int, rateLimited bool) error {
	now := date.Now(ctx)
	day := date.Of(now)

	errorCount := 0
	if status >= 400 && !rateLimited {
		errorCount = 1
	}

	rateLimitedCount := 0
	if rateLimited {
		rateLimitedCount = 1
	}

	increments := db.Values{
		"requests":     db.Raw("requests + 1"),
		"errors":       db.Raw("errors + ?", errorCount),
		"rate_limited": db.Raw("rate_limited + ?", rateLimitedCount),
		"updated_at":   now,
	}

	updated, err := model.Query[ApiTokenUsage]().
		WhereEq("token_id", tokenID).
		WhereDate("day", "=", day.String()).
		Update(ctx, increments)
	if err != nil {
		return err
	}

	if updated > 0 {
		return nil
	}

	row := ApiTokenUsage{
		TokenID:     tokenID,
		Day:         day,
		Requests:    1,
		Errors:      int64(errorCount),
		RateLimited: int64(rateLimitedCount),
	}

	err = model.Create(ctx, &row)
	if err == nil {
		return nil
	}

	if db.IsUniqueViolation(err) {
		// Another request created today's row first; count against it.
		_, err = model.Query[ApiTokenUsage]().
			WhereEq("token_id", tokenID).
			WhereDate("day", "=", day.String()).
			Update(ctx, increments)

		return err
	}

	return err
}

// UsageWindow is the rate-limit window of the usage summary: the token's
// per-minute limit, how much of it the current window used, how much is left
// and how many seconds until it resets.
type UsageWindow struct {
	Limit           int64 `json:"limit"`
	Used            int64 `json:"used"`
	Remaining       int64 `json:"remaining"`
	ResetsInSeconds int64 `json:"resets_in_seconds"`
}

// UsageTotals sums the daily counters of the summary window.
type UsageTotals struct {
	Requests    int64 `json:"requests"`
	Errors      int64 `json:"errors"`
	RateLimited int64 `json:"rate_limited"`
}

// UsageDay is one day of the summary's daily counters.
type UsageDay struct {
	Date        string `json:"date"`
	Requests    int64  `json:"requests"`
	Errors      int64  `json:"errors"`
	RateLimited int64  `json:"rate_limited"`
}

// TokenUsageSummary is the usage summary the API serves, the Go counterpart
// of the array TokenUsage::summary() returns; the json tags are the PHP
// array's keys, in the PHP order.
type TokenUsageSummary struct {
	TokenID            string        `json:"token_id"`
	Days               int           `json:"days"`
	From               string        `json:"from"`
	To                 string        `json:"to"`
	RateLimitPerMinute *int64        `json:"rate_limit_per_minute"`
	Window             *UsageWindow  `json:"window"`
	LastUsedAt         *string       `json:"last_used_at"`
	Totals             UsageTotals  `json:"totals"`
	Daily              []UsageDay   `json:"daily"`
}

// SummarizeUsage is the Go counterpart of TokenUsage::summary(): the usage
// of the token over the last days days (at most MaxUsageDays, at least 1),
// the daily counters, their totals and — when the token carries a per-minute
// rate limit — the current window of that limiter.
func SummarizeUsage(ctx context.Context, meta *ApiTokenMeta, days int) (*TokenUsageSummary, error) {
	days = max(1, min(MaxUsageDays, days))

	now := date.Now(ctx)
	from := now.AddDate(0, 0, -(days - 1)).Format(time.DateOnly)

	rows, err := model.Query[ApiTokenUsage]().
		WhereEq("token_id", meta.TokenID).
		WhereDate("day", ">=", from).
		OrderBy("day").
		Get(ctx)
	if err != nil {
		return nil, err
	}

	summary := &TokenUsageSummary{
		TokenID:            meta.TokenID,
		Days:               days,
		From:               from,
		To:                 now.Format(time.DateOnly),
		RateLimitPerMinute: meta.RateLimitPerMinute,
		Daily:              make([]UsageDay, 0, len(rows)),
	}

	for _, row := range rows {
		summary.Daily = append(summary.Daily, UsageDay{
			Date:        row.Day.String(),
			Requests:    row.Requests,
			Errors:      row.Errors,
			RateLimited: row.RateLimited,
		})

		summary.Totals.Requests += row.Requests
		summary.Totals.Errors += row.Errors
		summary.Totals.RateLimited += row.RateLimited
	}

	if meta.LastUsedAt != nil {
		stamp := meta.LastUsedAt.Format(time.RFC3339)
		summary.LastUsedAt = &stamp
	}

	if meta.RateLimitPerMinute != nil {
		summary.Window = rateWindow(ctx, meta.TokenID, *meta.RateLimitPerMinute)
	}

	return summary, nil
}

// rateWindow reads the token's rate-limit window from the framework's rate
// limiter, the counterpart of the PHP RateLimiter::attempts() and
// RateLimiter::availableIn() read the PHP summary runs.
func rateWindow(ctx context.Context, tokenID string, limit int64) *UsageWindow {
	used, resets := rateUsage(ctx, EnforceKeyFor(tokenID), limit)

	return &UsageWindow{
		Limit:           limit,
		Used:            used,
		Remaining:       max(0, limit-used),
		ResetsInSeconds: resets,
	}
}

// rateBucket is one span of the framework rate limiter's token bucket, the
// shape the rate package stores in the cache: Span is the limit's span in
// milliseconds and Full is the time the bucket is full again, in Unix
// nanoseconds. The rate package's bucket type is unexported; the JSON keys
// are the contract.
type rateBucket struct {
	Span int64 `json:"span"`
	Full int64 `json:"full"`
}

// rateUsage reads the attempts the framework's rate limiter recorded for key
// over its per-minute span: the attempts the current window used, capped at
// the limit, and the seconds until the window resets — zero when the window
// is unused, the PHP availableIn() of a fresh key. The rate package keeps a
// key's buckets under "rate_limit:" followed by the first 16 bytes of the
// key's SHA-256, the cache key its own reads and writes use; the bucket's
// Full time minus now is the capacity the recorded attempts consumed, one
// limit's interval per attempt.
func rateUsage(ctx context.Context, key string, limit int64) (used, resets int64) {
	sum := sha256.Sum256([]byte(key))
	cacheKey := "rate_limit:" + hex.EncodeToString(sum[:16])

	if limit <= 0 {
		// A zero limit leaves no window: the PHP min($limit, attempts)
		// answers zero whatever the counter holds.
		return 0, 0
	}

	rows, found, err := cache.From(ctx).Get[[]rateBucket](ctx, cacheKey)
	if err != nil || !found {
		return 0, 0
	}

	now := date.Now(ctx).UnixNano()
	span := int64(time.Minute.Milliseconds())
	interval := span / limit

	for _, row := range rows {
		if row.Span != span {
			continue
		}

		// The attempts the recorded capacity stands for: the rate
		// package's own quota answers Remaining = (span - consumed) /
		// interval, so the attempts used are the consumed capacity
		// rounded up to whole intervals — an attempt that happened
		// moments ago still holds its whole interval.
		consumed := max(0, row.Full-now)
		used = min(int64(math.Ceil(float64(consumed)/float64(interval*int64(time.Millisecond)))), limit)
		if used > 0 {
			resets = int64(math.Ceil(float64(consumed) / float64(time.Second)))
		}
	}

	return used, resets
}