package httpx

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// DefaultMaxBodyBytes is the default request body limit (1 MiB).
const DefaultMaxBodyBytes int64 = 1 << 20

// Empty represents an omitted request input or response output struct.
type Empty struct{}

// Handler is the canonical typed HTTP handler signature.
type Handler[In, Out any] func(ctx context.Context, in *In) (*Out, error)

// Middleware is a standard net/http middleware wrapper.
type Middleware = func(http.Handler) http.Handler

// ErrorMapper converts an application/domain error into a structured *Error.
// Returning nil falls back to default mapping (errors.AsType[*Error], otherwise 500 InternalError).
type ErrorMapper func(ctx context.Context, err error) *Error

// RouteInfo describes a registered typed route for introspection and TypeScript codegen (tsgen).
type RouteInfo struct {
	Method        string
	Pattern       string
	OperationID   string
	InputType     reflect.Type
	OutputType    reflect.Type
	Params        []ParamInfo
	RequestBody   reflect.Type
	BodyOptional  bool
	RawBody       bool
	ResponseBody  reflect.Type
	DefaultStatus int
}

// RouterOption configures a Router created with New.
type RouterOption func(*Router)

// WithLogger sets the slog.Logger used to record 5xx server errors.
func WithLogger(logger *slog.Logger) RouterOption {
	return func(r *Router) {
		if logger != nil {
			r.logger = logger
		}
	}
}

// WithErrorMapper configures a custom domain-error-to-Error mapper.
func WithErrorMapper(mapper ErrorMapper) RouterOption {
	return func(r *Router) {
		r.errorMapper = mapper
	}
}

// WithMaxBodyBytes sets the default maximum request body size in bytes.
// Pass <= 0 to disable the body size limit.
func WithMaxBodyBytes(n int64) RouterOption {
	return func(r *Router) {
		r.maxBodyBytes = n
	}
}

// WithAllowUnknownFields disables strict unknown JSON member rejection when decoding Body.
func WithAllowUnknownFields() RouterOption {
	return func(r *Router) {
		r.allowUnknownFields = true
	}
}

// WithJSONOptions appends custom encoding/json/v2 options used for marshaling and unmarshaling.
func WithJSONOptions(opts ...json.Options) RouterOption {
	return func(r *Router) {
		r.extraJSONOpts = append(r.extraJSONOpts, opts...)
	}
}

// RouteOption configures an individual route registration.
type RouteOption func(*routeConfig)

// WithMiddleware attaches middleware specific to a single route.
func WithMiddleware(mw ...Middleware) RouteOption {
	return func(cfg *routeConfig) {
		cfg.middlewares = append(cfg.middlewares, mw...)
	}
}

// WithRouteMaxBodyBytes overrides the maximum request body size in bytes for a single route.
func WithRouteMaxBodyBytes(n int64) RouteOption {
	return func(cfg *routeConfig) {
		cfg.maxBodyBytes = &n
	}
}

// WithDefaultStatus overrides the default HTTP success status code for a single route.
func WithDefaultStatus(status int) RouteOption {
	return func(cfg *routeConfig) {
		cfg.defaultStatus = status
	}
}

// WithOperationID sets an explicit operation identifier on RouteInfo (used by tsgen).
func WithOperationID(id string) RouteOption {
	return func(cfg *routeConfig) {
		cfg.operationID = strings.TrimSpace(id)
	}
}

// Router wraps net/http.ServeMux with typed generic route methods, precompiled
// request/response codecs, middleware groups, and structured HTTP errors.
type Router struct {
	mux                *http.ServeMux
	mu                 sync.RWMutex
	middlewares        []Middleware
	composed           http.Handler
	fallback           http.Handler
	routes             []RouteInfo
	logger             *slog.Logger
	errorMapper        ErrorMapper
	maxBodyBytes       int64
	allowUnknownFields bool
	extraJSONOpts      []json.Options
	jsonOptions        json.Options
}

// New creates a new Router configured with sensible production defaults:
// 1 MiB max body size, strict JSON unknown-field rejection, and structured JSON errors.
func New(opts ...RouterOption) *Router {
	r := &Router{
		mux:          http.NewServeMux(),
		logger:       slog.Default(),
		maxBodyBytes: DefaultMaxBodyBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}

	baseOpts := []json.Options{
		json.RejectUnknownMembers(!r.allowUnknownFields),
	}
	baseOpts = append(baseOpts, r.extraJSONOpts...)
	r.jsonOptions = json.JoinOptions(baseOpts...)
	r.rebuildHandler()
	return r
}

