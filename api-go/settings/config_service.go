package settings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/tenancy"
)

// configRegistration is one administrable config key the service knows about,
// the Go counterpart of the entry AdministrableConfigService::registerConfig
// stores in its $administrableConfig map: the full (dotted) key, the key
// after the first dot (PHP Str::after), the validation rules, and the public
// and readonly flags.
type configRegistration struct {
	FullKey  string
	Key      string
	Rules    []string
	Public   bool
	Readonly bool
}

// AdministrableConfigService is the Go port of
// Ulams\Settings\Services\AdministrableConfigService: the singleton other
// packages register administrable config keys through, and the service the
// config endpoints read and write. It is registered as an application service
// (laravel.ServicesOf) by Package.Register.
//
// The PHP service keeps the current values of the registered keys in Laravel's
// config repository (Config::get / Config::set), a generic key-value store the
// framework does not have. The Go port carries that repository as the
// per-tenant values map below, keyed by tenant id, because one Go process
// serves every tenant while one PHP process serves one request. The values
// are seeded from the tenant's cache or the config table on first use, the
// way the PHP service provider's boot() does; see
// port/packages/settings/deviations.md.
type AdministrableConfigService struct {
	env *config.Env

	mu            sync.RWMutex
	registrations map[string]configRegistration
	values        map[int64]map[string]any
	loaded        map[int64]bool
}

// NewAdministrableConfigService builds the service. env reads the
// ulams_settings.use_database config key (the CONFIG_USE_DATABASE variable).
func NewAdministrableConfigService(env *config.Env) *AdministrableConfigService {
	return &AdministrableConfigService{
		env:           env,
		registrations: map[string]configRegistration{},
		values:        map[int64]map[string]any{},
		loaded:        map[int64]bool{},
	}
}

// RegisterConfig registers one administrable config key, the PHP
// registerConfig: the key, its validation rules, and the public and readonly
// flags. The defaults match the PHP signature (public true, readonly false).
// Registrations are global — every tenant shares them — so they carry no
// tenant id.
func (s *AdministrableConfigService) RegisterConfig(key string, rules []string, public, readonly bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.registrations[key] = configRegistration{
		FullKey:  key,
		Key:      strAfter(key, "."),
		Rules:    rules,
		Public:   public,
		Readonly: readonly,
	}
}

// Set stores a single config value in the tenant's repository, the Go
// counterpart of the PHP config repository's Config::set. It bypasses the
// registered rules and the readonly flag; the load methods and the tests use
// it to seed values. See port/packages/settings/deviations.md.
func (s *AdministrableConfigService) Set(ctx context.Context, key string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tenantID := s.tenantID(ctx)
	if s.values[tenantID] == nil {
		s.values[tenantID] = map[string]any{}
	}
	s.values[tenantID][key] = value
}

// StoreConfig is the PHP storeConfig: it caches the writable (non-readonly)
// config under CacheKey, then saves it to the config table when
// ulams_settings.use_database is set, or to the published PHP config files
// when it is not. See port/packages/settings/deviations.md.
func (s *AdministrableConfigService) StoreConfig(ctx context.Context) error {
	s.ensureLoaded(ctx)

	if err := s.storeConfigInCache(ctx); err != nil {
		return err
	}

	if useDatabase(s.env) {
		_, err := s.saveConfigToDatabase(ctx)
		return err
	}

	return s.saveConfigToFiles(ctx)
}

// LoadConfigFromCache restores the config from the tenant's cache, the PHP
// loadConfigFromCache. It loads only when ulams_settings.use_database is set
// or forced, and only when the cache holds a value; it reports whether it
// loaded.
func (s *AdministrableConfigService) LoadConfigFromCache(ctx context.Context, forced bool) (bool, error) {
	loaded, err := s.loadFromCache(ctx, forced)
	if err != nil {
		return false, err
	}
	if loaded {
		s.markLoaded(s.tenantID(ctx))
	}

	return loaded, nil
}

// LoadConfigFromDatabase loads the config table's row id 1 and sets the
// registered non-readonly keys it holds, the PHP loadConfigFromDatabase. It
// loads only when ulams_settings.use_database is set or forced and the row
// exists; it reports whether it loaded.
func (s *AdministrableConfigService) LoadConfigFromDatabase(ctx context.Context, forced bool) (bool, error) {
	loaded, err := s.loadFromDatabase(ctx, forced)
	if err != nil {
		return false, err
	}
	if loaded {
		s.markLoaded(s.tenantID(ctx))
	}

	return loaded, nil
}

