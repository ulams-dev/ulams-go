package auth

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/str"

	"app/models"
	"app/passport"
)

// This file ports Ulams\Auth\Services\PersonalAccessTokenService
// (api/packages/auth/src/Services/PersonalAccessTokenService.php), the
// scoped personal access tokens on top of Passport (ADR 0074). The signed
// token string is returned once with the ulams_pat_ prefix; only Passport's
// token id and the api_token_meta row are stored, so there is nothing to leak
// from the database that can be replayed as a credential.
//
// Every method takes context.Context first, so the tenant's database flows
// through; the service never chooses a connection. The PHP service is a class
// the container injects; the Go port is a struct with a constructor. The
// request-derived host the PHP TokenScopes reads from request()->getHost() is
// an argument here — the handler passes tenancy.ResolveHost(r) (see
// port/packages/auth/deviations.md).

// Prefix is the Go port of PersonalAccessTokenService::PREFIX: the prefix of
// the secret a scoped token's client receives once.
const Prefix = "ulams_pat_"

// DefaultMaxTokensPerUser is the PHP config default of
// ulams_auth.max_tokens_per_user: the most active scoped tokens one user may
// hold.
const DefaultMaxTokensPerUser = 50

// issueMu serialises the passport.PersonalAccessTokensExpireIn
// set-and-read. The variable is process-wide (the Go counterpart of
// Passport::$personalAccessTokensExpireIn), and the Go server is concurrent,
// so two issuances could otherwise interleave their lifetimes; the mutex
// holds one issuance's lifetime from the set until passport.Issue has read
// it. See port/packages/auth/deviations.md.
var issueMu sync.Mutex

// PersonalAccessTokenService is the Go port of
// Ulams\Auth\Services\PersonalAccessTokenService.
type PersonalAccessTokenService struct{}

// NewPersonalAccessTokenService builds the scoped token service, the Go
// counterpart of the container's injection.
func NewPersonalAccessTokenService() *PersonalAccessTokenService {
	return &PersonalAccessTokenService{}
}

