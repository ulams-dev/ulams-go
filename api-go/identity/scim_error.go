package identity

import (
	"net/http"
	"strconv"

	"go.laravel.com/web"
)

// This file ports Ulams\Identity\Services\Scim\ScimError
// (api/packages/identity/src/Services/Scim/ScimError.php): an error in the
// SCIM error format (RFC 7644 3.12) — an HTTP status, an optional scimType
// and a human-readable detail. The PHP class extends RuntimeException and
// carries the status, the scimType and extra response headers; the Go port
// is a plain error type that the framework renders through its Responder
// interface, so web.Fail(scimErr) answers the SCIM JSON body with the
// application/scim+json content type instead of the compat envelope. The
// details never carry client-supplied filter text or tokens beyond what the
// client already sent.

// ScimErrorSchema is the SCIM error schema URN every SCIM error document
// lists (the PHP ScimError::SCHEMA constant).
const ScimErrorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"

// ScimContentType is the media type SCIM answers with (RFC 7644 3.12): the
// error type renders itself as application/scim+json, not as the compat
// envelope the rest of the API uses. See port/packages/identity/deviations.md.
const ScimContentType = "application/scim+json"

// ScimError is the Go port of Ulams\Identity\Services\Scim\ScimError: an
// error in the SCIM error format. It carries the HTTP status, the optional
// scimType (empty when the PHP carries null) and the extra response headers.
// It implements error, so the mappers and the directory raise it like the
// PHP code throws it, and web.Responder, so the framework renders it as a
// SCIM document.
type ScimError struct {
	// Status is the HTTP status code the error answers with.
	Status int
	// ScimType is the RFC 7644 error type (such as "invalidValue"); empty
	// when the PHP carries null.
	ScimType string
	// Detail is the human-readable message.
	Detail string
	// Headers are extra response headers the PHP constructor carries.
	Headers map[string]string
}

// Error implements the error interface with the detail.
func (e *ScimError) Error() string { return e.Detail }

// StatusCode reports the HTTP status the error answers with, so the
// framework's web.StatusOf reads it.
func (e *ScimError) StatusCode() int { return e.Status }

// Header returns the headers the error adds to its response: the SCIM media
// type plus the extra headers the PHP constructor carries. The framework
// merges them onto whichever response renders the error.
func (e *ScimError) Header() http.Header {
	header := http.Header{}
	header.Set("Content-Type", ScimContentType)
	for key, value := range e.Headers {
		header.Set(key, value)
	}

	return header
}

// ToArray is the Go port of the PHP toArray: the SCIM error document. The
// scimType key is left out when the error carries none (the PHP array_filter
// drops the null), the status is the string the RFC requires, and the detail
// is always present.
func (e *ScimError) ToArray() map[string]any {
	document := map[string]any{
		"schemas": []string{ScimErrorSchema},
		"status":  strconv.Itoa(e.Status),
		"detail":  e.Detail,
	}
	if e.ScimType != "" {
		document["scimType"] = e.ScimType
	}

	return document
}

// Respond renders the error as a SCIM document: the ToArray body with the
// error's status, the application/scim+json content type and the error's
// extra headers. The framework's error renderer calls it through the
// web.Responder interface, so web.Fail(err) answers the SCIM format for
// every SCIM error.
func (e *ScimError) Respond(r *web.Request) *web.Response {
	res := web.JSON(e.ToArray()).WithStatus(e.Status)
	res.WithHeader("Content-Type", ScimContentType)
	for key, value := range e.Headers {
		res.WithHeader(key, value)
	}

	return res
}

// The static constructors, the Go port of the PHP ScimError's named
// constructors. Each carries the status and scimType the PHP method sets.

// ScimInvalidFilter builds a 400 invalidFilter error.
func ScimInvalidFilter(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "invalidFilter", Detail: detail}
}

// ScimInvalidSyntax builds a 400 invalidSyntax error.
func ScimInvalidSyntax(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "invalidSyntax", Detail: detail}
}

// ScimInvalidPath builds a 400 invalidPath error.
func ScimInvalidPath(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "invalidPath", Detail: detail}
}

// ScimInvalidValue builds a 400 invalidValue error.
func ScimInvalidValue(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "invalidValue", Detail: detail}
}

// ScimNoTarget builds a 400 noTarget error.
func ScimNoTarget(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "noTarget", Detail: detail}
}

// ScimMutability builds a 400 mutability error.
func ScimMutability(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "mutability", Detail: detail}
}

// ScimUniqueness builds a 409 uniqueness error.
func ScimUniqueness(detail string) *ScimError {
	return &ScimError{Status: http.StatusConflict, ScimType: "uniqueness", Detail: detail}
}

// ScimTooMany builds a 400 tooMany error.
func ScimTooMany(detail string) *ScimError {
	return &ScimError{Status: http.StatusBadRequest, ScimType: "tooMany", Detail: detail}
}

// ScimNotFound builds the 404 the PHP notFound builds: no scimType, and the
// detail names the resource type and the id.
func ScimNotFound(resourceType, id string) *ScimError {
	return &ScimError{Status: http.StatusNotFound, Detail: resourceType + " " + id + " not found."}
}

// ScimForbidden builds a 403 forbidden error: no scimType.
func ScimForbidden(detail string) *ScimError {
	return &ScimError{Status: http.StatusForbidden, Detail: detail}
}

// ScimPreconditionFailed builds the 412 the PHP preconditionFailed builds:
// the If-Match version no longer matches.
func ScimPreconditionFailed() *ScimError {
	return &ScimError{
		Status: http.StatusPreconditionFailed,
		Detail: "The resource changed since the version in If-Match; fetch it again.",
	}
}