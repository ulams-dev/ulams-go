package auth_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/rate"

	"app/auth"
	"app/tenancy"
	"app/tenancy/tenancytest"
	"app/tests"
)

// This file proves the TokenUsage counters and the usage summary: the daily
// row is created on the first request of a day and incremented after that,
// the error and rate-limited counters follow the status rule, the create
// race falls back to the update, the summary sums the window and clamps the
// day count, the rate-limit window reads the ulams-token limiter, and the
// counters of one tenant are invisible to another.

// createApiTokenMeta creates the api_token_meta row that marks tokenID as a
// scoped token and answers it.
func createApiTokenMeta(t *testing.T, client *laraveltest.Client, tenant tenancy.Tenant, tokenID string, rateLimit *int64) auth.ApiTokenMeta {
	t.Helper()

	var meta auth.ApiTokenMeta
	if err := tenancy.Run(client.Context(), tenant, func(ctx context.Context) error {
		meta = auth.ApiTokenMeta{TokenID: tokenID, Kind: auth.ApiTokenKindAgent, RateLimitPerMinute: rateLimit}
		return model.Create(ctx, &meta)
	}); err != nil {
		t.Fatalf("creating the api token meta: %v", err)
	}

	return meta
}

func TestRecordUsageCountsTheDailyRow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tokenID := createAccessToken(t, client, a)

	// The first request of the day creates the row...
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.RecordUsage(ctx, tokenID, 200, false)
	}); err != nil {
		t.Fatalf("recording the first request: %v", err)
	}

	// ...the second increments it...
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.RecordUsage(ctx, tokenID, 200, false)
	}); err != nil {
		t.Fatalf("recording the second request: %v", err)
	}

	// ...a 500 counts as an error...
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.RecordUsage(ctx, tokenID, 500, false)
	}); err != nil {
		t.Fatalf("recording the error request: %v", err)
	}

	// ...and a rate-limited request counts as rate_limited, not as an
	// error, whatever its status.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		return auth.RecordUsage(ctx, tokenID, 429, true)
	}); err != nil {
		t.Fatalf("recording the rate-limited request: %v", err)
	}

	var usage auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		usage, err = model.Query[auth.ApiTokenUsage]().
			WhereEq("token_id", tokenID).
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the usage row back: %v", err)
	}

	today := date.Of(date.Now(client.Context())).String()
	if usage.Day.String() != today {
		t.Errorf("the usage row's day = %s, want today %s", usage.Day, today)
	}

	if usage.Requests != 4 || usage.Errors != 1 || usage.RateLimited != 1 {
		t.Errorf("the usage row = %d requests, %d errors, %d rate-limited, want 4, 1, 1",
			usage.Requests, usage.Errors, usage.RateLimited)
	}
}

func TestRecordUsageSurvivesTheCreateRace(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tokenID := createAccessToken(t, client, a)

	// Four requests race to create today's row: every one of them
	// updates nothing first, then inserts, and the losers of the unique
	// (token_id, day) index fall back to the update. Whatever the
	// interleaving, the row counts all four.
	const racers = 4

	errs := make([]error, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)

		go func(i int) {
			defer wg.Done()

			errs[i] = tenancy.Run(client.Context(), a, func(ctx context.Context) error {
				return auth.RecordUsage(ctx, tokenID, 200, false)
			})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("racer %d: %v", i, err)
		}
	}

	var usage auth.ApiTokenUsage
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		usage, err = model.Query[auth.ApiTokenUsage]().
			WhereEq("token_id", tokenID).
			First(ctx)
		return err
	}); err != nil {
		t.Fatalf("reading the usage row back: %v", err)
	}

	if usage.Requests != racers {
		t.Errorf("the usage row counts %d requests after %d racing requests, want %d", usage.Requests, racers, racers)
	}
}