// Issue is the Go port of PersonalAccessTokenService::issue: it mints a
// scoped personal access token for user. It validates the scopes through
// TokenScopes.Normalize, the kind and the creation channel, the lifetime
// (1..MaxDays days, 30 on a platform host), that the token grants no scope
// its caller's token lacks, and the per-user active-token limit; then, in one
// database transaction, it creates the Passport token and the api_token_meta
// row and answers the IssuedToken whose secret carries the Prefix.
//
// host is the request's host, the Go counterpart of the request()->getHost()
// the PHP TokenScopes::maxDays and ::isPlatformHost read; the handler passes
// tenancy.ResolveHost(r).
func (s *PersonalAccessTokenService) Issue(
	ctx context.Context,
	host string,
	user *models.User,
	name string,
	scopes []string,
	expiresInDays int,
	kind string,
	agentName *string,
	createdVia string,
	rateLimitPerMinute *int64,
	callerScopes []string,
	resourceIds []string,
) (IssuedToken, error) {
	normalized, err := Normalize(scopes)
	if err != nil {
		return IssuedToken{}, invalidArgument(err.Error())
	}

	validKinds := append(slices.Clone(ApiTokenKinds), ApiTokenKindScim)
	if !slices.Contains(validKinds, kind) {
		return IssuedToken{}, invalidArgument(fmt.Sprintf("Unknown token kind %s.", kind))
	}

	if !slices.Contains(ApiTokenCreatedVia, createdVia) {
		return IssuedToken{}, invalidArgument(fmt.Sprintf("Unknown creation channel %s.", createdVia))
	}

	max := MaxDays(ctx, host)
	if expiresInDays < 1 || expiresInDays > max {
		return IssuedToken{}, invalidArgument(fmt.Sprintf("A token lives 1 to %d days on this host.", max))
	}

	if HasPlatformScope(normalized) && !IsPlatformHost(ctx, host) {
		return IssuedToken{}, invalidArgument("Platform scopes can only be granted on a platform host.")
	}

	if callerScopes != nil && !Covers(callerScopes, normalized) {
		return IssuedToken{}, invalidArgument("A token cannot grant scopes its own token lacks.")
	}

	limit := maxTokensPerUser(ctx)
	active, err := model.Query[ApiTokenMeta]().
		HasWhere("token", func(q *model.Builder[passport.AccessToken]) *model.Builder[passport.AccessToken] {
			return q.WhereEq("user_id", user.ID).
				WhereEq("revoked", false).
				Where("expires_at", ">", date.Now(ctx))
		}).
		Count(ctx)
	if err != nil {
		return IssuedToken{}, err
	}
	if active >= limit {
		return IssuedToken{}, invalidArgument(fmt.Sprintf("At most %d active tokens per user; revoke one first.", limit))
	}

	// The PHP mb_substr truncations of the name and the agent name.
	truncName := str.Take(name, 100)
	var truncAgentName *string
	if agentName != nil {
		truncated := str.Take(*agentName, 100)
		truncAgentName = &truncated
	}

	// The PHP array_values(array_unique($resourceIds)): the distinct ids in
	// their first-occurrence order, null when the list is empty.
	var resourceIDs *db.JSON[[]string]
	if len(resourceIds) > 0 {
		resourceIDs = &db.JSON[[]string]{V: uniqueStrings(resourceIds)}
	}

	// The PHP sets Passport::$personalAccessTokensExpireIn to the requested
	// lifetime, issues inside DB::transaction and restores the previous value
	// in a finally block. The Go port sets passport.PersonalAccessTokensExpireIn
	// the way the passport package documents and holds issueMu across the
	// set-and-read so a concurrent issuance cannot interleave its lifetime.
	issueMu.Lock()
	defer issueMu.Unlock()

	previous := passport.PersonalAccessTokensExpireIn
	defer func() { passport.PersonalAccessTokensExpireIn = previous }()
	passport.PersonalAccessTokensExpireIn = time.Duration(expiresInDays) * 24 * time.Hour

	var issued IssuedToken
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		result, err := passport.Issue(ctx, user, truncName, normalized)
		if err != nil {
			return err
		}

		meta := ApiTokenMeta{
			TokenID:            result.AccessToken.ID,
			Kind:               kind,
			AgentName:          truncAgentName,
			CreatedVia:         createdVia,
			RateLimitPerMinute: rateLimitPerMinute,
			ResourceIDs:        resourceIDs,
		}
		if err := model.Create(ctx, &meta); err != nil {
			return err
		}

		meta.Token = &result.AccessToken
		issued = IssuedToken{
			Secret: Prefix + result.Token,
			Token:  result.AccessToken,
			Meta:   meta,
		}

		return nil
	}); err != nil {
		return IssuedToken{}, err
	}

	return issued, nil
}

// ListFor is the Go port of PersonalAccessTokenService::listFor: the user's
// scoped tokens, newest first, the token relation loaded. Without
// includeRevoked only the tokens that are neither revoked nor expired are
// listed.
func (s *PersonalAccessTokenService) ListFor(ctx context.Context, user *models.User, includeRevoked bool) ([]ApiTokenMeta, error) {
	q := s.metaQuery(ctx, includeRevoked).
		HasWhere("token", func(q *model.Builder[passport.AccessToken]) *model.Builder[passport.AccessToken] {
			return q.WhereEq("user_id", user.ID)
		})

	return q.Get(ctx)
}

// PaginateAll is the Go port of PersonalAccessTokenService::paginateAll: one
// page of the tenant's scoped tokens, newest first, optionally narrowed to one
// user and one kind. The PHP paginate($perPage) reads the page from the
// request; the Go port takes it from the caller (see
// port/packages/auth/deviations.md).
func (s *PersonalAccessTokenService) PaginateAll(ctx context.Context, userID *int64, kind *string, includeRevoked bool, perPage, page int) (*pagination.Paginator[ApiTokenMeta], error) {
	q := s.metaQuery(ctx, includeRevoked)

	if userID != nil {
		q = q.HasWhere("token", func(q *model.Builder[passport.AccessToken]) *model.Builder[passport.AccessToken] {
			return q.WhereEq("user_id", *userID)
		})
	}
	if kind != nil {
		q = q.WhereEq("kind", *kind)
	}

	return q.Paginate(ctx, pagination.Page{Number: page, Size: perPage})
}

