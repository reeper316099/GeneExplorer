// Package bridge is everything the UI may ask the Go side to do: the same functions the Electron
// preload exposed as window.geneExplorer (fetchJson, fetchText, cancel, cacheInfo, clearCache,
// saveFile, printPdf, openExternal, getAppInfo). Every argument from the UI is checked here before
// use, and every error goes back as data ({ok:false, error}), never as a thrown exception.
package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Limits on what the UI may send (the same limits as src/shared/schemas.ts).
const (
	maxRequestID  = 100
	maxURL        = 4096
	maxHeaders    = 20
	maxHeaderVal  = 1024
	maxBody       = 1_000_000
	maxSaveName   = 200
	maxSaveData   = 100_000_000
	maxFilters    = 10
	maxFilterName = 100
	maxExtensions = 10
	maxExtension  = 10
)

// FetchSpec is one fetch the UI asks for.
type FetchSpec struct {
	URL      string            `json:"url"`
	Method   string            `json:"method,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     *string           `json:"body,omitempty"`
	Priority string            `json:"priority,omitempty"`
}

// Payload is a fetched body plus its metadata. Data is parsed JSON for FetchJSON and a JSON string
// for FetchText.
type Payload struct {
	Data json.RawMessage `json:"data"`
	Meta netclient.Meta  `json:"meta"`
}

// FetchResult is {ok, value} or {ok, error}.
type FetchResult struct {
	OK    bool                `json:"ok"`
	Value *Payload            `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// CacheInfo feeds the status bar and the About page.
type CacheInfo struct {
	Stats  cache.Stats      `json:"stats"`
	Status netclient.Status `json:"status"`
}

// StatsResult is the result of ClearCache.
type StatsResult struct {
	OK    bool                `json:"ok"`
	Value *cache.Stats        `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// FileFilter is one entry of the save dialog's file-type list.
type FileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// SaveFileSpec is a file the UI wants saved through the native dialog.
type SaveFileSpec struct {
	SuggestedName string       `json:"suggestedName"`
	Data          string       `json:"data"`
	Encoding      string       `json:"encoding"` // "utf8" or "base64"
	Filters       []FileFilter `json:"filters"`
}

// Saved says where a file went; Saved is false when the user cancelled.
type Saved struct {
	Saved bool   `json:"saved"`
	Path  string `json:"path,omitempty"`
}

// SaveResult is the result of SaveFile.
type SaveResult struct {
	OK    bool                `json:"ok"`
	Value *Saved              `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// OpenResult is the result of OpenExternal (value is always true on success).
type OpenResult struct {
	OK    bool                `json:"ok"`
	Value bool                `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// AppInfo is shown on the About page.
type AppInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Runtime   string `json:"runtime"`
	Platform  string `json:"platform"`
	UserAgent string `json:"userAgent"`
}

// Desktop is what the bridge needs from the window system (Wails in the app, a fake in tests).
type Desktop interface {
	// SaveDialog asks where to save; "" means the user cancelled.
	SaveDialog(name string, filters []FileFilter) (string, error)
	// OpenURL opens an already-checked https link in the system browser.
	OpenURL(url string)
	// Progress reports how far a long job (an alignment) has got, 0-1.
	Progress(jobID string, fraction float64)
	// Print opens the system print dialog for the page (where macOS offers "Save as PDF").
	Print()
}

// Bridge is bound to the UI by Wails; its exported methods are window.go.bridge.Bridge.*.
type Bridge struct {
	net     *netclient.Client
	cache   *cache.Cache
	dash    *dashboard.Service // saved genes and folders; nil disables them
	desktop Desktop
	info    AppInfo
	saveDir string // test builds only: save here without a dialog

	mu      sync.Mutex
	current genekey.GeneID                // the gene page that is open; its downloads are saved under it ("" = none)
	jobs    map[string]context.CancelFunc // running alignments by job ID

	structures structureMemo // parsed AlphaFold models, for the overlay
}

// New builds the bridge. dash may be nil (no saved genes); saveDir is empty except in test runs.
func New(net *netclient.Client, c *cache.Cache, dash *dashboard.Service, d Desktop, info AppInfo, saveDir string) *Bridge {
	return &Bridge{net: net, cache: c, dash: dash, desktop: d, info: info, saveDir: saveDir}
}

// invalid builds an invalid_request error.
func invalid(msg string) *netclient.AppError {
	return &netclient.AppError{Kind: netclient.InvalidRequest, Message: msg}
}

// checkRequestID enforces the request ID limits.
func checkRequestID(id string) bool { return id != "" && len(id) <= maxRequestID }

// checkSpec enforces the fetch limits and converts the spec.
func checkSpec(s FetchSpec, kind netclient.FetchKind) (netclient.Request, bool) {
	if s.URL == "" || len(s.URL) > maxURL || len(s.Headers) > maxHeaders {
		return netclient.Request{}, false
	}
	if s.Method != "" && s.Method != "GET" && s.Method != "POST" {
		return netclient.Request{}, false
	}
	if s.Priority != "" && s.Priority != string(netclient.User) && s.Priority != string(netclient.Prefetch) {
		return netclient.Request{}, false
	}
	for _, v := range s.Headers {
		if len(v) > maxHeaderVal {
			return netclient.Request{}, false
		}
	}
	if s.Body != nil && len(*s.Body) > maxBody {
		return netclient.Request{}, false
	}
	return netclient.Request{
		URL: s.URL, Method: s.Method, Headers: s.Headers, Body: s.Body,
		Priority: netclient.Priority(s.Priority), Kind: kind,
	}, true
}

// fetch runs one checked request.
func (b *Bridge) fetch(requestID string, spec FetchSpec, kind netclient.FetchKind) FetchResult {
	req, ok := checkSpec(spec, kind)
	if !checkRequestID(requestID) || !ok {
		return FetchResult{Error: invalid("Malformed fetch request.")}
	}
	if res, ok := b.fromSaved(req); ok {
		return payload(res, kind)
	}
	res, err := b.net.Request(context.Background(), requestID, req)
	if err != nil {
		return FetchResult{Error: netclient.AsAppError(err)}
	}
	b.keep(req, res)
	return payload(res, kind)
}

// payload wraps a result for the UI: parsed JSON for JSON requests, a JSON string otherwise.
func payload(res netclient.Result, kind netclient.FetchKind) FetchResult {
	var data json.RawMessage
	var err error
	if kind == netclient.JSON {
		data = json.RawMessage(res.Text) // the client already checked it is valid JSON
	} else if data, err = json.Marshal(res.Text); err != nil {
		return FetchResult{Error: netclient.AsAppError(err)}
	}
	return FetchResult{OK: true, Value: &Payload{Data: data, Meta: res.Meta}}
}

// FetchJSON fetches and returns parsed JSON.
func (b *Bridge) FetchJSON(requestID string, spec FetchSpec) FetchResult {
	return b.fetch(requestID, spec, netclient.JSON)
}

// FetchText fetches and returns text.
func (b *Bridge) FetchText(requestID string, spec FetchSpec) FetchResult {
	return b.fetch(requestID, spec, netclient.Text)
}

// Cancel cancels every call made with this request ID.
func (b *Bridge) Cancel(requestID string) {
	if checkRequestID(requestID) {
		b.net.Cancel(requestID)
	}
}

// CacheInfo returns cache counters and the live network state.
func (b *Bridge) CacheInfo() CacheInfo {
	return CacheInfo{Stats: b.cache.Stats(), Status: b.net.Status()}
}

// ClearCache deletes every cached response.
func (b *Bridge) ClearCache() StatsResult {
	if err := b.cache.Clear(); err != nil {
		return StatsResult{Error: &netclient.AppError{Kind: netclient.BadResponse, Message: "Could not clear the cache."}}
	}
	s := b.cache.Stats()
	return StatsResult{OK: true, Value: &s}
}

// OpenExternal opens an allowlisted https link in the system browser.
func (b *Bridge) OpenExternal(url string) OpenResult {
	u, err := netclient.CheckExternalURL(url)
	if err != nil {
		return OpenResult{Error: netclient.AsAppError(err)}
	}
	b.desktop.OpenURL(u.String())
	return OpenResult{OK: true, Value: true}
}

// AppInfo returns the name, version, shell and user agent.
func (b *Bridge) AppInfo() AppInfo { return b.info }

// PrintReport opens the system print dialog for the report the page is showing. Wails has no silent
// print-to-PDF, so the user saves the PDF from the dialog ("Save as PDF" on macOS).
func (b *Bridge) PrintReport() DoneResult {
	b.desktop.Print()
	return DoneResult{OK: true}
}

// SafeName reduces a suggested file name to a plain base name: no folders, no control characters.
func SafeName(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ':' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	if name == "" {
		return "export"
	}
	return name
}

// checkSave enforces the save limits.
func checkSave(s SaveFileSpec) bool {
	if s.SuggestedName == "" || len(s.SuggestedName) > maxSaveName || len(s.Data) > maxSaveData {
		return false
	}
	if (s.Encoding != "utf8" && s.Encoding != "base64") || len(s.Filters) > maxFilters {
		return false
	}
	if s.Encoding == "utf8" && !utf8.ValidString(s.Data) {
		return false
	}
	for _, f := range s.Filters {
		if len(f.Name) > maxFilterName || len(f.Extensions) > maxExtensions {
			return false
		}
		for _, e := range f.Extensions {
			if len(e) > maxExtension {
				return false
			}
		}
	}
	return true
}

// SaveFile asks where to save (native dialog), then writes the file. The UI cannot pick a folder.
func (b *Bridge) SaveFile(spec SaveFileSpec) SaveResult {
	if !checkSave(spec) {
		return SaveResult{Error: invalid("Malformed save request.")}
	}
	content := []byte(spec.Data)
	if spec.Encoding == "base64" {
		raw, err := base64.StdEncoding.DecodeString(spec.Data)
		if err != nil {
			return SaveResult{Error: invalid("The file data is not valid base64.")}
		}
		content = raw
	}
	name := SafeName(spec.SuggestedName)
	var target string
	if b.saveDir != "" {
		target = filepath.Join(b.saveDir, name)
	} else {
		var err error
		if target, err = b.desktop.SaveDialog(name, spec.Filters); err != nil {
			return SaveResult{Error: invalid("The save dialog failed.")}
		}
	}
	if target == "" {
		return SaveResult{OK: true, Value: &Saved{}}
	}
	if err := os.WriteFile(target, content, 0o644); err != nil {
		msg := "Could not write the file."
		if errors.Is(err, os.ErrPermission) {
			msg = "No permission to write there."
		}
		return SaveResult{Error: &netclient.AppError{Kind: netclient.BadResponse, Message: msg}}
	}
	return SaveResult{OK: true, Value: &Saved{Saved: true, Path: target}}
}