// Use appends router-wide middleware applied to all requests (including 404 and 405 responses).
func (r *Router) Use(mw ...Middleware) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range mw {
		if m != nil {
			r.middlewares = append(r.middlewares, m)
		}
	}
	r.rebuildHandler()
}

// Routes returns a copy of all registered typed routes in registration order.
func (r *Router) Routes() []RouteInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]RouteInfo, len(r.routes))
	for i, rt := range r.routes {
		rt.Params = slices.Clone(rt.Params)
		out[i] = rt
	}
	return out
}

// ServeHTTP implements http.Handler.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	req = attachRequestAndRouter(req, r)
	r.mu.RLock()
	h := r.composed
	r.mu.RUnlock()
	h.ServeHTTP(w, req)
}

// Group creates a route group sharing a URL path prefix and optional group-scoped middleware.
func (r *Router) Group(prefix string, mw ...Middleware) *Group {
	return &Group{
		router:      r,
		prefix:      normalizeGroupPrefix(prefix),
		middlewares: filterMiddlewares(mw),
	}
}

// Get registers a typed GET (and HEAD) handler on the router.
func (r *Router) Get[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, http.MethodGet, pattern, h, opts...)
}

// Post registers a typed POST handler on the router.
func (r *Router) Post[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, http.MethodPost, pattern, h, opts...)
}

// Put registers a typed PUT handler on the router.
func (r *Router) Put[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, http.MethodPut, pattern, h, opts...)
}

// Patch registers a typed PATCH handler on the router.
func (r *Router) Patch[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, http.MethodPatch, pattern, h, opts...)
}

// Delete registers a typed DELETE handler on the router.
func (r *Router) Delete[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, http.MethodDelete, pattern, h, opts...)
}

// Method registers a typed handler for an arbitrary HTTP method on the router.
func (r *Router) Method[In, Out any](method, pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(r, "", nil, method, pattern, h, opts...)
}

// Handle registers a raw net/http Handler using standard ServeMux pattern semantics.
func (r *Router) Handle(pattern string, h http.Handler, opts ...RouteOption) {
	r.registerRaw("", nil, pattern, h, opts...)
}

// HandleFunc registers a raw net/http HandlerFunc using standard ServeMux pattern semantics.
func (r *Router) HandleFunc(pattern string, h http.HandlerFunc, opts ...RouteOption) {
	if h == nil {
		panic("httpx: nil HandlerFunc")
	}
	r.registerRaw("", nil, pattern, h, opts...)
}

// Fallback registers a catch-all http.Handler invoked when no registered route
// matches the incoming request path (after 405 Method Not Allowed checks).
// It is ideal for mounting a static asset and SPA frontend handler.
func (r *Router) Fallback(h http.Handler, mw ...Middleware) {
	if h == nil {
		panic("httpx: nil Fallback http.Handler")
	}
	wrapped := chainMiddleware(h, filterMiddlewares(mw))
	r.mu.Lock()
	r.fallback = wrapped
	r.mu.Unlock()
}

// Group scopes routes under a common URL prefix and middleware chain.
type Group struct {
	router      *Router
	prefix      string
	middlewares []Middleware
}

// Use appends middleware to this group for subsequently registered routes and subgroups.
func (g *Group) Use(mw ...Middleware) {
	g.middlewares = append(g.middlewares, filterMiddlewares(mw)...)
}

// Group creates a nested subgroup inheriting this group's prefix and middleware.
func (g *Group) Group(prefix string, mw ...Middleware) *Group {
	combinedMW := make([]Middleware, 0, len(g.middlewares)+len(mw))
	combinedMW = append(combinedMW, g.middlewares...)
	combinedMW = append(combinedMW, filterMiddlewares(mw)...)
	return &Group{
		router:      g.router,
		prefix:      joinGroupPrefixes(g.prefix, prefix),
		middlewares: combinedMW,
	}
}