// SetConfig validates and stores the config, the PHP setConfig. values is
// either a map of key to value or the list form the admin request sends, a
// list of {"key": ..., "value": ...} entries; the PHP method accepts both.
//
// Keys that are not registered, or are registered readonly, are skipped. The
// remaining values are validated against their registered rules with the dots
// of the key replaced by "__" (the PHP validator's flat-key trick); a failure
// answers the *web.InputError the handler renders as the 422 the PHP
// ValidationException produces. The valid values are stored and the writable
// config is re-cached.
func (s *AdministrableConfigService) SetConfig(ctx context.Context, values any) error {
	s.ensureLoaded(ctx)

	pairs := normalizeConfig(values)

	var invalid validation.Errors
	for _, pair := range pairs {
		reg, ok := s.registration(pair.key)
		if !ok || reg.Readonly {
			continue
		}

		keyWithoutDot := strings.ReplaceAll(pair.key, ".", "__")
		for _, message := range validateValue(ctx, pair.value, reg.Rules) {
			invalid.Add(keyWithoutDot, message)
		}
	}
	if len(invalid) > 0 {
		return &web.InputError{Fields: invalid}
	}

	s.mu.Lock()
	tenantID := s.tenantID(ctx)
	for _, pair := range pairs {
		reg, ok := s.registrations[pair.key]
		if !ok || reg.Readonly {
			continue
		}

		if s.values[tenantID] == nil {
			s.values[tenantID] = map[string]any{}
		}
		s.values[tenantID][pair.key] = pair.value
	}
	s.mu.Unlock()

	return s.storeConfigInCache(ctx)
}

// GetConfig answers the registered config, the PHP getConfig. With an empty
// key it answers every registered key merged with its current value, in the
// nested (undotted) shape the admin endpoint returns; with a key it answers
// that one key's entry, or an empty map when the key is not registered.
func (s *AdministrableConfigService) GetConfig(ctx context.Context, key string) (map[string]any, error) {
	s.ensureLoaded(ctx)

	s.mu.RLock()
	defer s.mu.RUnlock()

	tenantID := s.tenantID(ctx)

	if key == "" {
		result := make(map[string]any, len(s.registrations))
		for fullKey, reg := range s.registrations {
			result[fullKey] = s.entry(reg, s.values[tenantID][fullKey])
		}

		return undot(result), nil
	}

	reg, ok := s.registrations[key]
	if !ok {
		return map[string]any{}, nil
	}

	return undot(s.entry(reg, s.values[tenantID][key])), nil
}

// GetPublicConfig answers the public config, the PHP getPublicConfig: the
// registered keys flagged public, each with its current value, in the nested
// (undotted) shape the public endpoint returns.
func (s *AdministrableConfigService) GetPublicConfig(ctx context.Context) (map[string]any, error) {
	s.ensureLoaded(ctx)

	s.mu.RLock()
	defer s.mu.RUnlock()

	tenantID := s.tenantID(ctx)

	result := map[string]any{}
	for fullKey, reg := range s.registrations {
		if reg.Public {
			result[fullKey] = s.values[tenantID][fullKey]
		}
	}

	return undot(result), nil
}

// entry builds one registered key's answer: the registration merged with its
// current value, the PHP array_merge($value, ['value' => Config::get($key)]).
// The caller holds the lock.
func (s *AdministrableConfigService) entry(reg configRegistration, value any) map[string]any {
	return map[string]any{
		"full_key": reg.FullKey,
		"key":      reg.Key,
		"rules":    reg.Rules,
		"public":   reg.Public,
		"readonly": reg.Readonly,
		"value":    value,
	}
}

// registration reads one registration under the read lock.
func (s *AdministrableConfigService) registration(key string) (configRegistration, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	reg, ok := s.registrations[key]

	return reg, ok
}

// tenantID answers the tenant the context carries, or 0 for a platform
// context that belongs to no tenant.
func (s *AdministrableConfigService) tenantID(ctx context.Context) int64 {
	if tenant, ok := tenancy.From(ctx); ok {
		return tenant.ID
	}

	return 0
}

