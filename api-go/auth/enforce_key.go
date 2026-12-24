package auth

// EnforceKeyFor is the rate limiter key of a scoped token's per-minute
// limit, the Go counterpart of Ulams\Auth\Support\EnforceKey::for. The
// middleware that enforces the limit (EnforceTokenScopes) and the usage
// summary (TokenUsage) share the key, so both count the same window.
func EnforceKeyFor(tokenID string) string {
	return "ulams-token:" + tokenID
}