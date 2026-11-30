//go:build testmode

// Package e2e drives the real UI end to end: the built UI and the real Go bridge (through
// internal/uiharness, with every API request answered from the recorded fixtures) in headless Chrome
// via chromedp. No native window opens, so nothing takes focus. Run from goport/ after building the
// UI: go test -tags testmode ./e2e
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/reeper316099/GeneExplorer/goport/internal/testmode"
	"github.com/reeper316099/GeneExplorer/goport/internal/uiharness"
)

// browser is the one headless Chrome all tests share; each test gets its own browser context
// (separate storage) and its own harness.
var browser context.Context

// TestMain builds the UI if needed, starts Chrome, and runs the tests.
func TestMain(m *testing.M) {
	if _, err := os.Stat(filepath.Join("..", "frontend", "dist", "index.html")); err != nil {
		cmd := exec.Command("go", "run", "./cmd/buildui")
		cmd.Dir = ".."
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: building the UI failed: %v\n%s", err, out)
			os.Exit(1)
		}
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(1280, 1600))
	if os.Getenv("CI") != "" {
		opts = append(opts, chromedp.NoSandbox) // GitHub's Ubuntu runners restrict Chrome's sandbox
	}
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	b, cancelBrowser := chromedp.NewContext(alloc)
	if err := chromedp.Do(b); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: Chrome could not start (is it installed?):", err)
		cancelBrowser()
		cancelAlloc()
		os.Exit(1)
	}
	browser = b
	code := m.Run()
	cancelBrowser()
	cancelAlloc()
	os.Exit(code)
}

// helperJS finds elements the way a person does: by role and visible name, or by label. It is added
// to every page load.
const helperJS = `window.__t = (() => {
  const visible = (el) => !!el && (el.offsetParent !== null || getComputedStyle(el).position === 'fixed');
  const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
  const roleOf = (el) => {
    const r = el.getAttribute('role');
    if (r) return r;
    const t = el.tagName;
    if (t === 'BUTTON') return 'button';
    if (t === 'A' && el.hasAttribute('href')) return 'link';
    if (/^H[1-6]$/.test(t)) return 'heading';
    if (t === 'SELECT') return 'combobox';
    if (t === 'OPTION') return 'option';
    if (t === 'TEXTAREA') return 'textbox';
    if (t === 'INPUT') {
      const ty = (el.getAttribute('type') || 'text').toLowerCase();
      return { checkbox: 'checkbox', range: 'slider', radio: 'radio', button: 'button', submit: 'button' }[ty] || 'textbox';
    }
    return '';
  };
  const labelOf = (el) => {
    if (el.getAttribute('aria-label')) return norm(el.getAttribute('aria-label'));
    const by = el.getAttribute('aria-labelledby');
    if (by) return norm(by.split(' ').map((id) => document.getElementById(id)?.textContent).join(' '));
    if (el.id) { const l = document.querySelector('label[for="' + el.id + '"]'); if (l) return norm(l.textContent); }
    const wrap = el.closest('label');
    if (wrap) return norm(wrap.textContent);
    return '';
  };
  const nameOf = (el) => labelOf(el) || norm(el.textContent) || norm(el.getAttribute('placeholder')) || norm(el.getAttribute('title'));
  const match = (got, want, exact) => exact ? got === want : got.toLowerCase().includes(want.toLowerCase());
  const scopeOf = (sel) => (sel ? document.querySelector(sel) : document);
  return {
    byRole(role, name, exact, scope) {
      const root = scopeOf(scope);
      if (!root) return null;
      for (const el of root.querySelectorAll('*')) if (roleOf(el) === role && visible(el) && (name === '' || match(nameOf(el), name, exact))) return el;
      return null;
    },
    byLabel(text, scope) {
      const root = scopeOf(scope);
      if (!root) return null;
      for (const el of root.querySelectorAll('input, select, textarea, [role=listbox], [role=combobox]')) if (visible(el) && match(labelOf(el), text, false)) return el;
      return null;
    },
    text(sel) { const el = document.querySelector(sel); return el ? norm(el.innerText) : ''; },
    count(sel) { return [...document.querySelectorAll(sel)].filter(visible).length; },
    setValue(el, v) {
      const proto = el.tagName === 'SELECT' ? HTMLSelectElement.prototype : el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, v);
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
    },
  };
})();`

