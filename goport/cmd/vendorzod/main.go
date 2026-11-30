// Command vendorzod writes a single-file ES module copy of zod (MIT) into uivendor/zod, so building
// the UI needs no node_modules. It only has to be re-run when the zod version changes, and it goes
// away in phase G4, when response checking moves from the UI to Go.
//
// Run from goport/ (needs ../node_modules/zod once): go run ./cmd/vendorzod
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// main bundles zod and copies its licence.
func main() {
	if err := run(filepath.Join("..", "node_modules", "zod"), filepath.Join("uivendor", "zod")); err != nil {
		fmt.Fprintln(os.Stderr, "vendorzod:", err)
		os.Exit(1)
	}
}

// run bundles the package's main entry into one minified ES module.
func run(pkg, out string) error {
	raw, err := os.ReadFile(filepath.Join(pkg, "package.json"))
	if err != nil {
		return err
	}
	var meta struct {
		Version string `json:"version"`
		License string `json:"license"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	stdin := `export * from "zod";`
	r := api.Build(api.BuildOptions{
		Stdin:            &api.StdinOptions{Contents: stdin, ResolveDir: filepath.Dir(pkg), Loader: api.LoaderJS},
		NodePaths:        []string{filepath.Dir(pkg)},
		Bundle:           true,
		Write:            true,
		Format:           api.FormatESModule,
		Outfile:          filepath.Join(out, "zod.mjs"),
		MinifySyntax:     true,
		MinifyWhitespace: true,
		LegalComments:    api.LegalCommentsEndOfFile,
		Banner:           map[string]string{"js": fmt.Sprintf("/* zod %s (%s), bundled by goport/cmd/vendorzod */", meta.Version, meta.License)},
	})
	if len(r.Errors) > 0 {
		return errors.New(strings.Join(api.FormatMessages(r.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage}), "\n"))
	}
	licence, err := os.ReadFile(filepath.Join(pkg, "LICENSE"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "LICENSE"), licence, 0o644)
}