// markLoaded records that the tenant's config has been loaded, so the lazy
// boot load does not run again for it.
func (s *AdministrableConfigService) markLoaded(tenantID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.loaded[tenantID] = true
}

// ensureLoaded runs the PHP service provider's boot load — the cache first,
// the database as the fallback — for the tenant the context carries, once per
// tenant per process. The PHP provider boots per request; the Go process is
// long-lived and serves every tenant, so the load happens lazily on the first
// access instead. See port/packages/settings/deviations.md.
func (s *AdministrableConfigService) ensureLoaded(ctx context.Context) {
	tenantID := s.tenantID(ctx)

	s.mu.Lock()
	if s.loaded[tenantID] {
		s.mu.Unlock()
		return
	}
	s.loaded[tenantID] = true
	s.mu.Unlock()

	if loaded, err := s.loadFromCache(ctx, false); err == nil && loaded {
		return
	}

	_, _ = s.loadFromDatabase(ctx, false)
}

// loadFromCache is the body of LoadConfigFromCache without the loaded bookkeeping.
func (s *AdministrableConfigService) loadFromCache(ctx context.Context, forced bool) (bool, error) {
	if !useDatabase(s.env) && !forced {
		return false, nil
	}

	cache, found, err := tenancy.Cache(ctx).Get[map[string]any](ctx, CacheKey)
	if err != nil {
		return false, err
	}
	if !found || len(cache) == 0 {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tenantID := s.tenantID(ctx)
	if s.values[tenantID] == nil {
		s.values[tenantID] = map[string]any{}
	}
	for key, value := range cache {
		s.values[tenantID][key] = value
	}

	return true, nil
}

// loadFromDatabase is the body of LoadConfigFromDatabase without the loaded
// bookkeeping.
func (s *AdministrableConfigService) loadFromDatabase(ctx context.Context, forced bool) (bool, error) {
	if !useDatabase(s.env) && !forced {
		return false, nil
	}

	config, err := model.Query[Config]().WhereEq("id", 1).First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return false, nil
		}

		return false, err
	}

	var values map[string]any
	if config.Value != nil {
		values = config.Value.V
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tenantID := s.tenantID(ctx)
	if s.values[tenantID] == nil {
		s.values[tenantID] = map[string]any{}
	}
	for key, value := range values {
		if reg, ok := s.registrations[key]; ok && !reg.Readonly {
			s.values[tenantID][key] = value
		}
	}

	return true, nil
}

// storeConfigInCache caches the writable config under CacheKey, the PHP
// storeConfigInCache.
func (s *AdministrableConfigService) storeConfigInCache(ctx context.Context) error {
	return tenancy.Cache(ctx).Put(ctx, CacheKey, s.writableConfig(ctx), cacheForever)
}

// saveConfigToDatabase writes the writable config to the config table's row
// id 1, the PHP saveConfigToDatabase's updateOrCreate.
func (s *AdministrableConfigService) saveConfigToDatabase(ctx context.Context) (bool, error) {
	_, _, err := model.UpdateOrCreate[Config](ctx,
		db.Values{"id": 1},
		db.Values{"value": s.writableConfig(ctx)},
	)
	if err != nil {
		return false, err
	}

	return true, nil
}