// Page is one app window: a harness, its server, and a browser tab.
type Page struct {
	t        *testing.T
	ctx      context.Context
	H        *uiharness.Harness
	url      string
	mu       sync.Mutex
	problems []string // console errors and uncaught exceptions
}

// options for Open.
type options struct {
	rateLimit *testmode.RateLimitSim
}

// Option changes how Open starts the app.
type Option func(*options)

// WithRateLimit makes the first matching requests answer HTTP 429.
func WithRateLimit(r testmode.RateLimitSim) Option { return func(o *options) { o.rateLimit = &r } }

// Open starts a fresh app (empty cache, saved genes and storage) and waits until the page is up.
func Open(t *testing.T, opts ...Option) *Page {
	t.Helper()
	var o options
	for _, f := range opts {
		f(&o)
	}
	h, err := uiharness.New(uiharness.Options{
		Dist:      filepath.Join("..", "frontend", "dist"),
		Fixtures:  filepath.Join("..", "..", "tests", "fixtures", "api"),
		DataDir:   t.TempDir(),
		RateLimit: o.rateLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.Handler)
	t.Cleanup(srv.Close)
	ctx, cancel := chromedp.NewContext(browser, chromedp.WithNewBrowserContext())
	t.Cleanup(cancel)
	p := &Page{t: t, ctx: ctx, H: h, url: srv.URL}
	if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: helperJS}); err != nil {
		t.Fatal(err)
	}
	go func() { // collect console errors and uncaught exceptions until the tab closes
		for m, err := range chromedp.Console(ctx) {
			if err != nil {
				return
			}
			if m.Type == chromedp.ConsoleError || m.IsException() {
				p.problem(string(m.Type) + ": " + m.Text + " (" + m.URL + ")")
			}
		}
	}()
	if err := chromedp.Do(ctx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatal(err)
	}
	p.WaitJS(`!!document.querySelector('.topbar') && window.__t !== undefined`, "the page to start")
	return p
}

// problem records a console error.
func (p *Page) problem(s string) {
	p.mu.Lock()
	p.problems = append(p.problems, s)
	p.mu.Unlock()
}

// Problems returns the console errors and exceptions seen so far.
func (p *Page) Problems() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.problems...)
}

// Eval runs JavaScript and decodes its result into out (nil to ignore it).
func (p *Page) Eval(js string, out any) {
	p.t.Helper()
	raw, err := chromedp.Run(p.ctx, chromedp.Evaluate[json.RawMessage]("(async () => JSON.stringify((await ("+js+")) ?? null))()", chromedp.EvalAwaitPromise))
	if err != nil {
		p.t.Fatalf("evaluate %s: %v", short(js), err)
	}
	var text string // the expression was serialised in the page, so undefined and DOM nodes cannot break decoding
	if err := json.Unmarshal(raw, &text); err != nil {
		p.t.Fatalf("evaluate %s: %v (%s)", short(js), err, raw)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			p.t.Fatalf("evaluate %s: %v (%s)", short(js), err, text)
		}
	}
}

// short trims long JavaScript for error messages.
func short(js string) string {
	if len(js) > 120 {
		return js[:120] + "…"
	}
	return js
}

// timeout is how long a wait may take (the slowest panels load several recorded files).
const timeout = 30 * time.Second

