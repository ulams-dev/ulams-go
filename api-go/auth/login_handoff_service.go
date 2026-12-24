package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// This file ports Ulams\Auth\Services\LoginHandoffService
// (api/packages/auth/src/Services/LoginHandoffService.php): the state and
// one-time codes of browser logins that go through another party (ADR
// 0121). A login starts with StartState: the string handed to the other
// party is signed (HMAC with a key derived from the application's APP_KEY)
// and carries a random nonce, the provider, the tenant API host and an
// expiry; everything else (allow-listed return URL, the front end's S256
// challenge, protocol data) stays server-side in a row keyed by the hash of
// the nonce. When the other party calls back, ConsumeState checks the
// signature, expiry, provider and host and burns the row, so a state works
// once. The callback then mints a one-time code with IssueCode; the front
// end's server redeems it with RedeemCode and the secret verifier only it
// holds (PKCE style), so a code that leaks through a URL, a log or the
// Referer is useless to anybody else. Codes live 60 seconds and are single
// use. The PHP service reads its tables through the global model facade;
// every Go function takes context.Context first, so the tenant's database
// flows through (see port/packages/auth/deviations.md).

// The state and code lifetimes, the Go ports of the PHP class constants
// STATE_TTL_SECONDS and CODE_TTL_SECONDS.
const (
	StateTTLSeconds = 600
	CodeTTLSeconds  = 60
)

// Challenge and verifier format: base64url of 32 random bytes (43
// characters) or longer, RFC 7636 style. The Go ports of the PHP
// CHALLENGE_PATTERN and VERIFIER_PATTERN regular expressions.
const (
	ChallengePattern = `^[A-Za-z0-9_-]{43}$`
	VerifierPattern  = `^[A-Za-z0-9._~-]{43,128}$`
)

var (
	challengePatternRE = regexp.MustCompile(ChallengePattern)
	verifierPatternRE  = regexp.MustCompile(VerifierPattern)
)

// LoginHandoffService is the Go port of Ulams\Auth\Services\LoginHandoffService.
type LoginHandoffService struct{}

// NewLoginHandoffService builds the service.
func NewLoginHandoffService() *LoginHandoffService {
	return &LoginHandoffService{}
}

// StartState is the Go port of LoginHandoffService::startState: it stores
// the state row (TTL StateTTLSeconds) and answers the signed state string
// `nonce.exp.signature` to give to the other party. The data is the
// protocol data (OIDC nonce, SAML request id, ...), stored encrypted; a nil
// map stores the empty map the PHP `array $data = []` default stores.
func (s *LoginHandoffService) StartState(
	ctx context.Context,
	protocol string,
	provider string,
	host string,
	returnTo string,
	challenge string,
	data map[string]any,
) (string, error) {
	nonce := randomBase64URL(32)
	expires := date.Now(ctx).Add(time.Duration(StateTTLSeconds) * time.Second)

	if data == nil {
		data = map[string]any{}
	}

	state := LoginHandoffState{
		StateHash: sha256Hex(nonce),
		Protocol:  protocol,
		Provider:  provider,
		Host:      strings.ToLower(host),
		ReturnTo:  returnTo,
		Challenge: challenge,
		Data:      &crypt.Encrypted[map[string]any]{Value: data},
		ExpiresAt: expires,
	}
	if err := model.Create(ctx, &state); err != nil {
		return "", err
	}

	exp := strconv.FormatInt(expires.Unix(), 10)

	return nonce + "." + exp + "." + s.sign(ctx, protocol, provider, host, nonce, exp), nil
}

