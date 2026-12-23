package backup

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/auth"
)

const (
	// MaxUpload is the largest backup the page accepts, Cloudflare's limit
	// on a request body. Larger ones restore from the command line.
	MaxUpload = 100 << 20
	// stagedFor is how long an uploaded backup waits to be confirmed.
	stagedFor = 10 * time.Minute
	// transferTime is how long a download, an upload, or a restore may
	// take, in place of the server's short read and write timeouts.
	transferTime = 30 * time.Minute
)

// uploadTypes are the content types a backup may be uploaded as. Which it
// is, zip or JSON, is told from the file itself, since browsers label zip
// files differently.
var uploadTypes = map[string]bool{
	"application/zip": true, "application/x-zip-compressed": true, "application/octet-stream": true, "application/json": true,
}

// PasswordChecker confirms the signed-in admin's password.
type PasswordChecker interface {
	ConfirmPassword(ctx context.Context, user auth.User, password string) error
}

// Handler serves backups and restores under /api/admin. Mount it behind
// RequireUser and RequireAdmin.
type Handler struct {
	manager   *Manager
	passwords PasswordChecker
	logger    *slog.Logger
	now       func() time.Time

	mu      sync.Mutex
	pending *pendingRestore
}

// pendingRestore is an uploaded backup waiting for its admin to confirm.
type pendingRestore struct {
	token   string
	userID  string
	staged  *Staged
	expires time.Time
	timer   *time.Timer
}

// NewHandler returns a handler. A nil manager, before the database opens,
// refuses every request.
func NewHandler(manager *Manager, passwords PasswordChecker, logger *slog.Logger) *Handler {
	return &Handler{manager: manager, passwords: passwords, logger: logger, now: time.Now}
}

func (h *Handler) Mount(r chi.Router) {
	r.Get("/backup", h.download)
	r.Post("/restore", h.upload)
	r.Post("/restore/{token}", h.confirm)
	r.Delete("/restore/{token}", h.cancel)
}

// Close discards a backup still waiting to be confirmed.
func (h *Handler) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropLocked()
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	user, _ := auth.UserFrom(r.Context())
	extendDeadlines(w)
	out := &trackingWriter{ResponseWriter: w}
	at := h.manager.Now()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+FileName(at)+`"`)
	summary, err := h.manager.Export(r.Context(), out, user.Username, at)
	if err != nil {
		if out.wrote {
			// The status is sent, so the only way to say the file is
			// incomplete is to cut the connection.
			h.logger.Error("backup failed partway", "by", user.Username, "error", err)
			panic(http.ErrAbortHandler)
		}
		w.Header().Del("Content-Disposition")
		if errors.Is(err, ErrBusy) {
			writeError(w, http.StatusConflict, "A restore is under way. Try again when it finishes.")
			return
		}
		h.logger.Error("back up", "by", user.Username, "error", err)
		writeError(w, http.StatusInternalServerError, "Could not make the backup.")
		return
	}
	h.logger.Info("backup downloaded", "by", user.Username, "contents", Describe(summary.Counts))
}

type stageResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Backup    Summary   `json:"backup"`
	// Admins counts the backup's admins who are not disabled.
	Admins  int            `json:"admins"`
	Current map[string]int `json:"current"`
	// Mode is "empty" when this server holds no data yet, and "replace"
	// when a restore would wipe data, which needs the admin's password.
	Mode             string `json:"mode"`
	RequiresPassword bool   `json:"requires_password"`
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || !uploadTypes[mediaType] {
		writeError(w, http.StatusUnsupportedMediaType, "Send the backup as a zip or JSON file.")
		return
	}
	user, _ := auth.UserFrom(r.Context())
	extendDeadlines(w)
	// A new upload replaces one waiting to be confirmed.
	h.mu.Lock()
	h.dropLocked()
	h.mu.Unlock()

	staged, err := h.manager.Stage(r.Context(), http.MaxBytesReader(w, r.Body, MaxUpload))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "The backup is larger than 100 MB. Restore it from the command line: my-home restore <file>.")
		return
	case errors.Is(err, ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, "Another backup or restore is under way. Try again when it finishes.")
		return
	case err != nil:
		if r.Context().Err() != nil {
			return
		}
		h.logger.Error("check backup", "by", user.Username, "error", err)
		writeError(w, http.StatusInternalServerError, "Could not check the backup.")
		return
	}
	if staged.Admins == 0 {
		staged.Discard()
		writeError(w, http.StatusUnprocessableEntity, "This backup has no admin who can sign in, so no one could manage my-home after restoring it. "+
			"Restore it from the command line instead (my-home restore <file>), then add an admin with my-home user add <username> --admin.")
		return
	}
	state, err := h.manager.Current(r.Context(), user.ID)
	if err != nil {
		staged.Discard()
		h.logger.Error("describe current data", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not check the backup.")
		return
	}
	pending := &pendingRestore{token: rand.Text(), userID: user.ID, staged: staged, expires: h.now().Add(stagedFor)}
	pending.timer = time.AfterFunc(stagedFor, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.pending == pending {
			h.dropLocked()
		}
	})
	h.mu.Lock()
	h.dropLocked()
	h.pending = pending
	h.mu.Unlock()
	h.logger.Info("backup uploaded for restore", "by", user.Username, "backup_created", staged.Summary.CreatedAt,
		"contents", Describe(staged.Summary.Counts))
	writeJSON(w, http.StatusOK, stageResponse{
		Token: pending.token, ExpiresAt: pending.expires, Backup: staged.Summary, Admins: staged.Admins,
		Current: state.Counts, Mode: mode(state), RequiresPassword: !state.Empty,
	})
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w) {
		return
	}
	user, _ := auth.UserFrom(r.Context())
	var body struct {
		Password string `json:"password"`
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Send JSON.")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "The request is not valid JSON.")
		return
	}
	token := chi.URLParam(r, "token")
	if h.find(token, user.ID) == nil {
		writeError(w, http.StatusNotFound, "This upload expired or was cancelled. Choose the backup again.")
		return
	}
	// Decided again now: data added since the upload needs the password.
	state, err := h.manager.Current(r.Context(), user.ID)
	if err != nil {
		h.logger.Error("describe current data", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not restore the backup. Nothing was changed.")
		return
	}
	if !state.Empty {
		if body.Password == "" {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "This server holds data. Enter your password to replace it.", "requires_password": true,
			})
			return
		}
		err := h.passwords.ConfirmPassword(r.Context(), user, body.Password)
		var retry *auth.RetryError
		switch {
		case errors.As(err, &retry):
			writeRetry(w, retry)
			return
		case errors.Is(err, auth.ErrNoPassword):
			writeError(w, http.StatusForbidden, "Replacing data that is here needs a my-home admin's password. Open my-home at its own address, sign in with a my-home admin account, and restore there.")
			return
		case errors.Is(err, auth.ErrWrongPassword):
			h.logger.Warn("restore refused: wrong password", "by", user.Username)
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "The password is wrong.", "requires_password": true})
			return
		case err != nil:
			h.logger.Error("confirm password", "error", err)
			writeError(w, http.StatusInternalServerError, "Could not check your password.")
			return
		}
	}
	pending := h.take(token, user.ID)
	if pending == nil {
		writeError(w, http.StatusNotFound, "This upload expired or was cancelled. Choose the backup again.")
		return
	}
	extendDeadlines(w)
	// The restore ends this request's session, which would cancel its
	// context, and must finish once started in any case.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), transferTime)
	defer cancel()
	result, err := h.manager.Apply(ctx, pending.staged, user.Username)
	pending.staged.Discard()
	if !result.Restored {
		if errors.Is(err, ErrBusy) {
			writeError(w, http.StatusConflict, "Another backup or restore is under way. Choose the backup again when it finishes.")
			return
		}
		writeError(w, http.StatusInternalServerError, "Could not restore the backup. Nothing was changed.")
		return
	}
	auth.ClearCookies(w, r)
	response := map[string]any{"restored": true, "counts": result.Counts}
	if err != nil {
		h.logger.Error("after restore", "error", err)
		response["warning"] = "The backup was restored, but tasks did not start again. Restart my-home."
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFrom(r.Context())
	if pending := h.take(chi.URLParam(r, "token"), user.ID); pending != nil {
		pending.staged.Discard()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ready(w http.ResponseWriter) bool {
	if h.manager == nil {
		writeError(w, http.StatusServiceUnavailable, "my-home is starting. Try again in a moment.")
		return false
	}
	return true
}

// find returns the pending restore with token if userID uploaded it.
func (h *Handler) find(token, userID string) *pendingRestore {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p := h.pending; p != nil && p.token == token && p.userID == userID && h.now().Before(p.expires) {
		return p
	}
	return nil
}

// take removes and returns the pending restore with token if userID
// uploaded it, so it is applied or discarded only once.
func (h *Handler) take(token, userID string) *pendingRestore {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.pending
	if p == nil || p.token != token || p.userID != userID {
		return nil
	}
	p.timer.Stop()
	h.pending = nil
	if !h.now().Before(p.expires) {
		p.staged.Discard()
		return nil
	}
	return p
}

func (h *Handler) dropLocked() {
	if h.pending != nil {
		h.pending.timer.Stop()
		h.pending.staged.Discard()
		h.pending = nil
	}
}

func mode(state State) string {
	if state.Empty {
		return "empty"
	}
	return "replace"
}

// extendDeadlines lets a large backup or a slow connection take longer than
// the server's read and write timeouts allow ordinary requests.
func extendDeadlines(w http.ResponseWriter) {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(transferTime)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
}

// trackingWriter records whether any of the response was written.
type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackingWriter) Write(p []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(p)
}

func writeRetry(w http.ResponseWriter, retry *auth.RetryError) {
	seconds := int(math.Ceil(retry.After.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, "Too many wrong passwords. Try again in "+strconv.Itoa(seconds)+" seconds.")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
