package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codedbyshoe/bridge/server"
)

func TestServerDefaultsAndTimeoutDisabling(t *testing.T) {
	t.Parallel()

	s := server.New(http.NotFoundHandler())
	raw := s.HTTPServer()
	if s.Addr() != server.DefaultAddr ||
		raw.ReadHeaderTimeout != server.DefaultReadHeaderTimeout ||
		raw.ReadTimeout != server.DefaultReadTimeout ||
		raw.WriteTimeout != server.DefaultWriteTimeout ||
		raw.IdleTimeout != server.DefaultIdleTimeout ||
		raw.MaxHeaderBytes != server.DefaultMaxHeaderBytes {
		t.Fatalf("unexpected default server settings: %+v", raw)
	}

	sNoWriteTimeout := server.New(http.NotFoundHandler(), server.Config{
		Addr:         "127.0.0.1:9090",
		WriteTimeout: -1,
	})
	if sNoWriteTimeout.HTTPServer().WriteTimeout != 0 {
		t.Fatalf("expected WriteTimeout < 0 to disable timeout (0), got %v", sNoWriteTimeout.HTTPServer().WriteTimeout)
	}
}

func TestServerGracefulShutdownDrainsInFlightRequestsAndRunsHooks(t *testing.T) {
	t.Parallel()

	requestStarted := make(chan struct{})
	allowFinish := make(chan struct{})
	var requestFinished atomic.Bool
	var hookSawFinishedRequest atomic.Bool

	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(requestStarted)
		<-allowFinish
		// Verify req.Context() was NOT prematurely canceled when server shutdown began.
		if err := req.Context().Err(); err != nil {
			http.Error(w, "request context prematurely canceled: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		requestFinished.Store(true)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "drained-cleanly")
	})

	srv := server.New(handler, server.Config{
		Logger:          slog.New(slog.DiscardHandler),
		ShutdownTimeout: 3 * time.Second,
		OnShutdown: []func(context.Context) error{
			func(ctx context.Context) error {
				hookSawFinishedRequest.Store(requestFinished.Load())
				return nil
			},
		},
	})

	ln := newPipeListener()
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ctx, ln)
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return ln.DialContext(ctx)
			},
		},
	}

	type clientResult struct {
		status int
		body   string
		err    error
	}
	resCh := make(chan clientResult, 1)
	go func() {
		resp, reqErr := client.Get("http://pipe.local/work")
		if reqErr != nil {
			resCh <- clientResult{err: reqErr}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		resCh <- clientResult{status: resp.StatusCode, body: string(b)}
	}()

	select {
	case <-requestStarted:
	case res := <-resCh:
		t.Fatalf("request failed before reaching handler: %v", res.err)
	}

	if srv.Addr() != ln.Addr().String() {
		t.Fatalf("srv.Addr() = %q, want %q", srv.Addr(), ln.Addr().String())
	}

	// Trigger graceful shutdown while handler is still mid-flight
	cancel()
	time.Sleep(25 * time.Millisecond)
	close(allowFinish)

	res := <-resCh
	if res.err != nil {
		t.Fatalf("in-flight HTTP request failed: %v", res.err)
	}
	if res.status != http.StatusOK || res.body != "drained-cleanly" {
		t.Fatalf("unexpected drained response: status=%d body=%q", res.status, res.body)
	}

	if serveErr := <-serveErrCh; serveErr != nil {
		t.Fatalf("Serve returned unexpected error on graceful shutdown: %v", serveErr)
	}
	if !hookSawFinishedRequest.Load() {
		t.Fatalf("expected OnShutdown hook to execute after in-flight request drained")
	}
}

func TestServerNilListenerAndPanicContracts(t *testing.T) {
	t.Parallel()

	srv := server.New(http.NotFoundHandler(), server.Config{
		Logger: slog.New(slog.DiscardHandler),
	})
	if err := srv.Serve(context.Background(), nil); err == nil {
		t.Fatalf("expected error on nil listener")
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatalf("expected panic on nil handler")
			}
		}()
		_ = server.New(nil)
	}()
}

