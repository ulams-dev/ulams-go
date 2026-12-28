package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"
)

// This file ports Ulams\Identity\Http\Controllers\Scim\ScimController
// (api/packages/identity/src/Http/Controllers/Scim/ScimController.php): what
// the SCIM controllers share — the provider of the token, the SCIM error and
// list formats, the JSON body limits, the ETag preconditions, the pagination
// and the `attributes` / `excludedAttributes` projection, and the base URL
// derivation. The PHP class is an abstract controller the SCIM controllers
// extend; the Go port carries package-level functions named after its
// protected methods, which the SCIM controllers of the later tasks call.
//
// The PHP run() wrapper catches ScimError, ValidationException and
// ModelNotFoundException and renders each in the SCIM error format. The Go
// port needs no wrapper: ScimError implements web.Responder, so web.Fail
// renders every SCIM error as the SCIM document, the directory queries raise
// ScimError themselves (ScimNotFound, not ModelNotFoundException) and the
// SCIM mappers raise ScimError for every invalid value — the ValidationException
// catch has no trigger left (port/packages/identity/deviations.md).

// ScimProvider is the Go port of ScimController::provider: the identity
// provider the ScimAuthenticate middleware resolved for the request. It
// panics when the request carries none — a SCIM controller route that does
// not run behind the middleware is a wiring bug.
func ScimProvider(r *web.Request) *IdentityProvider {
	provider := ScimProviderFrom(r.Context())
	if provider == nil {
		panic("identity: the SCIM request carries no provider; the route must run behind ScimAuthenticate")
	}

	return provider
}

// ScimBase is the Go port of ScimController::base: the SCIM service's base
// URI, the request's scheme and host plus the /api/scim/v2 prefix the PHP
// routes.php registers the group under.
func ScimBase(r *web.Request) string {
	return schemeAndHost(r) + "/api/scim/v2"
}

