package identity

// The identity package's events (task 101421). The PHP package raises
// SamlMetadataNeedsAttention synchronously (event(new …)); the Go port
// dispatches it in-process with event.Dispatch and no listener is registered
// (port/packages/identity/deviations.md, deviations 3 and 18).

// SamlMetadataNeedsAttention is the Go port of
// Ulams\Identity\Events\SamlMetadataNeedsAttention
// (api/packages/identity/src/Events/SamlMetadataNeedsAttention.php): the
// metadata refresh found a change it will not apply on its own (a different
// entity id, certificates with nothing in common with the trusted ones): an
// administrator has to look. Listeners can notify people; the change is also
// in the identity audit trail and in the provider's last_error.
type SamlMetadataNeedsAttention struct {
	// ProviderID is the provider the change concerns.
	ProviderID string
	// Slug is the provider's slug.
	Slug string
	// Reason is the fixed reason code.
	Reason string
}
