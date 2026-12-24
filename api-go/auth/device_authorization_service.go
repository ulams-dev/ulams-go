package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/passport"
)

// This file ports Ulams\Auth\Services\DeviceAuthorizationService
// (api/packages/auth/src/Services/DeviceAuthorizationService.php), the RFC
// 8628 device login (ADR 0075). Only keyed hashes of the codes are stored
// (HMAC with the application key, so a code made on one tenant is unknown on
// every other — the tenant databases are separate). Codes live ten minutes.
//
// Every method takes context.Context first, so the tenant's database flows
// through; the service never chooses a connection. The PHP service is a class
// the container injects with the PersonalAccessTokenService; the Go port holds
// the package's PersonalAccessTokenService. The request-derived host the PHP
// TokenScopes reads from request()->getHost() is an argument here — the
// handler passes tenancy.ResolveHost(r) (see
// port/packages/auth/deviations.md).

// The device authorization lifetimes, the Go ports of
// DeviceAuthorizationService::TTL_SECONDS and ::INTERVAL_SECONDS. The device
// code expires ten minutes after it is issued; the CLI polls every five
// seconds.
const (
	DeviceTTLSeconds      = 600
	DeviceIntervalSeconds = 5
)

// minPollGapSeconds is the Go port of DeviceAuthorizationService::
// MIN_POLL_GAP_SECONDS: polling faster than this (network jitter allowed) is
// answered with slow_down.
const minPollGapSeconds = 4

// deviceAlphabet is the Go port of DeviceAuthorizationService::ALPHABET: no
// vowels, no 0/1/I/O look-alikes, so a user code is read aloud and typed by
// hand.
const deviceAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// deviceTagPattern strips HTML and PHP tags from a client or agent name, the
// Go counterpart of PHP strip_tags. It is an approximation: it removes every
// <…> run, where PHP's strip_tags also requires a plausible tag name (see
// port/packages/auth/deviations.md).
var deviceTagPattern = regexp.MustCompile(`<[^>]*>`)

// DeviceStartResult is the Go shape of DeviceAuthorizationService::start's
// return array: the plaintext device code and user code the caller keeps, and
// the pending device_authorizations row.
type DeviceStartResult struct {
	// DeviceCode is the plaintext device code; only its hash is stored.
	DeviceCode string

	// UserCode is the plaintext user code in the XXXX-XXXX form a person
	// types; only its hash is stored.
	UserCode string

	// Authorization is the pending device_authorizations row.
	Authorization DeviceAuthorization
}

// DevicePollResult is the Go shape of DeviceAuthorizationService::poll's
// return array. An RFC 8628 error carries Error (expired_token,
// authorization_pending, slow_down or access_denied); a collected token
// carries the secret and the token's metadata. The handler renders the error
// as a 400 {"error": …} and the token as a 200 (see
// port/packages/auth/deviations.md).
type DevicePollResult struct {
	// Error is the RFC 8628 error code, empty when the poll collected a
	// token.
	Error string

	// AccessToken is the scoped token's secret, returned exactly once.
	AccessToken string

	// TokenType is always "Bearer" for a collected token.
	TokenType string

	// ExpiresAt is the collected token's expiry, nil when the token row is
	// gone.
	ExpiresAt *time.Time

	// Scopes are the approved scopes the token carries.
	Scopes []string

	// TokenID is the collected token's oauth_access_tokens id.
	TokenID string
}

// DevicePruneResult is the Go shape of DeviceAuthorizationService::prune's
// return array: how many approved-but-uncollected tokens were revoked and how
// many old rows were deleted.
type DevicePruneResult struct {
	Revoked int
	Deleted int
}

// DeviceAuthorizationService is the Go port of
// Ulams\Auth\Services\DeviceAuthorizationService.
type DeviceAuthorizationService struct {
	tokens *PersonalAccessTokenService
}

// NewDeviceAuthorizationService builds the device authorization service over
// the scoped token service, the Go counterpart of the container's injection.
func NewDeviceAuthorizationService() *DeviceAuthorizationService {
	return &DeviceAuthorizationService{tokens: NewPersonalAccessTokenService()}
}

