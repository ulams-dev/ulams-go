package translations

import (
	"context"
	"os"
	"path/filepath"

	"go.laravel.com/console"

	"app/compat"
)

// MergeTranslationsOfPermissions is the Go port of
// Ulams\Translations\Console\Command\MergeTranslationsOfPermissionsCommand
// (api/packages/translations/src/Console/Command/MergeTranslationsOfPermissionsCommand.php).
//
// The PHP command is a synchronous artisan command
// (translations:merge-permissions): it reads the permissions translations of
// every registered translation namespace and merges them into per-language
// PHP files under ulams_translations.lang_path. It is in-process — no queue,
// no ShouldQueue, no afterResponse dispatch — so the Go command runs inline
// too.
//
// In Go the language files are already converted: the lang:convert command
// (api-go/commands/lang.go, which calls compat.ConvertLang) turns
// api/resources/lang and every api/packages/*/resources/lang into the flat
// api-go/lang/<locale>.json files compat.T reads, and the six
// permissions.translation_* keys of this package are already there. So the
// Go command is a thin wrapper that regenerates those files: a full
// lang:convert run over the PHP application's language directories, writing
// into the directory compat reads (compat.LangDir()). Every permission label
// from every package therefore lands in api-go/lang/<locale>.json, which is
// the observable outcome the PHP command produces. See
// port/packages/translations/deviations.md for the decision.
type MergeTranslationsOfPermissions struct{}

func (*MergeTranslationsOfPermissions) Name() string { return "translations:merge-permissions" }
func (*MergeTranslationsOfPermissions) Description() string {
	return "Create files with translations of permissions from other packages"
}

// Run regenerates the merged language files. It is a full lang:convert run
// over the PHP application's language directories, writing into the
// directory compat reads, so every permission label from every package ends
// up in the lang files.
func (*MergeTranslationsOfPermissions) Run(ctx context.Context, c *console.Console) error {
	apiRoot := findAPIRoot()
	if apiRoot == "" {
		c.Errorf("No PHP language files found; run from inside the repository.")

		return console.Exit(1)
	}

	outDir := compat.LangDir()

	written, unparseable, err := compat.ConvertLang(apiRoot, outDir)
	if err != nil {
		return err
	}

	c.Successf("Wrote %d language files to %s.", len(written), outDir)
	for _, locale := range written {
		c.Line("  " + locale)
	}

	for _, file := range unparseable {
		c.Warnf("Could not parse %s.", file)
	}

	return nil
}

// findAPIRoot walks up from the working directory and returns the first
// ancestor that holds the PHP application's language files, the way the
// lang:convert command locates its input.
func findAPIRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}

	for range 8 {
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent

		if _, err := os.Stat(filepath.Join(dir, "api", "resources", "lang")); err == nil {
			return filepath.Join(dir, "api")
		}
	}

	return ""
}