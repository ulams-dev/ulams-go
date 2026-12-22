package tenancy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// This file holds the Go counterpart of the PHP TenantDerivations service
// (api/packages/tenancy/src/Services/TenantDerivations.php): tenants created
// by another tenant for a purpose, with the limits and the record (ADR 0141,
// amendment): one tenant per (parent, purpose, reference), at most
// ulams_tenancy.derived.max_per_parent active ones per parent, and no chains
// (a derived tenant cannot itself be a parent). The ledger row is written
// before provisioning starts, so a crash or a retry resumes the same tenant
// instead of making another.

// PurposePattern matches a valid derivation purpose: 2-32 characters, a
// lowercase letter first, then lowercase letters, digits and underscores.
// The PHP TenantDerivations::PURPOSE_PATTERN is
// '/^[a-z][a-z0-9_]{1,31}$/'; the Go pattern drops the PHP delimiters.
var PurposePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)

// RegisterDerivation records (or finds) the derivation of slug, the PHP
// TenantDerivations::register. It answers the existing row when the same
// (parent, purpose, reference) is registered again for the same tenant; the
// same reference for another tenant is refused. It answers an error carrying
// the PHP message when the parent does not exist or is itself derived, the
// reference is used by another tenant, the slug belongs to another
// derivation, or the parent is over its quota.
func RegisterDerivation(ctx context.Context, slug, parentSlug, purpose, reference string, template, requestedBy *string) (TenantDerivation, error) {
	if !PurposePattern.MatchString(purpose) {
		return TenantDerivation{}, errors.New("the purpose is 2 to 32 lowercase letters, digits and underscores, starting with a letter.")
	}

	reference = strings.TrimSpace(reference)
	if reference == "" || utf8.RuneCountInString(reference) > 128 {
		return TenantDerivation{}, errors.New("the reference is 1 to 128 characters.")
	}

	parentExists, err := model.Query[Tenant]().
		WhereEq("slug", parentSlug).
		Exists(ctx)
	if err != nil {
		return TenantDerivation{}, err
	}
	if !parentExists {
		return TenantDerivation{}, fmt.Errorf("the parent tenant '%s' does not exist.", parentSlug)
	}

	derivedParent, err := model.Query[TenantDerivation]().
		WhereEq("tenant_slug", parentSlug).
		WhereEq("status", DerivationActive).
		Exists(ctx)
	if err != nil {
		return TenantDerivation{}, err
	}
	if derivedParent {
		return TenantDerivation{}, fmt.Errorf("'%s' was itself created for another tenant and cannot create tenants.", parentSlug)
	}

	existing, err := model.Query[TenantDerivation]().
		WhereEq("parent_slug", parentSlug).
		WhereEq("purpose", purpose).
		WhereEq("reference", reference).
		First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if !errors.As(err, &notFound) {
			return TenantDerivation{}, err
		}
		// No row for this (parent, purpose, reference); the checks below
		// and the create answer.
	} else if existing.Status == DerivationActive {
		if existing.TenantSlug != slug {
			return TenantDerivation{}, fmt.Errorf("this reference already has the tenant '%s'.", existing.TenantSlug)
		}

		return existing, nil
	}
	// An existing row here is deleted: the delete below replaces it.

	servesAnother, err := model.Query[TenantDerivation]().
		WhereEq("tenant_slug", slug).
		WhereEq("status", DerivationActive).
		Exists(ctx)
	if err != nil {
		return TenantDerivation{}, err
	}
	if servesAnother {
		return TenantDerivation{}, fmt.Errorf("the tenant '%s' was created for another purpose.", slug)
	}

	max := derivedMaxPerParent(ctx)
	active, err := model.Query[TenantDerivation]().
		WhereEq("parent_slug", parentSlug).
		WhereEq("status", DerivationActive).
		Count(ctx)
	if err != nil {
		return TenantDerivation{}, err
	}
	if active >= max {
		return TenantDerivation{}, fmt.Errorf("'%s' already has %d tenants created from it; the limit is %d (TENANCY_MAX_DERIVED_PER_PARENT).", parentSlug, active, max)
	}

	// an earlier, deleted derivation of the same reference or slug is
	// replaced: the new row is the live record
	_, err = model.Query[TenantDerivation]().
		WhereEq("status", DerivationDeleted).
		WhereGroup(func(q *model.Builder[TenantDerivation]) *model.Builder[TenantDerivation] {
			return q.
				WhereEq("tenant_slug", slug).
				OrWhereGroup(func(q *model.Builder[TenantDerivation]) *model.Builder[TenantDerivation] {
					return q.
						WhereEq("parent_slug", parentSlug).
						WhereEq("purpose", purpose).
						WhereEq("reference", reference)
				})
		}).
		Delete(ctx)
	if err != nil {
		return TenantDerivation{}, err
	}

	derivation := TenantDerivation{
		TenantSlug:   slug,
		ParentSlug:   parentSlug,
		TemplateSlug: template,
		Purpose:      purpose,
		Reference:    reference,
		Status:       DerivationActive,
	}
	if requestedBy != nil {
		by := truncate(*requestedBy, 190)
		derivation.RequestedBy = &by
	}
	if err := model.Create(ctx, &derivation); err != nil {
		return TenantDerivation{}, err
	}

	return derivation, nil
}

// ActiveDerivationsOf answers the active tenants created by parentSlug,
// ordered by id, the PHP TenantDerivations::activeOf.
func ActiveDerivationsOf(ctx context.Context, parentSlug string) ([]TenantDerivation, error) {
	return model.Query[TenantDerivation]().
		WhereEq("parent_slug", parentSlug).
		WhereEq("status", DerivationActive).
		OrderBy("id").
		Get(ctx)
}

// MarkDerivationDeleted records that the tenant is gone: the ledger keeps
// the row as the record, the PHP TenantDerivations::markDeleted. The status
// turns deleted and deleted_at stamps now; the freed quota and reference let
// the parent create again and the same reference be used again.
func MarkDerivationDeleted(ctx context.Context, slug string) error {
	_, err := model.Query[TenantDerivation]().
		WhereEq("tenant_slug", slug).
		WhereEq("status", DerivationActive).
		Update(ctx, db.Values{
			"status":     DerivationDeleted,
			"deleted_at": date.Now(ctx),
		})

	return err
}

// derivedMaxPerParent reads the ulams_tenancy.derived.max_per_parent quota:
// the TENANCY_MAX_DERIVED_PER_PARENT environment variable with the PHP
// default 5, read the way naming.go reads the environment until task 101119
// consolidates the config. A non-numeric value casts to 0, the PHP (int)
// cast, which refuses every registration until the variable is fixed.
func derivedMaxPerParent(ctx context.Context) int {
	max, err := strconv.Atoi(namingEnv(ctx, "TENANCY_MAX_DERIVED_PER_PARENT", "5"))
	if err != nil {
		return 0
	}

	return max
}