// Start is the Go port of DeviceAuthorizationService::start: it opens a
// pending device authorization and answers the plaintext device code and user
// code. The scopes are validated through TokenScopes.Normalize; a platform
// scope may only be requested on a platform host. The device code is 32 random
// bytes in hex; the user code is eight characters from the device alphabet,
// regenerated until no unexpired authorization carries its hash.
//
// host is the request's host, the Go counterpart of the request()->getHost()
// the PHP TokenScopes::isPlatformHost reads.
func (s *DeviceAuthorizationService) Start(ctx context.Context, host string, clientName string, scopes []string, agentName *string, ip *string, userAgent *string) (DeviceStartResult, error) {
	normalized, err := Normalize(scopes)
	if err != nil {
		return DeviceStartResult{}, &ServiceError{Message: err.Error(), Status: http.StatusBadRequest}
	}

	if HasPlatformScope(normalized) && !IsPlatformHost(ctx, host) {
		return DeviceStartResult{}, &ServiceError{Message: "Platform scopes can only be requested on a platform host.", Status: http.StatusBadRequest}
	}

	deviceCode, err := newDeviceCode()
	if err != nil {
		return DeviceStartResult{}, err
	}

	// The PHP do/while: regenerate the user code until no unexpired
	// authorization carries its hash.
	var userCode string
	for {
		userCode, err = newUserCode()
		if err != nil {
			return DeviceStartResult{}, err
		}

		exists, err := model.Query[DeviceAuthorization]().
			WhereEq("user_code_hash", s.hash(ctx, userCode)).
			Where("expires_at", ">", date.Now(ctx)).
			Exists(ctx)
		if err != nil {
			return DeviceStartResult{}, err
		}
		if !exists {
			break
		}
	}

	now := date.Now(ctx)

	// The PHP mb_substr(trim(strip_tags(…))) truncations.
	client := str.Take(strings.TrimSpace(deviceTagPattern.ReplaceAllString(clientName, "")), 100)
	var agent *string
	if agentName != nil {
		truncated := str.Take(strings.TrimSpace(deviceTagPattern.ReplaceAllString(*agentName, "")), 100)
		agent = &truncated
	}
	var agentUserAgent *string
	if userAgent != nil {
		truncated := str.Take(*userAgent, 255)
		agentUserAgent = &truncated
	}

	authorization := DeviceAuthorization{
		DeviceCodeHash:  s.hash(ctx, deviceCode),
		UserCodeHash:    s.hash(ctx, userCode),
		ClientName:      client,
		AgentName:       agent,
		RequestedScopes: db.JSON[[]string]{V: normalized},
		Status:          DeviceAuthorizationPending,
		IP:              ip,
		UserAgent:       agentUserAgent,
		ExpiresAt:       now.Add(time.Duration(DeviceTTLSeconds) * time.Second),
	}
	if err := model.Create(ctx, &authorization); err != nil {
		return DeviceStartResult{}, err
	}

	return DeviceStartResult{
		DeviceCode:    deviceCode,
		UserCode:      userCode[:4] + "-" + userCode[4:],
		Authorization: authorization,
	}, nil
}

// FindPendingByUserCode is the Go port of
// DeviceAuthorizationService::findPendingByUserCode: the pending, unexpired
// authorization for a user code as typed by a person (any case, with or
// without the dash), or nil when none matches.
func (s *DeviceAuthorizationService) FindPendingByUserCode(ctx context.Context, userCode string) (*DeviceAuthorization, error) {
	normalized := NormalizeUserCode(userCode)
	if len(normalized) != 8 {
		return nil, nil
	}

	row, err := model.Query[DeviceAuthorization]().
		WhereEq("user_code_hash", s.hash(ctx, normalized)).
		WhereEq("status", DeviceAuthorizationPending).
		Where("expires_at", ">", date.Now(ctx)).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &row, nil
}