// Get registers a typed GET (and HEAD) handler on the group.
func (g *Group) Get[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, http.MethodGet, pattern, h, opts...)
}

// Post registers a typed POST handler on the group.
func (g *Group) Post[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, http.MethodPost, pattern, h, opts...)
}

// Put registers a typed PUT handler on the group.
func (g *Group) Put[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, http.MethodPut, pattern, h, opts...)
}

// Patch registers a typed PATCH handler on the group.
func (g *Group) Patch[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, http.MethodPatch, pattern, h, opts...)
}

// Delete registers a typed DELETE handler on the group.
func (g *Group) Delete[In, Out any](pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, http.MethodDelete, pattern, h, opts...)
}

// Method registers a typed handler for an arbitrary HTTP method on the group.
func (g *Group) Method[In, Out any](method, pattern string, h Handler[In, Out], opts ...RouteOption) {
	registerTyped(g.router, g.prefix, g.middlewares, method, pattern, h, opts...)
}

// Handle registers a raw net/http Handler under the group's prefix and middleware.
func (g *Group) Handle(pattern string, h http.Handler, opts ...RouteOption) {
	g.router.registerRaw(g.prefix, g.middlewares, pattern, h, opts...)
}

// HandleFunc registers a raw net/http HandlerFunc under the group's prefix and middleware.
func (g *Group) HandleFunc(pattern string, h http.HandlerFunc, opts ...RouteOption) {
	if h == nil {
		panic("httpx: nil HandlerFunc")
	}
	g.router.registerRaw(g.prefix, g.middlewares, pattern, h, opts...)
}

type routeConfig struct {
	middlewares   []Middleware
	maxBodyBytes  *int64
	defaultStatus int
	operationID   string
}

func (r *Router) rebuildHandler() {
	core := http.HandlerFunc(r.dispatch)
	r.composed = chainMiddleware(core, r.middlewares)
}

func (r *Router) dispatch(w http.ResponseWriter, req *http.Request) {
	h, pattern := r.mux.Handler(req)
	if pattern != "" {
		r.mux.ServeHTTP(w, req)
		return
	}

	// Unmatched path or unmatched HTTP method: probe ServeMux's built-in handler
	// so 405 Method Not Allowed preserves ServeMux's exact Allow header calculation.
	probe := statusProbeWriter{header: make(http.Header)}
	h.ServeHTTP(&probe, req)
	if probe.status == http.StatusMethodNotAllowed {
		if allow := probe.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		writeError(w, req, MethodNotAllowed("method "+req.Method+" is not allowed for "+req.URL.Path), r.jsonOptions)
		return
	}

	r.mu.RLock()
	fb := r.fallback
	r.mu.RUnlock()
	if fb != nil {
		fb.ServeHTTP(w, req)
		return
	}

	writeError(w, req, NotFound("no route matches "+req.Method+" "+req.URL.Path), r.jsonOptions)
}

