package tenancy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// This file holds the Go counterpart of the PHP H5PServiceConfigExporter
// (api/packages/tenancy/src/Services/H5PServiceConfigExporter.php): the
// least-privilege configuration for the H5P service (api/h5p) in production.
//
// In development the service mounts the whole API directory read-only and
// reads the env files and Passport public keys from it, which also exposes
// the application code and every secret of every env file. With
// H5P_SERVICE_CONFIG_DIR set, the exporter writes a directory holding only
// what the service reads, and the service mounts that directory instead:
//
//	<dir>/.env                                   platform: the keys in H5PKeys
//	<dir>/.env.<host>                            each tenant: the keys in H5PKeys
//	<dir>/keys/oauth-public.key                  platform Passport public key
//	<dir>/keys/<host_with_underscores>/oauth-public.key
//
// Files are written atomically (temp file + rename) because the service
// re-reads them while running. Without the setting every method is a no-op.
//
// The PHP class is a container singleton built from the environment path,
// storage_path() and the ulams_tenancy.h5p_service_config_dir setting; the
// Go port registers the struct as an application service in the package
// Register, built from the same three values, and the provisioner and the
// ulams:h5p:export-config command resolve it from the context they carry.

// H5PKeys are the env keys the H5P service reads from a tenant file
// (api/h5p/src/tenancy/EnvFileTenantResolver.ts), the PHP
// H5PServiceConfigExporter::KEYS.
var H5PKeys = []string{
	"APP_URL",
	"FRONTEND_URL",
	"ADMIN_URL",
	"TENANT_SLUG",
	"DB_HOST",
	"DB_PORT",
	"DB_DATABASE",
	"DB_USERNAME",
	"DB_PASSWORD",
	"AWS_ENDPOINT",
	"AWS_DEFAULT_REGION",
	"AWS_ACCESS_KEY_ID",
	"AWS_SECRET_ACCESS_KEY",
	"AWS_BUCKET",
	"AWS_USE_PATH_STYLE_ENDPOINT",
	"PASSPORT_PUBLIC_KEY",
	"H5P_INTERNAL_TOKEN",
}

// h5pFileMode is the mode of every exported file: readable by its owner and
// by the storage group the H5P service container joins (group_add in
// docker-compose.yml), the PHP FILE_MODE.
const h5pFileMode os.FileMode = 0o640

// h5pDirMode is the mode of the directories the exporter creates, the PHP
// ensureDirectoryExists(dirname, 0750).
const h5pDirMode os.FileMode = 0o750

// H5PServiceConfigExporter writes the least-privilege env files and Passport
// public keys the H5P service mounts in production, the PHP
// H5PServiceConfigExporter. The provisioner calls ExportTenant and Remove
// through the H5PConfigExporter interface; the ulams:h5p:export-config
// command calls ExportPlatform. Every method is a no-op while the exporter
// is disabled (no H5P_SERVICE_CONFIG_DIR).
type H5PServiceConfigExporter struct {
	envDir          string
	platformStorage string
	exportDir       string
}

var _ H5PConfigExporter = (*H5PServiceConfigExporter)(nil)

// NewH5PServiceConfigExporter returns the exporter reading the platform env
// files from envDir (the PHP environmentPath), the Passport public key from
// platformStorage (storage_path()) and writing the export into exportDir
// (H5P_SERVICE_CONFIG_DIR). An empty exportDir disables it.
func NewH5PServiceConfigExporter(envDir, platformStorage, exportDir string) *H5PServiceConfigExporter {
	return &H5PServiceConfigExporter{
		envDir:          strings.TrimRight(envDir, "/"),
		platformStorage: platformStorage,
		exportDir:       exportDir,
	}
}

// Enabled reports whether the exporter writes anything: the PHP
// H5PServiceConfigExporter::enabled, false without an export directory.
func (e *H5PServiceConfigExporter) Enabled() bool {
	return e.exportDir != ""
}

// ExportPlatform writes the platform `.env` and the platform Passport public
// key into the export directory, the PHP exportPlatform.
func (e *H5PServiceConfigExporter) ExportPlatform(_ context.Context) error {
	if !e.Enabled() {
		return nil
	}

	if err := e.writeEnv(".env", filepath.Join(e.envDir, ".env")); err != nil {
		return err
	}

	return e.copyKey(e.platformStorage, "keys")
}

// ExportTenant writes the tenant's `.env.<host>` and its Passport public key
// into the export directory, the PHP exportTenant. storagePath is the
// tenant's storage directory, the one holding its Passport keys.
func (e *H5PServiceConfigExporter) ExportTenant(_ context.Context, host, storagePath string) error {
	if !e.Enabled() {
		return nil
	}

	if err := assertH5PHost(host); err != nil {
		return err
	}

	if err := e.writeEnv(".env."+host, filepath.Join(e.envDir, ".env."+host)); err != nil {
		return err
	}

	return e.copyKey(storagePath, filepath.Join("keys", strings.ReplaceAll(host, ".", "_")))
}

