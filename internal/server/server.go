package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/my-home/internal/addon"
	"github.com/prasenjit-net/my-home/internal/api"
	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/backup"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/homeassistant"
	"github.com/prasenjit-net/my-home/internal/tasks"
	"github.com/prasenjit-net/my-home/internal/version"
)

type Options struct {
	DevMode bool
	UIFS    fs.FS
	// Settings, when set, lets admins change the saved settings over the API.
	Settings *api.SettingsOptions
	// AddOn is set when my-home runs as a Home Assistant add-on.
	AddOn bool
	// Now replaces the task clock in tests.
	Now func() time.Time
}

// App owns the long-lived components: the Home Assistant client, the task
// store, and the task runtime. Construct it once, call Start before serving
// requests, and Stop after the HTTP server has shut down.
type App struct {
	cfg     config.Config
	logger  *slog.Logger
	build   version.Info
	options Options
	hosts   *hostGuard
	client  *clientIP

	home      *homeassistant.Client
	store     *tasks.Store
	users     *auth.Store
	auth      *auth.Service
	runtime   *tasks.Runtime
	tasks     *tasks.Service
	backups   *backup.Manager
	lock      *backup.Lock
	stopHome  context.CancelFunc
	homeDone  chan struct{}
	isStarted bool
	stopping  chan struct{}
	stopOnce  sync.Once
}

func New(cfg config.Config, logger *slog.Logger, build version.Info, options Options) (*App, error) {
	hosts, err := newHostGuard(cfg, logger)
	if err != nil {
		return nil, err
	}
	client, err := newClientIP(cfg.Server)
	if err != nil {
		return nil, err
	}
	homeURL, homeToken := addon.HomeAssistant(os.Getenv)
	home := homeassistant.NewClient(homeURL, homeToken, logger)
	if addon.Active(os.Getenv) && homeURL == addon.CoreURL {
		home.UseSupervisor()
	}
	return &App{
		cfg: cfg, logger: logger, build: build, options: options, stopping: make(chan struct{}),
		hosts: hosts, client: client, home: home,
	}, nil
}

// Start connects to Home Assistant, opens the task database, and starts the
// task runtime, which recovers interrupted runs before admitting new work.
func (a *App) Start(ctx context.Context) error {
	if a.isStarted {
		return errors.New("app already started")
	}
	path := a.cfg.Tasks.DatabasePath
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create database folder: %w", err)
	}
	// Held while the server runs, so a command-line restore cannot run
	// under it.
	lock, err := backup.LockDatabase(path)
	if errors.Is(err, backup.ErrLocked) {
		return fmt.Errorf("another my-home process is using %s: a server already running, or a restore under way", path)
	}
	if err != nil {
		return fmt.Errorf("lock database: %w", err)
	}
	store, err := tasks.OpenStore(ctx, path)
	if err != nil {
		lock.Release()
		return fmt.Errorf("open task database: %w", err)
	}
	users, err := auth.OpenStore(ctx, path)
	if err != nil {
		store.Close()
		lock.Release()
		return fmt.Errorf("open user database: %w", err)
	}
	authService, err := auth.NewService(auth.Options{Store: users, Logger: a.logger.With("component", "auth"), Now: a.options.Now})
	if err != nil {
		store.Close()
		users.Close()
		lock.Release()
		return err
	}
	backups, err := backup.Open(ctx, backup.Options{
		Path: path, Logger: a.logger.With("component", "backup"), Now: a.options.Now, AppVersion: a.build.Version,
		Pause: a.pauseTasks,
	})
	if err != nil {
		store.Close()
		users.Close()
		lock.Release()
		return fmt.Errorf("open database for backups: %w", err)
	}
	backups.RemoveLeftovers()
	homeCtx, stopHome := context.WithCancel(context.Background())
	homeDone := make(chan struct{})
	go func() {
		defer close(homeDone)
		a.home.Run(homeCtx)
	}()
	home := &homeAdapter{client: a.home}
	allow := tasks.Allowlist{
		Actions: a.cfg.Tasks.AllowedActions, Entities: a.cfg.Tasks.AllowedEntities,
		Notifications: a.cfg.Tasks.AllowedNotifications,
	}
	runtime, err := tasks.NewRuntime(tasks.RuntimeOptions{
		Store: store, Home: home, Allow: allow, Now: a.options.Now,
		LateGrace: a.cfg.Tasks.LateGrace, Drain: a.cfg.Tasks.ShutdownDrain, Settle: 2 * time.Second,
		AppURL: strings.TrimSuffix(a.cfg.App.URL, "/"), Logger: a.logger.With("component", "tasks"),
	})
	var service *tasks.Service
	if err == nil {
		service, err = tasks.NewService(tasks.ServiceOptions{
			Store: store, Runtime: runtime, Home: home, Allow: allow, Now: a.options.Now, LateGrace: a.cfg.Tasks.LateGrace,
		})
	}
	if err == nil {
		err = runtime.Start(ctx)
	}
	if err != nil {
		stopHome()
		<-homeDone
		store.Close()
		users.Close()
		backups.Close()
		lock.Release()
		return fmt.Errorf("start task runtime: %w", err)
	}
	a.users, a.auth, a.backups, a.lock = users, authService, backups, lock
	a.store, a.runtime, a.tasks, a.stopHome, a.homeDone, a.isStarted = store, runtime, service, stopHome, homeDone, true
	return nil
}

// BeginShutdown ends long-lived streams. Register it with
// http.Server.RegisterOnShutdown, since Shutdown waits for every connection
// to go idle and a stream never does.
func (a *App) BeginShutdown() {
	a.stopOnce.Do(func() { close(a.stopping) })
}

