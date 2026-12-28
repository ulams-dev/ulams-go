package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/auth"
	"app/core"
	"app/passport"
	"app/permissions"
)

// This file ports Ulams\Identity\Services\AccountResolver
// (api/packages/identity/src/Services/AccountResolver.php): it turns a
// verified identity (provider + subject + claims) into a local user. The PHP
// class carries its UserService by injection; the Go port builds the auth
// package's services directly, through the identity | app/auth import
// exception (port/packages/identity/deviations.md deviation 1).

// ResolveResult is the Go counterpart of AccountResolver::resolve's return
// array {user, created, linked_via}.
type ResolveResult struct {
	// User is the local account the identity resolved to.
	User *auth.User
	// Created reports whether the account was created by this sign-in (the
	// JIT path), the PHP $result['created'].
	Created bool
	// LinkedVia is the link the sign-in created ("jit" or "email_trust"),
	// or nil when an existing link carried the identity, the PHP
	// $result['linked_via'].
	LinkedVia *string
}

// ResolveAccount is the Go port of AccountResolver::resolve: the existing
// link for (provider, subject) wins whatever e-mail the provider sends now;
// no link and no local account JIT-creates a student with a verified address
// when the provider allows it and vouches for the address; no link and a
// local account links it by e-mail only when the provider is trusted for the
// address's domain, the provider says the address is verified and the
// account is not privileged; inactive and deleted accounts are refused. The
// attempt counter carries the one retry of a parallel first sign-in that won
// the unique-index race, the PHP $attempt.
func ResolveAccount(ctx context.Context, provider *IdentityProvider, subject string, claims map[string]any, attempt int) (ResolveResult, error) {
	// 1. A link for (provider, subject) exists: that user, whatever e-mail
	// the provider sends now.
	link, err := model.Query[IdentityLink]().
		WhereEq("provider_id", provider.ID).
		WhereEq("subject", subject).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return ResolveResult{}, err
		}
	} else {
		user, err := findUserWithTrashed(ctx, link.UserID)
		if err != nil {
			return ResolveResult{}, err
		}
		if err := assertUsable(user); err != nil {
			return ResolveResult{}, err
		}

		return ResolveResult{User: user}, nil
	}

	// 2. The e-mail claim: a valid address or no account at all.
	email, ok := claimEmail(ctx, claims)
	if !ok {
		return ResolveResult{}, NewSsoRefusedException(SsoEmailRequired, "no_email_claim")
	}
	verified := claimVerified(claims)

	// 3. A local account with that address: link it by e-mail only when the
	// provider vouches for it.
	existing, err := WithTrashedUsers(ctx).
		WhereRaw("LOWER(email) = ?", email).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return ResolveResult{}, err
		}

		// No local account: fall through to the JIT creation below.
	} else {
		user := &existing
		if err := assertUsable(user); err != nil {
			return ResolveResult{}, err
		}

		mayLink, err := mayLinkByEmail(ctx, provider, user, email, verified)
		if err != nil {
			return ResolveResult{}, err
		}
		if !mayLink {
			detail := "not_trusted_for_domain"
			if !verified {
				detail = "email_not_verified_by_provider"
			}

			return ResolveResult{}, NewSsoRefusedException(SsoLinkRequired, detail)
		}

		if err := claimAccount(ctx, user); err != nil {
			return ResolveResult{}, err
		}
		if err := linkAccount(ctx, provider, user, subject, email, LinkedViaEmailTrust); err != nil {
			return ResolveResult{}, err
		}

		via := LinkedViaEmailTrust

		return ResolveResult{User: user, LinkedVia: &via}, nil
	}

	// 4. No link and no local account: JIT-create a student, when the
	// provider allows it and vouches for the address.
	if !provider.JitEnabled {
		return ResolveResult{}, NewSsoRefusedException(SsoSignupDisabled, "jit_disabled")
	}
	if !verified && !provider.TrustEmail {
		// an address the provider did not vouch for would let anybody claim
		// it before its owner registers
		return ResolveResult{}, NewSsoRefusedException(SsoEmailUnverified, "email_not_verified_by_provider")
	}

	var created *auth.User
	err = db.Transaction(ctx, func(ctx context.Context) error {
		first, last := claimNames(claims, email)

		// no password: the person signs in through the provider, or sets one
		// with "forgot password"
		user, err := auth.NewUserService().Create(ctx, auth.UserSaveDto{
			FirstName: first,
			LastName:  last,
			IsActive:  true,
			Roles:     []string{providerRole(provider)},
			Email:     &email,
			Verified:  true,
		})
		if err != nil {
			return err
		}
		if err := linkAccount(ctx, provider, &user, subject, email, LinkedViaJIT); err != nil {
			return err
		}

		created = &user

		return nil
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			// a parallel first sign-in of the same person or address won the
			// race: try again from the top, once
			if attempt > 0 {
				return ResolveResult{}, NewSsoRefusedException(SsoAccountUnavailable, "race_unresolved")
			}

			return ResolveAccount(ctx, provider, subject, claims, 1)
		}

		return ResolveResult{}, err
	}

	via := LinkedViaJIT

	return ResolveResult{User: created, Created: true, LinkedVia: &via}, nil
}

