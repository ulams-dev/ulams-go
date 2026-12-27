package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"uuid"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// This file ports Ulams\Identity\Services\IdentityAuditLog
// (api/packages/identity/src/Services/IdentityAuditLog.php): the only
// writer of the tenant's identity_audit table. Every row carries the hash
// of the previous row, so editing or removing a row breaks the chain from
// there on; Verify recomputes it. The row lock on the one-row head table
// serialises writers. Rows hold reason codes, ids and hashes, never a
// token, assertion, code, secret or password.

// Actions is the Go port of IdentityAuditLog::ACTIONS: the action codes a
// row may carry. Record refuses an action outside the list.
var Actions = []string{
	"sso.login", "sso.login_failed", "sso.link",
	"provider.created", "provider.updated", "provider.deleted",
	// SAML (ID-2): certificates, metadata refresh, SHA-1 opt-in, SP key rotation, single logout
	"saml.certs_changed", "saml.metadata_refreshed", "saml.metadata_failed", "saml.metadata_attention",
	// SCIM (ID-4): tokens and user provisioning
	"scim.token_created", "scim.token_revoked",
	"scim.user_created", "scim.user_updated", "scim.user_deactivated", "scim.user_reactivated", "scim.user_deleted",
	// SCIM groups (ID-5) and the roles their members get
	"scim.group_created", "scim.group_updated", "scim.group_deleted", "scim.group_members_changed",
	"role.granted_by_mapping", "role.revoked_by_mapping",
	"saml.sha1_changed", "saml.sha1_accepted", "saml.sp_keys_rotated", "saml.logout", "saml.logout_failed",
}

// The actor values IdentityAuditLog::ACTORS carries: who caused the audited
// event.
const (
	ActorUser   = "user"
	ActorScim   = "scim"
	ActorHris   = "hris"
	ActorSystem = "system"
	ActorIdp    = "idp"
)

// Actors is the Go port of IdentityAuditLog::ACTORS.
var Actors = []string{ActorUser, ActorScim, ActorHris, ActorSystem, ActorIdp}

// Genesis is the Go port of IdentityAuditLog::GENESIS: the hash the first
// row of a trail chains from — 64 zeros.
const Genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// AuditContext carries the optional fields of a PHP audit row — the
// IdentityAuditLog::record $context array: actor, actor_id, provider_id,
// subject_type, subject_id, data (never secrets), ip, user_agent and
// request_id. A nil field falls back to the authenticated user and the
// current request, the way the PHP row() does.
type AuditContext struct {
	Actor       *string
	ActorID     *int64
	ProviderID  *uuid.UUID
	SubjectType *string
	SubjectID   *string
	Data        map[string]any
	IP          *string
	UserAgent   *string
	RequestID   *string
}

// AuditRow is the canonical row the audit hash covers: the PHP
// IdentityAuditLog::FIELDS, in the same order. HashOf renders it as
// canonical JSON; Record and Verify both build it.
type AuditRow struct {
	Actor       string         `json:"actor"`
	ActorID     *int64         `json:"actor_id"`
	ProviderID  *uuid.UUID     `json:"provider_id"`
	Action      string         `json:"action"`
	SubjectType *string        `json:"subject_type"`
	SubjectID   *string        `json:"subject_id"`
	Data        map[string]any `json:"data"`
	IP          *string        `json:"ip"`
	UserAgent   *string        `json:"user_agent"`
	RequestID   *string        `json:"request_id"`
	CreatedAt   time.Time      `json:"created_at"`
}

// auditHead is the identity_audit_head row the audit log reads and writes:
// the one-row table whose row lock serialises writers.
type auditHead struct {
	ID       int64  `db:"id"`
	LastID   int64  `db:"last_id"`
	LastHash string `db:"last_hash"`
}

