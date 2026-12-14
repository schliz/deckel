package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"
)

var zeroTime time.Time

// CSSAsset serves a stylesheet under a content-hashed URL from memory, so
// nothing is ever written to disk at runtime. In dev mode the file is re-read
// on every call so rebuilt CSS shows up without a restart.
type CSSAsset struct {
	fsys fs.FS
	name string // e.g. "css/styles.css", relative to fsys
	dev  bool

	mu  sync.Mutex
	cur *cssVersion
}

type cssVersion struct {
	hashedPath string // URL path, e.g. /static/css/styles.<hash>.css; unhashed fallback if missing
	content    []byte // nil if the source file does not exist
}

// NewCSSAsset loads the stylesheet at name (e.g. "css/styles.css") from the
// static file system. A missing file is not an error: the unhashed path is
// reported and nothing is served from memory.
func NewCSSAsset(staticFS fs.FS, name string, dev bool) (*CSSAsset, error) {
	a := &CSSAsset{fsys: staticFS, name: name, dev: dev}
	if _, err := a.load(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *CSSAsset) load() (*cssVersion, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur != nil && !a.dev {
		return a.cur, nil
	}
	data, err := fs.ReadFile(a.fsys, a.name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			a.cur = &cssVersion{hashedPath: "/static/" + a.name}
			return a.cur, nil
		}
		return nil, fmt.Errorf("reading CSS file %s: %w", a.name, err)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:8])
	dot := strings.LastIndex(a.name, ".")
	a.cur = &cssVersion{
		hashedPath: "/static/" + a.name[:dot] + "." + hash + a.name[dot:],
		content:    data,
	}
	return a.cur, nil
}

// Path returns the URL path templates should link to.
func (a *CSSAsset) Path() string {
	v, err := a.load()
	if err != nil {
		return "/static/" + a.name
	}
	return v.hashedPath
}

// ServeIfHashed serves the in-memory stylesheet when the request is for the
// current hashed URL and reports whether it handled the request.
func (a *CSSAsset) ServeIfHashed(w http.ResponseWriter, r *http.Request) bool {
	v, err := a.load()
	if err != nil || v.content == nil || r.URL.Path != v.hashedPath {
		return false
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	if a.dev {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, "", zeroTime, bytes.NewReader(v.content))
	return true
}