// saveConfigToFiles is the PHP saveConfigToFiles: it writes the writable
// config to the published PHP config files. A key whose config file exists is
// rewritten in place through the ConfigRepositoryExtension — the regex
// rewriter that leaves the file's comments and everything else intact; a key
// whose file was not published gets a whole file written from the tenant's
// current values, the PHP var_export branch. See
// port/packages/settings/deviations.md.
func (s *AdministrableConfigService) saveConfigToFiles(ctx context.Context) error {
	configDir := s.configDir(ctx)
	extension := NewConfigRepositoryExtension(configDir)

	writable := s.writableConfig(ctx)

	keys := make([]string, 0, len(writable))
	for key := range writable {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// The keys whose config file does not exist get a whole file written.
	var missing []string
	seen := map[string]bool{}

	for _, key := range keys {
		filename, _, _ := strings.Cut(key, ".")

		if _, err := os.Stat(filepath.Join(configDir, filename+".php")); err != nil {
			if !seen[filename] {
				seen[filename] = true
				missing = append(missing, filename)
			}

			continue
		}

		if err := extension.Write(key, writable[key]); err != nil {
			return err
		}
	}

	for _, filename := range missing {
		path := filepath.Join(configDir, filename+".php")
		content := "<?php\n\nreturn " + varExport(s.configForMasterKey(ctx, filename)) + ";"

		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}

	return nil
}

// configDir answers the directory the published PHP config files live in, the
// PHP App::configPath: the ULAMS_CONFIG_PATH override, or the config directory
// beneath the application's base path.
func (s *AdministrableConfigService) configDir(ctx context.Context) string {
	if path := s.env.String(ConfigPathEnv); path != "" {
		return path
	}

	return filepath.Join(config.From(ctx).App.BasePath, "config")
}

// configForMasterKey answers the tenant's whole config sub-array for one
// master key, the PHP Config::get($master_key): every value the tenant's
// repository holds under the key, registered or not, readonly or not — plus
// the registered keys the repository does not hold, with their empty tenant
// value. The PHP config repository carries the package config's keys from
// the merge, so Config::get answers them; the Go service's repository only
// holds the administrable values, and a published file that lacked the
// registered keys would break the next storeConfig's in-place rewrite of
// them (the missing-key error). Answering the registered keys with nil keeps
// the published file complete. See port/packages/settings/deviations.md.
func (s *AdministrableConfigService) configForMasterKey(ctx context.Context, masterKey string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	tenantID := s.tenantID(ctx)

	prefix := masterKey + "."
	result := map[string]any{}

	for key, value := range s.values[tenantID] {
		if strings.HasPrefix(key, prefix) {
			setDotted(result, strings.TrimPrefix(key, prefix), value)
		}
	}

	for key := range s.registrations {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, ok := s.values[tenantID][key]; ok {
			continue
		}
		setDotted(result, strings.TrimPrefix(key, prefix), nil)
	}

	return result
}

// varExport renders a value the way PHP's var_export does: a PHP array
// literal with single-quoted strings, NULL, true/false and numbers. The
// saveConfigToFiles branch writes it into a freshly published config file.
func varExport(value any) string {
	var out strings.Builder

	writeVarExport(&out, value, 0)

	return out.String()
}

func writeVarExport(out *strings.Builder, value any, depth int) {
	indent := strings.Repeat("  ", depth)
	childIndent := strings.Repeat("  ", depth+1)

	switch typed := value.(type) {
	case nil:
		out.WriteString("NULL")
	case bool:
		if typed {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case string:
		out.WriteString("'" + escapePHPString(typed) + "'")
	case float64:
		out.WriteString(formatPHPNumber(typed))
	case int:
		out.WriteString(strconv.Itoa(typed))
	case int64:
		out.WriteString(strconv.FormatInt(typed, 10))
	case []any:
		writeVarExportArray(out, typed, depth, childIndent, indent)
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		out.WriteString("array (\n")
		for _, key := range keys {
			out.WriteString(childIndent + "'" + escapePHPString(key) + "' => ")
			writeVarExport(out, typed[key], depth+1)
			out.WriteString(",\n")
		}
		out.WriteString(indent + ")")
	default:
		fmt.Fprintf(out, "%v", typed)
	}
}

func writeVarExportArray(out *strings.Builder, array []any, depth int, childIndent, indent string) {
	out.WriteString("array (\n")
	for i, value := range array {
		out.WriteString(childIndent + strconv.Itoa(i) + " => ")
		writeVarExport(out, value, depth+1)
		out.WriteString(",\n")
	}
	out.WriteString(indent + ")")
}

// escapePHPString escapes a string the way PHP's var_export does for a
// single-quoted literal: backslashes and single quotes.
func escapePHPString(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "'", "\\'")

	return value
}

// writableConfig answers the current values of the registered non-readonly
// keys, the PHP getWritableConfig. The caller holds the read lock.
func (s *AdministrableConfigService) writableConfig(ctx context.Context) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	tenantID := s.tenantID(ctx)

	result := map[string]any{}
	for key, reg := range s.registrations {
		if !reg.Readonly {
			result[key] = s.values[tenantID][key]
		}
	}

	return result
}

// configPair is one normalized key-value input to SetConfig.
type configPair struct {
	key   string
	value any
}