// Stop drains the task runtime within the configured period, then closes the
// Home Assistant connection and the task database.
func (a *App) Stop(ctx context.Context) error {
	if !a.isStarted {
		return nil
	}
	a.isStarted = false
	a.BeginShutdown()
	runtimeErr := a.runtime.Stop(ctx)
	a.stopHome()
	<-a.homeDone
	return errors.Join(runtimeErr, a.store.Close(), a.users.Close(), a.backups.Close(), a.lock.Release())
}

// pauseTasks stops the task runtime while a restore replaces the data under
// it, and returns a function that starts it again.
func (a *App) pauseTasks(ctx context.Context) (func() error, error) {
	if err := a.runtime.Stop(ctx); err != nil {
		return nil, err
	}
	return func() error { return a.runtime.Start(context.Background()) }, nil
}

func (a *App) Handler() http.Handler {
	devProxy := a.options.DevMode && strings.TrimSpace(a.cfg.UI.DevProxyURL) != ""
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	// Before the client address is rewritten: ingress is told apart by who
	// connected, not by who the proxy says the client is.
	r.Use(ingressMiddleware)
	r.Use(a.client.Handler)
	r.Use(middleware.Recoverer)
	// Before the host check, so a health check can use any address.
	r.Use(middleware.Heartbeat("/livez"))
	r.Use(requestLogger(a.logger))
	r.Use(a.hosts.Handler)
	r.Use(securityHeaders(a.cfg, devProxy))

	r.Mount("/api", api.NewRouter(a.cfg, a.logger, a.build, api.Dependencies{Home: a.home, Tasks: a.tasks, Auth: a.auth, Backups: a.backups, Stopping: a.stopping, Settings: a.options.Settings, AddOn: a.options.AddOn}))

	if devProxy {
		r.Handle("/*", newDevProxy(a.cfg.UI.DevProxyURL, a.logger))
		return r
	}

	spa, err := newSPAHandler(a.options.UIFS)
	if err != nil {
		a.logger.Error("embedded ui not available", "error", err)
		r.HandleFunc("/*", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "embedded UI missing; run `make build-ui` before building the binary", http.StatusServiceUnavailable)
		})
		return r
	}

	r.Handle("/*", spa)

	return r
}

func newDevProxy(rawURL string, logger *slog.Logger) http.Handler {
	target, err := url.Parse(rawURL)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, fmt.Sprintf("invalid UI dev proxy URL: %v", err), http.StatusInternalServerError)
		})
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		logger.Error("vite proxy error", "error", proxyErr)
		http.Error(w, "Vite dev server is unavailable. Start it with `make dev-ui` or `make dev-all`.", http.StatusBadGateway)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	})
}

type spaHandler struct {
	fsys       fs.FS
	fileServer http.Handler
	index      []byte
}

// baseHref matches the <base> tag in index.html however it was formatted.
var baseHref = regexp.MustCompile(`<base href="/"\s*/?>`)

func newSPAHandler(uiFS fs.FS) (http.Handler, error) {
	if uiFS == nil {
		return nil, fs.ErrNotExist
	}
	fsys, err := fs.Sub(uiFS, "ui/dist")
	if err != nil {
		return nil, err
	}
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return nil, err
	}

	return &spaHandler{
		fsys:       fsys,
		fileServer: http.FileServerFS(fsys),
		index:      index,
	}, nil
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if cleanPath != "" && cleanPath != "index.html" {
		if info, err := fs.Stat(h.fsys, cleanPath); err == nil && info.Mode().IsRegular() {
			h.fileServer.ServeHTTP(w, r)
			return
		}
		if cleanPath == "assets" || strings.HasPrefix(cleanPath, "assets/") || path.Ext(cleanPath) != "" {
			http.NotFound(w, r)
			return
		}

		w.Header().Add("Vary", "Accept")
		if !acceptsHTML(strings.Join(r.Header.Values("Accept"), ",")) {
			http.NotFound(w, r)
			return
		}
	}

	// Revalidate the shell on navigation so it picks up the current asset URLs.
	w.Header().Set("Cache-Control", "no-cache")
	index := h.index
	if in, ok := addon.IngressFrom(r.Context()); ok {
		// The app's URLs are relative to <base href>, so serving it under
		// Home Assistant's path needs only this one change.
		index = baseHref.ReplaceAll(index, []byte(`<base href="`+in.Prefix+`/">`))
	}
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
}

func acceptsHTML(accept string) bool {
	if strings.TrimSpace(accept) == "" {
		return true
	}

	bestMatch := -1
	allowed := false
	for _, entry := range strings.Split(accept, ",") {
		mediaType, params, err := mime.ParseMediaType(entry)
		if err != nil {
			continue
		}
		var specificity int
		switch mediaType {
		case "text/html":
			specificity = 2
		case "text/*":
			specificity = 1
		case "*/*":
			specificity = 0
		default:
			continue
		}
		if specificity <= bestMatch {
			continue
		}
		quality := 1.0
		if value, ok := params["q"]; ok {
			quality, _ = strconv.ParseFloat(value, 64)
		}
		bestMatch, allowed = specificity, quality > 0 && quality <= 1
	}
	return allowed
}

func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			logger.Info("request complete",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"bytes", ww.BytesWritten(),
				"duration", time.Since(start).String(),
				"remote", r.RemoteAddr,
				"request_id", middleware.GetReqID(r.Context()),
			)
		})
	}
}

// ingressMiddleware notes a request that Home Assistant's ingress proxy
// forwarded, so later code can serve it under the proxy's path.
func ingressMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if in, ok := addon.FromRequest(r); ok {
			r = r.WithContext(addon.WithIngress(r.Context(), in))
		}
		next.ServeHTTP(w, r)
	})
}
