package middleware

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
)

// StaticConfig configures static file, prerendered HTML, and Single Page Application serving.
type StaticConfig struct {
	// FS is the file system containing static assets (such as an embed.FS or os.DirFS).
	// Required.
	FS fs.FS

	// Root is an optional subdirectory inside FS (for example, "build" or "dist")
	// resolved once at startup via fs.Sub.
	Root string

	// Prefix is an optional URL path prefix stripped before looking up files in FS
	// (for example, "/static").
	Prefix string

	// Index is the directory index filename. Defaults to "index.html".
	Index string

	// SPA enables client-router fallback for unmatched extensionless GET/HEAD paths.
	SPA bool

	// Fallback is the SPA shell file inside Root served when SPA is true.
	// When omitted, Static auto-detects "200.html" (SvelteKit adapter-static)
	// and falls back to Index ("index.html").
	Fallback string

	// DisableCleanURLs disables resolving extensionless paths like "/pricing"
	// to "pricing.html" (useful for prerendered SEO pages).
	DisableCleanURLs bool

	// ImmutablePrefixes lists URL prefixes whose assets receive
	// "Cache-Control: public, max-age=31536000, immutable".
	// Defaults to []string{"/_app/immutable/", "/assets/"} when nil.
	ImmutablePrefixes []string

	// MaxAge sets "Cache-Control: public, max-age=<seconds>" on non-immutable,
	// non-HTML assets when > 0. HTML responses always default to "no-cache".
	MaxAge time.Duration

	// ExcludePrefixes lists URL path prefixes excluded from static and SPA
	// fallback handling (for example, "/api"). Defaults to []string{"/api"} when nil.
	ExcludePrefixes []string
}

// StaticHandler returns an http.Handler that serves static assets, clean-URL
// prerendered HTML files, and optional SPA fallback pages from cfg.FS.
// Mount it via r.Fallback(middleware.StaticHandler(...)) on an httpx.Router so
// API routes and 405 Method Not Allowed responses take precedence automatically.
func StaticHandler(cfg StaticConfig) http.Handler {
	eng := newStaticEngine(cfg)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if eng.tryServe(w, req) {
			return
		}
		httpx.WriteError(w, req, httpx.NotFound("no route matches "+req.Method+" "+req.URL.Path))
	})
}

