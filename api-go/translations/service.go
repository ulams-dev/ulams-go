package translations

import (
	"context"
	"errors"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/compat"
)

// The service holds the translations package's queries and writes, the way
// the PHP packages keep their repositories behind their services: handlers
// validate and authorize, the service touches the database, handlers shape
// the response. Every function takes the context the caller carries, so its
// queries run on the tenant's database — the service never chooses a
// connection.
//
// The PHP package keeps a repository behind a service (LanguageLineService →
// LanguageLineRepository → the core BaseRepository); the Go port collapses
// those layers into the service functions below over the LanguageLine model,
// the way api-go/example/service.go does.

// The defaults the PHP Enum\ConstantEnum declares. The admin list and the
// public list fall back to them when the request carries no order, and the
// public list paginates at PerPage.
const (
	PerPage              = 15
	DefaultSort          = "created_at"
	DefaultSortDirection = "desc"
)

// Translation is one resolved translation: the key and its value. It is the
// port of the PHP Dto\TranslationDto and the shape the
// Http\Resources\RetrieveTranslationResource renders.
type Translation struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// LanguageLineInput is the validated payload a create or update writes: the
// group and key, the text mapping a locale code to the translation, and
// whether the line is public. It mirrors the PHP create(array $data) and
// update($line, array $data) payloads.
type LanguageLineInput struct {
	Group  string
	Key    string
	Text   map[string]string
	Public bool
}

// List returns the admin list query, the port of
// LanguageLineService::getList: the exact-match search filters the PHP
// repository's $fieldSearchable (group, key, public) and its BaseRepository
// allQuery apply, for the search keys present, then the order criterion. It
// returns the builder so the handler paginates or drains it.
func List(ctx context.Context, search map[string]string, orderBy, order string) *model.Builder[LanguageLine] {
	// The builder runs on the connection ctx carries, the tenant's database:
	// the service never chooses a connection, it binds the one the caller
	// carries, the way the PHP builder is bound to the tenant connection.
	query := model.Query[LanguageLine]().On(db.From(ctx))

	// The PHP repository searches group, key and public with exact where
	// matches (BaseRepository::allQuery); mirror that for the keys present.
	if group, ok := search["group"]; ok {
		query = query.WhereEq("group", group)
	}
	if key, ok := search["key"]; ok {
		query = query.WhereEq("key", key)
	}
	if public, ok := search["public"]; ok {
		query = query.WhereEq("public", public)
	}

	return applyOrder(query, orderBy, order)
}

// PublicList returns the public list query, the port of
// LanguageLineService::getPublicLanguageLinesPaginatedList and its
// PublicTranslationListCriteriaDto: where public = true, plus an optional
// whereIn on key and on group when those query parameters are present, plus
// the order criterion. It returns the builder; the handler paginates when
// perPage is positive and drains it when perPage is not. perPage is the
// handler's paginate-or-drain switch, so the query itself does not apply it.
func PublicList(ctx context.Context, key, group []string, orderBy, order string, perPage int) *model.Builder[LanguageLine] {
	// The builder runs on the connection ctx carries, the tenant's database.
	query := model.Query[LanguageLine]().On(db.From(ctx)).WhereEq("public", true)

	if len(key) > 0 {
		query = query.WhereIn("key", key)
	}
	if len(group) > 0 {
		query = query.WhereIn("group", group)
	}

	return applyOrder(query, orderBy, order)
}

// applyOrder applies the order criterion, the port of the PHP OrderCriterion:
// orderBy/order, defaulting to created_at desc the way ConstantEnum does.
func applyOrder(query *model.Builder[LanguageLine], orderBy, order string) *model.Builder[LanguageLine] {
	if orderBy == "" {
		orderBy = DefaultSort
	}
	if order == "" {
		order = DefaultSortDirection
	}
	if strings.EqualFold(order, "desc") {
		return query.OrderByDesc(orderBy)
	}

	return query.OrderBy(orderBy)
}

// Create stores a language line from the validated input and returns it, the
// port of LanguageLineService::create.
func Create(ctx context.Context, data LanguageLineInput) (LanguageLine, error) {
	line := LanguageLine{
		Group:  data.Group,
		Key:    data.Key,
		Text:   db.NewJSON(data.Text),
		Public: data.Public,
	}
	if err := model.Create(ctx, &line); err != nil {
		return LanguageLine{}, err
	}

	return line, nil
}

// UpdateLine writes the given line's columns. model.Update writes only the
// columns whose values differ from the line's fields and stamps updated_at,
// the port of LanguageLineService::update. The name carries the Line suffix
// because the package's Update handler takes the bare Update name.
func UpdateLine(ctx context.Context, line *LanguageLine, data LanguageLineInput) error {
	return model.Update(ctx, line, db.Values{
		"group":  data.Group,
		"key":    data.Key,
		"text":   db.NewJSON(data.Text),
		"public": data.Public,
	})
}