// ConsumeState is the Go port of LoginHandoffService::consumeState: it
// validates and burns a state, answering the state row. A nil or malformed
// state, a bad signature, an expiry, an unknown row, a wrong provider, a
// wrong host and a replayed state answer *LoginHandoffError with the PHP
// reasons (malformed, bad_signature, expired, unknown, wrong_provider,
// wrong_host, replayed).
func (s *LoginHandoffService) ConsumeState(
	ctx context.Context,
	state *string,
	protocol string,
	provider string,
	host string,
) (*LoginHandoffState, error) {
	var parts []string
	if state != nil {
		parts = strings.Split(*state, ".")
	}
	if len(parts) != 3 || len(*state) > 256 ||
		!challengePatternRE.MatchString(parts[0]) ||
		!isAllDigits(parts[1]) ||
		!challengePatternRE.MatchString(parts[2]) {
		return nil, NewLoginHandoffError(LoginHandoffMalformed)
	}

	nonce, exp, signature := parts[0], parts[1], parts[2]

	// Signed over protocol, provider and host: a state started for another
	// provider or tenant fails here, before any lookup.
	expected := s.sign(ctx, protocol, provider, host, nonce, exp)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) != 1 {
		return nil, NewLoginHandoffError(LoginHandoffBadSignature)
	}

	expUnix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil {
		return nil, NewLoginHandoffError(LoginHandoffMalformed)
	}
	if expUnix < date.Now(ctx).Unix() {
		return nil, NewLoginHandoffError(LoginHandoffExpired)
	}

	row, err := model.Query[LoginHandoffState]().
		WhereEq("state_hash", sha256Hex(nonce)).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, NewLoginHandoffError(LoginHandoffUnknown)
		}

		return nil, err
	}
	if row.ExpiresAt.Before(date.Now(ctx)) {
		return nil, NewLoginHandoffError(LoginHandoffExpired)
	}
	if row.Protocol != protocol || row.Provider != provider {
		return nil, NewLoginHandoffError(LoginHandoffWrongProvider)
	}
	if row.Host != strings.ToLower(host) {
		return nil, NewLoginHandoffError(LoginHandoffWrongHost)
	}

	// single use: only the request that flips the flag wins
	won, err := model.Query[LoginHandoffState]().
		WhereEq("id", row.ID).
		WhereNull("consumed_at").
		Update(ctx, db.Values{"consumed_at": date.Now(ctx)})
	if err != nil {
		return nil, err
	}
	if won != 1 {
		return nil, NewLoginHandoffError(LoginHandoffReplayed)
	}

	return &row, nil
}

// IssueCode is the Go port of LoginHandoffService::issueCode: it mints the
// one-time code (TTL CodeTTLSeconds, the payload encrypted through the
// model's crypt.Encrypted field) for the redirect back to the front end and
// answers the plaintext code.
func (s *LoginHandoffService) IssueCode(
	ctx context.Context,
	state *LoginHandoffState,
	kind string,
	userID *int64,
	payload *string,
	rememberMe bool,
) (string, error) {
	code := randomBase64URL(32)

	row := LoginHandoffCode{
		CodeHash:   sha256Hex(code),
		Kind:       kind,
		Host:       state.Host,
		UserID:     userID,
		Challenge:  state.Challenge,
		RememberMe: rememberMe,
		ExpiresAt:  date.Now(ctx).Add(time.Duration(CodeTTLSeconds) * time.Second),
	}
	if payload != nil {
		row.Payload = &crypt.Encrypted[string]{Value: *payload}
	}
	if err := model.Create(ctx, &row); err != nil {
		return "", err
	}

	return code, nil
}

