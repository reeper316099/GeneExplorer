// GeneExplorer (Go version): a Wails desktop app. Go does all networking, caching and file access;
// the UI in frontend/dist (built from ../src by cmd/buildui) talks to Go only through the bridge.
package main

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"github.com/reeper316099/GeneExplorer/goport/internal/bridge"
	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
	"github.com/reeper316099/GeneExplorer/goport/internal/testmode"
	"github.com/reeper316099/GeneExplorer/goport/internal/webguard"
	"github.com/reeper316099/GeneExplorer/goport/internal/winstate"
)

//go:embed all:frontend/dist
var assets embed.FS

// version is set at build time with -ldflags "-X main.version=…".
var version = "0.2.0"

// wailsVersion is the Wails release in go.mod (shown on the About page).
const wailsVersion = "2.17.1"

// MB is a megabyte.
const MB = 1 << 20

// main starts the app and reports a startup failure on stderr.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "GeneExplorer:", err)
		os.Exit(1)
	}
}

// appDataDir is the per-user folder for the cache, saved genes and window state. Separate from the Electron
// app's folder so the two versions never touch each other's files.
func appDataDir(ts testmode.Settings) (string, error) {
	if ts.Enabled && ts.DataDir != "" {
		return ts.DataDir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "GeneExplorerGo"), nil
}

// run wires the parts together and opens the window.
func run() error {
	ts := testmode.Read(os.Getenv)
	dataDir, err := appDataDir(ts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	c, err := cache.Open(cache.Options{Dir: filepath.Join(dataDir, "cache"), MaxBytes: 500 * MB, MaxEntryBytes: 50 * MB})
	if err != nil {
		return err
	}
	doer := netclient.NewHTTPDoer()
	if ts.Enabled {
		if doer, err = testmode.FixtureDoer(ts.FixturesDir, ts.RateLimit); err != nil {
			return err
		}
	}
	userAgent := "GeneExplorer/" + version // generic client name and version only; never personal data
	nc := netclient.New(netclient.Options{Doer: doer, Cache: c, UserAgent: userAgent})

	sh := &shell{net: nc, cache: c, stateFile: winstate.Path(dataDir), state: winstate.Load(winstate.Path(dataDir))}
	info := bridge.AppInfo{
		Name: "GeneExplorer", Version: version,
		Runtime:  fmt.Sprintf("Wails %s · %s", wailsVersion, goruntime.Version()),
		Platform: goruntime.GOOS, UserAgent: userAgent,
	}
	st, err := store.Open(filepath.Join(dataDir, "saved"))
	if err != nil {
		return err
	}
	dash, err := dashboard.New(st, nil, nil)
	if err != nil {
		return err
	}
	b := bridge.New(nc, c, dash, sh, info, ts.SaveDir)

	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return err
	}
	return wails.Run(&options.App{
		Title:                    "GeneExplorer",
		Width:                    sh.state.Width,
		Height:                   sh.state.Height,
		MinWidth:                 winstate.MinWidth,
		MinHeight:                winstate.MinHeight,
		StartHidden:              ts.Background,
		AssetServer:              &assetserver.Options{Assets: dist, Middleware: webguard.Middleware},
		Menu:                     sh.menu(),
		OnStartup:                sh.startup,
		OnBeforeClose:            sh.beforeClose,
		Bind:                     []interface{}{b}, // Wails' own API type; the bound methods are fully typed
		EnableDefaultContextMenu: false,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "io.github.reeper316099.geneexplorer.go",
			OnSecondInstanceLaunch: sh.secondInstance,
		},
		Mac: &mac.Options{About: &mac.AboutInfo{
			Title:   "GeneExplorer " + version,
			Message: "Gene explorer for any species. Data from UniProt, NCBI, AlphaFold and OrthoDB.",
		}},
	})
}