// ScimBody is the Go port of ScimController::body: the JSON object of the
// request body. The body is capped at ulams_identity.scim.max_body_bytes —
// a larger body answers the 413 — and anything but a JSON object (a list, a
// scalar, malformed JSON) answers invalidSyntax. An empty list answers the
// empty object, the way the PHP array_is_list check lets [] through.
//
// The body decodes with json.Number so a later scimInteger reads the exact
// number text; the PHP json_decode carries a 32-level nesting cap the Go
// decoder does not (port/packages/identity/deviations.md).
func ScimBody(r *web.Request) (map[string]any, error) {
	max := ConfigFrom(r).SCIM.MaxBodyBytes

	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > max {
		return nil, &ScimError{
			Status: http.StatusRequestEntityTooLarge,
			Detail: "The request body is larger than " + strconv.Itoa(max) + " bytes.",
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, ScimInvalidSyntax("The body must be a JSON object.")
	}

	switch object := value.(type) {
	case map[string]any:
		return object, nil
	case []any:
		if len(object) == 0 {
			return map[string]any{}, nil
		}
	}

	return nil, ScimInvalidSyntax("The body must be a JSON object.")
}

// ScimResource is the Go port of ScimController::resource: a SCIM resource
// document. The content type is the SCIM media type; the ETag header carries
// the resource's meta.version when it has one, and a created resource (201)
// carries its meta.location as the Location header. The extra headers ride on
// top, the way the PHP $headers array does.
func ScimResource(data map[string]any, status int, headers map[string]string) *web.Response {
	res := web.JSON(data).WithStatus(status)
	res.WithHeader("Content-Type", ScimContentType)
	for key, value := range headers {
		res.WithHeader(key, value)
	}

	if meta, ok := data["meta"].(map[string]any); ok {
		if version, ok := meta["version"]; ok {
			res.WithHeader("ETag", scimString(version))
		}
		if status == http.StatusCreated {
			if location, ok := meta["location"]; ok {
				res.WithHeader("Location", scimString(location))
			}
		}
	}

	return res
}

// ScimListing is the Go port of ScimController::listing: the RFC 7644 3.4.2
// filtered, paged list as a ListResponse. `startIndex` is 1-based and below 1
// means 1, `count` defaults to the configured page and is capped at the
// maximum, `count=0` returns only `totalResults`. Ordered by orderColumn: the
// server does not support `sortBy`. present renders one row of the query as a
// SCIM resource; the `attributes` / `excludedAttributes` projection runs over
// every rendered resource.
//
// The PHP method takes the Eloquent builder and mutates it; the framework's
// builder is immutable, so the filter, the order and the page each return a
// new builder, and the total counts the filtered query before the page is
// applied — the PHP getCountForPagination on the clone.
func ScimListing[T any](
	ctx context.Context,
	q *model.Builder[T],
	attributes map[string]ScimFilterAttr,
	params map[string]any,
	orderColumn string,
	present func(context.Context, T) (map[string]any, error),
) (*web.Response, error) {
	cfg := ConfigFrom(ctx)

	if raw, ok := params["filter"]; ok && raw != nil {
		filter, ok := raw.(string)
		if !ok {
			return nil, ScimInvalidFilter("The filter must be a string.")
		}

		node, err := ScimParseFilter(filter)
		if err != nil {
			return nil, err
		}

		q, err = NewScimFilterCompiler[T](attributes).Apply(q, node)
		if err != nil {
			return nil, err
		}
	}

	start := 1
	if raw, ok := params["startIndex"]; ok && raw != nil {
		value, err := scimInteger(raw, "startIndex")
		if err != nil {
			return nil, err
		}
		start = value
	}
	start = max(start, 1)

	count := cfg.SCIM.DefaultCount
	if raw, ok := params["count"]; ok && raw != nil {
		value, err := scimInteger(raw, "count")
		if err != nil {
			return nil, err
		}
		count = value
	}
	count = max(0, min(cfg.SCIM.MaxCount, count))

	total, err := q.Count(ctx)
	if err != nil {
		return nil, err
	}

	var items []T
	if count != 0 {
		items, err = q.OrderBy(orderColumn).Offset(start - 1).Limit(count).Get(ctx)
		if err != nil {
			return nil, err
		}
	}

	resources := make([]map[string]any, 0, len(items))
	for _, item := range items {
		resource, err := present(ctx, item)
		if err != nil {
			return nil, err
		}
		resources = append(resources, ScimProject(resource, params["attributes"], params["excludedAttributes"]))
	}

	body := map[string]any{
		"schemas":      []string{ScimListResponseSchema},
		"totalResults": total,
		"startIndex":   start,
		"itemsPerPage": len(resources),
		"Resources":    resources,
	}

	return web.JSON(body).WithStatus(http.StatusOK).WithHeader("Content-Type", ScimContentType), nil
}

// ScimProject is the Go port of ScimController::project: the
// `attributes` / `excludedAttributes` projection. `attributes` keeps the
// named attributes (plus id and schemas), `excludedAttributes` drops them;
// both take comma-separated names, sub-attributes as `name.givenName` and the
// enterprise extension by its URN prefix.
func ScimProject(resource map[string]any, attributes, excluded any) map[string]any {
	only := scimNames(attributes)
	drop := scimNames(excluded)
	if len(only) == 0 && len(drop) == 0 {
		return resource
	}

	out := map[string]any{}
	for key, value := range resource {
		lower := strings.ToLower(key)
		if lower == "id" || lower == "schemas" {
			out[key] = value

			continue
		}

		if len(only) > 0 {
			if kept, ok := scimPick(lower, value, only); ok {
				out[key] = kept
			}

			continue
		}

		if rest, ok := scimStrip(lower, value, drop); ok {
			out[key] = rest
		}
	}

	return out
}

// ScimAssertMatch is the Go port of ScimController::assertMatch: the If-Match
// precondition. An absent or `*` header passes; otherwise the resource's
// meta.version must match one of the header's entity tags, and a mismatch
// answers the 412.
func ScimAssertMatch(r *web.Request, resource map[string]any) error {
	header := strings.TrimSpace(r.Header.Get("If-Match"))
	if header == "" || header == "*" {
		return nil
	}

	current := scimBareTag(scimResourceVersion(resource))
	for _, tag := range strings.Split(header, ",") {
		if scimBareTag(tag) == current {
			return nil
		}
	}

	return ScimPreconditionFailed()
}

// ScimNotModified is the Go port of ScimController::notModified: whether the
// If-None-Match header lets the client keep its cached copy — an absent header
// is false, `*` and a matching entity tag are true.
func ScimNotModified(r *web.Request, resource map[string]any) bool {
	header := strings.TrimSpace(r.Header.Get("If-None-Match"))
	if header == "" {
		return false
	}

	current := scimBareTag(scimResourceVersion(resource))
	if header == "*" {
		return true
	}

	for _, tag := range strings.Split(header, ",") {
		if scimBareTag(tag) == current {
			return true
		}
	}

	return false
}

// scimResourceVersion answers the resource's meta.version as a string, the
// PHP $resource['meta']['version'] ?? ''.
func scimResourceVersion(resource map[string]any) string {
	meta, ok := resource["meta"].(map[string]any)
	if !ok {
		return ""
	}

	return scimString(meta["version"])
}

// scimWeakPrefix is the PHP preg_replace('/^\s*W\//') the bare-tag helper
// strips: the weak ETag validator prefix.
var scimWeakPrefix = regexp.MustCompile(`^\s*W/`)

// scimBareTag is the Go port of ScimController::bare: the entity tag without
// its weak prefix and its surrounding whitespace and quotes.
func scimBareTag(tag string) string {
	trimmed := strings.TrimSpace(tag)
	trimmed = scimWeakPrefix.ReplaceAllString(trimmed, "")

	return strings.Trim(trimmed, " \t\"")
}

// scimIntPattern is the PHP preg_match('/^-?[0-9]{1,9}$/') the integer helper
// carries: an optionally negative number of up to nine digits.
var scimIntPattern = regexp.MustCompile(`^-?[0-9]{1,9}$`)

// scimInteger is the Go port of ScimController::integer: a query or body
// parameter that is an integer. A JSON number reads through json.Number so
// its exact text is checked; a float or any other value answers invalidValue,
// the way the PHP is_int check does.
func scimInteger(value any, name string) (int, error) {
	var text string

	switch typed := value.(type) {
	case int:
		return typed, nil
	case int64:
		return int(typed), nil
	case json.Number:
		text = typed.String()
	case string:
		text = typed
	default:
		return 0, ScimInvalidValue(name + " must be an integer.")
	}

	if !scimIntPattern.MatchString(text) {
		return 0, ScimInvalidValue(name + " must be an integer.")
	}

	parsed, err := strconv.Atoi(text)
	if err != nil {
		return 0, ScimInvalidValue(name + " must be an integer.")
	}

	return parsed, nil
}

// scimNameSplit is the PHP preg_split('/[\s,]+/') the names helper carries:
// the separator between comma- or whitespace-separated attribute names.
var scimNameSplit = regexp.MustCompile(`[\s,]+`)

// scimNames is the Go port of ScimController::names: the lower-cased,
// trimmed list of attribute names a projection parameter carries. The
// enterprise extension's URN prefix maps to its dotted form, the PHP
// str_starts_with check.
func scimNames(value any) []string {
	text, ok := value.(string)
	if !ok || strings.TrimSpace(text) == "" {
		return nil
	}

	prefix := strings.ToLower(ScimEnterpriseUserSchema) + ":"
	enterprise := strings.ToLower(ScimEnterpriseUserSchema)

	var out []string
	for _, name := range scimNameSplit.Split(strings.ToLower(strings.TrimSpace(text)), -1) {
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, prefix) {
			out = append(out, enterprise+"."+name[len(prefix):])

			continue
		}
		out = append(out, name)
	}

	return out
}

