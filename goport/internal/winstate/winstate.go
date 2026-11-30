// Package winstate remembers the window's size and position between runs. A missing or damaged file
// falls back to the defaults.
package winstate

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Defaults and limits, matching the Electron app.
const (
	DefaultWidth  = 1360
	DefaultHeight = 860
	MinWidth      = 1200
	MinHeight     = 760
	maxSide       = 20000
)

// State is the remembered window geometry.
type State struct {
	X         *int `json:"x,omitempty"`
	Y         *int `json:"y,omitempty"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized,omitempty"`
}

// Default is the first-run geometry.
func Default() State { return State{Width: DefaultWidth, Height: DefaultHeight} }

// Load reads the file; anything missing, unreadable or out of range gives the defaults.
func Load(file string) State {
	raw, err := os.ReadFile(file)
	if err != nil {
		return Default()
	}
	var s State
	if json.Unmarshal(raw, &s) != nil || s.Width < MinWidth || s.Height < MinHeight || s.Width > maxSide || s.Height > maxSide {
		return Default()
	}
	if (s.X == nil) != (s.Y == nil) || (s.X != nil && (abs(*s.X) > maxSide || abs(*s.Y) > maxSide)) {
		s.X, s.Y = nil, nil
	}
	return s
}

// abs is the absolute value of an int.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Save writes the file atomically (temp file, then rename).
func Save(file string, s State) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Path is where the state file lives inside the app's data folder.
func Path(dataDir string) string { return filepath.Join(dataDir, "window-state.json") }
