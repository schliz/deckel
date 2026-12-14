package render

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"text/template/parse"
)

// Names of the template blocks every page defines.
const (
	blockContent = "content"
	blockLayout  = "layout"
)

// templateSet is an immutable snapshot of all parsed templates.
type templateSet struct {
	// pages maps a page name (e.g. "member/menu") to its template set
	// (shared templates + the page file).
	pages map[string]*template.Template
	// fragments maps a template name defined in a shared file (layouts,
	// partials, components) to the template to execute.
	fragments map[string]*template.Template
	// pageFragments maps names defined inside page files (other than the
	// per-page blocks) to the page template containing them.
	pageFragments map[string]*template.Template
}

func (s *templateSet) lookup(name string) *template.Template {
	if t, ok := s.pages[name]; ok {
		return t
	}
	if t, ok := s.fragments[name]; ok {
		return t
	}
	return s.pageFragments[name]
}

// Renderer handles template parsing and rendering for full pages, HTMX partials,
// and out-of-band swaps.
type Renderer struct {
	fsys    fs.FS
	isDev   bool
	funcMap template.FuncMap
	current atomic.Pointer[templateSet]
}

var bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// New creates a Renderer that parses all templates from fsys at startup.
// fsys is rooted at the template directory (layouts/, pages/, partials/,
// components/). Startup fails if two shared files define the same template
// name. In dev mode templates are re-parsed on every request.
func New(fsys fs.FS, isDev bool, funcMap template.FuncMap) (*Renderer, error) {
	r := &Renderer{fsys: fsys, isDev: isDev, funcMap: funcMap}
	set, err := r.parse()
	if err != nil {
		return nil, err
	}
	r.current.Store(set)
	return r, nil
}

// snapshot returns the current template set, re-parsing first in dev mode.
// Each parse builds a fresh immutable set that is swapped in atomically, so
// concurrent requests never observe a half-built set.
func (r *Renderer) snapshot() (*templateSet, error) {
	if r.isDev {
		set, err := r.parse()
		if err != nil {
			return nil, fmt.Errorf("re-parsing templates: %w", err)
		}
		r.current.Store(set)
		return set, nil
	}
	return r.current.Load(), nil
}

func (r *Renderer) parse() (*templateSet, error) {
	var shared []string
	for _, dir := range []string{"layouts", "partials", "components"} {
		files, err := globHTML(r.fsys, dir)
		if err != nil {
			return nil, fmt.Errorf("reading templates from %s: %w", dir, err)
		}
		shared = append(shared, files...)
	}

	// Parse every shared file on its own first to detect duplicate defines;
	// html/template would otherwise let the last definition win silently.
	definedIn := make(map[string]string)
	sharedSet := template.New("shared").Funcs(r.funcMap)
	for _, file := range shared {
		src, err := fs.ReadFile(r.fsys, file)
		if err != nil {
			return nil, fmt.Errorf("reading template %s: %w", file, err)
		}
		probe, err := template.New(file).Funcs(r.funcMap).Parse(string(src))
		if err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", file, err)
		}
		for _, name := range definedNames(probe, file) {
			if prev, dup := definedIn[name]; dup {
				return nil, fmt.Errorf("template %q is defined in both %s and %s", name, prev, file)
			}
			definedIn[name] = file
		}
		if _, err := sharedSet.New(file).Parse(string(src)); err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", file, err)
		}
	}

	set := &templateSet{
		pages:         make(map[string]*template.Template),
		fragments:     make(map[string]*template.Template),
		pageFragments: make(map[string]*template.Template),
	}
	for name := range definedIn {
		set.fragments[name] = sharedSet.Lookup(name)
	}

	pages, err := globHTML(r.fsys, "pages")
	if err != nil {
		return nil, fmt.Errorf("reading page templates: %w", err)
	}
	pageDefined := make(map[string]string)
	for _, page := range pages {
		name := strings.TrimSuffix(strings.TrimPrefix(page, "pages/"), ".html")
		src, err := fs.ReadFile(r.fsys, page)
		if err != nil {
			return nil, fmt.Errorf("reading template %s: %w", page, err)
		}
		clone, err := sharedSet.Clone()
		if err != nil {
			return nil, fmt.Errorf("cloning shared templates for %s: %w", name, err)
		}
		t, err := clone.New(path.Base(page)).Parse(string(src))
		if err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", name, err)
		}
		set.pages[name] = t

		probe, err := template.New(path.Base(page)).Funcs(r.funcMap).Parse(string(src))
		if err != nil {
			return nil, fmt.Errorf("parsing template %s: %w", name, err)
		}
		for _, dn := range definedNames(probe, path.Base(page)) {
			if dn == blockContent || dn == blockLayout || definedIn[dn] != "" {
				continue
			}
			if prev, dup := pageDefined[dn]; dup {
				return nil, fmt.Errorf("template %q is defined in both %s and %s", dn, prev, page)
			}
			pageDefined[dn] = page
			set.pageFragments[dn] = t.Lookup(dn)
		}
	}
	return set, nil
}