// Delete removes the line and reports whether a row was deleted, the port of
// LanguageLineService::delete. model.Delete answers a [*db.NotFoundError]
// when the row is already gone; that is a false, not an error.
func Delete(ctx context.Context, line *LanguageLine) (bool, error) {
	if err := model.Delete(ctx, line); err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

// Retrieve resolves key through the translation system, the port of
// TranslationService::retrieve calling __($key, $replace). The PHP
// TranslationLoaderManager merges the converted language files with the
// tenant's database translations, the database overriding the files; this
// reproduces that observable behaviour:
//
//   - A key may carry a Laravel namespace prefix
//     ("translation::permissions.translation_list"); the converted language
//     files hold the flat key, so the lookup strips a leading "namespace::"
//     while the answer keeps the original string.
//   - Database translations come from language_lines, read at the locale
//     compat.Locale resolves (region stripped, "pl-PL" → "pl").
//   - File translations come from the converted language files, with the
//     fallback locale "en" the way compat.T falls back.
//   - The database overrides the files, the way array_replace_recursive does
//     in TranslationLoaderManager::load.
//
// A key that resolves to one string answers one Translation; a key that names
// a group answers one Translation per leaf, each Key the full leaf key, the
// way Arr::dot and the array_map in TranslationService.retrieve do. A dotted
// key that resolves to nothing answers the key itself, the way Laravel's __()
// returns the requested key for a missing translation; a bare group key with
// no lines answers the empty list.
func Retrieve(ctx context.Context, key string, replace map[string]string) ([]Translation, error) {
	flatKey := stripNamespace(key)
	locale := compat.Locale(ctx)

	fileLines := compat.Load(locale)
	var fallbackLines map[string]string
	if locale != "en" {
		fallbackLines = compat.Load("en")
	}

	// The file's contribution: an exact line, or a group of leaves under the
	// key's prefix. The fallback locale fills what the request locale lacks,
	// the way compat.T falls back.
	fileExact, fileHasExact := "", false
	if value, ok := fileLines[flatKey]; ok {
		fileExact, fileHasExact = value, true
	} else if fallbackLines != nil {
		if value, ok := fallbackLines[flatKey]; ok {
			fileExact, fileHasExact = value, true
		}
	}

	fileLeaves := map[string]string{}
	if !fileHasExact {
		prefix := flatKey + "."
		collect := func(lines map[string]string) {
			for candidate, value := range lines {
				if strings.HasPrefix(candidate, prefix) {
					leaf := strings.TrimPrefix(candidate, prefix)
					if _, exists := fileLeaves[leaf]; !exists {
						fileLeaves[leaf] = value
					}
				}
			}
		}
		collect(fileLines)
		if fallbackLines != nil {
			collect(fallbackLines)
		}
	}

	// The database's contribution: the group/key the key names, read at the
	// locale with its region stripped.
	dbLocale := locale
	if base, _, hasRegion := strings.Cut(dbLocale, "-"); hasRegion {
		dbLocale = base
	}

	group, rest, _ := strings.Cut(flatKey, ".")
	dbExact, dbHasExact := "", false
	dbLeaves := map[string]string{}

	if rest != "" {
		lines, err := model.Query[LanguageLine]().
			WhereEq("group", group).
			WhereEq("key", rest).
			Get(ctx)
		if err != nil {
			return nil, err
		}
		if len(lines) > 0 {
			if value, ok := lines[0].Text.V[dbLocale]; ok {
				dbExact, dbHasExact = value, true
			}
		}
	} else {
		lines, err := model.Query[LanguageLine]().
			WhereEq("group", group).
			Get(ctx)
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			if value, ok := line.Text.V[dbLocale]; ok {
				dbLeaves[line.Key] = value
			}
		}
	}

	// The database overrides the files, the way array_replace_recursive does.
	if fileHasExact || dbHasExact {
		value := fileExact
		if dbHasExact {
			value = dbExact
		}

		return []Translation{{Key: key, Value: compat.Replace(value, replace)}}, nil
	}

	merged := make(map[string]string, len(fileLeaves)+len(dbLeaves))
	for leaf, value := range fileLeaves {
		merged[leaf] = value
	}
	for leaf, value := range dbLeaves {
		merged[leaf] = value
	}

	// A dotted key that resolves to nothing answers the key itself, the way
	// Laravel's __() returns the requested key when no translation exists
	// (TranslationService::retrieve then wraps that string in one
	// TranslationDto). A bare group key answers the empty list instead, the
	// way the translator answers an empty or absent group.
	if rest != "" && len(merged) == 0 {
		return []Translation{{Key: key, Value: key}}, nil
	}

	leaves := make([]string, 0, len(merged))
	for leaf := range merged {
		leaves = append(leaves, leaf)
	}
	sort.Strings(leaves)

	result := make([]Translation, 0, len(leaves))
	for _, leaf := range leaves {
		result = append(result, Translation{
			Key:   key + "." + leaf,
			Value: compat.Replace(merged[leaf], replace),
		})
	}

	return result, nil
}

// stripNamespace removes a leading Laravel namespace prefix ("translation::")
// from a translation key: the converted language files hold the flat key, so
// the lookup runs on the key without the namespace.
func stripNamespace(key string) string {
	if _, rest, ok := strings.Cut(key, "::"); ok {
		return rest
	}

	return key
}