package httpx_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/httpx"
	"github.com/codedbyshoe/bridge/server"
)

type itemDTO struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type listNilSliceOutput struct {
	TotalCount int           `header:"X-Total-Count"`
	OptionalH  *int          `header:"X-Optional"`
	MultiH     []string      `header:"X-Tag"`
	Expires    time.Time     `header:"Expires"`
	Cookie     *http.Cookie
	Cookies    []*http.Cookie
	Body       struct {
		Items []itemDTO `json:"items"`
	}
}

func TestResponseJSONv2NilSliceHeadersAndCookies(t *testing.T) {
	t.Parallel()

	expTime := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	r := httpx.New()
	r.Get("/items", func(ctx context.Context, _ *httpx.Empty) (*listNilSliceOutput, error) {
		out := &listNilSliceOutput{
			TotalCount: 0, // 0 must still be emitted as "0"
			OptionalH:  nil,
			MultiH:     []string{"one", "two"},
			Expires:    expTime,
			Cookie:     &http.Cookie{Name: "a", Value: "1", Path: "/"},
			Cookies:    []*http.Cookie{{Name: "b", Value: "2", Path: "/"}},
		}
		// Intentionally leave out.Body.Items as nil to verify encoding/json/v2 emits [] rather than null.
		return out, nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"items":[]}` {
		t.Fatalf("expected nil slice to encode as [], got %s", got)
	}
	if rec.Header().Get("X-Total-Count") != "0" {
		t.Fatalf("expected X-Total-Count: 0, got %q", rec.Header().Get("X-Total-Count"))
	}
	if rec.Header().Get("X-Optional") != "" {
		t.Fatalf("expected nil *int header to be omitted, got %q", rec.Header().Get("X-Optional"))
	}
	if tags := rec.Header().Values("X-Tag"); len(tags) != 2 || tags[0] != "one" || tags[1] != "two" {
		t.Fatalf("unexpected multi-value header X-Tag: %v", tags)
	}
	if rec.Header().Get("Expires") != expTime.Format(http.TimeFormat) {
		t.Fatalf("unexpected Expires header: %q", rec.Header().Get("Expires"))
	}
	if len(rec.Result().Cookies()) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(rec.Result().Cookies()))
	}

	// HEAD request must preserve status and headers while omitting body bytes
	recHead := httptest.NewRecorder()
	r.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/items", nil))
	if recHead.Code != http.StatusOK {
		t.Fatalf("HEAD got status %d, want 200", recHead.Code)
	}
	if recHead.Body.Len() != 0 {
		t.Fatalf("HEAD should have empty body, got %q", recHead.Body.String())
	}
}

type trackingReadCloser struct {
	io.Reader
	closed bool
}

func (t *trackingReadCloser) Close() error {
	t.closed = true
	return nil
}

type rawBytesOutput struct {
	ContentType string `header:"Content-Type"`
	Body        []byte
}

type rawStringOutput struct {
	Body string
}

type readerOutput struct {
	ContentType string `header:"Content-Type"`
	Body        io.ReadCloser
}

type streamOutput struct {
	ContentType string `header:"Content-Type"`
	Stream      func(w http.ResponseWriter) error
}

func TestResponseRawBytesStringReaderAndStream(t *testing.T) {
	t.Parallel()

	r := httpx.New(httpx.WithLogger(slog.New(slog.DiscardHandler)))

	r.Get("/bytes", func(ctx context.Context, _ *httpx.Empty) (*rawBytesOutput, error) {
		return &rawBytesOutput{
			ContentType: "application/pdf",
			Body:        []byte("%PDF-1.7"),
		}, nil
	})

	r.Get("/text", func(ctx context.Context, _ *httpx.Empty) (*rawStringOutput, error) {
		return &rawStringOutput{Body: "hello world"}, nil
	})

	rc := &trackingReadCloser{Reader: strings.NewReader("streamed-file")}
	r.Get("/download", func(ctx context.Context, _ *httpx.Empty) (*readerOutput, error) {
		return &readerOutput{
			ContentType: "text/csv",
			Body:        rc,
		}, nil
	})

	r.Get("/events", func(ctx context.Context, _ *httpx.Empty) (*streamOutput, error) {
		return &streamOutput{
			ContentType: "text/event-stream",
			Stream: func(w http.ResponseWriter) error {
				ctrl := http.NewResponseController(w)
				_, _ = io.WriteString(w, "data: ping\n\n")
				return ctrl.Flush()
			},
		}, nil
	})

	r.Get("/events-fail-before-write", func(ctx context.Context, _ *httpx.Empty) (*streamOutput, error) {
		return &streamOutput{
			ContentType: "text/event-stream",
			Stream: func(w http.ResponseWriter) error {
				return errors.New("upstream unavailable")
			},
		}, nil
	})

	// Bytes
	recBytes := httptest.NewRecorder()
	r.ServeHTTP(recBytes, httptest.NewRequest(http.MethodGet, "/bytes", nil))
	if recBytes.Header().Get("Content-Type") != "application/pdf" || recBytes.Body.String() != "%PDF-1.7" {
		t.Fatalf("unexpected bytes response: ct=%q body=%q", recBytes.Header().Get("Content-Type"), recBytes.Body.String())
	}

	// String
	recText := httptest.NewRecorder()
	r.ServeHTTP(recText, httptest.NewRequest(http.MethodGet, "/text", nil))
	if recText.Header().Get("Content-Type") != "text/plain; charset=utf-8" || recText.Body.String() != "hello world" {
		t.Fatalf("unexpected text response: ct=%q body=%q", recText.Header().Get("Content-Type"), recText.Body.String())
	}

	// ReadCloser
	recDL := httptest.NewRecorder()
	r.ServeHTTP(recDL, httptest.NewRequest(http.MethodGet, "/download", nil))
	if !rc.closed || recDL.Body.String() != "streamed-file" {
		t.Fatalf("expected ReadCloser to be streamed and closed: closed=%v body=%q", rc.closed, recDL.Body.String())
	}

	// SSE Stream with ResponseController.Flush via Unwrap()
	recSSE := httptest.NewRecorder()
	r.ServeHTTP(recSSE, httptest.NewRequest(http.MethodGet, "/events", nil))
	if recSSE.Header().Get("Content-Type") != "text/event-stream" || !recSSE.Flushed || recSSE.Body.String() != "data: ping\n\n" {
		t.Fatalf("unexpected SSE response: ct=%q flushed=%v body=%q", recSSE.Header().Get("Content-Type"), recSSE.Flushed, recSSE.Body.String())
	}

	// Stream failing before writing headers should cleanly render 500 error JSON
	recFail := httptest.NewRecorder()
	r.ServeHTTP(recFail, httptest.NewRequest(http.MethodGet, "/events-fail-before-write", nil))
	if recFail.Code != http.StatusInternalServerError || recFail.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("expected 500 Error response on pre-write stream failure, got status=%d ct=%q", recFail.Code, recFail.Header().Get("Content-Type"))
	}
}

type unmarshalableFloatOutput struct {
	Body struct {
		Value float64 `json:"value"`
	}
}

func TestResponseJSONMarshalFailureProducesClean500Error(t *testing.T) {
	t.Parallel()

	r := httpx.New(httpx.WithLogger(slog.New(slog.DiscardHandler)))
	r.Get("/nan", func(ctx context.Context, _ *httpx.Empty) (*unmarshalableFloatOutput, error) {
		out := &unmarshalableFloatOutput{}
		out.Body.Value = math.NaN()
		return out, nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nan", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("got status %d, want 500", rec.Code)
	}
	if rec.Header().Get("Content-Type") != httpx.ErrorMediaType {
		t.Fatalf("got Content-Type %q, want %q", rec.Header().Get("Content-Type"), httpx.ErrorMediaType)
	}
}

type customTextHeader string

func (c customTextHeader) MarshalText() ([]byte, error) {
	return []byte("text-" + string(c)), nil
}

type customStringerHeader struct{ val string }

func (c customStringerHeader) String() string { return c.val }

type statusAndCustomHeadersOutput struct {
	Status   int
	Flag     bool                 `header:"X-Flag"`
	Quota    uint64               `header:"X-Quota"`
	Marsh    customTextHeader     `header:"X-Marshaled"`
	Stringer customStringerHeader `header:"X-Stringer"`
	Body     map[string]int
}

func TestResponseCustomStatusHeadersAndJSONOptions(t *testing.T) {
	t.Parallel()

	r := httpx.New(httpx.WithJSONOptions(json.Deterministic(true)))
	r.Post("/created", func(ctx context.Context, _ *httpx.Empty) (*statusAndCustomHeadersOutput, error) {
		return &statusAndCustomHeadersOutput{
			Status:   http.StatusCreated,
			Flag:     true,
			Quota:    99,
			Marsh:    "ok",
			Stringer: customStringerHeader{val: "str-val"},
			Body:     map[string]int{"b": 2, "a": 1},
		}, nil
	})
	r.HandleFunc("GET /ping", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/created", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("got status %d, want 201", rec.Code)
	}
	if rec.Header().Get("X-Flag") != "true" ||
		rec.Header().Get("X-Quota") != "99" ||
		rec.Header().Get("X-Marshaled") != "text-ok" ||
		rec.Header().Get("X-Stringer") != "str-val" {
		t.Fatalf("unexpected custom headers: %v", rec.Header())
	}
	if rec.Body.String() != `{"a":1,"b":2}` {
		t.Fatalf("expected deterministic map JSON order, got %s", rec.Body.String())
	}

	recPing := httptest.NewRecorder()
	r.ServeHTTP(recPing, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if recPing.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", recPing.Code)
	}
}

func TestOutputStreamClearsServerWriteTimeout(t *testing.T) {
	t.Parallel()

	r := httpx.New(httpx.WithLogger(slog.New(slog.DiscardHandler)))
	r.Get("/events", func(ctx context.Context, _ *httpx.Empty) (*streamOutput, error) {
		return &streamOutput{
			ContentType: "text/event-stream",
			Stream: func(w http.ResponseWriter) error {
				ctrl := http.NewResponseController(w)
				for _, msg := range []string{"one", "two", "three"} {
					if _, err := io.WriteString(w, "data: "+msg+"\n\n"); err != nil {
						return err
					}
					if err := ctrl.Flush(); err != nil {
						return err
					}
					time.Sleep(35 * time.Millisecond)
				}
				return nil
			},
		}, nil
	})

	// Configure a short 40ms Server WriteTimeout while the stream runs >100ms.
	srv := server.New(r, server.Config{
		Logger:       slog.New(slog.DiscardHandler),
		WriteTimeout: 40 * time.Millisecond,
	})

	ln := newInMemoryListener()
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.Serve(ctx, ln)
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return ln.Dial(ctx)
			},
		},
	}

	resp, err := client.Get("http://pipe.local/events")
	if err != nil {
		t.Fatalf("GET /events failed: %v", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("expected Output.Stream to survive past Server WriteTimeout, got read error: %v", readErr)
	}
	want := "data: one\n\ndata: two\n\ndata: three\n\n"
	if string(body) != want {
		t.Fatalf("got stream body %q, want %q", string(body), want)
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("server shutdown error: %v", err)
	}
}

type inMemoryAddr struct{}

func (inMemoryAddr) Network() string { return "pipe" }
func (inMemoryAddr) String() string  { return "pipe:0" }

type inMemoryListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newInMemoryListener() *inMemoryListener {
	return &inMemoryListener{
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (l *inMemoryListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *inMemoryListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *inMemoryListener) Addr() net.Addr { return inMemoryAddr{} }

func (l *inMemoryListener) Dial(ctx context.Context) (net.Conn, error) {
	c1, c2 := net.Pipe()
	select {
	case l.conns <- c2:
		return c1, nil
	case <-l.closed:
		_ = c1.Close()
		_ = c2.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = c1.Close()
		_ = c2.Close()
		return nil, ctx.Err()
	}
}