// Approve is the Go port of DeviceAuthorizationService::approve: it mints a
// scoped token for the approver with the approved ∩ requested scopes and
// stores it encrypted in the row, marking the authorization approved. The
// PHP version intersects the two scope lists, refuses an empty intersection,
// then inside a transaction re-reads the row with a lock, refuses a row that
// is no longer pending, issues the token and fills the row.
//
// host is the request's host, passed to the scoped token issuance the way the
// PHP TokenScopes reads request()->getHost().
func (s *DeviceAuthorizationService) Approve(ctx context.Context, host string, authorization *DeviceAuthorization, approver *models.User, scopes []string, expiresInDays int) (*DeviceAuthorization, error) {
	approvedScopes, err := Normalize(scopes)
	if err != nil {
		return nil, invalidArgument(err.Error())
	}

	approved := intersectScopes(authorization.RequestedScopes.V, approvedScopes)
	if len(approved) == 0 {
		return nil, invalidArgument("None of the approved scopes was requested by the client.")
	}

	kind := ApiTokenKindCli
	if authorization.AgentName != nil {
		kind = ApiTokenKindAgent
	}

	var result *DeviceAuthorization
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		row, err := model.Query[DeviceAuthorization]().
			LockForUpdate().
			Find(ctx, authorization.ID)
		if err != nil {
			return err
		}
		if !row.IsPending() {
			return invalidArgument("This request is no longer pending.")
		}

		issued, err := s.tokens.Issue(ctx, host, approver, row.ClientName, approved, expiresInDays, kind, row.AgentName, "device", nil, nil, nil)
		if err != nil {
			return err
		}

		approverID := approver.ID
		row.Status = DeviceAuthorizationApproved
		row.UserID = &approverID
		row.TokenID = &issued.Token.ID
		row.ApprovedScopes = &db.JSON[[]string]{V: approved}
		row.AccessTokenEncrypted = &crypt.Encrypted[string]{Value: issued.Secret}

		if err := model.Save(ctx, &row); err != nil {
			return err
		}

		result = &row

		return nil
	}); err != nil {
		return nil, err
	}

	return result, nil
}

// Deny is the Go port of DeviceAuthorizationService::deny: inside a
// transaction it re-reads the row with a lock, refuses a row that is no longer
// pending and marks it denied.
func (s *DeviceAuthorizationService) Deny(ctx context.Context, authorization *DeviceAuthorization) (*DeviceAuthorization, error) {
	var result *DeviceAuthorization
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		row, err := model.Query[DeviceAuthorization]().
			LockForUpdate().
			Find(ctx, authorization.ID)
		if err != nil {
			return err
		}
		if !row.IsPending() {
			return invalidArgument("This request is no longer pending.")
		}

		row.Status = DeviceAuthorizationDenied
		if err := model.Save(ctx, &row); err != nil {
			return err
		}

		result = &row

		return nil
	}); err != nil {
		return nil, err
	}

	return result, nil
}

// Poll is the Go port of DeviceAuthorizationService::poll: one RFC 8628 token
// poll. A pending authorization answers authorization_pending (or slow_down
// when polled too fast); a denied one answers access_denied; an approved one
// delivers the token exactly once and marks the row consumed; an expired,
// consumed or unknown code answers expired_token.
func (s *DeviceAuthorizationService) Poll(ctx context.Context, deviceCode string) (DevicePollResult, error) {
	var result DevicePollResult

	if err := db.Transaction(ctx, func(ctx context.Context) error {
		row, err := model.Query[DeviceAuthorization]().
			LockForUpdate().
			WhereEq("device_code_hash", s.hash(ctx, deviceCode)).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				result = DevicePollResult{Error: "expired_token"}

				return nil
			}

			return err
		}

		if row.Status == DeviceAuthorizationConsumed || row.Status == DeviceAuthorizationExpired {
			result = DevicePollResult{Error: "expired_token"}

			return nil
		}
		if row.IsExpired() && row.Status != DeviceAuthorizationApproved {
			result = DevicePollResult{Error: "expired_token"}

			return nil
		}
		if row.Status == DeviceAuthorizationDenied {
			result = DevicePollResult{Error: "access_denied"}

			return nil
		}

		now := date.Now(ctx)
		tooFast := false
		if row.LastPolledAt != nil {
			gap := now.Sub(*row.LastPolledAt)
			if gap < 0 {
				gap = -gap
			}
			tooFast = int(gap.Seconds()) < minPollGapSeconds
		}
		row.LastPolledAt = &now

		if row.Status == DeviceAuthorizationPending {
			if err := model.Save(ctx, &row); err != nil {
				return err
			}
			if tooFast {
				result = DevicePollResult{Error: "slow_down"}
			} else {
				result = DevicePollResult{Error: "authorization_pending"}
			}

			return nil
		}

		// Approved: deliver the token exactly once, unless the code expired
		// before it was collected.
		if row.IsExpired() {
			if err := s.discard(ctx, &row); err != nil {
				return err
			}
			result = DevicePollResult{Error: "expired_token"}

			return nil
		}

		secret := ""
		if row.AccessTokenEncrypted != nil {
			secret = row.AccessTokenEncrypted.Value
		}

		var expiresAt *time.Time
		var tokenID string
		if row.TokenID != nil {
			tokenID = *row.TokenID
			if token, err := model.Find[passport.AccessToken](ctx, tokenID); err == nil {
				expiresAt = token.ExpiresAt
			}
		}

		scopes := []string{}
		if row.ApprovedScopes != nil {
			scopes = row.ApprovedScopes.V
		}

		row.Status = DeviceAuthorizationConsumed
		row.AccessTokenEncrypted = nil
		if err := model.Save(ctx, &row); err != nil {
			return err
		}

		result = DevicePollResult{
			AccessToken: secret,
			TokenType:   "Bearer",
			ExpiresAt:   expiresAt,
			Scopes:      scopes,
			TokenID:     tokenID,
		}

		return nil
	}); err != nil {
		return DevicePollResult{}, err
	}

	return result, nil
}