// assertUsable is the Go port of AccountResolver::assertUsable: a missing,
// soft-deleted or inactive account is refused.
func assertUsable(user *auth.User) error {
	if user == nil {
		return NewSsoRefusedException(SsoAccountUnavailable, "user_missing")
	}
	if user.DeletedAt != nil {
		return NewSsoRefusedException(SsoAccountUnavailable, "user_deleted")
	}
	if !user.IsActive {
		return NewSsoRefusedException(SsoAccountUnavailable, "user_inactive")
	}

	return nil
}

// mayLinkByEmail is the Go port of AccountResolver::mayLinkByEmail: an
// existing local account is linked by e-mail only when the provider is
// trusted for the address's domain, the provider says the address is
// verified and the account is not privileged (admin or tutor) nor a
// superadmin. An account the provider's own SCIM client provisioned (or an
// administrator let it adopt) is linked without `trust_email`: the provider
// has already asserted that address for this account.
func mayLinkByEmail(ctx context.Context, provider *IdentityProvider, existing *auth.User, email string, providerVerified bool) (bool, error) {
	provisioned, err := provisionedByScim(ctx, provider, existing)
	if err != nil {
		return false, err
	}
	if !provisioned && (!provider.TrustEmail || !providerVerified || !provider.OwnsDomainOf(email)) {
		return false, nil
	}

	for _, super := range auth.SuperadminEmails() {
		if strings.ToLower(super) == email {
			return false, nil
		}
	}

	isAdmin, err := permissions.HasRole(ctx, &existing.User, string(core.UserRoleAdmin))
	if err != nil {
		return false, err
	}
	if isAdmin {
		return false, nil
	}

	isTutor, err := permissions.HasRole(ctx, &existing.User, string(core.UserRoleTutor))
	if err != nil {
		return false, err
	}

	return !isTutor, nil
}

// provisionedByScim is the Go port of AccountResolver::
// provisionedByScim: whether the provider's own SCIM client created this
// account (or an administrator let it adopt it) — a non-deleted
// identity_external_ids row of the user at the provider.
func provisionedByScim(ctx context.Context, provider *IdentityProvider, user *auth.User) (bool, error) {
	return model.Query[ExternalId]().
		WhereEq("provider_id", provider.ID).
		WhereEq("resource_type", ExternalIdUser).
		WhereEq("local_id", user.ID).
		WhereNull("deleted_at").
		Exists(ctx)
}