func TestSummarizeUsageSumsTheWindow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tokenID := createAccessToken(t, client, a)

	lastUsed := date.Now(client.Context()).Add(-time.Hour)
	meta := createApiTokenMeta(t, client, a, tokenID, nil)
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		meta.LastUsedAt = &lastUsed
		_, err := model.Query[auth.ApiTokenMeta]().
			WhereEq("token_id", tokenID).
			Update(ctx, map[string]any{"last_used_at": lastUsed})
		return err
	}); err != nil {
		t.Fatalf("stamping the meta's last_used_at: %v", err)
	}

	// Two requests today and a row two days ago.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := auth.RecordUsage(ctx, tokenID, 200, false); err != nil {
			return err
		}

		if err := auth.RecordUsage(ctx, tokenID, 500, false); err != nil {
			return err
		}

		past := auth.ApiTokenUsage{
			TokenID:  tokenID,
			Day:      date.Of(date.Now(ctx)).AddDays(-2),
			Requests: 7,
			Errors:   2,
		}
		return model.Create(ctx, &past)
	}); err != nil {
		t.Fatalf("recording the usage: %v", err)
	}

	var summary *auth.TokenUsageSummary
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		summary, err = auth.SummarizeUsage(ctx, &meta, 7)
		return err
	}); err != nil {
		t.Fatalf("summarizing the usage: %v", err)
	}

	now := date.Now(client.Context())
	if summary.TokenID != tokenID {
		t.Errorf("the summary's token_id = %s, want %s", summary.TokenID, tokenID)
	}

	if summary.Days != 7 {
		t.Errorf("the summary's days = %d, want 7", summary.Days)
	}

	if want := now.AddDate(0, 0, -6).Format(time.DateOnly); summary.From != want {
		t.Errorf("the summary's from = %s, want %s", summary.From, want)
	}

	if want := now.Format(time.DateOnly); summary.To != want {
		t.Errorf("the summary's to = %s, want %s", summary.To, want)
	}

	if summary.Totals.Requests != 9 || summary.Totals.Errors != 3 || summary.Totals.RateLimited != 0 {
		t.Errorf("the summary's totals = %d requests, %d errors, %d rate-limited, want 9, 3, 0",
			summary.Totals.Requests, summary.Totals.Errors, summary.Totals.RateLimited)
	}

	if len(summary.Daily) != 2 {
		t.Fatalf("the summary's daily holds %d days, want 2: %+v", len(summary.Daily), summary.Daily)
	}

	// The daily rows come ordered by day, oldest first.
	if summary.Daily[0].Date != now.AddDate(0, 0, -2).Format(time.DateOnly) || summary.Daily[0].Requests != 7 {
		t.Errorf("the summary's older day = %+v, want 7 requests two days ago", summary.Daily[0])
	}

	if summary.Daily[1].Date != now.Format(time.DateOnly) || summary.Daily[1].Requests != 2 || summary.Daily[1].Errors != 1 {
		t.Errorf("the summary's today = %+v, want 2 requests and 1 error", summary.Daily[1])
	}

	if summary.LastUsedAt == nil || *summary.LastUsedAt != lastUsed.Format(time.RFC3339) {
		t.Errorf("the summary's last_used_at = %v, want %s", summary.LastUsedAt, lastUsed.Format(time.RFC3339))
	}

	// A token without a rate limit carries no window.
	if summary.RateLimitPerMinute != nil || summary.Window != nil {
		t.Errorf("the summary carries a rate window for a token without a limit: %+v", summary.Window)
	}
}

func TestSummarizeUsageClampsTheDayCount(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tokenID := createAccessToken(t, client, a)
	meta := createApiTokenMeta(t, client, a, tokenID, nil)

	// Zero days reads as one, more than MAX_DAYS reads as MAX_DAYS.
	for _, c := range []struct {
		days int
		want int
	}{
		{0, 1},
		{-5, 1},
		{500, auth.MaxUsageDays},
	} {
		var summary *auth.TokenUsageSummary
		if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
			var err error
			summary, err = auth.SummarizeUsage(ctx, &meta, c.days)
			return err
		}); err != nil {
			t.Fatalf("summarizing with %d days: %v", c.days, err)
		}

		if summary.Days != c.want {
			t.Errorf("SummarizeUsage(days=%d).Days = %d, want %d", c.days, summary.Days, c.want)
		}
	}
}

