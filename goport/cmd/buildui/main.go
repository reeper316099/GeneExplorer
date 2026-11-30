// Command buildui bundles the TypeScript UI in ../src into goport/frontend/dist using esbuild's Go
// library, so building the app needs no Node or npm. 3Dmol comes from the vendored copy in uivendor/.
//
// Run from goport/: go run ./cmd/buildui
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/reeper316099/GeneExplorer/goport/internal/webguard"
)

// workerURL is the worker reference in align-client.ts; the bundle serves the worker next to it.
const (
	workerSource = "new URL('../workers/align.worker.ts', import.meta.url)"
	workerBuilt  = "new URL('./align.worker.js', import.meta.url)"
)

// main parses flags, builds, and prints a size summary.
func main() {
	root := flag.String("root", "..", "repository root (holds src/)")
	out := flag.String("out", "frontend/dist", "output directory")
	vendor := flag.String("vendor", "uivendor", "vendored UI libraries")
	flag.Parse()
	start := time.Now()
	if err := build(*root, *out, *vendor); err != nil {
		fmt.Fprintln(os.Stderr, "buildui:", err)
		os.Exit(1)
	}
	total, err := dirSize(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "buildui:", err)
		os.Exit(1)
	}
	fmt.Printf("buildui ok: %s, %.1f KB in %s\n", *out, float64(total)/1024, time.Since(start).Round(time.Millisecond))
}

// build cleans the output folder, bundles the app and the worker, and writes index.html.
func build(root, out, vendor string) error {
	src := filepath.Join(root, "src")
	threeDmol, err := filepath.Abs(filepath.Join(vendor, "3dmol", "3Dmol.es6-min.js"))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	assets := filepath.Join(out, "assets")
	common := api.BuildOptions{
		Bundle:            true,
		Write:             true,
		Format:            api.FormatESModule,
		Platform:          api.PlatformBrowser,
		Engines:           []api.Engine{{Name: api.EngineSafari, Version: "16"}, {Name: api.EngineChrome, Version: "120"}},
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		LegalComments:     api.LegalCommentsExternal,
		Loader:            map[string]api.Loader{".woff2": api.LoaderFile, ".png": api.LoaderFile, ".svg": api.LoaderFile},
		LogLevel:          api.LogLevelWarning,
	}

	app := common
	app.EntryPoints = []string{filepath.Join(src, "main.ts")}
	app.Outdir = assets
	app.Splitting = true // 3Dmol is loaded on demand into its own chunk
	app.EntryNames = "[name]"
	app.ChunkNames = "chunk-[hash]"
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	app.Plugins = []api.Plugin{goModulesPlugin(srcAbs), vendorPlugin(map[string]string{"3dmol": threeDmol}), workerPlugin()}
	if err := run(app); err != nil {
		return err
	}

	worker := common
	worker.EntryPoints = []string{filepath.Join(src, "workers", "align.worker.ts")}
	worker.Outfile = filepath.Join(assets, "align.worker.js")
	if err := run(worker); err != nil {
		return err
	}
	return writeIndex(filepath.Join(src, "index.html"), filepath.Join(out, "index.html"))
}

// run executes one esbuild build and turns its messages into an error.
func run(o api.BuildOptions) error {
	r := api.Build(o)
	if len(r.Errors) == 0 {
		return nil
	}
	msgs := api.FormatMessages(r.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
	return errors.New(strings.Join(msgs, "\n"))
}

// goModules are the UI modules the Go app replaces with Go-backed versions of the same functions:
// the data layer, gene lookup, the panel loaders, and the comparison and overlay all run in Go.
var goModules = map[string]string{
	"api/client.ts":   "platform/go/client.ts",
	"core/resolve.ts": "platform/go/resolve.ts",
	"core/loaders.ts": "platform/go/loaders.ts",
	"ui/compute.ts":   "platform/go/compute.ts",
}

// goModulesPlugin points imports of the modules in goModules at their Go-backed versions.
func goModulesPlugin(src string) api.Plugin {
	swap := map[string]string{}
	for from, to := range goModules {
		swap[filepath.Join(src, from)] = filepath.Join(src, to)
	}
	return api.Plugin{Name: "go-modules", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^\.\.?/`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			target := filepath.Join(a.ResolveDir, a.Path)
			if filepath.Ext(target) == "" {
				target += ".ts"
			}
			if to, ok := swap[target]; ok && a.Importer != to {
				return api.OnResolveResult{Path: to}, nil
			}
			return api.OnResolveResult{}, nil
		})
	}}
}

// vendorPlugin resolves bare imports ("3dmol") to the vendored files, and fails the build
// for any other bare import, so the UI build can never quietly start reading node_modules.
func vendorPlugin(files map[string]string) api.Plugin {
	return api.Plugin{Name: "vendor", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^[^./]`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if f, ok := files[a.Path]; ok {
				return api.OnResolveResult{Path: f}, nil
			}
			if strings.HasPrefix(a.Importer, filepath.Dir(files["3dmol"])) {
				return api.OnResolveResult{}, nil // inside a vendored file: let esbuild handle it
			}
			return api.OnResolveResult{}, fmt.Errorf("bare import %q is not vendored in goport/uivendor", a.Path)
		})
	}}
}

// workerPlugin points the alignment worker URL at the separately built worker file. Temporary: the
// aligner moves to Go in phase G3 and the worker goes away.
func workerPlugin() api.Plugin {
	return api.Plugin{Name: "worker", Setup: func(b api.PluginBuild) {
		b.OnLoad(api.OnLoadOptions{Filter: `align-client\.ts$`}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			raw, err := os.ReadFile(a.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			text := string(raw)
			if !strings.Contains(text, workerSource) {
				return api.OnLoadResult{}, fmt.Errorf("%s: worker URL not found; update cmd/buildui", a.Path)
			}
			text = strings.Replace(text, workerSource, workerBuilt, 1)
			return api.OnLoadResult{Contents: &text, Loader: api.LoaderTS}, nil
		})
	}}
}

// writeIndex copies index.html, swapping the TypeScript entry for the built script and stylesheet.
func writeIndex(from, to string) error {
	raw, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	const entry = `<script type="module" src="./main.ts"></script>`
	html := string(raw)
	if !strings.Contains(html, entry) {
		return fmt.Errorf("%s: entry script tag not found", from)
	}
	if !strings.Contains(html, "</head>") {
		return fmt.Errorf("%s: </head> not found", from)
	}
	html = strings.Replace(html, entry, `<script type="module" src="./assets/main.js"></script>`, 1)
	head := `  <meta http-equiv="Content-Security-Policy" content="` + webguard.MetaCSP() + `" />` + "\n" +
		`    <link rel="stylesheet" href="./assets/main.css" />` + "\n  </head>"
	html = strings.Replace(html, "</head>", head, 1)
	return os.WriteFile(to, []byte(html), 0o644)
}

// dirSize sums file sizes under dir.
func dirSize(dir string) (int64, error) {
	var total int64
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		files = append(files, p)
		return nil
	})
	sort.Strings(files)
	return total, err
}