// claimAccount is the Go port of AccountResolver::claim: the provider proved
// the address belongs to the person signing in. If the local account never
// confirmed it, somebody else may have registered it with a password of
// their own (pre-hijacking): drop that password and every token before the
// real owner takes over, and dispatch AccountConfirmed.
func claimAccount(ctx context.Context, user *auth.User) error {
	if user.EmailVerified() {
		return nil
	}

	// The PHP drops the password with forceFill(['password' => null]) — the
	// PHP schema declares users.password nullable. The Go scaffold's
	// users.password is NOT NULL, so the port stores an unusable random
	// hash instead: the same effect, the old password no longer works and the
	// real owner sets a new one with "forgot password" — the pattern the auth
	// package's social service carries (port/packages/auth/deviations.md).
	disarmed, err := hash.Make(ctx, randomAlphanumeric(64))
	if err != nil {
		return err
	}

	updated, err := auth.NewUserRepository().Update(ctx, map[string]any{
		"password":          disarmed,
		"email_verified_at": date.Now(ctx),
	}, user.ID)
	if err != nil {
		return err
	}
	*user = updated

	if err := passport.RevokeAll(ctx, user.ID); err != nil {
		return err
	}

	event.Dispatch(ctx, auth.AccountConfirmed{User: user.User})

	return nil
}

// linkAccount is the Go port of AccountResolver::link: the identity_links
// row between the provider's subject and the local user.
func linkAccount(ctx context.Context, provider *IdentityProvider, user *auth.User, subject, email, via string) error {
	link := IdentityLink{
		ProviderID:  provider.ID,
		UserID:      user.ID,
		Subject:     subject,
		EmailAtLink: &email,
		LinkedVia:   via,
	}

	return model.Create(ctx, &link)
}

// providerRole is the Go port of AccountResolver::role: never admin from a
// provider setting; the admin API only accepts student and tutor.
func providerRole(provider *IdentityProvider) string {
	if provider.DefaultRole == string(core.UserRoleTutor) {
		return string(core.UserRoleTutor)
	}

	return string(core.UserRoleStudent)
}

// claimEmail is the Go port of AccountResolver::email: the lower-cased,
// trimmed e-mail claim when it is a valid address of at most 255 characters.
func claimEmail(ctx context.Context, claims map[string]any) (string, bool) {
	raw, ok := claims["email"].(string)
	if !ok {
		return "", false
	}

	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > 255 {
		return "", false
	}
	if rule.Email.Validate(ctx, validation.Field{Path: "email", Value: email, Present: true}) != nil {
		return "", false
	}

	return email, true
}

// claimVerified is the Go port of AccountResolver's `$verified` check: the
// email_verified claim is true only when it is the boolean true or the string
// "true".
func claimVerified(claims map[string]any) bool {
	switch value := claims["email_verified"].(type) {
	case bool:
		return value
	case string:
		return value == "true"
	default:
		return false
	}
}

// claimNames is the Go port of AccountResolver::names: the first and last
// name from the claims, control characters stripped and each name cut to 120
// characters; a single "name" claim splits at the first space when both
// given and family name are empty; the address's local part is the last
// fallback for the first name.
func claimNames(claims map[string]any, email string) (string, string) {
	clean := func(value any) string {
		text, ok := value.(string)
		if !ok {
			return ""
		}

		var builder strings.Builder
		for _, r := range text {
			if r >= 0x20 && r != 0x7f {
				builder.WriteRune(r)
			}
		}
		runes := []rune(builder.String())
		if len(runes) > 120 {
			runes = runes[:120]
		}

		return strings.TrimSpace(string(runes))
	}

	first := clean(claims["given_name"])
	last := clean(claims["family_name"])
	if first == "" && last == "" {
		name := clean(claims["name"])
		before, after, found := strings.Cut(name, " ")
		first = before
		if found {
			last = strings.TrimSpace(after)
		}
	}
	if first == "" {
		first, _, _ = strings.Cut(email, "@")
	}

	return first, last
}

// findUserWithTrashed is the Go port of `Users::withTrashed()->find($id)`:
// the user with the id including the soft-deleted rows, or nil when no row
// matches.
func findUserWithTrashed(ctx context.Context, id int64) (*auth.User, error) {
	user, err := WithTrashedUsers(ctx).Find(ctx, id)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, err
	}

	return &user, nil
}

// randomAlphanumeric answers n random alphanumeric characters, the helper the
// auth package's social service carries for the disarmed password.
func randomAlphanumeric(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}

	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}

	return string(buf)
}