// RedeemCode is the Go port of LoginHandoffService::redeemCode: the
// PKCE-style single-use redemption. The row is burned before the verifier is
// looked at, so guessing verifiers against a stolen code is not possible. A
// malformed code or verifier, an unknown code, a replayed or expired code, a
// wrong host and a wrong verifier answer *LoginHandoffError with the PHP
// reasons.
func (s *LoginHandoffService) RedeemCode(
	ctx context.Context,
	code *string,
	verifier *string,
	host string,
) (*LoginHandoffCode, error) {
	if code == nil || !challengePatternRE.MatchString(*code) ||
		verifier == nil || !verifierPatternRE.MatchString(*verifier) {
		return nil, NewLoginHandoffError(LoginHandoffMalformed)
	}

	row, err := model.Query[LoginHandoffCode]().
		WhereEq("code_hash", sha256Hex(*code)).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, NewLoginHandoffError(LoginHandoffUnknown)
		}

		return nil, err
	}

	won, err := model.Query[LoginHandoffCode]().
		WhereEq("id", row.ID).
		WhereNull("consumed_at").
		Where("expires_at", ">", date.Now(ctx)).
		Update(ctx, db.Values{"consumed_at": date.Now(ctx)})
	if err != nil {
		return nil, err
	}
	if won != 1 {
		if row.ConsumedAt != nil {
			return nil, NewLoginHandoffError(LoginHandoffReplayed)
		}

		return nil, NewLoginHandoffError(LoginHandoffExpired)
	}

	if row.Host != strings.ToLower(host) {
		return nil, NewLoginHandoffError(LoginHandoffWrongHost)
	}
	if subtle.ConstantTimeCompare([]byte(row.Challenge), []byte(ChallengeFor(*verifier))) != 1 {
		return nil, NewLoginHandoffError(LoginHandoffBadVerifier)
	}

	return &row, nil
}

// ChallengeFor is the Go port of LoginHandoffService::challengeFor: S256,
// base64url(sha256(verifier)).
func ChallengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Prune is the Go port of LoginHandoffService::prune: it deletes states and
// codes that expired more than a day ago and answers how many rows it
// deleted.
func (s *LoginHandoffService) Prune(ctx context.Context) (int64, error) {
	before := date.Now(ctx).Add(-24 * time.Hour)

	states, err := model.Query[LoginHandoffState]().
		Where("expires_at", "<", before).
		Delete(ctx)
	if err != nil {
		return 0, err
	}

	codes, err := model.Query[LoginHandoffCode]().
		Where("expires_at", "<", before).
		Delete(ctx)
	if err != nil {
		return 0, err
	}

	return states + codes, nil
}

// sign is the Go port of LoginHandoffService::sign: the base64url HMAC-SHA256
// of "v1|protocol|provider|host|nonce|exp" with the derived key.
func (s *LoginHandoffService) sign(ctx context.Context, protocol, provider, host, nonce, exp string) string {
	message := strings.Join([]string{"v1", protocol, provider, strings.ToLower(host), nonce, exp}, "|")

	mac := hmac.New(sha256.New, s.key(ctx))
	mac.Write([]byte(message))

	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// key is the Go port of LoginHandoffService::key: the HMAC-SHA256 of
// "ulams.login-handoff.v1" with the application key. The PHP version reads
// config('app.key') and base64-decodes it when it carries the "base64:"
// prefix; the Go port reads config.From(ctx).App.Key the same way (the
// device authorization service derives its key the same way, see
// port/packages/auth/deviations.md).
func (s *LoginHandoffService) key(ctx context.Context) []byte {
	appKey := config.From(ctx).App.Key
	if strings.HasPrefix(appKey, "base64:") {
		if decoded, err := base64.StdEncoding.DecodeString(appKey[7:]); err == nil && len(decoded) > 0 {
			appKeyBytes := decoded
			mac := hmac.New(sha256.New, appKeyBytes)
			mac.Write([]byte("ulams.login-handoff.v1"))

			return mac.Sum(nil)
		}
	}

	mac := hmac.New(sha256.New, []byte(appKey))
	mac.Write([]byte("ulams.login-handoff.v1"))

	return mac.Sum(nil)
}

// randomBase64URL answers base64url (RFC 4648 §5, no padding) of n random
// bytes, the Go counterpart of the PHP base64Url(random_bytes(n)) helper.
func randomBase64URL(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}

	return base64.RawURLEncoding.EncodeToString(buf)
}

// sha256Hex answers the lowercase hex SHA-256 of value, the Go counterpart
// of PHP's hash('sha256', $value).
func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

// isAllDigits reports whether s is non-empty and every byte is a digit, the
// Go counterpart of PHP's ctype_digit.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}

	return true
}