// Remove deletes the tenant's exported files, the PHP remove.
func (e *H5PServiceConfigExporter) Remove(_ context.Context, host string) error {
	if !e.Enabled() {
		return nil
	}

	if err := assertH5PHost(host); err != nil {
		return err
	}

	if err := os.Remove(e.path(".env." + host)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return os.RemoveAll(e.path(filepath.Join("keys", strings.ReplaceAll(host, ".", "_"))))
}

// H5PEnvFilter returns the exported subset of an env file: the entries whose
// key is one of H5PKeys, the PHP H5PServiceConfigExporter::filter. Go has no
// equivalent of vlucas/phpdotenv's Dotenv::parse, so the parsing is the small
// hand-written parser of parseDotenv (port/packages/tenancy/deviations.md).
func H5PEnvFilter(contents string) map[string]string {
	entries := h5pFilterEntries(contents)

	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		values[entry.Key] = entry.Value
	}

	return values
}

// h5pEnvEntry is one KEY=VALUE pair of a dotenv file, in file order.
type h5pEnvEntry struct {
	Key   string
	Value string
}

// h5pFilterEntries parses contents and keeps the entries whose key is one of
// H5PKeys, in file order — the PHP array_intersect_key of the parsed vars
// with the KEYS list, which preserves the parsed file's order.
func h5pFilterEntries(contents string) []h5pEnvEntry {
	allowed := make(map[string]bool, len(H5PKeys))
	for _, key := range H5PKeys {
		allowed[key] = true
	}

	var entries []h5pEnvEntry
	for _, entry := range parseDotenv(contents) {
		if allowed[entry.Key] {
			entries = append(entries, entry)
		}
	}

	return entries
}

// parseDotenv parses the subset of dotenv files the H5P service writes and
// reads (api/h5p/src/tenancy/dotenv.ts documents the same subset): KEY=VALUE
// lines, an optional "export " prefix, blank lines and "#" comments,
// single-quoted (literal) and double-quoted values with the \n \r \t \" \\ \$
// escapes, and inline " #" comments on unquoted values. Later keys replace
// earlier ones in place. It is the hand-written counterpart of the PHP
// Dotenv::parse (vlucas/phpdotenv); see port/packages/tenancy/deviations.md.
func parseDotenv(contents string) []h5pEnvEntry {
	var entries []h5pEnvEntry
	index := map[string]int{}

	for line := range strings.SplitSeq(strings.ReplaceAll(contents, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))

		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}

		key := strings.TrimSpace(trimmed[:eq])
		if key == "" {
			continue
		}

		value := unquoteDotenvValue(strings.TrimSpace(trimmed[eq+1:]))

		if at, ok := index[key]; ok {
			entries[at].Value = value

			continue
		}

		index[key] = len(entries)
		entries = append(entries, h5pEnvEntry{Key: key, Value: value})
	}

	return entries
}

// unquoteDotenvValue strips the quotes of a dotenv value and resolves its
// escapes: a double-quoted value resolves \n \r \t and leaves \" \\ \$ and
// any other escaped character as the character itself, a single-quoted value
// is literal, and an unquoted value loses a trailing inline " #" comment.
func unquoteDotenvValue(raw string) string {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return unescapeDoubleQuoted(raw[1 : len(raw)-1])
	}

	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return raw[1 : len(raw)-1]
	}

	if hash := strings.Index(raw, " #"); hash >= 0 {
		raw = raw[:hash]
	}

	return strings.TrimSpace(raw)
}

// unescapeDoubleQuoted resolves the escape sequences of a double-quoted
// dotenv value: \n \r \t become the control characters, \" \\ \$ become the
// character itself, and any other backslash sequence is kept as it is — the
// escapes the H5P service's parser handles (api/h5p/src/tenancy/dotenv.ts).
func unescapeDoubleQuoted(body string) string {
	var builder strings.Builder
	builder.Grow(len(body))

	for i := 0; i < len(body); i++ {
		ch := body[i]
		if ch != '\\' || i+1 >= len(body) {
			builder.WriteByte(ch)

			continue
		}

		i++
		switch body[i] {
		case 'n':
			builder.WriteByte('\n')
		case 'r':
			builder.WriteByte('\r')
		case 't':
			builder.WriteByte('\t')
		case '"', '\\', '$':
			builder.WriteByte(body[i])
		default:
			// an escape the service's parser leaves alone stays as it is
			builder.WriteByte('\\')
			builder.WriteByte(body[i])
		}
	}

	return builder.String()
}