func registerTyped[In, Out any](
	r *Router,
	groupPrefix string,
	groupMW []Middleware,
	method string,
	pattern string,
	h Handler[In, Out],
	opts ...RouteOption,
) {
	if h == nil {
		panic("httpx: nil Handler")
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		panic("httpx: HTTP method must not be empty")
	}

	var cfg routeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	displayPattern, muxPattern := buildTypedPatterns(method, groupPrefix, pattern)
	inPlan := compileInputPlan[In](method, displayPattern)
	outPlan := compileOutputPlan[Out](method, displayPattern, cfg.defaultStatus)

	maxBody := r.maxBodyBytes
	if cfg.maxBodyBytes != nil {
		maxBody = *cfg.maxBodyBytes
	}

	opID := cfg.operationID
	if opID == "" {
		opID = deriveOperationID(h, method, displayPattern)
	}

	var reqBodyType reflect.Type
	if inPlan.hasBody {
		reqBodyType = inPlan.bodyType
		if reqBodyType.Kind() == reflect.Pointer {
			reqBodyType = reqBodyType.Elem()
		}
	}

	info := RouteInfo{
		Method:        method,
		Pattern:       displayPattern,
		OperationID:   opID,
		InputType:     inPlan.inputType,
		OutputType:    outPlan.outputType,
		Params:        slices.Clone(inPlan.params),
		RequestBody:   reqBodyType,
		BodyOptional:  inPlan.bodyOptional,
		RawBody:       inPlan.hasRawBody,
		ResponseBody:  outPlan.responseBodyType,
		DefaultStatus: outPlan.defaultStatus,
	}

	jsonOpts := r.jsonOptions

	var core http.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		req = attachRequest(req)
		ctx := req.Context()

		in, bindErr := inPlan.bindAndValidate(w, req, maxBody, jsonOpts)
		if bindErr != nil {
			r.handleError(ctx, w, req, bindErr)
			return
		}

		out, err := h(ctx, in)
		if err != nil {
			r.handleError(ctx, w, req, err)
			return
		}

		if outPlan.bodyKind == bodyStream {
			tracker := &streamResponseTracker{ResponseWriter: w}
			if writeErr := outPlan.writeResponse(tracker, req, out, jsonOpts); writeErr != nil {
				if !tracker.wroteHeader {
					r.handleError(ctx, w, req, writeErr)
				} else {
					r.logServerError(ctx, req, http.StatusInternalServerError, writeErr)
				}
			}
			return
		}

		if writeErr := outPlan.writeResponse(w, req, out, jsonOpts); writeErr != nil {
			r.handleError(ctx, w, req, writeErr)
		}
	})

	allMW := make([]Middleware, 0, len(groupMW)+len(cfg.middlewares))
	allMW = append(allMW, groupMW...)
	allMW = append(allMW, filterMiddlewares(cfg.middlewares)...)
	wrapped := chainMiddleware(core, allMW)

	r.mux.Handle(muxPattern, wrapped)

	r.mu.Lock()
	r.routes = append(r.routes, info)
	r.mu.Unlock()
}

func (r *Router) registerRaw(
	groupPrefix string,
	groupMW []Middleware,
	pattern string,
	h http.Handler,
	opts ...RouteOption,
) {
	if h == nil {
		panic("httpx: nil http.Handler")
	}
	var cfg routeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	muxPattern := joinRawPattern(groupPrefix, pattern)
	allMW := make([]Middleware, 0, len(groupMW)+len(cfg.middlewares))
	allMW = append(allMW, groupMW...)
	allMW = append(allMW, filterMiddlewares(cfg.middlewares)...)
	wrapped := chainMiddleware(h, allMW)

	r.mux.Handle(muxPattern, wrapped)
}

func (r *Router) handleError(ctx context.Context, w http.ResponseWriter, req *http.Request, err error) {
	var httpErr *Error
	if r.errorMapper != nil {
		httpErr = r.errorMapper(ctx, err)
	}
	if httpErr == nil {
		if target, ok := errors.AsType[*Error](err); ok && target != nil {
			httpErr = target
		} else {
			httpErr = InternalError(err)
		}
	}

	status := httpErr.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	if status >= 500 {
		cause := httpErr.Cause
		if cause == nil {
			cause = err
		}
		r.logServerError(ctx, req, status, cause)
	}

	writeError(w, req, httpErr, r.jsonOptions)
}

func (r *Router) logServerError(ctx context.Context, req *http.Request, status int, err error) {
	if r.logger == nil {
		return
	}
	var method, path string
	if req != nil {
		method = req.Method
		if req.URL != nil {
			path = req.URL.Path
		}
	}
	r.logger.ErrorContext(ctx, "http server error",
		slog.String("method", method),
		slog.String("path", path),
		slog.Int("status", status),
		slog.Any("err", err),
	)
}

func chainMiddleware(h http.Handler, mws []Middleware) http.Handler {
	for _, mw := range slices.Backward(mws) {
		if mw != nil {
			h = mw(h)
		}
	}
	return h
}