// Static returns a standard middleware that serves matching files from cfg.FS
// and delegates unhandled requests to the next http.Handler.
func Static(cfg StaticConfig) func(http.Handler) http.Handler {
	eng := newStaticEngine(cfg)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if eng.tryServe(w, req) {
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

type staticEngine struct {
	fsys              fs.FS
	prefix            string
	index             string
	spa               bool
	fallback          string
	cleanURLs         bool
	immutablePrefixes []string
	maxAgeHeader      string
	excludePrefixes   []string
}

func newStaticEngine(cfg StaticConfig) *staticEngine {
	if cfg.FS == nil {
		panic("middleware.Static: FS must not be nil")
	}

	fsys := cfg.FS
	if root := strings.Trim(strings.TrimSpace(cfg.Root), "/"); root != "" && root != "." {
		sub, err := fs.Sub(fsys, root)
		if err != nil {
			panic(fmt.Sprintf("middleware.Static: failed to open Root %q: %v", cfg.Root, err))
		}
		fsys = sub
	}

	index := strings.TrimSpace(cfg.Index)
	if index == "" {
		index = "index.html"
	}

	prefix := strings.TrimSpace(cfg.Prefix)
	if prefix != "" && prefix != "/" {
		if !strings.HasPrefix(prefix, "/") {
			prefix = "/" + prefix
		}
		prefix = strings.TrimRight(prefix, "/")
	} else {
		prefix = ""
	}

	immutable := cfg.ImmutablePrefixes
	if immutable == nil {
		immutable = []string{"/_app/immutable/", "/assets/"}
	}

	exclude := cfg.ExcludePrefixes
	if exclude == nil {
		exclude = []string{"/api"}
	}
	normalizedExclude := make([]string, 0, len(exclude))
	for _, p := range exclude {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		p = strings.TrimRight(p, "/")
		if p != "" {
			normalizedExclude = append(normalizedExclude, p)
		}
	}

	fallback := strings.TrimPrefix(strings.TrimSpace(cfg.Fallback), "/")
	if cfg.SPA && fallback == "" {
		if info, err := fs.Stat(fsys, "200.html"); err == nil && !info.IsDir() {
			fallback = "200.html"
		} else {
			fallback = index
		}
	}

	var maxAgeHdr string
	if cfg.MaxAge > 0 {
		maxAgeHdr = "public, max-age=" + strconv.Itoa(int(cfg.MaxAge.Seconds()))
	}

	return &staticEngine{
		fsys:              fsys,
		prefix:            prefix,
		index:             index,
		spa:               cfg.SPA,
		fallback:          fallback,
		cleanURLs:         !cfg.DisableCleanURLs,
		immutablePrefixes: immutable,
		maxAgeHeader:      maxAgeHdr,
		excludePrefixes:   normalizedExclude,
	}
}

func (e *staticEngine) tryServe(w http.ResponseWriter, req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}

	urlPath := req.URL.Path
	if strings.ContainsRune(urlPath, '\\') || strings.ContainsRune(urlPath, 0) {
		return false
	}

	for _, ex := range e.excludePrefixes {
		if hasPathSegmentPrefix(urlPath, ex) {
			return false
		}
	}

	rel := urlPath
	if e.prefix != "" {
		if !hasPathSegmentPrefix(urlPath, e.prefix) {
			return false
		}
		rel = strings.TrimPrefix(urlPath, e.prefix)
	}

	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if file, info, name, ok := e.openCandidate(cleaned); ok {
		defer func() { _ = file.Close() }()
		e.serveFile(w, req, urlPath, name, info, file)
		return true
	}

	// SPA fallback: only serve the HTML shell for navigation routes (extensionless
	// or .html/.htm), never returning HTML disguised as a missing .js/.css/.png asset.
	if e.spa && e.fallback != "" && isSPARouteCandidate(cleaned) {
		file, err := e.fsys.Open(e.fallback)
		if err != nil {
			return false
		}
		defer func() { _ = file.Close() }()
		info, err := file.Stat()
		if err != nil || info.IsDir() {
			return false
		}
		e.serveFile(w, req, urlPath, e.fallback, info, file)
		return true
	}

	return false
}

func (e *staticEngine) openCandidate(cleaned string) (fs.File, fs.FileInfo, string, bool) {
	if cleaned == "" || cleaned == "." {
		f, info, ok := openRegularFile(e.fsys, e.index)
		return f, info, e.index, ok
	}

	if f, err := e.fsys.Open(cleaned); err == nil {
		info, statErr := f.Stat()
		if statErr == nil && !info.IsDir() {
			return f, info, cleaned, true
		}
		_ = f.Close()
		if statErr == nil && info.IsDir() {
			idxPath := path.Join(cleaned, e.index)
			if idxFile, idxInfo, ok := openRegularFile(e.fsys, idxPath); ok {
				return idxFile, idxInfo, idxPath, true
			}
		}
	}

	if e.cleanURLs && path.Ext(cleaned) == "" {
		htmlPath := cleaned + ".html"
		if f, info, ok := openRegularFile(e.fsys, htmlPath); ok {
			return f, info, htmlPath, true
		}
	}

	return nil, nil, "", false
}

func openRegularFile(fsys fs.FS, name string) (fs.File, fs.FileInfo, bool) {
	if !fs.ValidPath(name) {
		return nil, nil, false
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, nil, false
	}
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		_ = f.Close()
		return nil, nil, false
	}
	return f, info, true
}

func (e *staticEngine) serveFile(
	w http.ResponseWriter,
	req *http.Request,
	urlPath string,
	servedName string,
	info fs.FileInfo,
	file fs.File,
) {
	hdr := w.Header()
	if hdr.Get("Cache-Control") == "" {
		hdr.Set("Cache-Control", e.cacheControlFor(urlPath, servedName))
	}

	if seeker, ok := file.(io.ReadSeeker); ok {
		http.ServeContent(w, req, servedName, info.ModTime(), seeker)
		return
	}

	data, err := io.ReadAll(file)
	if err != nil {
		httpx.WriteError(w, req, httpx.InternalError(err))
		return
	}
	if hdr.Get("Content-Type") == "" {
		ct := mime.TypeByExtension(path.Ext(servedName))
		if ct == "" {
			ct = http.DetectContentType(data)
		}
		hdr.Set("Content-Type", ct)
	}
	http.ServeContent(w, req, servedName, info.ModTime(), bytes.NewReader(data))
}

func (e *staticEngine) cacheControlFor(urlPath, servedName string) string {
	ext := strings.ToLower(path.Ext(servedName))
	if ext == ".html" || ext == ".htm" {
		return "no-cache"
	}
	for _, imm := range e.immutablePrefixes {
		if imm != "" && strings.HasPrefix(urlPath, imm) {
			return "public, max-age=31536000, immutable"
		}
	}
	if e.maxAgeHeader != "" {
		return e.maxAgeHeader
	}
	return "public, max-age=0, must-revalidate"
}

func hasPathSegmentPrefix(urlPath, prefix string) bool {
	if urlPath == prefix {
		return true
	}
	return strings.HasPrefix(urlPath, prefix+"/")
}

func isSPARouteCandidate(cleaned string) bool {
	ext := strings.ToLower(path.Ext(cleaned))
	return ext == "" || ext == ".html" || ext == ".htm"
}