// Record is the Go port of IdentityAuditLog::record: it appends one
// hash-chained row to the tenant's identity_audit table inside a
// transaction, locking the head row so concurrent writers serialise, and
// answers the stored row. The action must be one of Actions; the context
// carries the optional fields of the row.
func Record(ctx context.Context, action string, c AuditContext) (IdentityAudit, error) {
	if !slices.Contains(Actions, action) {
		return IdentityAudit{}, fmt.Errorf("unknown identity audit action %s.", action)
	}

	var stored IdentityAudit
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		// The head row the PHP record seeds with insertOrIgnore; the
		// migration usually seeded it already.
		if _, err := db.Table("identity_audit_head").InsertOrIgnore(ctx, db.Values{
			"id":        1,
			"last_id":   0,
			"last_hash": Genesis,
		}); err != nil {
			return err
		}

		row := auditRow(ctx, action, c)

		// The row lock on the one-row head table serialises writers, the
		// PHP lockForUpdate.
		head, err := db.Table("identity_audit_head").
			WhereEq("id", 1).
			LockForUpdate().
			First[auditHead](ctx)
		if err != nil {
			return err
		}

		prev := head.LastHash
		if prev == "" {
			prev = Genesis
		}

		var data *db.JSON[map[string]any]
		if len(row.Data) > 0 {
			data = &db.JSON[map[string]any]{V: row.Data}
		}

		stored = IdentityAudit{
			Actor:       row.Actor,
			ActorID:     row.ActorID,
			ProviderID:  row.ProviderID,
			Action:      row.Action,
			SubjectType: row.SubjectType,
			SubjectID:   row.SubjectID,
			Data:        data,
			IP:          row.IP,
			UserAgent:   row.UserAgent,
			RequestID:   row.RequestID,
			CreatedAt:   row.CreatedAt,
			PrevHash:    prev,
			Hash:        HashOf(prev, row),
		}

		if err := model.Create(ctx, &stored); err != nil {
			return err
		}

		if _, err := db.Table("identity_audit_head").
			WhereEq("id", 1).
			Update(ctx, db.Values{"last_id": stored.ID, "last_hash": stored.Hash}); err != nil {
			return err
		}

		return nil
	}); err != nil {
		return IdentityAudit{}, err
	}

	// The PHP record answers the re-read row (findOrFail).
	return model.Find[IdentityAudit](ctx, stored.ID)
}

// auditRow is the Go port of IdentityAuditLog::row: the canonical row for
// an action and a context. The actor defaults to the authenticated user
// ("user") or "system"; ip, user_agent and request_id fall back to the
// current request when the context does not carry them, the PHP request()
// fallback — a context that is not a request (a queued job, the console)
// leaves them nil, the PHP runningInConsole branch.
func auditRow(ctx context.Context, action string, c AuditContext) AuditRow {
	// The PHP row() reads Auth::guard('api')->user(); auth.ID answers the
	// authenticated user's id, or "" for a guest and for a context without
	// authentication (a queued job, the console) — the PHP null user.
	userIDText := auth.ID(ctx)

	actor := ActorSystem
	switch {
	case c.Actor != nil:
		actor = *c.Actor
	case userIDText != "":
		actor = ActorUser
	}

	var actorID *int64
	switch {
	case c.ActorID != nil:
		actorID = c.ActorID
	case actor == ActorUser && userIDText != "":
		if id, err := strconv.ParseInt(userIDText, 10, 64); err == nil {
			actorID = &id
		}
	}

	data := c.Data
	if len(data) == 0 {
		data = nil
	}

	row := AuditRow{
		Actor:       actor,
		ActorID:     actorID,
		ProviderID:  c.ProviderID,
		Action:      action,
		SubjectType: c.SubjectType,
		SubjectID:   c.SubjectID,
		Data:        data,
		IP:          c.IP,
		UserAgent:   c.UserAgent,
		RequestID:   c.RequestID,
		CreatedAt:   time.Now().UTC().Truncate(time.Microsecond),
	}

	if request, ok := ctx.(*web.Request); ok {
		if row.IP == nil {
			if ip := request.IP(); ip != "" {
				row.IP = &ip
			}
		}
		if row.UserAgent == nil {
			if userAgent := request.Header.Get("User-Agent"); userAgent != "" {
				row.UserAgent = &userAgent
			}
		}
		if row.RequestID == nil {
			if requestID := limitRunes(web.RequestID(ctx), 64); requestID != "" {
				row.RequestID = &requestID
			}
		}
	}

	// The PHP row() truncates user_agent to 255 characters, whichever
	// source it came from.
	if row.UserAgent != nil {
		userAgent := limitRunes(*row.UserAgent, 255)
		row.UserAgent = &userAgent
	}

	return row
}