// WaitJS waits until a JavaScript expression is true.
func (p *Page) WaitJS(js, what string) {
	p.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var ok bool
		p.Eval("(() => { try { return !!("+js+"); } catch { return false; } })()", &ok)
		if ok {
			return
		}
		if time.Now().After(deadline) {
			var state string
			p.Eval(`'main: ' + __t.text('main').slice(0, 300) + ' | status: ' + __t.text('.statusbar') + ' | toast: ' + __t.text('div[role=status]')`, &state)
			p.t.Fatalf("timed out waiting for %s\n  page: %s", what, state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// js quotes a Go string as a JavaScript string literal.
func js(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Finder names an element the way a person would.
type Finder struct {
	expr string // JavaScript that returns the element or null
	desc string
}

// Role finds a visible element by role and name (case-insensitive substring) inside scope ("" = page).
func Role(role, name string, scope ...string) Finder {
	sc := ""
	if len(scope) > 0 {
		sc = scope[0]
	}
	return Finder{fmt.Sprintf("__t.byRole(%s, %s, false, %s)", js(role), js(name), js(sc)), role + " " + name}
}

// RoleExact finds a visible element by role and exact name.
func RoleExact(role, name string, scope ...string) Finder {
	sc := ""
	if len(scope) > 0 {
		sc = scope[0]
	}
	return Finder{fmt.Sprintf("__t.byRole(%s, %s, true, %s)", js(role), js(name), js(sc)), role + " “" + name + "”"}
}

// Label finds a form control by its label.
func Label(text string, scope ...string) Finder {
	sc := ""
	if len(scope) > 0 {
		sc = scope[0]
	}
	return Finder{fmt.Sprintf("__t.byLabel(%s, %s)", js(text), js(sc)), "control labelled " + text}
}

// CSS finds the first element matching a selector.
func CSS(sel string) Finder { return Finder{"document.querySelector(" + js(sel) + ")", sel} }

// Click waits for an element and clicks its centre with the mouse (a real press and release, so
// mousedown handlers run too), as a person would. It waits until the element has stopped moving (a
// panel that loads above it shifts the page) and is what the pointer would actually hit.
func (p *Page) Click(f Finder) {
	p.t.Helper()
	p.WaitJS(f.expr+" !== null", f.desc)
	deadline := time.Now().Add(timeout)
	for {
		var at struct {
			X, Y float64
			OK   bool
		}
		p.Eval(`(async () => {
		  const find = () => `+f.expr+`;
		  let el = find();
		  if (!el) return { OK: false };
		  el.scrollIntoView({ block: 'center' });
		  const box = () => { const r = el.getBoundingClientRect(); return [r.left, r.top, r.width, r.height].join(','); };
		  const before = box();
		  await new Promise((r) => setTimeout(r, 120));
		  el = find();
		  if (!el || box() !== before) return { OK: false };
		  const r = el.getBoundingClientRect();
		  const X = r.left + r.width / 2, Y = r.top + r.height / 2;
		  const hit = document.elementFromPoint(X, Y);
		  return { X, Y, OK: !!hit && (el === hit || el.contains(hit) || hit.contains(el)) };
		})()`, &at)
		if at.OK {
			if err := chromedp.Do(p.ctx, chromedp.MouseClickXY(at.X, at.Y)); err != nil {
				p.t.Fatal(err)
			}
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("could not click %s: it kept moving or was covered", f.desc)
		}
	}
}

// Fill sets a control's value as if typed (input and change events fire).
func (p *Page) Fill(f Finder, value string) {
	p.t.Helper()
	p.WaitJS(f.expr+" !== null", f.desc)
	p.Eval("(() => { const el = "+f.expr+"; el.focus(); __t.setValue(el, "+js(value)+"); })()", nil)
}

// Focus focuses an element.
func (p *Page) Focus(f Finder) {
	p.t.Helper()
	p.WaitJS(f.expr+" !== null", f.desc)
	p.Eval("("+f.expr+").focus()", nil)
}

// Key presses a key on the focused element; alt adds the Alt modifier.
func (p *Page) Key(key string, alt bool) {
	p.t.Helper()
	var opts []chromedp.KeyOption
	if alt {
		opts = append(opts, chromedp.KeyModifiers(kb.ModifierAlt))
	}
	if err := chromedp.Do(p.ctx, chromedp.KeyEvent(key, opts...)); err != nil {
		p.t.Fatal(err)
	}
}

// Keys used by the tests.
const (
	ArrowLeft  = kb.ArrowLeft
	ArrowRight = kb.ArrowRight
	Escape     = kb.Escape
)

// Text is the visible text of the first element matching a selector ("" when there is none).
func (p *Page) Text(sel string) string {
	p.t.Helper()
	var s string
	p.Eval("__t.text("+js(sel)+")", &s)
	return s
}

// WaitText waits until the element's text contains want.
func (p *Page) WaitText(sel, want string) {
	p.t.Helper()
	p.WaitJS("__t.text("+js(sel)+").includes("+js(want)+")", fmt.Sprintf("%s to contain %q (it has %q)", sel, want, trimTo(p.Text(sel), 300)))
}

// WaitMatch waits until the element's text matches a regular expression and returns the match.
func (p *Page) WaitMatch(sel string, re *regexp.Regexp) []string {
	p.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if m := re.FindStringSubmatch(p.Text(sel)); m != nil {
			return m
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for %s to match %s (it has %q)", sel, re, trimTo(p.Text(sel), 300))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// NoText checks right now that an element's text does not contain s.
func (p *Page) NoText(sel, s string) {
	p.t.Helper()
	if strings.Contains(p.Text(sel), s) {
		p.t.Errorf("%s should not contain %q", sel, s)
	}
}

// Count is the number of visible elements matching a selector.
func (p *Page) Count(sel string) int {
	p.t.Helper()
	var n int
	p.Eval("__t.count("+js(sel)+")", &n)
	return n
}

// WaitCount waits until exactly n visible elements match.
func (p *Page) WaitCount(sel string, n int) {
	p.t.Helper()
	p.WaitJS(fmt.Sprintf("__t.count(%s) === %d", js(sel), n), fmt.Sprintf("%d of %s", n, sel))
}

// Exists waits for an element to be found.
func (p *Page) Exists(f Finder) {
	p.t.Helper()
	p.WaitJS(f.expr+" !== null", f.desc)
}

// Reload reloads the page (local storage is kept, as in the app).
func (p *Page) Reload() {
	p.t.Helper()
	if err := chromedp.Do(p.ctx, chromedp.Reload()); err != nil {
		p.t.Fatal(err)
	}
	p.WaitJS(`!!document.querySelector('.topbar') && window.__t !== undefined`, "the page to start again")
}

// WaitFile waits until a saved file exists and returns its contents.
func (p *Page) WaitFile(name string) []byte {
	p.t.Helper()
	path := filepath.Join(p.H.SaveDir, name)
	deadline := time.Now().Add(timeout)
	for {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return b
		}
		if time.Now().After(deadline) {
			entries, _ := os.ReadDir(p.H.SaveDir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			p.t.Fatalf("timed out waiting for saved file %s (saved: %v)", name, names)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// trimTo shortens text for messages.
func trimTo(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// Home goes to a fresh search screen.
func (p *Page) Home() {
	p.t.Helper()
	p.Click(RoleExact("button", "New search"))
}

// OpenExample opens a gene page from its example chip and waits for the header.
func (p *Page) OpenExample(chip, symbol string) {
	p.t.Helper()
	p.Home()
	p.Click(RoleExact("button", chip))
	p.WaitJS("__t.text('.geneheader h2') === "+js(symbol), symbol+" to open")
}

// Tab selects a gene-page tab.
func (p *Page) Tab(name string) {
	p.t.Helper()
	p.Click(RoleExact("tab", name))
}

// Panel is the selector of the open tab's panel.
const Panel = "[role=tabpanel]"

// Toast is the selector of the short messages box (the status bar is a footer, not a div).
const Toast = "div[role=status]"
