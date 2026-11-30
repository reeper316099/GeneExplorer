package winstate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTripAndFallbacks(t *testing.T) {
	dir := t.TempDir()
	f := Path(dir)
	if s := Load(f); s != Default() {
		t.Fatalf("missing file: %+v", s)
	}
	x, y := 40, -20
	want := State{X: &x, Y: &y, Width: 1500, Height: 900, Maximized: true}
	if err := Save(f, want); err != nil {
		t.Fatal(err)
	}
	got := Load(f)
	if got.Width != 1500 || got.Height != 900 || !got.Maximized || *got.X != 40 || *got.Y != -20 {
		t.Fatalf("%+v", got)
	}
	bad := []string{"{", `{"width":100,"height":900}`, `{"width":1500,"height":99999}`, `[]`}
	for _, b := range bad {
		_ = os.WriteFile(f, []byte(b), 0o600)
		if s := Load(f); s != Default() {
			t.Errorf("%q gave %+v", b, s)
		}
	}
	_ = os.WriteFile(f, []byte(`{"x":5,"width":1500,"height":900}`), 0o600)
	if s := Load(f); s.X != nil || s.Width != 1500 {
		t.Errorf("half a position kept: %+v", s)
	}
	_ = os.WriteFile(f, []byte(`{"x":5,"y":999999,"width":1500,"height":900}`), 0o600)
	if s := Load(f); s.X != nil {
		t.Errorf("off-screen position kept: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "window-state.json.tmp")); !os.IsNotExist(err) {
		t.Error("temp file left behind")
	}
}