// normalizeConfig turns the setConfig input into key-value pairs. It accepts
// the straightforward map form ({"foo": "bar"}) and the list form the admin
// request sends ([{"key": "foo", "value": "bar"}]), the two shapes the PHP
// setConfig handles. The map form is sorted so the validation errors come out
// in a stable order.
func normalizeConfig(values any) []configPair {
	var pairs []configPair

	switch typed := values.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			pairs = append(pairs, configPair{key: key, value: typed[key]})
		}
	case []any:
		for _, element := range typed {
			entry, ok := element.(map[string]any)
			if !ok {
				continue
			}

			key, ok := entry["key"].(string)
			if !ok {
				continue
			}

			pairs = append(pairs, configPair{key: key, value: entry["value"]})
		}
	}

	return pairs
}

// valueWrapper carries one config value so the framework's struct-based
// validator can check it against the registered rules.
type valueWrapper struct {
	Value any
}

// validateValue checks one value against the registered PHP rule strings and
// answers the failure messages, empty when it passes. The framework has no
// map validator, so each value is checked on its own through a one-field
// wrapper; the caller keys the messages by the config key.
func validateValue(ctx context.Context, value any, rules []string) []string {
	checks := parseRules(rules)
	if len(checks) == 0 {
		return nil
	}

	wrapper := valueWrapper{Value: value}

	errs, err := validation.Validate(ctx, &wrapper, rule.Field(&wrapper.Value, checks...))
	if err != nil {
		return nil
	}

	var messages []string
	for _, fieldError := range errs {
		messages = append(messages, fieldError.Messages...)
	}

	return messages
}

// arrayRule is the PHP "array" rule, which the framework's rule package does
// not carry: the value must be a list or a map.
type arrayRule struct{}

// Validate reports the failure the PHP array rule reports.
func (arrayRule) Validate(_ context.Context, f validation.Field) error {
	switch f.Value.(type) {
	case []any, map[string]any:
		return nil
	}

	return &validation.Failure{Rule: "array", Message: "The selected value must be an array."}
}

// parseRules turns the registered PHP rule strings into framework checks. The
// rules the packages register are required, string, numeric, integer, boolean,
// json, array, nullable, in:..., min:... and max:...; an unrecognised rule is
// ignored. See port/packages/settings/deviations.md.
func parseRules(rules []string) []validation.Rule {
	var checks []validation.Rule

	for _, registered := range rules {
		name, argument, _ := strings.Cut(registered, ":")

		switch name {
		case "required":
			checks = append(checks, rule.Required)
		case "string":
			checks = append(checks, rule.String)
		case "numeric":
			checks = append(checks, rule.Numeric)
		case "integer":
			checks = append(checks, rule.Integer)
		case "boolean":
			checks = append(checks, rule.Boolean)
		case "json":
			checks = append(checks, rule.JSON)
		case "email":
			checks = append(checks, rule.Email)
		case "url":
			checks = append(checks, rule.URL)
		case "array":
			checks = append(checks, arrayRule{})
		case "nullable":
			// The framework skips the non-implicit rules for a null value,
			// so nullable needs no check of its own.
		case "in":
			checks = append(checks, rule.In(strings.Split(argument, ",")...))
		case "min":
			if number, err := parseNumber(argument); err == nil {
				checks = append(checks, rule.Min(number))
			}
		case "max":
			if number, err := parseNumber(argument); err == nil {
				checks = append(checks, rule.Max(number))
			}
		}
	}

	return checks
}

// parseNumber reads a rule argument such as the "1" of min:1.
func parseNumber(argument string) (float64, error) {
	return strconv.ParseFloat(argument, 64)
}

// strAfter is the PHP Str::after: the part of s after the first occurrence of
// search, or all of s when search does not occur in it.
func strAfter(s, search string) string {
	if search == "" {
		return s
	}

	parts := strings.SplitN(s, search, 2)
	if len(parts) < 2 {
		return s
	}

	return parts[1]
}

// undot is the PHP Arr::set loop: it turns a map of dotted keys into the
// nested map the config endpoints answer.
func undot(dotted map[string]any) map[string]any {
	result := map[string]any{}

	for key, value := range dotted {
		setDotted(result, key, value)
	}

	return result
}

// setDotted sets value at the nested path the dotted key names.
func setDotted(target map[string]any, key string, value any) {
	segments := strings.Split(key, ".")

	current := target
	for _, segment := range segments[:len(segments)-1] {
		nested, ok := current[segment].(map[string]any)
		if !ok {
			nested = map[string]any{}
			current[segment] = nested
		}

		current = nested
	}

	current[segments[len(segments)-1]] = value
}