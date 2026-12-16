package server

import (
	"bytes"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/my-home/internal/api"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
)

type Options struct {
	DevMode bool
	UIFS    fs.FS
}

type App struct {
	cfg     config.Config
	logger  *slog.Logger
	build   version.Info
	options Options
}

func New(cfg config.Config, logger *slog.Logger, build version.Info, options Options) (*App, error) {
	return &App{cfg: cfg, logger: logger, build: build, options: options}, nil
}

func (a *App) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Heartbeat("/livez"))
	r.Use(requestLogger(a.logger))

	r.Mount("/api", api.NewRouter(a.cfg, a.logger, a.build))

	if a.options.DevMode && strings.TrimSpace(a.cfg.UI.DevProxyURL) != "" {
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
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(h.index))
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
				"request_id", middleware.GetReqID(r.Context()),
			)
		})
	}
}
