package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultAddr              = ":8080"
	DefaultReadHeaderTimeout = 5 * time.Second
	DefaultReadTimeout       = 15 * time.Second
	DefaultWriteTimeout      = 30 * time.Second
	DefaultIdleTimeout       = 60 * time.Second
	DefaultShutdownTimeout   = 10 * time.Second
	DefaultMaxHeaderBytes    = 1 << 20 // 1 MiB
)

// Config configures a Server created with New.
type Config struct {
	// Addr is the TCP bind address (for example, ":8080" or "127.0.0.1:3000").
	// Defaults to DefaultAddr (":8080").
	Addr string

	// Logger records server startup, shutdown, and error events.
	// Defaults to slog.Default().
	Logger *slog.Logger

	// ReadHeaderTimeout limits how long the server waits to read request headers,
	// protecting against Slowloris attacks. Defaults to 5s (set < 0 to disable).
	ReadHeaderTimeout time.Duration

	// ReadTimeout limits the total duration for reading the entire request.
	// Defaults to 15s (set < 0 to disable).
	ReadTimeout time.Duration

	// WriteTimeout limits response write duration. Defaults to 30s
	// (set < 0 to disable for unbounded Server-Sent Events endpoints, or extend
	// deadlines per-request via http.ResponseController).
	WriteTimeout time.Duration

	// IdleTimeout limits how long keep-alive connections remain open between requests.
	// Defaults to 60s (set < 0 to disable).
	IdleTimeout time.Duration

	// ShutdownTimeout bounds how long graceful shutdown waits for active requests
	// and OnShutdown hooks to finish. Defaults to 10s.
	ShutdownTimeout time.Duration

	// MaxHeaderBytes bounds the total size of request headers. Defaults to 1 MiB.
	MaxHeaderBytes int

	// TLSConfig enables HTTPS when non-nil.
	TLSConfig *tls.Config

	// OnDrain registers functions executed immediately when graceful shutdown
	// begins, before http.Server.Shutdown waits for active connections to close.
	// Use OnDrain to close long-lived SSE brokers or WebSocket hubs so open
	// streams exit promptly.
	OnDrain []func()

	// OnShutdown registers cleanup functions executed in order after in-flight
	// HTTP requests finish draining (for example, flushing background workers
	// and closing database pools). Each hook run receives a fresh ShutdownTimeout
	// context budget independent of HTTP connection draining.
	OnShutdown []func(context.Context) error
}

// Server manages the lifecycle of a production net/http.Server.
type Server struct {
	httpServer      *http.Server
	logger          *slog.Logger
	shutdownTimeout time.Duration
	onDrain         []func()
	onShutdown      []func(context.Context) error

	mu        sync.RWMutex
	boundAddr string
}

// DrainDone returns a channel that is closed immediately when the enclosing
// Server begins graceful shutdown. If ctx did not originate from a bridge
// Server (for example, in unit tests using httptest), DrainDone returns nil,
// which blocks forever safely in a select statement.
func DrainDone(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	ch, _ := ctx.Value(drainChanContextKey{}).(<-chan struct{})
	return ch
}

// New constructs a Server wrapping handler with production timeout defaults.
func New(handler http.Handler, cfg ...Config) *Server {
	if handler == nil {
		panic("server.New: handler must not be nil")
	}
	if len(cfg) > 1 {
		panic("server.New: expected at most one Config struct")
	}

	var c Config
	if len(cfg) == 1 {
		c = cfg[0]
	}

	addr := strings.TrimSpace(c.Addr)
	if addr == "" {
		addr = DefaultAddr
	}

	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}

	shutdownTimeout := c.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = DefaultShutdownTimeout
	}

	maxHeaders := c.MaxHeaderBytes
	if maxHeaders <= 0 {
		maxHeaders = DefaultMaxHeaderBytes
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: resolveDuration(c.ReadHeaderTimeout, DefaultReadHeaderTimeout),
		ReadTimeout:       resolveDuration(c.ReadTimeout, DefaultReadTimeout),
		WriteTimeout:      resolveDuration(c.WriteTimeout, DefaultWriteTimeout),
		IdleTimeout:       resolveDuration(c.IdleTimeout, DefaultIdleTimeout),
		MaxHeaderBytes:    maxHeaders,
		TLSConfig:         c.TLSConfig,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	return &Server{
		httpServer:      httpSrv,
		logger:          logger,
		shutdownTimeout: shutdownTimeout,
		onDrain:         slices.Clone(c.OnDrain),
		onShutdown:      slices.Clone(c.OnShutdown),
	}
}

