package auth

import "context"

// This file defines the outbound Socialite HTTP the auth package's social
// login needs: laravel/socialite is the PHP package's only outbound HTTP
// client (Socialite::driver($provider)->stateless()), and the Go port puts
// it behind the small SocialiteClient interface below. The real
// Google/Facebook implementation is task 101313 (infrastructure); the
// service and this task's tests work against the interface. See
// port/packages/auth/deviations.md.

// ProviderUser is the Go counterpart of Laravel Socialite's AbstractUser:
// the provider identity the outbound client answers after it exchanged the
// callback's code. The PHP service reads getId(), getEmail(), getName() and
// the provider's raw email_verified / verified_email flags (with
// filter_var FILTER_VALIDATE_BOOLEAN); the Go struct carries the four
// values the service consumes, and the real client (task 101313) applies
// the raw-flag mapping to Verified.
type ProviderUser struct {
	// ID is the provider's user id, the PHP $socialUser->getId().
	ID string

	// Email is the provider-reported email address, nil when the provider
	// reports none.
	Email *string

	// Name is the provider-reported display name, the PHP
	// $socialUser->getName().
	Name string

	// Verified reports whether the provider vouches for the email address:
	// the PHP service reads the provider's raw email_verified, then
	// verified_email, flag with filter_var FILTER_VALIDATE_BOOLEAN.
	Verified bool
}

// SocialiteClient is the outbound Socialite HTTP the social login flow needs
// from a provider: the authorization URL the browser is sent to, and the
// provider user fetched from the callback after the code exchange.
type SocialiteClient interface {
	// AuthorizationURL answers the provider's authorization URL for the
	// signed hand-off state: the URL the socialRedirect handler (task
	// 101309) sends the browser to. The state is ours — signed, single
	// use, kept server-side — not the provider session's, the PHP
	// Socialite::driver($provider)->stateless()->with(['state' => $state]).
	AuthorizationURL(ctx context.Context, provider, state string) (string, error)

	// UserFromCallback exchanges the callback's code and answers the
	// provider user, the PHP Socialite::driver($provider)->stateless()->user().
	// A provider error — a denied consent, an unreachable provider, a
	// missing code — answers the error; the service turns it into the
	// provider_failed redirect.
	UserFromCallback(ctx context.Context, provider string, code *string) (*ProviderUser, error)
}