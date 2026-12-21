package commands

import (
	"context"
	"os"
	"path/filepath"

	"go.laravel.com/console"

	"app/compat"
)

// ConvertLang turns the PHP language files into the JSON files compat.T
// reads: go run . lang:convert [api-root] [out-dir]. The api root defaults
// to the repository's api directory, found by walking up from the working
// directory; the output directory defaults to lang beneath it. The
// unparseable files, if any, print at the end.
type ConvertLang struct{}

func (ConvertLang) Name() string { return "lang:convert" }
func (ConvertLang) Description() string {
	return "Convert the PHP language files to api-go/lang/<locale>.json"
}

func (ConvertLang) Run(ctx context.Context, c *console.Console) error {
	apiRoot, outDir := "../api", "lang"

	args := c.Args
	if len(args) > 0 && args[0] != "" {
		apiRoot = args[0]
	}
	if len(args) > 1 && args[1] != "" {
		outDir = args[1]
	}

	if _, err := os.Stat(filepath.Join(apiRoot, "resources", "lang")); err != nil {
		found := findAPIRoot()
		if found == "" {
			c.Errorf("No PHP language files under %s; pass the api root as the first argument.", apiRoot)

			return console.Exit(1)
		}
		apiRoot = found
	}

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
// ancestor that holds the PHP application's language files.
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
