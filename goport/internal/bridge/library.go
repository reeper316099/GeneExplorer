package bridge

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Limits on library calls from the UI.
const (
	maxOpenURLs    = 500
	maxNameRunes   = 200
	maxFolderInput = 200
	maxFolderIDs   = 200
)

// GeneInfo is what the UI knows about a gene page when it opens.
type GeneInfo struct {
	GeneID  string `json:"geneId"`
	Symbol  string `json:"symbol"`
	Name    string `json:"name"`
	TaxonID string `json:"taxonId"`
	Species string `json:"species"`
}

// ViewResult is the dashboard screen for one folder.
type ViewResult struct {
	OK    bool                `json:"ok"`
	Value *dashboard.View     `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// DoneResult is the result of a change with nothing to return.
type DoneResult struct {
	OK    bool                `json:"ok"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// IDResult returns a new folder's ID.
type IDResult struct {
	OK    bool                `json:"ok"`
	Value string              `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// DeletedResult lists the genes deleted with a folder.
type DeletedResult struct {
	OK    bool                `json:"ok"`
	Value []string            `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// Picker is the data for the "Folders…" and "Move to…" dialogs.
type Picker struct {
	Folders  []dashboard.FolderOption `json:"folders"`
	Selected []folders.ID             `json:"selected"` // folders ticked now ("Folders…") or the current parent ("Move to…")
	TopLevel bool                     `json:"topLevel"` // "Move to…": whether the top level is allowed
}

// PickerResult wraps a Picker.
type PickerResult struct {
	OK    bool                `json:"ok"`
	Value *Picker             `json:"value,omitempty"`
	Error *netclient.AppError `json:"error,omitempty"`
}

// PreviewResult wraps a delete preview.
type PreviewResult struct {
	OK    bool                     `json:"ok"`
	Value *dashboard.DeletePreview `json:"value,omitempty"`
	Error *netclient.AppError      `json:"error,omitempty"`
}

// noLibrary is returned when saved genes are not available (no dashboard was given).
var noLibrary = invalid("Saved genes are not available.")

// asError turns a dashboard or folder error into a message the UI can show as it is.
func asError(err error) *netclient.AppError { return invalid(err.Error()) }

// done wraps an error-only result.
func done(err error) DoneResult {
	if err != nil {
		return DoneResult{Error: asError(err)}
	}
	return DoneResult{OK: true}
}

// folderArg checks a folder ID from the UI ("" = top level).
func folderArg(id string) (folders.ID, bool) {
	f := folders.ID(id)
	return f, f == folders.Root || folders.ValidID(f)
}

// geneArg checks a gene ID from the UI.
func geneArg(id string) (genekey.GeneID, bool) {
	g, err := genekey.ParseGeneID(id)
	return g, err == nil
}

// shortText accepts text up to n characters.
func shortText(s string, n int) bool { return utf8.ValidString(s) && utf8.RuneCountInString(s) <= n }

// fromSaved answers a GET from saved gene data, whatever its age.
func (b *Bridge) fromSaved(req netclient.Request) (netclient.Result, bool) {
	if b.dash == nil || req.Body != nil || (req.Method != "" && req.Method != "GET") || req.ForceRefresh {
		return netclient.Result{}, false
	}
	u, err := b.net.Normalize(req.URL)
	if err != nil {
		return netclient.Result{}, false
	}
	body, at, ok := b.dash.Saved(u)
	if !ok || (req.Kind == netclient.JSON && !json.Valid(body)) {
		return netclient.Result{}, false
	}
	return netclient.Result{Text: string(body), Meta: netclient.Meta{
		URL: u, FetchedAt: at.UnixMilli(), FromCache: true, Bytes: len(body),
	}}, true
}

// keep saves a fresh GET under the gene page that is open. A failed save only costs the saved copy.
func (b *Bridge) keep(req netclient.Request, res netclient.Result) {
	b.mu.Lock()
	gene := b.current
	b.mu.Unlock()
	if b.dash == nil || gene == "" || req.Body != nil || (req.Method != "" && req.Method != "GET") {
		return
	}
	_ = b.dash.AddResponse(gene, res.Meta.URL, []byte(res.Text), time.UnixMilli(res.Meta.FetchedAt))
}

// LibraryOpenGene saves the gene whose page just opened, copies the responses it already loaded (urls)
// from the cache, and saves everything that page downloads from now on.
func (b *Bridge) LibraryOpenGene(g GeneInfo, urls []string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	id, ok := geneArg(g.GeneID)
	if !ok || len(urls) > maxOpenURLs || !shortText(g.Name, maxNameRunes) {
		return DoneResult{Error: invalid("Malformed gene.")}
	}
	if g.Name == "" || !shortText(g.Name, maxNameRunes) {
		g.Name = ""
	}
	e := library.Entry{GeneID: id, Symbol: g.Symbol, Name: g.Name, TaxonID: g.TaxonID, Species: g.Species}
	if err := b.dash.Remember(e); err != nil {
		return DoneResult{Error: asError(err)}
	}
	for _, raw := range urls {
		u, err := b.net.Normalize(raw)
		if err != nil {
			continue
		}
		if hit := b.cache.Get(cache.Key("GET", u, "")); hit != nil {
			_ = b.dash.AddResponse(id, u, []byte(hit.Body), hit.StoredAt)
		}
	}
	b.mu.Lock()
	b.current = id
	b.mu.Unlock()
	return DoneResult{OK: true}
}

// LibraryCloseGene stops saving downloads (the gene page was left).
func (b *Bridge) LibraryCloseGene() {
	b.mu.Lock()
	b.current = ""
	b.mu.Unlock()
}

// LibraryView builds the dashboard for a folder ("" = top level) and sort.
func (b *Bridge) LibraryView(folderID, sort string) ViewResult {
	if b.dash == nil {
		return ViewResult{Error: noLibrary}
	}
	f, ok := folderArg(folderID)
	if !ok {
		return ViewResult{Error: invalid("Malformed folder.")}
	}
	v, err := b.dash.View(f, library.Sort(sort))
	if err != nil {
		return ViewResult{Error: asError(err)}
	}
	return ViewResult{OK: true, Value: &v}
}

// LibraryRefresh downloads a saved gene's data again. If any download fails, the old data stays.
func (b *Bridge) LibraryRefresh(geneID string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	id, ok := geneArg(geneID)
	if !ok {
		return DoneResult{Error: invalid("Malformed gene.")}
	}
	fetch := func(ctx context.Context, url string) ([]byte, error) {
		res, err := b.net.Request(ctx, "refresh-"+geneID, netclient.Request{URL: url, Kind: netclient.File, ForceRefresh: true})
		if err != nil {
			return nil, err
		}
		return []byte(res.Text), nil
	}
	return done(b.dash.Refresh(context.Background(), id, fetch))
}

// LibraryDeleteGene deletes one saved gene and its files.
func (b *Bridge) LibraryDeleteGene(geneID string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	id, ok := geneArg(geneID)
	if !ok {
		return DoneResult{Error: invalid("Malformed gene.")}
	}
	b.forget(id)
	return done(b.dash.DeleteGene(id))
}

// forget stops saving under a gene that is being deleted.
func (b *Bridge) forget(id genekey.GeneID) {
	b.mu.Lock()
	if b.current == id {
		b.current = ""
	}
	b.mu.Unlock()
}

// LibraryDeleteAll deletes every saved gene (folders stay).
func (b *Bridge) LibraryDeleteAll() DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	b.LibraryCloseGene()
	return done(b.dash.DeleteAll())
}

// FolderCreate makes a folder inside parent ("" = top level).
func (b *Bridge) FolderCreate(name, parent string) IDResult {
	if b.dash == nil {
		return IDResult{Error: noLibrary}
	}
	p, ok := folderArg(parent)
	if !ok || !shortText(name, maxFolderInput) {
		return IDResult{Error: invalid("Malformed folder.")}
	}
	id, err := b.dash.CreateFolder(name, p)
	if err != nil {
		return IDResult{Error: asError(err)}
	}
	return IDResult{OK: true, Value: string(id)}
}

// FolderRename renames a folder.
func (b *Bridge) FolderRename(id, name string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	f, ok := folderArg(id)
	if !ok || f == folders.Root || !shortText(name, maxFolderInput) {
		return DoneResult{Error: invalid("Malformed folder.")}
	}
	return done(b.dash.RenameFolder(f, name))
}

// FolderMove moves a folder into another ("" = top level).
func (b *Bridge) FolderMove(id, to string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	f, ok1 := folderArg(id)
	t, ok2 := folderArg(to)
	if !ok1 || !ok2 || f == folders.Root {
		return DoneResult{Error: invalid("Malformed folder.")}
	}
	return done(b.dash.MoveFolder(f, t))
}

// FolderDelete deletes a folder; withContents also deletes genes that were only inside it.
// It returns the deleted genes' IDs.
func (b *Bridge) FolderDelete(id string, withContents bool) DeletedResult {
	if b.dash == nil {
		return DeletedResult{Error: noLibrary}
	}
	f, ok := folderArg(id)
	if !ok || f == folders.Root {
		return DeletedResult{Error: invalid("Malformed folder.")}
	}
	deleted, err := b.dash.DeleteFolder(f, withContents)
	out := make([]string, 0, len(deleted))
	for _, g := range deleted {
		b.forget(g)
		out = append(out, string(g))
	}
	if err != nil {
		return DeletedResult{Value: out, Error: asError(err)}
	}
	return DeletedResult{OK: true, Value: out}
}

// FolderPreviewDelete says what deleting a folder with its contents would remove.
func (b *Bridge) FolderPreviewDelete(id string) PreviewResult {
	if b.dash == nil {
		return PreviewResult{Error: noLibrary}
	}
	f, ok := folderArg(id)
	if !ok || f == folders.Root {
		return PreviewResult{Error: invalid("Malformed folder.")}
	}
	p, err := b.dash.PreviewDelete(f)
	if err != nil {
		return PreviewResult{Error: asError(err)}
	}
	return PreviewResult{OK: true, Value: &p}
}

// FolderMoveOptions lists where a folder may move ("Move to…").
func (b *Bridge) FolderMoveOptions(id string) PickerResult {
	if b.dash == nil {
		return PickerResult{Error: noLibrary}
	}
	f, ok := folderArg(id)
	if !ok || f == folders.Root {
		return PickerResult{Error: invalid("Malformed folder.")}
	}
	targets, top := b.dash.MoveOptions(f)
	return PickerResult{OK: true, Value: &Picker{Folders: targets, Selected: []folders.ID{}, TopLevel: top}}
}

// GeneFolderOptions lists every folder and the ones the gene is in ("Folders…").
func (b *Bridge) GeneFolderOptions(geneID string) PickerResult {
	if b.dash == nil {
		return PickerResult{Error: noLibrary}
	}
	id, ok := geneArg(geneID)
	if !ok {
		return PickerResult{Error: invalid("Malformed gene.")}
	}
	return PickerResult{OK: true, Value: &Picker{Folders: b.dash.FolderOptions(), Selected: b.dash.GeneFolders(id)}}
}

// GeneSetFolders puts a gene in exactly these folders (none = top level).
func (b *Bridge) GeneSetFolders(geneID string, ids []string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	id, ok := geneArg(geneID)
	if !ok || len(ids) > maxFolderIDs {
		return DoneResult{Error: invalid("Malformed request.")}
	}
	fs := make([]folders.ID, 0, len(ids))
	for _, raw := range ids {
		f, ok := folderArg(raw)
		if !ok || f == folders.Root {
			return DoneResult{Error: invalid("Malformed folder.")}
		}
		fs = append(fs, f)
	}
	return done(b.dash.SetGeneFolders(id, fs))
}

// GeneMove moves a gene from one folder to another (drag and drop; "" = top level).
func (b *Bridge) GeneMove(geneID, from, to string) DoneResult {
	if b.dash == nil {
		return DoneResult{Error: noLibrary}
	}
	id, ok := geneArg(geneID)
	f, ok1 := folderArg(from)
	t, ok2 := folderArg(to)
	if !ok || !ok1 || !ok2 {
		return DoneResult{Error: invalid("Malformed request.")}
	}
	return done(b.dash.MoveGene(id, f, t))
}