// Run binds the configured TCP address, listens for SIGINT and SIGTERM (as well
// as ctx cancellation), and performs a graceful shutdown when signaled.
func (s *Server) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var lc net.ListenConfig
	ln, err := lc.Listen(sigCtx, "tcp", s.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("server: listen %s: %w", s.httpServer.Addr, err)
	}

	return s.Serve(sigCtx, ln)
}

// Serve accepts connections on an existing net.Listener and blocks until the
// listener fails or ctx is canceled, draining active requests within ShutdownTimeout.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ln == nil {
		return errors.New("server: listener must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	bound := ln.Addr().String()
	s.mu.Lock()
	s.boundAddr = bound
	s.mu.Unlock()

	// Preserve context values for handlers without canceling active in-flight
	// database queries the instant shutdown begins; ShutdownTimeout governs draining,
	// while DrainDone notifies long-lived streaming handlers immediately.
	drainCh := make(chan struct{})
	baseCtx := withDrainDone(context.WithoutCancel(ctx), drainCh)
	s.httpServer.BaseContext = func(net.Listener) context.Context {
		return baseCtx
	}

	activeListener := ln
	if s.httpServer.TLSConfig != nil {
		activeListener = tls.NewListener(ln, s.httpServer.TLSConfig.Clone())
	}

	s.logger.InfoContext(ctx, "http server listening", slog.String("addr", bound))

	errCh := make(chan error, 1)
	go func() {
		err := s.httpServer.Serve(activeListener)
		if errors.Is(err, http.ErrServerClosed) {
			errCh <- nil
			return
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err

	case <-ctx.Done():
		s.logger.Info("http server shutting down",
			slog.String("addr", bound),
			slog.Duration("timeout", s.shutdownTimeout),
		)

		close(drainCh)
		s.runDrainHooks()

		drainCtx, cancelDrain := context.WithTimeout(context.Background(), s.shutdownTimeout)
		shutdownErr := s.httpServer.Shutdown(drainCtx)
		cancelDrain()

		serveErr := <-errCh

		hookCtx, cancelHooks := context.WithTimeout(context.Background(), s.shutdownTimeout)
		hookErr := s.runShutdownHooks(hookCtx)
		cancelHooks()

		s.logger.Info("http server stopped", slog.String("addr", bound))
		return errors.Join(shutdownErr, serveErr, hookErr)
	}
}

// Addr returns the active bound listener address once running, or the configured
// address before listening starts.
func (s *Server) Addr() string {
	s.mu.RLock()
	bound := s.boundAddr
	s.mu.RUnlock()
	if bound != "" {
		return bound
	}
	return s.httpServer.Addr
}

// HTTPServer returns the underlying standard library *http.Server for advanced customization.
func (s *Server) HTTPServer() *http.Server {
	return s.httpServer
}

type drainChanContextKey struct{}

func withDrainDone(ctx context.Context, ch <-chan struct{}) context.Context {
	return context.WithValue(ctx, drainChanContextKey{}, ch)
}

func (s *Server) runDrainHooks() {
	for _, hook := range s.onDrain {
		if hook != nil {
			hook()
		}
	}
}

func (s *Server) runShutdownHooks(ctx context.Context) error {
	var errs []error
	for _, hook := range s.onShutdown {
		if hook == nil {
			continue
		}
		if err := hook(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func resolveDuration(configured, fallback time.Duration) time.Duration {
	if configured < 0 {
		return 0
	}
	if configured == 0 {
		return fallback
	}
	return configured
}
