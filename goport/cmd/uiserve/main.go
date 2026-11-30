//go:build testmode

// Command uiserve is a TEST-ONLY harness: it serves the built UI to an ordinary browser on localhost
// and answers window.go.bridge.Bridge.* calls by calling the real Go bridge over JSON, the same way
// `wails dev` does. All API requests are answered from the recorded fixtures. It exists so the UI can
// be checked without opening a native window (which on macOS always takes focus).
//
// Run from goport/: go run -tags testmode ./cmd/uiserve -addr 127.0.0.1:34199
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/reeper316099/GeneExplorer/goport/internal/bridge"
	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
	"github.com/reeper316099/GeneExplorer/goport/internal/testmode"
	"github.com/reeper316099/GeneExplorer/goport/internal/webguard"
)

// harnessJS stands in for the Wails runtime: window.go.bridge.Bridge.<Method>(...) POSTs to /call.
const harnessJS = `(() => {
  const call = (m, args) => fetch('/call/' + m, { method: 'POST', body: JSON.stringify(args) }).then(async (r) => {
    if (!r.ok) throw new Error(await r.text());
    return r.json();
  });
  const methods = %s;
  const b = {};
  for (const m of methods) b[m] = (...a) => call(m, a);
  window.go = { bridge: { Bridge: b } };
  const listeners = {};
  window.runtime = {
    EventsOn(name, cb) { (listeners[name] ||= []).push(cb); return () => { listeners[name] = listeners[name].filter((x) => x !== cb); }; },
  };
  window.__harnessEmit = (name, ...data) => (listeners[name] || []).forEach((cb) => cb(...data));
})();
`

// desktop is the headless stand-in for dialogs and the system browser.
type desktop struct {
	mu     sync.Mutex
	opened []string
}

// SaveDialog is never reached: the harness always uses a save folder.
func (d *desktop) SaveDialog(string, []bridge.FileFilter) (string, error) {
	return "", errors.New("no dialogs in the harness")
}

// OpenURL records the link instead of opening a browser.
func (d *desktop) OpenURL(u string) {
	d.mu.Lock()
	d.opened = append(d.opened, u)
	d.mu.Unlock()
	log.Printf("open external: %s", u)
}

// Progress is dropped in the harness (no event channel to the browser).
func (d *desktop) Progress(string, float64) {}

// main starts the harness server.
func main() {
	addr := flag.String("addr", "127.0.0.1:34199", "listen address (localhost only)")
	dist := flag.String("dist", "frontend/dist", "built UI")
	fixtures := flag.String("fixtures", filepath.Join("..", "tests", "fixtures", "api"), "recorded API responses")
	flag.Parse()
	if !strings.HasPrefix(*addr, "127.0.0.1:") {
		log.Fatal("uiserve only listens on 127.0.0.1")
	}
	tmp, err := os.MkdirTemp("", "ge-uiserve-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	c, err := cache.Open(cache.Options{Dir: filepath.Join(tmp, "cache"), MaxBytes: 500 << 20, MaxEntryBytes: 50 << 20})
	if err != nil {
		log.Fatal(err)
	}
	doer, err := testmode.FixtureDoer(*fixtures, testmode.Read(os.Getenv).RateLimit)
	if err != nil {
		log.Fatal(err)
	}
	nc := netclient.New(netclient.Options{Doer: doer, Cache: c, UserAgent: "GeneExplorer/harness"})
	saveDir := filepath.Join(tmp, "saved")
	_ = os.MkdirAll(saveDir, 0o700)
	st, err := store.Open(filepath.Join(tmp, "saved-genes"))
	if err != nil {
		log.Fatal(err)
	}
	dash, err := dashboard.New(st, nil, nil)
	if err != nil {
		log.Fatal(err)
	}
	b := bridge.New(nc, c, dash, &desktop{}, bridge.AppInfo{
		Name: "GeneExplorer", Version: "harness", Runtime: "uiserve (test harness)", Platform: "test", UserAgent: "GeneExplorer/harness",
	}, saveDir)

	mux := http.NewServeMux()
	mux.HandleFunc("/harness.js", func(w http.ResponseWriter, _ *http.Request) {
		names, _ := json.Marshal(methodNames(b))
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprintf(w, harnessJS, names)
	})
	mux.HandleFunc("/call/", func(w http.ResponseWriter, r *http.Request) { handleCall(w, r, b) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			raw, err := os.ReadFile(filepath.Join(*dist, "index.html"))
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			html := strings.Replace(string(raw), `<script type="module"`, `<script src="/harness.js"></script>`+"\n    "+`<script type="module"`, 1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, html)
			return
		}
		http.FileServer(http.Dir(*dist)).ServeHTTP(w, r)
	})
	log.Printf("uiserve: http://%s (fixtures from %s)", *addr, *fixtures)
	log.Fatal(http.ListenAndServe(*addr, webguard.Middleware(mux)))
}

// methodNames lists the bridge's exported methods.
func methodNames(b *bridge.Bridge) []string {
	t := reflect.TypeOf(b)
	out := make([]string, t.NumMethod())
	for i := range out {
		out[i] = t.Method(i).Name
	}
	return out
}

// handleCall decodes the JSON argument list into the method's parameter types and calls it, like Wails.
func handleCall(w http.ResponseWriter, r *http.Request, b *bridge.Bridge) {
	name := strings.TrimPrefix(r.URL.Path, "/call/")
	m := reflect.ValueOf(b).MethodByName(name)
	if r.Method != http.MethodPost || !m.IsValid() {
		http.Error(w, "unknown method", http.StatusNotFound)
		return
	}
	var raw []json.RawMessage
	if err := json.NewDecoder(io.LimitReader(r.Body, 200<<20)).Decode(&raw); err != nil || len(raw) != m.Type().NumIn() {
		http.Error(w, "bad arguments", http.StatusBadRequest)
		return
	}
	args := make([]reflect.Value, len(raw))
	for i, a := range raw {
		p := reflect.New(m.Type().In(i))
		if err := json.Unmarshal(a, p.Interface()); err != nil {
			http.Error(w, "bad argument: "+err.Error(), http.StatusBadRequest)
			return
		}
		args[i] = p.Elem()
	}
	out := m.Call(args)
	w.Header().Set("Content-Type", "application/json")
	if len(out) == 0 {
		_, _ = io.WriteString(w, "null")
		return
	}
	_ = json.NewEncoder(w).Encode(out[0].Interface())
}