func TestServerDrainDoneAndOnDrainUnblockLongLivedStreams(t *testing.T) {
	t.Parallel()

	// Outside Server.Serve, DrainDone returns nil so select blocks safely without panicking.
	if server.DrainDone(nil) != nil || server.DrainDone(context.Background()) != nil {
		t.Fatalf("expected DrainDone outside Server to return nil channel")
	}

	streamReady := make(chan struct{})
	brokerClosed := make(chan struct{})
	var onDrainCalled atomic.Bool
	var onShutdownSawActiveBudget atomic.Bool

	mux := http.NewServeMux()
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, req *http.Request) {
		ctrl := http.NewResponseController(w)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, ": connected\n\n")
		_ = ctrl.Flush()
		close(streamReady)

		select {
		case <-req.Context().Done():
		case <-server.DrainDone(req.Context()):
		case <-brokerClosed:
		}
	})

	srv := server.New(mux, server.Config{
		Logger:          slog.New(slog.DiscardHandler),
		ShutdownTimeout: 3 * time.Second,
		OnDrain: []func(){
			func() {
				onDrainCalled.Store(true)
				close(brokerClosed)
			},
		},
		OnShutdown: []func(context.Context) error{
			func(ctx context.Context) error {
				onShutdownSawActiveBudget.Store(ctx.Err() == nil)
				return nil
			},
		},
	})

	ln := newPipeListener()
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ctx, ln)
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return ln.DialContext(ctx)
			},
		},
	}

	respCh := make(chan error, 1)
	go func() {
		resp, err := client.Get("http://pipe.local/events")
		if err != nil {
			respCh <- err
			return
		}
		defer func() { _ = resp.Body.Close() }()
		_, err = io.ReadAll(resp.Body)
		respCh <- err
	}()

	<-streamReady

	start := time.Now()
	cancel()

	if err := <-serveErrCh; err != nil {
		t.Fatalf("Serve returned error during stream drain: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("expected stream to exit immediately on drain, took %v", elapsed)
	}
	if err := <-respCh; err != nil {
		t.Fatalf("SSE client read error on graceful drain: %v", err)
	}
	if !onDrainCalled.Load() || !onShutdownSawActiveBudget.Load() {
		t.Fatalf("expected OnDrain and OnShutdown to run cleanly: onDrain=%v onShutdownBudget=%v",
			onDrainCalled.Load(), onShutdownSawActiveBudget.Load())
	}
}

func TestServerOnShutdownReceivesFreshTimeoutBudgetAfterStalledHTTPDrain(t *testing.T) {
	t.Parallel()

	handlerEntered := make(chan struct{})
	releaseStalledHandler := make(chan struct{})
	defer close(releaseStalledHandler)

	var hookCtxErr error
	var hookHasDeadline atomic.Bool

	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(handlerEntered)
		<-releaseStalledHandler
	})

	srv := server.New(handler, server.Config{
		Logger:          slog.New(slog.DiscardHandler),
		ShutdownTimeout: 40 * time.Millisecond,
		OnShutdown: []func(context.Context) error{
			func(ctx context.Context) error {
				hookCtxErr = ctx.Err()
				_, ok := ctx.Deadline()
				hookHasDeadline.Store(ok)
				return nil
			},
		},
	})

	ln := newPipeListener()
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ctx, ln)
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return ln.DialContext(ctx)
			},
		},
	}
	go func() {
		resp, err := client.Get("http://pipe.local/stalled")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()

	<-handlerEntered
	cancel()

	serveErr := <-serveErrCh
	if !errors.Is(serveErr, context.DeadlineExceeded) {
		t.Fatalf("expected httpServer.Shutdown DeadlineExceeded, got %v", serveErr)
	}
	if hookCtxErr != nil || !hookHasDeadline.Load() {
		t.Fatalf("expected OnShutdown hook to receive fresh unexpired timeout budget, got err=%v hasDeadline=%v",
			hookCtxErr, hookHasDeadline.Load())
	}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe:0" }

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeAddr{}
}

func (l *pipeListener) DialContext(ctx context.Context) (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, errors.New("listener closed")
	default:
	}
	clientConn, serverConn := net.Pipe()
	select {
	case l.conns <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, errors.New("listener closed")
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}