// h5pPlainToken matches the dotenv values that need no quoting: letters,
// digits and the characters ._: /@+-. It is the PHP exporter's own inline
// pattern, stricter than the TenantNaming one (no "=" and no ",").
var h5pPlainToken = regexp.MustCompile(`^[A-Za-z0-9_.:/@+-]+$`)

// h5pQuote quotes a value for a dotenv file when it is not a plain token,
// the PHP H5PServiceConfigExporter::quote: backslashes, double quotes,
// newlines and dollar signs are escaped and the value wrapped in double
// quotes. The H5P service's parser handles the same escapes.
func h5pQuote(value string) string {
	if value == "" || h5pPlainToken.MatchString(value) {
		return value
	}

	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	escaped = strings.ReplaceAll(escaped, `$`, `\$`)

	return `"` + escaped + `"`
}

// writeEnv writes the filtered subset of the env file source into the export
// directory under name, the PHP writeEnv.
func (e *H5PServiceConfigExporter) writeEnv(name, source string) error {
	if info, err := os.Stat(source); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("Env file %s does not exist", source)
	}

	contents, err := os.ReadFile(source)
	if err != nil {
		return err
	}

	lines := make([]string, 0, len(H5PKeys))
	for _, entry := range h5pFilterEntries(string(contents)) {
		lines = append(lines, entry.Key+"="+h5pQuote(entry.Value))
	}

	return e.atomicPut(e.path(name), strings.Join(lines, "\n")+"\n")
}

// copyKey copies the Passport public key of storagePath into the export
// directory under target, the PHP copyKey. A missing key file is skipped.
func (e *H5PServiceConfigExporter) copyKey(storagePath, target string) error {
	source := filepath.Join(storagePath, PassportPublicKeyFile)

	if info, err := os.Stat(source); err != nil || !info.Mode().IsRegular() {
		// a missing key file is skipped, the PHP is_file check
		return nil
	}

	contents, err := os.ReadFile(source)
	if err != nil {
		return err
	}

	return e.atomicPut(e.path(filepath.Join(target, PassportPublicKeyFile)), string(contents))
}

// atomicPut writes contents to path through a temp file and a rename, so the
// service never reads a half-written file, the PHP atomicPut. A file that
// already holds the contents is left alone; the temp file is removed when
// the rename fails.
func (e *H5PServiceConfigExporter) atomicPut(path, contents string) error {
	if err := os.MkdirAll(filepath.Dir(path), h5pDirMode); err != nil {
		return err
	}

	if existing, err := os.ReadFile(path); err == nil && string(existing) == contents {
		return nil
	}

	temp := fmt.Sprintf("%s.tmp-%s", path, hex.EncodeToString(randomBytes(4)))

	if err := os.WriteFile(temp, []byte(contents), h5pFileMode); err != nil {
		return err
	}

	// the chmod defeats the umask, the PHP @chmod: its failure is suppressed
	// and the rename still runs
	_ = os.Chmod(temp, h5pFileMode)

	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)

		return fmt.Errorf("Cannot write %s", path)
	}

	e.handOver(path)

	return nil
}

// handOver gives the written file and its directories up to the export
// directory root to the owner and group of the platform storage directory,
// the PHP handOver: the export command usually runs as root, while the
// service reads the files through its storage group. A non-root process, an
// unreadable storage directory or a root-owned one skips the hand-over, and
// the chown errors stay suppressed, the PHP @.
func (e *H5PServiceConfigExporter) handOver(path string) {
	if os.Geteuid() != 0 {
		return
	}

	info, err := os.Stat(e.platformStorage)
	if err != nil {
		return
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}

	owner, group := stat.Uid, stat.Gid
	if owner == 0 {
		// the owner already is root
		return
	}

	root := strings.TrimRight(e.exportDir, "/")
	for item := path; strings.HasPrefix(item, root) && len(item) >= len(root); item = filepath.Dir(item) {
		_ = os.Chown(item, int(owner), int(group))

		if item == root {
			break
		}

		if next := filepath.Dir(item); next == item {
			// the file system root: stop rather than loop
			break
		}
	}
}

// path joins relative onto the export directory, the PHP path.
func (e *H5PServiceConfigExporter) path(relative string) string {
	return filepath.Join(strings.TrimRight(e.exportDir, "/"), relative)
}

// h5pHostPattern matches a valid host name: a lowercase letter or digit
// first, then lowercase letters, digits, dots and hyphens, at most 254
// characters in total, the PHP assertHost pattern.
var h5pHostPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)

// assertH5PHost rejects a host that could escape the export directory
// through the file name, the PHP assertHost.
func assertH5PHost(host string) error {
	if !h5pHostPattern.MatchString(host) || strings.Contains(host, "..") {
		return fmt.Errorf("Invalid host %s", host)
	}

	return nil
}