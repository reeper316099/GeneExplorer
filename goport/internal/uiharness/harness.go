//go:build testmode

// Package uiharness is a TEST-ONLY stand-in for the Wails window: it serves the built UI over HTTP on
// localhost and answers window.go.bridge.Bridge.* calls by calling the real Go bridge, the same way
// `wails dev` does. API requests are answered from the recorded fixtures. Events (alignment progress,
// menu commands) reach the page over a server-sent event stream. It lets the UI be driven from a
// headless browser, so tests never open a native window (which on macOS always takes focus).
package uiharness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// harnessJS stands in for the Wails runtime: Bridge.<Method>(...) POSTs to /call, and events arrive
// from /events.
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
  const emit = (name, data) => (listeners[name] || []).forEach((cb) => cb(...data));
  window.__harnessEmit = (name, ...data) => emit(name, data);
  const es = new EventSource('/events');
  es.onmessage = (e) => { const m = JSON.parse(e.data); emit(m.name, m.data); };
})();
`

// Options configure a harness.
type Options struct {
	Dist      string                 // built UI (goport/frontend/dist)
	Fixtures  string                 // recorded API responses (tests/fixtures/api)
	DataDir   string                 // cache, saved genes and saved files live here
	RateLimit *testmode.RateLimitSim // optional: answer some requests with HTTP 429 first
}

// Harness is a running stand-in for the app window.
type Harness struct {
	Handler http.Handler
	Bridge  *bridge.Bridge
	Net     *netclient.Client
	Cache   *cache.Cache
	SaveDir string // files the UI saves land here, without a dialog
	desk    *desktop
}

// desktop is the headless stand-in for dialogs, printing and the system browser.
type desktop struct {
	mu      sync.Mutex
	opened  []string
	prints  int
	clients map[chan []byte]bool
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
}

// Print records that the print dialog would have opened.
func (d *desktop) Print() {
	d.mu.Lock()
	d.prints++
	d.mu.Unlock()
}

// Progress sends alignment progress to the page, as Wails events do.
func (d *desktop) Progress(jobID string, fraction float64) {
	d.emit("align:progress", jobID, fraction)
}

// emit sends one event to every connected page.
func (d *desktop) emit(name string, data ...any) {
	msg, err := json.Marshal(struct {
		Name string `json:"name"`
		Data []any  `json:"data"`
	}{name, data})
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for c := range d.clients {
		select {
		case c <- msg:
		default: // a slow page misses an event rather than blocking the bridge
		}
	}
}

// New builds a harness over the recorded fixtures.
func New(o Options) (*Harness, error) {
	c, err := cache.Open(cache.Options{Dir: filepath.Join(o.DataDir, "cache"), MaxBytes: 500 << 20, MaxEntryBytes: 50 << 20})
	if err != nil {
		return nil, err
	}
	doer, err := testmode.FixtureDoer(o.Fixtures, o.RateLimit)
	if err != nil {
		return nil, err
	}
	nc := netclient.New(netclient.Options{Doer: doer, Cache: c, UserAgent: "GeneExplorer/harness"})
	saveDir := filepath.Join(o.DataDir, "saved-files")
	if err := os.MkdirAll(saveDir, 0o700); err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(o.DataDir, "saved-genes"))
	if err != nil {
		return nil, err
	}
	dash, err := dashboard.New(st, nil, nil)
	if err != nil {
		return nil, err
	}
	d := &desktop{clients: map[chan []byte]bool{}}
	b := bridge.New(nc, c, dash, d, bridge.AppInfo{
		Name: "GeneExplorer", Version: "harness", Runtime: "uiharness (test harness)", Platform: "test", UserAgent: "GeneExplorer/harness",
	}, saveDir)
	h := &Harness{Bridge: b, Net: nc, Cache: c, SaveDir: saveDir, desk: d}

	mux := http.NewServeMux()
	mux.HandleFunc("/harness.js", func(w http.ResponseWriter, _ *http.Request) {
		names, _ := json.Marshal(methodNames(b))
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprintf(w, harnessJS, names)
	})
	mux.HandleFunc("/call/", func(w http.ResponseWriter, r *http.Request) { handleCall(w, r, b) })
	mux.HandleFunc("/events", d.serveEvents)
	// A browser asks for /favicon.ico by itself (the Wails window does not); answer "no content".
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			raw, err := os.ReadFile(filepath.Join(o.Dist, "index.html"))
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			html := strings.Replace(string(raw), `<script type="module"`, `<script src="/harness.js"></script>`+"\n    "+`<script type="module"`, 1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, html)
			return
		}
		http.FileServer(http.Dir(o.Dist)).ServeHTTP(w, r)
	})
	h.Handler = webguard.Middleware(mux)
	return h, nil
}

// Emit sends an event to the page (a menu command, for example), as the Wails runtime would.
func (h *Harness) Emit(name string, data ...any) { h.desk.emit(name, data...) }

// Opened lists the links the UI asked to open in the system browser.
func (h *Harness) Opened() []string {
	h.desk.mu.Lock()
	defer h.desk.mu.Unlock()
	return append([]string{}, h.desk.opened...)
}

// Prints counts how often the print dialog would have opened.
func (h *Harness) Prints() int {
	h.desk.mu.Lock()
	defer h.desk.mu.Unlock()
	return h.desk.prints
}

// Connected reports how many pages are listening for events.
func (h *Harness) Connected() int {
	h.desk.mu.Lock()
	defer h.desk.mu.Unlock()
	return len(h.desk.clients)
}

// serveEvents streams events to one page until it goes away.
func (d *desktop) serveEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	c := make(chan []byte, 64)
	d.mu.Lock()
	d.clients[c] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.clients, c)
		d.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-c:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			fl.Flush()
		}
	}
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
