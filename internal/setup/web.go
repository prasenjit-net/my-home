package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/prasenjit-net/my-home/internal/addon"
	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/config"
)

//go:embed setup.html
var page []byte

const maxSetupBody = 64 << 10

// maxCodeFailures is how many wrong setup codes the page accepts before it
// stops answering, until the server restarts.
const maxCodeFailures = 10

// Needed reports whether this is a first run: neither the config file nor
// the database exists, so there is nothing to start from.
func Needed(configPath, databasePath string) bool {
	return !exists(configPath) && !exists(databasePath)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// WebOptions configures Web.
type WebOptions struct {
	Addr   string
	Target Target
	// Defaults prefill the form, such as the address and port the server
	// would use anyway.
	Defaults config.Config
	Logger   *slog.Logger
	// Code replaces the generated setup code in tests.
	Code string
	// AddOn is set when my-home runs as a Home Assistant add-on. The form
	// then leaves out what the add-on fixes: Home Assistant's address and
	// token, which the Supervisor provides, and the address and port the
	// server listens on, which the Supervisor maps.
	AddOn bool
}

// NewCode returns a setup code such as K7QF-9XPD, easy to read off a terminal.
func NewCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	for i, b := range raw {
		raw[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(raw[:4]) + "-" + string(raw[4:])
}

// CodeEnv names the environment variable that sets the setup code.
const CodeEnv = "MY_HOME_SETUP_CODE"

// minCodeLength is the shortest code worth accepting: it is the only thing
// between the network and the setup form.
const minCodeLength = 8

// ResolveCode returns the code from value, normally $MY_HOME_SETUP_CODE, or a
// generated one when value is empty. generated says which.
func ResolveCode(value string) (code string, generated bool, err error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return NewCode(), true, nil
	}
	if len(normalizeCode(value)) < minCodeLength {
		return "", false, fmt.Errorf("%s must be at least %d characters", CodeEnv, minCodeLength)
	}
	return value, false, nil
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
}

type webSetup struct {
	opts WebOptions
	code string
	done chan struct{}

	mu       sync.Mutex
	url      string
	failures int
	finished bool
}

// Web serves the setup page until a form is submitted and the files are
// written, or ctx ends. The visitor must enter code, which the caller shows
// on the terminal: anyone who can reach this port could otherwise
// configure the server. It returns the address the app will answer at.
func Web(ctx context.Context, opts WebOptions) (string, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &webSetup{opts: opts, code: normalizeCode(opts.Code), done: make(chan struct{})}
	if s.code == "" {
		return "", errors.New("setup: a code is required")
	}
	srv := &http.Server{
		Addr: opts.Addr, Handler: s.handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	var result error
	select {
	case <-s.done:
	case err := <-errCh:
		return "", err
	case <-ctx.Done():
		result = ctx.Err()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	return s.url, result
}

func (s *webSetup) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/setup/options", s.options)
	mux.HandleFunc("POST /api/setup", s.submit)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self' http: https:; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}

type optionsResponse struct {
	// Ingress is set when the request came through Home Assistant: the
	// person is already signed in there, so no setup code is asked.
	Ingress   bool                 `json:"ingress"`
	AddOn     bool                 `json:"addon"`
	Values    Values               `json:"values"`
	Providers []agent.ProviderInfo `json:"providers"`
}

func (s *webSetup) options(w http.ResponseWriter, r *http.Request) {
	_, viaIngress := addon.FromRequest(r)
	d := s.opts.Defaults
	writeJSON(w, http.StatusOK, optionsResponse{
		Ingress: viaIngress,
		AddOn:   s.opts.AddOn,
		Values: Values{
			Name: d.App.Name, Env: "production", URL: d.App.URL, Host: d.Server.Host, Port: d.Server.Port,
			LogLevel: d.Logging.Level, Database: d.Tasks.DatabasePath, Provider: d.Agent.Provider,
		},
		Providers: agent.Providers(),
	})
}

type submission struct {
	Code string `json:"code"`
	Values
	Admin struct {
		Username string `json:"username"`
		Name     string `json:"name"`
		Password string `json:"password"`
	} `json:"admin"`
}

func (s *webSetup) submit(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "send JSON"})
		return
	}
	var in submission
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSetupBody))
	if err := decoder.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "the form could not be read"})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "setup is already done"})
		return
	}
	if s.failures >= maxCodeFailures {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many wrong codes: restart my-home to try again"})
		return
	}
	// Through Home Assistant's ingress, only a signed-in admin gets here
	// (the add-on's panel_admin), so the code adds nothing. It is still
	// needed on the add-on's published port, which anyone on the network
	// can reach.
	if _, viaIngress := addon.FromRequest(r); !viaIngress && subtle.ConstantTimeCompare([]byte(normalizeCode(in.Code)), []byte(s.code)) != 1 {
		s.failures++
		s.opts.Logger.Warn("setup: wrong setup code", "remote", r.RemoteAddr)
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "that setup code is wrong", "fields": map[string]string{"code": "that setup code is wrong"}})
		return
	}

	if s.opts.AddOn {
		in.Values.HAURL, in.Values.HAToken = "", ""
		in.Values.Host, in.Values.Port = "0.0.0.0", addon.Port
	}
	fields := in.Values.Validate()
	if _, err := auth.NormalizeUsername(in.Admin.Username); err != nil {
		fields["adminUsername"] = err.Error()
	}
	if err := auth.ValidatePassword(in.Admin.Password); err != nil {
		fields["adminPassword"] = capitalize(err.Error())
	}
	if len(fields) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "some answers need another look", "fields": fields})
		return
	}

	if err := s.create(r.Context(), in); err != nil {
		s.opts.Logger.Error("setup failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.finished, s.url = true, in.Values.URL
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": in.Values.URL})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	close(s.done)
}

// create makes the first admin, then writes the files. If writing fails, a
// database this call created is removed again, so the next start is
// still a first run.
func (s *webSetup) create(ctx context.Context, in submission) error {
	dbPath, err := filepath.Abs(in.Values.Database)
	if err != nil {
		return err
	}
	dbExisted := exists(dbPath)
	if err := addAdmin(ctx, dbPath, in); err != nil {
		if !dbExisted {
			removeDatabase(dbPath)
		}
		return fmt.Errorf("create the admin account: %w", err)
	}
	if err := Apply(s.opts.Target, in.Values); err != nil {
		if !dbExisted {
			removeDatabase(dbPath)
		}
		return fmt.Errorf("write the settings: %w", err)
	}
	s.opts.Logger.Info("setup done", "config", s.opts.Target.ConfigPath, "admin", strings.ToLower(strings.TrimSpace(in.Admin.Username)))
	return nil
}

func addAdmin(ctx context.Context, dbPath string, in submission) error {
	store, err := auth.OpenStore(ctx, dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	users, err := auth.NewService(auth.Options{Store: store})
	if err != nil {
		return err
	}
	_, err = users.AddUser(ctx, in.Admin.Username, in.Admin.Name, auth.RoleAdmin, in.Admin.Password, false)
	return err
}

func removeDatabase(path string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
}

func capitalize(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