func TestSummarizeUsageReadsTheRateWindow(t *testing.T) {
	client := tests.New(t)
	a, _ := tenancytest.TwoTenants(t, client)
	tokenID := createAccessToken(t, client, a)

	limit := int64(6)
	meta := createApiTokenMeta(t, client, a, tokenID, &limit)

	// Three requests against the token's own limiter: the summary
	// reports the window the middleware enforces.
	key := auth.EnforceKeyFor(tokenID)
	for range 3 {
		if err := rate.Hit(client.Context(), key, rate.PerMinute(6)); err != nil {
			t.Fatalf("hitting the limiter: %v", err)
		}
	}

	var summary *auth.TokenUsageSummary
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		summary, err = auth.SummarizeUsage(ctx, &meta, 7)
		return err
	}); err != nil {
		t.Fatalf("summarizing the usage: %v", err)
	}

	if summary.Window == nil {
		t.Fatal("the summary carries no rate window for a limited token")
	}

	if summary.Window.Limit != limit {
		t.Errorf("the window's limit = %d, want %d", summary.Window.Limit, limit)
	}

	if summary.Window.Used != 3 {
		t.Errorf("the window's used = %d, want 3", summary.Window.Used)
	}

	if summary.Window.Remaining != 3 {
		t.Errorf("the window's remaining = %d, want 3", summary.Window.Remaining)
	}

	// The window resets when the recorded capacity drains: at most the
	// limit's span, more than zero while attempts stand.
	if summary.Window.ResetsInSeconds <= 0 || summary.Window.ResetsInSeconds > 60 {
		t.Errorf("the window's resets_in_seconds = %d, want a value in (0, 60]", summary.Window.ResetsInSeconds)
	}
}

func TestTokenUsageIsInvisibleAcrossTenants(t *testing.T) {
	client := tests.New(t)
	a, b := tenancytest.TwoTenants(t, client)

	tokenA := createAccessToken(t, client, a)
	tokenB := createAccessToken(t, client, b)
	metaA := createApiTokenMeta(t, client, a, tokenA, nil)
	metaB := createApiTokenMeta(t, client, b, tokenB, nil)

	// Tenant a records two requests, tenant b one error.
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		if err := auth.RecordUsage(ctx, tokenA, 200, false); err != nil {
			return err
		}
		return auth.RecordUsage(ctx, tokenA, 200, false)
	}); err != nil {
		t.Fatalf("recording tenant a's usage: %v", err)
	}

	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		return auth.RecordUsage(ctx, tokenB, 500, false)
	}); err != nil {
		t.Fatalf("recording tenant b's usage: %v", err)
	}

	// Tenant a's summary sees its own counts...
	var summaryA *auth.TokenUsageSummary
	if err := tenancy.Run(client.Context(), a, func(ctx context.Context) error {
		var err error
		summaryA, err = auth.SummarizeUsage(ctx, &metaA, 7)
		return err
	}); err != nil {
		t.Fatalf("summarizing tenant a's usage: %v", err)
	}

	if summaryA.Totals.Requests != 2 || summaryA.Totals.Errors != 0 {
		t.Errorf("tenant a's totals = %d requests, %d errors, want 2, 0", summaryA.Totals.Requests, summaryA.Totals.Errors)
	}

	// ...and tenant b sees only its own: tenant a's token has no row on
	// b's database, so its summary comes back empty.
	var summaryAOnB *auth.TokenUsageSummary
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		summaryAOnB, err = auth.SummarizeUsage(ctx, &metaA, 7)
		return err
	}); err != nil {
		t.Fatalf("summarizing tenant a's token on tenant b: %v", err)
	}

	if len(summaryAOnB.Daily) != 0 || summaryAOnB.Totals.Requests != 0 {
		t.Errorf("tenant a's token on tenant b = %+v, want no usage at all", summaryAOnB)
	}

	var summaryB *auth.TokenUsageSummary
	if err := tenancy.Run(client.Context(), b, func(ctx context.Context) error {
		var err error
		summaryB, err = auth.SummarizeUsage(ctx, &metaB, 7)
		return err
	}); err != nil {
		t.Fatalf("summarizing tenant b's usage: %v", err)
	}

	if summaryB.Totals.Requests != 1 || summaryB.Totals.Errors != 1 {
		t.Errorf("tenant b's totals = %d requests, %d errors, want 1, 1", summaryB.Totals.Requests, summaryB.Totals.Errors)
	}
}