// scimPick is the Go port of ScimController::pick: the value of one resource
// key under an `attributes` projection. The key itself keeps the whole value;
// a `key.sub` name keeps only the named sub-attributes of a complex value.
// The second answer is false when nothing is kept — the PHP null the caller
// drops.
func scimPick(key string, value any, only []string) (any, bool) {
	var subs []string
	for _, name := range only {
		if name == key {
			return value, value != nil
		}
		if strings.HasPrefix(name, key+".") {
			subs = append(subs, name[len(key)+1:])
		}
	}

	if len(subs) == 0 {
		return nil, false
	}

	return scimFilterSubs(value, subs, true)
}

// scimStrip is the Go port of ScimController::strip: the value of one resource
// key under an `excludedAttributes` projection. The key itself drops the whole
// value; a `key.sub` name drops only the named sub-attributes. The second
// answer is false when the key is dropped — the PHP null the caller drops.
func scimStrip(key string, value any, drop []string) (any, bool) {
	var subs []string
	for _, name := range drop {
		if name == key {
			return nil, false
		}
		if strings.HasPrefix(name, key+".") {
			subs = append(subs, name[len(key)+1:])
		}
	}

	if len(subs) == 0 {
		return value, value != nil
	}

	return scimFilterSubs(value, subs, false)
}

// scimFilterSubs applies the sub-attribute filter to a complex value: a list
// filters every map item and keeps the other items as they are, a map filters
// its own keys. keep selects the named sub-attributes (the `attributes`
// projection); drop selects the rest (the `excludedAttributes` projection). A
// value that is not a list or a map keeps nothing, the PHP !is_array check.
func scimFilterSubs(value any, subs []string, keep bool) (any, bool) {
	switch typed := value.(type) {
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			if object, ok := item.(map[string]any); ok {
				out = append(out, scimFilterKeys(object, subs, keep))

				continue
			}
			out = append(out, item)
		}

		return out, true
	case map[string]any:
		return scimFilterKeys(typed, subs, keep), true
	default:
		return nil, false
	}
}

// scimFilterKeys keeps the map's keys the sub-attribute filter selects: the
// PHP array_filter with ARRAY_FILTER_USE_KEY, comparing the lower-cased keys.
func scimFilterKeys(object map[string]any, subs []string, keep bool) map[string]any {
	out := map[string]any{}
	for key, value := range object {
		selected := false
		for _, sub := range subs {
			if strings.ToLower(key) == sub {
				selected = true

				break
			}
		}
		if selected == keep {
			out[key] = value
		}
	}

	return out
}

// scimString answers the PHP (string) cast of a resource value: the string
// itself, the number's text, or the empty string for null.
func scimString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}