// HashOf is the Go port of IdentityAuditLog::hashOf: sha256 of the previous
// row's hash concatenated with the canonical JSON of the row's hashed
// fields — the PHP FIELDS, in the same order, with the data map's keys
// sorted recursively (the PHP sorted()).
func HashOf(prev string, row AuditRow) string {
	var canonical strings.Builder
	writeCanonicalRow(&canonical, row)

	sum := sha256.Sum256([]byte(prev + canonical.String()))

	return hex.EncodeToString(sum[:])
}

// AuditVerifyResult is the Go port of IdentityAuditLog::verify's return
// array: whether the chain verifies, how many rows were checked, the id of
// the first broken row (or of the missing row at the end of the trail) and
// the reason.
type AuditVerifyResult struct {
	OK       bool    `json:"ok"`
	Checked  int     `json:"checked"`
	BrokenID *int64  `json:"broken_id"`
	Reason   *string `json:"reason"`
}

// Verify is the Go port of IdentityAuditLog::verify: it recomputes the
// whole hash chain of the tenant's identity_audit table and compares the
// head row with the end of the trail.
func Verify(ctx context.Context) (AuditVerifyResult, error) {
	prev := Genesis
	checked := 0
	lastID := int64(0)

	rows, err := model.Query[IdentityAudit]().OrderBy("id").Get(ctx)
	if err != nil {
		return AuditVerifyResult{}, err
	}

	for _, row := range rows {
		fields := AuditRow{
			Actor:       row.Actor,
			ActorID:     row.ActorID,
			ProviderID:  row.ProviderID,
			Action:      row.Action,
			SubjectType: row.SubjectType,
			SubjectID:   row.SubjectID,
			IP:          row.IP,
			UserAgent:   row.UserAgent,
			RequestID:   row.RequestID,
			CreatedAt:   row.CreatedAt,
		}
		if row.Data != nil {
			fields.Data = row.Data.V
		}

		if row.PrevHash != prev {
			id := row.ID
			reason := "The link to the previous entry does not match (an entry was removed or reordered)."

			return AuditVerifyResult{Checked: checked, BrokenID: &id, Reason: &reason}, nil
		}

		if HashOf(prev, fields) != row.Hash {
			id := row.ID
			reason := "The entry was changed after it was written."

			return AuditVerifyResult{Checked: checked, BrokenID: &id, Reason: &reason}, nil
		}

		prev = row.Hash
		lastID = row.ID
		checked++
	}

	head, headErr := db.Table("identity_audit_head").WhereEq("id", 1).First[auditHead](ctx)

	var notFound *db.NotFoundError
	if headErr != nil && !errors.As(headErr, &notFound) {
		return AuditVerifyResult{}, headErr
	}

	// The PHP $head !== null guard: a missing head row skips the check.
	if headErr == nil && (head.LastID != lastID || head.LastHash != prev) {
		id := lastID + 1
		reason := "Entries at the end of the trail are missing."

		return AuditVerifyResult{Checked: checked, BrokenID: &id, Reason: &reason}, nil
	}

	return AuditVerifyResult{OK: true, Checked: checked}, nil
}