// Find is the Go port of PersonalAccessTokenService::find: the api_token_meta
// row of the Passport token with the given id, the token relation loaded, or
// nil when no row carries it.
func (s *PersonalAccessTokenService) Find(ctx context.Context, tokenID string) (*ApiTokenMeta, error) {
	meta, err := model.Query[ApiTokenMeta]().
		With("token").
		WhereEq("token_id", tokenID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &meta, nil
}

// Revoke is the Go port of PersonalAccessTokenService::revoke: it sets the
// Passport token's revoked column, which is all the PHP update does.
func (s *PersonalAccessTokenService) Revoke(ctx context.Context, meta *ApiTokenMeta) error {
	return passport.Revoke(ctx, meta.TokenID)
}

// SetRateLimit is the Go port of PersonalAccessTokenService::setRateLimit: it
// sets (or with nil clears) the per-minute request limit and answers the
// refreshed row with the token relation loaded.
func (s *PersonalAccessTokenService) SetRateLimit(ctx context.Context, meta *ApiTokenMeta, perMinute *int64) (*ApiTokenMeta, error) {
	if err := model.Update(ctx, meta, db.Values{"rate_limit_per_minute": perMinute}); err != nil {
		return nil, err
	}

	return s.Find(ctx, meta.TokenID)
}

// metaQuery is the Go port of PersonalAccessTokenService::query: the
// api_token_meta query with the token relation loaded, newest first, and —
// without includeRevoked — narrowed to the tokens that are neither revoked
// nor expired.
func (s *PersonalAccessTokenService) metaQuery(ctx context.Context, includeRevoked bool) *model.Builder[ApiTokenMeta] {
	q := model.Query[ApiTokenMeta]().
		With("token").
		OrderByDesc("id")

	if !includeRevoked {
		q = q.HasWhere("token", func(q *model.Builder[passport.AccessToken]) *model.Builder[passport.AccessToken] {
			return q.WhereEq("revoked", false).
				Where("expires_at", ">", date.Now(ctx))
		})
	}

	return q
}

// invalidArgument wraps a message in the *ServiceError the PHP handlers answer
// with 422 for an InvalidArgumentException (TokenController::store and
// DeviceAuthController::approve and ::deny catch it and sendError 422).
func invalidArgument(message string) error {
	return &ServiceError{Message: message, Status: http.StatusUnprocessableEntity}
}

// maxTokensPerUser answers ulams_auth.max_tokens_per_user, the PHP
// Config::get(UlamsAuthServiceProvider::CONFIG_KEY . '.max_tokens_per_user',
// 50): the most active scoped tokens one user may hold. The Go port reads the
// settings package's AdministrableConfigService through the context the way
// tokenExpirationMinutes reads the token lifetime; when the service is not
// installed, the key is not registered or it carries no value, it answers the
// DefaultMaxTokensPerUser. See port/packages/auth/deviations.md.
func maxTokensPerUser(ctx context.Context) int {
	limit := DefaultMaxTokensPerUser

	var service administrableConfig
	func() {
		// ServicesOf panics when no service of the type is registered; the
		// auth services run without the settings package too.
		defer func() { _ = recover() }()

		service = laravel.ServicesOf[administrableConfig](ctx)
	}()

	if service == nil {
		return limit
	}

	entry, err := service.GetConfig(ctx, "ulams_auth.max_tokens_per_user")
	if err != nil {
		return limit
	}

	value, ok := entry["value"]
	if !ok || value == nil {
		return limit
	}

	switch typed := value.(type) {
	case int:
		if typed > 0 {
			limit = typed
		}
	case float64:
		if typed > 0 {
			limit = int(typed)
		}
	case string:
		if parsed, err := strconv.Atoi(typed); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	return limit
}

// uniqueStrings is the Go counterpart of PHP array_values(array_unique()):
// the distinct values in their first-occurrence order.
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))

	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}

	return out
}