// Prune is the Go port of DeviceAuthorizationService::prune: it revokes the
// tokens that were approved but never collected, expires the stale pending
// rows and deletes the rows that expired more than a day ago, answering how
// many tokens it revoked and how many rows it deleted.
func (s *DeviceAuthorizationService) Prune(ctx context.Context) (DevicePruneResult, error) {
	now := date.Now(ctx)
	var result DevicePruneResult

	approved, err := model.Query[DeviceAuthorization]().
		WhereEq("status", DeviceAuthorizationApproved).
		Where("expires_at", "<", now).
		Get(ctx)
	if err != nil {
		return result, err
	}
	for i := range approved {
		if err := s.discard(ctx, &approved[i]); err != nil {
			return result, err
		}
		result.Revoked++
	}

	if _, err := model.Query[DeviceAuthorization]().
		WhereEq("status", DeviceAuthorizationPending).
		Where("expires_at", "<", now).
		Update(ctx, db.Values{"status": DeviceAuthorizationExpired}); err != nil {
		return result, err
	}

	deleted, err := model.Query[DeviceAuthorization]().
		Where("expires_at", "<", now.AddDate(0, 0, -1)).
		Delete(ctx)
	if err != nil {
		return result, err
	}
	result.Deleted = int(deleted)

	return result, nil
}

// NormalizeUserCode is the Go port of
// DeviceAuthorizationService::normalizeUserCode: it strips every non-letter
// and upper-cases, so a user code typed in any case, with or without the dash,
// normalises to the same eight letters.
func NormalizeUserCode(code string) string {
	var builder strings.Builder
	builder.Grow(len(code))

	for _, r := range code {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			builder.WriteRune(r)
		}
	}

	return strings.ToUpper(builder.String())
}

// discard is the Go port of DeviceAuthorizationService::discard: an approved
// token nobody collected — revoke it and clear the stored secret.
func (s *DeviceAuthorizationService) discard(ctx context.Context, row *DeviceAuthorization) error {
	if row.TokenID != nil {
		if err := passport.Revoke(ctx, *row.TokenID); err != nil {
			return err
		}
	}

	row.Status = DeviceAuthorizationExpired
	row.AccessTokenEncrypted = nil

	return model.Save(ctx, row)
}

// hash is the Go port of DeviceAuthorizationService::hash: an HMAC-SHA256 of
// the value keyed with the application key, a 64-character lowercase hex
// digest. The PHP version keys with config('app.key'); the Go port reads
// config.From(ctx).App.Key (see port/packages/auth/deviations.md).
func (s *DeviceAuthorizationService) hash(ctx context.Context, value string) string {
	mac := hmac.New(sha256.New, []byte(config.From(ctx).App.Key))
	mac.Write([]byte(value))

	return hex.EncodeToString(mac.Sum(nil))
}

// newDeviceCode is the Go port of the PHP bin2hex(random_bytes(32)): a
// 64-character lowercase hex device code.
func newDeviceCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	return hex.EncodeToString(buf), nil
}

// newUserCode is the Go port of DeviceAuthorizationService::newUserCode:
// eight characters drawn uniformly from the device alphabet.
func newUserCode() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	code := make([]byte, 8)
	for i := range code {
		code[i] = deviceAlphabet[int(buf[i])%len(deviceAlphabet)]
	}

	return string(code), nil
}

// intersectScopes is the Go port of DeviceAuthorizationService::intersect:
// the approved scopes the requested list covers — a scope survives when the
// requested list covers it (courses:write requested covers an approved
// courses:read; * covers anything).
func intersectScopes(requested, approved []string) []string {
	out := make([]string, 0, len(approved))
	for _, scope := range approved {
		if Covers(requested, []string{scope}) {
			out = append(out, scope)
		}
	}

	if len(out) == 0 {
		return []string{}
	}

	normalized, err := Normalize(out)
	if err != nil {
		return []string{}
	}

	return normalized
}