// writeCanonicalRow writes the row's canonical JSON: the PHP FIELDS in
// their order, each value encoded the way PHP's json_encode with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES writes it.
func writeCanonicalRow(b *strings.Builder, row AuditRow) {
	b.WriteByte('{')

	b.WriteString(`"actor":`)
	writeCanonicalString(b, row.Actor)

	b.WriteString(`,"actor_id":`)
	writeCanonicalInt64(b, row.ActorID)

	b.WriteString(`,"provider_id":`)
	if row.ProviderID == nil {
		b.WriteString("null")
	} else {
		writeCanonicalString(b, row.ProviderID.String())
	}

	b.WriteString(`,"action":`)
	writeCanonicalString(b, row.Action)

	b.WriteString(`,"subject_type":`)
	writeCanonicalStringPtr(b, row.SubjectType)

	b.WriteString(`,"subject_id":`)
	writeCanonicalStringPtr(b, row.SubjectID)

	b.WriteString(`,"data":`)
	writeCanonicalValue(b, row.Data)

	b.WriteString(`,"ip":`)
	writeCanonicalStringPtr(b, row.IP)

	b.WriteString(`,"user_agent":`)
	writeCanonicalStringPtr(b, row.UserAgent)

	b.WriteString(`,"request_id":`)
	writeCanonicalStringPtr(b, row.RequestID)

	b.WriteString(`,"created_at":`)
	writeCanonicalString(b, formatAuditTimestamp(row.CreatedAt))

	b.WriteByte('}')
}

func writeCanonicalStringPtr(b *strings.Builder, s *string) {
	if s == nil {
		b.WriteString("null")

		return
	}

	writeCanonicalString(b, *s)
}

func writeCanonicalInt64(b *strings.Builder, id *int64) {
	if id == nil {
		b.WriteString("null")

		return
	}

	b.WriteString(strconv.FormatInt(*id, 10))
}

// formatAuditTimestamp renders a timestamp the way the PHP row() and
// hashOf do: 'Y-m-d H:i:s.u' in UTC — the framework writes and reads every
// time.Time in UTC, so the value a row stores and the value Verify reads
// back render the same string.
func formatAuditTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000000")
}

// writeCanonicalString writes s as a JSON string the way PHP's
// json_encode(JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) writes it:
// quotes and backslashes escaped, the short control-character escapes,
// \u00xx for the other control characters, and every other character —
// including non-ASCII and slashes — verbatim.
func writeCanonicalString(b *strings.Builder, s string) {
	b.WriteByte('"')

	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}

	b.WriteByte('"')
}

// writeCanonicalValue writes v — a value of the data map — as canonical
// JSON: maps with their keys sorted (the PHP sorted()), lists in order,
// numbers in their shortest form.
func writeCanonicalValue(b *strings.Builder, v any) {
	switch typed := v.(type) {
	case nil:
		b.WriteString("null")
	case string:
		writeCanonicalString(b, typed)
	case bool:
		b.WriteString(strconv.FormatBool(typed))
	case int:
		b.WriteString(strconv.FormatInt(int64(typed), 10))
	case int32:
		b.WriteString(strconv.FormatInt(int64(typed), 10))
	case int64:
		b.WriteString(strconv.FormatInt(typed, 10))
	case float32:
		writeCanonicalFloat(b, float64(typed))
	case float64:
		writeCanonicalFloat(b, typed)
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		b.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalString(b, key)
			b.WriteByte(':')
			writeCanonicalValue(b, typed[key])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalValue(b, item)
		}
		b.WriteByte(']')
	default:
		// Values the PHP audit context never carries; encode them the way
		// encoding/json would so the hash stays deterministic.
		encoded, err := json.Marshal(typed)
		if err != nil {
			b.WriteString("null")

			return
		}

		b.Write(encoded)
	}
}

// writeCanonicalFloat writes f the way the hash must survive the JSON
// round-trip: an integer-valued float in integer form (the database reads
// numbers back as float64, so int 5 and float64(5) must hash the same),
// any other float in its shortest round-trip form.
func writeCanonicalFloat(b *strings.Builder, f float64) {
	if f == math.Trunc(f) && !math.IsInf(f, 0) && math.Abs(f) < 1e18 {
		b.WriteString(strconv.FormatInt(int64(f), 10))

		return
	}

	b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
}

// limitRunes truncates s to at most n characters, the PHP mb_substr.
func limitRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}

	return string(runes[:n])
}
