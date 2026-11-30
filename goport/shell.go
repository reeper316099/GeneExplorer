package main

import (
	"context"
	"fmt"
	goruntime "runtime"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/reeper316099/GeneExplorer/goport/internal/bridge"
	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/winstate"
)

// repoURL is the project page opened from the Help menu.
const repoURL = "https://github.com/reeper316099/GeneExplorer"

// shell is the window-system side: menu, dialogs, window state. It implements bridge.Desktop.
type shell struct {
	ctx       context.Context
	net       *netclient.Client
	cache     *cache.Cache
	stateFile string
	state     winstate.State
}

// startup keeps the Wails context and restores the window position.
func (s *shell) startup(ctx context.Context) {
	s.ctx = ctx
	if s.state.X != nil && s.state.Y != nil {
		runtime.WindowSetPosition(ctx, *s.state.X, *s.state.Y)
	}
	if s.state.Maximized {
		runtime.WindowMaximise(ctx)
	}
}

// beforeClose saves the window geometry. Returning false lets the window close.
func (s *shell) beforeClose(ctx context.Context) bool {
	st := s.state
	st.Maximized = runtime.WindowIsMaximised(ctx)
	if !st.Maximized { // a maximised window keeps the last normal size for next time
		w, h := runtime.WindowGetSize(ctx)
		x, y := runtime.WindowGetPosition(ctx)
		st.Width, st.Height, st.X, st.Y = w, h, &x, &y
	}
	_ = winstate.Save(s.stateFile, st) // losing the window position is not worth blocking quit
	return false
}

// secondInstance brings the existing window forward when the app is launched again.
func (s *shell) secondInstance(options.SecondInstanceData) {
	runtime.WindowUnminimise(s.ctx)
	runtime.Show(s.ctx)
}

// SaveDialog shows the native Save dialog; "" means cancelled.
func (s *shell) SaveDialog(name string, filters []bridge.FileFilter) (string, error) {
	var ff []runtime.FileFilter
	for _, f := range filters {
		pats := make([]string, len(f.Extensions))
		for i, e := range f.Extensions {
			pats[i] = "*." + e
		}
		ff = append(ff, runtime.FileFilter{DisplayName: fmt.Sprintf("%s (%s)", f.Name, strings.Join(pats, ", ")), Pattern: strings.Join(pats, ";")})
	}
	return runtime.SaveFileDialog(s.ctx, runtime.SaveDialogOptions{DefaultFilename: name, Filters: ff})
}

// OpenURL opens a link that the bridge has already checked against the allowlist.
func (s *shell) OpenURL(url string) { runtime.BrowserOpenURL(s.ctx, url) }

// Print opens the system print dialog for the page.
func (s *shell) Print() { runtime.WindowPrint(s.ctx) }

// Progress forwards an alignment's progress to the UI.
func (s *shell) Progress(jobID string, fraction float64) {
	runtime.EventsEmit(s.ctx, "align:progress", jobID, fraction)
}

// send forwards a menu command to the UI.
func (s *shell) send(command string) func(*menu.CallbackData) {
	return func(*menu.CallbackData) { runtime.EventsEmit(s.ctx, "menu:command", command) }
}

// clearCacheWithConfirm asks, then deletes every cached item.
func (s *shell) clearCacheWithConfirm(*menu.CallbackData) {
	st := s.cache.Stats()
	choice, err := runtime.MessageDialog(s.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         "Clear cache",
		Message:       fmt.Sprintf("Delete %d cached items (%.1f MB)? Your saved genes are kept and still open offline; other lookups will use the network again.", st.Entries, float64(st.Bytes)/MB),
		Buttons:       []string{"Clear cache", "Cancel"},
		DefaultButton: "Cancel",
		CancelButton:  "Cancel",
	})
	if err == nil && choice == "Clear cache" {
		_ = s.cache.Clear()
	}
}

// menu builds the app menu and its shortcuts; every command is handled by the UI.
func (s *shell) menu() *menu.Menu {
	m := menu.NewMenu()
	isMac := goruntime.GOOS == "darwin"
	if isMac {
		m.Append(menu.AppMenu())
	}

	file := m.AddSubmenu("File")
	file.AddText("Export Report (Print / PDF)…", keys.CmdOrCtrl("p"), s.send("export-report"))
	file.AddText("Export Table (CSV)", nil, s.send("export-csv"))
	file.AddText("Export Sequences (FASTA)", nil, s.send("export-fasta"))
	file.AddText("Export Image (PNG)", nil, s.send("export-png"))
	file.AddSeparator()
	file.AddText("Focus Search", keys.CmdOrCtrl("k"), s.send("focus-search"))
	file.AddSeparator()
	if isMac {
		file.AddText("Close Window", keys.CmdOrCtrl("w"), func(*menu.CallbackData) { runtime.Quit(s.ctx) })
	} else {
		file.AddText("Quit", keys.CmdOrCtrl("q"), func(*menu.CallbackData) { runtime.Quit(s.ctx) })
	}

	m.Append(menu.EditMenu())

	view := m.AddSubmenu("View")
	view.AddText("Reload", keys.CmdOrCtrl("r"), func(*menu.CallbackData) { runtime.WindowReloadApp(s.ctx) })
	view.AddText("Toggle Dark Mode", keys.CmdOrCtrl("d"), s.send("toggle-dark"))
	view.AddCheckbox("Work Offline (use cache only)", false, nil, func(d *menu.CallbackData) {
		s.net.SetOffline(d.MenuItem.Checked)
	})
	view.AddSeparator()
	// Wails v2 has no zoom roles, so the UI zooms itself (CSS zoom) on these commands.
	view.AddText("Zoom In", keys.CmdOrCtrl("="), s.send("zoom-in"))
	view.AddText("Zoom Out", keys.CmdOrCtrl("-"), s.send("zoom-out"))
	view.AddText("Actual Size", keys.CmdOrCtrl("0"), s.send("zoom-reset"))
	view.AddSeparator()
	for n := 1; n <= 5; n++ {
		view.AddText(fmt.Sprintf("Tab %d", n), keys.CmdOrCtrl(fmt.Sprint(n)), s.send(fmt.Sprintf("tab-%d", n)))
	}
	view.AddSeparator()
	view.AddText("Back", keys.OptionOrAlt("left"), s.send("nav-back"))
	view.AddText("Forward", keys.OptionOrAlt("right"), s.send("nav-forward"))
	view.AddSeparator()
	view.AddText("Toggle Full Screen", keys.Combo("f", keys.CmdOrCtrlKey, keys.ControlKey), func(*menu.CallbackData) {
		if runtime.WindowIsFullscreen(s.ctx) {
			runtime.WindowUnfullscreen(s.ctx)
		} else {
			runtime.WindowFullscreen(s.ctx)
		}
	})

	if isMac {
		m.Append(menu.WindowMenu())
	}

	help := m.AddSubmenu("Help")
	help.AddText("About", nil, s.send("show-about"))
	help.AddText("Data sources", nil, s.send("show-sources"))
	help.AddText("Clear cache…", nil, s.clearCacheWithConfirm)
	help.AddSeparator()
	help.AddText("GitHub repository", nil, func(*menu.CallbackData) { runtime.BrowserOpenURL(s.ctx, repoURL) })
	help.AddText("Report an issue", nil, func(*menu.CallbackData) { runtime.BrowserOpenURL(s.ctx, repoURL+"/issues") })
	return m
}