// definedNames lists the templates a freshly parsed file defines, ignoring the
// file's own root template and empty bodies: {{block "x" .}}{{end}} creates an
// empty default definition that pages or components are meant to override.
func definedNames(t *template.Template, root string) []string {
	var names []string
	for _, d := range t.Templates() {
		if d.Name() == root || d.Tree == nil || parse.IsEmptyTree(d.Tree.Root) {
			continue
		}
		names = append(names, d.Name())
	}
	sort.Strings(names)
	return names
}

// Page renders a full page for normal requests, or just the page content block
// for HTMX requests (detected via HX-Request header).
func (r *Renderer) Page(w http.ResponseWriter, req *http.Request, name string, data any) {
	set, err := r.snapshot()
	if err != nil {
		fail(w, req, name, err)
		return
	}
	t, ok := set.pages[name]
	if !ok {
		fail(w, req, name, fmt.Errorf("template %q not found", name))
		return
	}
	block := blockLayout
	if isHTMX(req) {
		block = blockContent
	}
	buf := getBuf()
	defer putBuf(buf)
	if err := t.ExecuteTemplate(buf, block, data); err != nil {
		fail(w, req, name, err)
		return
	}
	writeHTML(w, buf)
}

// Fragment renders a named template: a page, or a template defined in a
// layout, partial, component (or, as fallback, inside a page file).
func (r *Renderer) Fragment(w http.ResponseWriter, req *http.Request, name string, data any) {
	set, err := r.snapshot()
	if err != nil {
		fail(w, req, name, err)
		return
	}
	t := set.lookup(name)
	if t == nil {
		fail(w, req, name, fmt.Errorf("template %q not found", name))
		return
	}
	buf := getBuf()
	defer putBuf(buf)
	if err := t.Execute(buf, data); err != nil {
		fail(w, req, name, err)
		return
	}
	writeHTML(w, buf)
}

// AppendOOB appends an out-of-band swapped fragment to the response.
// The fragment should contain hx-swap-oob attribute for HTMX processing.
// The fragment is rendered completely before anything is written; on error it
// is logged and nothing is appended (the response is usually already
// committed by then, so no error page is sent).
func (r *Renderer) AppendOOB(w http.ResponseWriter, name string, data any) {
	set, err := r.snapshot()
	if err != nil {
		slog.Error("render oob failed", "template", name, "error", err)
		return
	}
	t := set.lookup(name)
	if t == nil {
		slog.Error("render oob failed", "template", name, "error", "template not found")
		return
	}
	buf := getBuf()
	defer putBuf(buf)
	if err := t.Execute(buf, data); err != nil {
		slog.Error("render oob failed", "template", name, "error", err)
		return
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Debug("write oob failed", "template", name, "error", err)
	}
}

func fail(w http.ResponseWriter, req *http.Request, name string, err error) {
	slog.Error("render failed", "template", name, "path", req.URL.Path, "error", err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}

func writeHTML(w http.ResponseWriter, buf *bytes.Buffer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Debug("write response failed", "error", err)
	}
}

func getBuf() *bytes.Buffer {
	b := bufPool.Get().(*bytes.Buffer)
	b.Reset()
	return b
}

func putBuf(b *bytes.Buffer) {
	// Don't keep very large buffers alive in the pool.
	if b.Cap() > 1<<20 {
		return
	}
	bufPool.Put(b)
}

// isHTMX checks if the request was made by HTMX.
func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

// globHTML returns all .html files under dir (slash-separated, relative to
// fsys), sorted by path. A missing directory yields no files.
func globHTML(fsys fs.FS, dir string) ([]string, error) {
	if _, err := fs.Stat(fsys, dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".html") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