func filterMiddlewares(mws []Middleware) []Middleware {
	var out []Middleware
	for _, m := range mws {
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

func normalizeGroupPrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

func joinGroupPrefixes(base, sub string) string {
	b := normalizeGroupPrefix(base)
	s := normalizeGroupPrefix(sub)
	if b == "" {
		return s
	}
	if s == "" {
		return b
	}
	return b + s
}

func buildTypedPatterns(method, groupPrefix, pattern string) (displayPattern, muxPattern string) {
	p := strings.TrimSpace(pattern)
	if p == "" || p == "/" || p == "/{$}" {
		if groupPrefix == "" {
			return "/", method + " /{$}"
		}
		return groupPrefix, method + " " + groupPrefix
	}

	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}

	// Preserve explicit trailing-slash exact match ("/users/{$}"),
	// while stripping accidental trailing slashes ("/users/" -> "/users")
	// so typed endpoints never silently become ServeMux subtree catch-alls.
	if strings.HasSuffix(p, "/{$}") {
		trimmed := strings.TrimSuffix(p, "{$}")
		fullDisplay := groupPrefix + trimmed
		fullMux := groupPrefix + p
		return fullDisplay, method + " " + fullMux
	}

	p = strings.TrimRight(p, "/")
	full := groupPrefix + p
	if full == "" || full == "/" {
		return "/", method + " /{$}"
	}
	return full, method + " " + full
}

func joinRawPattern(groupPrefix, pattern string) string {
	p := strings.TrimSpace(pattern)
	if groupPrefix == "" {
		return p
	}

	if idx := strings.IndexAny(p, " \t"); idx > 0 {
		methodPart := strings.TrimSpace(p[:idx])
		rest := strings.TrimSpace(p[idx+1:])
		return methodPart + " " + joinRawPath(groupPrefix, rest)
	}
	return joinRawPath(groupPrefix, p)
}

func joinRawPath(groupPrefix, path string) string {
	if path == "" {
		return groupPrefix
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return groupPrefix + path
}

func deriveOperationID(fn any, method, pattern string) string {
	if name := extractGoFuncName(fn); name != "" {
		return lowerCamel(name)
	}
	return methodPathToCamel(method, pattern)
}

func extractGoFuncName(fn any) string {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func {
		return ""
	}
	rf := runtime.FuncForPC(v.Pointer())
	if rf == nil {
		return ""
	}
	full := rf.Name()
	if full == "" {
		return ""
	}

	full = strings.TrimSuffix(full, "-fm")
	if bracket := strings.IndexByte(full, '['); bracket >= 0 {
		full = full[:bracket]
	}

	if slash := strings.LastIndexByte(full, '/'); slash >= 0 {
		full = full[slash+1:]
	}

	parts := strings.Split(full, ".")
	last := parts[len(parts)-1]
	if last == "" || isAnonymousClosureName(last) {
		return ""
	}
	return last
}

func isAnonymousClosureName(seg string) bool {
	if !strings.HasPrefix(seg, "func") || len(seg) <= 4 {
		return false
	}
	for _, r := range seg[4:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func methodPathToCamel(method, pattern string) string {
	var words []string
	words = append(words, strings.ToLower(method))

	for seg := range strings.SplitSeq(pattern, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "{$}" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
			name = strings.TrimSuffix(name, "...")
			if name != "" {
				words = append(words, "by", name)
			}
			continue
		}
		for part := range strings.FieldsFuncSeq(seg, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			if part != "" {
				words = append(words, part)
			}
		}
	}

	var b strings.Builder
	for i, w := range words {
		if i == 0 {
			b.WriteString(strings.ToLower(w))
			continue
		}
		b.WriteString(upperFirst(w))
	}
	return b.String()
}

func lowerCamel(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	i := 0
	for i < len(runes) && unicode.IsUpper(runes[i]) {
		i++
	}
	if i == 0 {
		return s
	}
	if i == 1 {
		runes[0] = unicode.ToLower(runes[0])
		return string(runes)
	}
	if i == len(runes) {
		return strings.ToLower(s)
	}
	for j := 0; j < i-1; j++ {
		runes[j] = unicode.ToLower(runes[j])
	}
	return string(runes)
}

func upperFirst(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

type statusProbeWriter struct {
	header http.Header
	status int
}

func (p *statusProbeWriter) Header() http.Header { return p.header }
func (p *statusProbeWriter) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
}
func (p *statusProbeWriter) Write(b []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}
	return len(b), nil
}

type streamResponseTracker struct {
	http.ResponseWriter
	wroteHeader bool
}

func (s *streamResponseTracker) WriteHeader(code int) {
	s.wroteHeader = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *streamResponseTracker) Write(b []byte) (int, error) {
	s.wroteHeader = true
	return s.ResponseWriter.Write(b)
}

func (s *streamResponseTracker) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}
