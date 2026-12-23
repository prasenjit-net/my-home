package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/addon"
	"github.com/prasenjit-net/my-home/internal/requestctx"
)

// The session cookie is __Host- prefixed over HTTPS, which browsers accept
// only with Secure, Path=/ and no Domain. Over plain HTTP on the LAN, where a
// Secure cookie cannot be set, it goes without the prefix.
const (
	secureCookie = "__Host-my_home_session"
	plainCookie  = "my_home_session"
)

// Handler serves /api/auth and /api/users, and guards the other API routes.
type Handler struct {
	service *Service
	logger  *slog.Logger
	// recheck is how often a request still running, such as a dashboard's
	// stream or a voice conversation, checks that its session is still
	// valid. It ends when the session does.
	recheck time.Duration
}

const defaultRecheck = 30 * time.Second

// NewHandler returns a handler. A nil service, before the database opens,
// refuses every request.
func NewHandler(service *Service, logger *slog.Logger) *Handler {
	return &Handler{service: service, logger: logger, recheck: defaultRecheck}
}

func (h *Handler) Mount(r chi.Router) {
	r.Post("/login", h.login)
	r.Get("/me", h.me)
	r.Group(func(r chi.Router) {
		// Someone with a temporary password may use these to replace it.
		r.Use(h.session(false), localOnly)
		r.Post("/logout", h.logout)
		r.Post("/password", h.changePassword)
		r.Get("/sessions", h.sessions)
		r.Delete("/sessions/{id}", h.revokeSession)
	})
}

// RequireUser lets a request through only with a valid session cookie, and
// puts the user in its context. Someone signed in with a temporary password
// must replace it first.
func (h *Handler) RequireUser(next http.Handler) http.Handler { return h.session(true)(next) }

// RequireAdmin, after RequireUser, lets only admins through.
func (h *Handler) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _ := UserFrom(r.Context()); user.Role != RoleAdmin {
			writeError(w, http.StatusForbidden, "Only an admin can do this.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localOnly, after session, refuses Home Assistant users what only a local
// account has: a password, sessions, and signing out, which for them is
// signing out of Home Assistant.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _ := UserFrom(r.Context()); user.Source == SourceHomeAssistant {
			writeError(w, http.StatusConflict, "Home Assistant signs you in here. Manage your account in Home Assistant.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// homeAssistantUser returns the Home Assistant user a request came from
// through Home Assistant's sidebar. handled is false for any other request,
// which signs in with a session cookie. Through the sidebar the cookie is
// not used, so a local account is never mixed up with whoever Home
// Assistant signed in. When handled, ok says whether user is set; when it is
// not, a response has been written.
func (h *Handler) homeAssistantUser(w http.ResponseWriter, r *http.Request) (user User, ok, handled bool) {
	in, viaIngress := addon.IngressFrom(r.Context())
	if !viaIngress || in.User == nil {
		return User{}, false, false
	}
	if h.service == nil {
		writeError(w, http.StatusServiceUnavailable, "my-home is starting. Try again in a moment.")
		return User{}, false, true
	}
	user, err := h.service.HomeAssistantUser(r.Context(), in.User.ID, in.User.Name, in.User.DisplayName)
	if err != nil {
		h.logger.Error("record Home Assistant user", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not sign you in.")
		return User{}, false, true
	}
	return user, true, true
}

func (h *Handler) session(fullAccess bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Home Assistant checks its own users on every request, so there
			// is no session to watch.
			if user, ok, handled := h.homeAssistantUser(w, r); handled {
				if ok {
					next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), user, "")))
				}
				return
			}
			user, session, ok := h.authenticate(w, r)
			if !ok {
				return
			}
			if fullAccess && user.MustChangePassword {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "Choose a new password to continue.", "must_change_password": true})
				return
			}
			ctx, cancel := context.WithCancel(WithUser(r.Context(), user, session.ID))
			defer cancel()
			go h.watch(ctx, cancel, readToken(r), fullAccess)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// watch cancels a request whose session ends while it runs: signed out,
// ended from another device, or its user disabled or deleted.
func (h *Handler) watch(ctx context.Context, cancel context.CancelFunc, token string, fullAccess bool) {
	ticker := time.NewTicker(h.recheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			user, _, err := h.service.Authenticate(ctx, token)
			if errors.Is(err, ErrNotFound) || (err == nil && fullAccess && user.MustChangePassword) {
				cancel()
				return
			}
		}
	}
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (User, Session, bool) {
	if h.service == nil {
		writeError(w, http.StatusServiceUnavailable, "my-home is starting. Try again in a moment.")
		return User{}, Session{}, false
	}
	user, session, err := h.service.Authenticate(r.Context(), readToken(r))
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			h.logger.Error("check session", "error", err)
			writeError(w, http.StatusInternalServerError, "Could not check your session.")
			return User{}, Session{}, false
		}
		writeError(w, http.StatusUnauthorized, "Sign in to continue.")
		return User{}, Session{}, false
	}
	return user, session, true
}

func readToken(r *http.Request) string {
	for _, name := range []string{secureCookie, plainCookie} {
		if cookie, err := r.Cookie(name); err == nil && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

func (h *Handler) setCookie(w http.ResponseWriter, r *http.Request, token string, maxAge time.Duration) {
	name, secure, path := plainCookie, requestctx.IsHTTPS(r), "/"
	if in, ok := addon.IngressFrom(r.Context()); ok {
		// Under Home Assistant's address the cookie is shared with every
		// other page there, so it is kept to this add-on's path. A __Host-
		// cookie must be for "/", so this one cannot have the prefix.
		path = in.Prefix
	} else if secure {
		name = secureCookie
	}
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: token, Path: path, HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(maxAge.Seconds()),
	})
}

// ClearCookies removes the session cookie, for a response that ends the
// session in some other way, such as a restore.
func ClearCookies(w http.ResponseWriter, r *http.Request) { clearCookies(w, r) }

func clearCookies(w http.ResponseWriter, r *http.Request) {
	path := "/"
	if in, ok := addon.IngressFrom(r.Context()); ok {
		path = in.Prefix
	}
	for _, name := range []string{secureCookie, plainCookie} {
		if _, err := r.Cookie(name); err == nil {
			http.SetCookie(w, &http.Cookie{
				Name: name, Value: "", Path: path, HttpOnly: true, Secure: name == secureCookie,
				SameSite: http.SameSiteLaxMode, MaxAge: -1,
			})
		}
	}
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeError(w, http.StatusServiceUnavailable, "my-home is starting. Try again in a moment.")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	token, user, err := h.service.Login(r.Context(), body.Username, body.Password, Client{IP: r.RemoteAddr, UserAgent: r.UserAgent()})
	var retry *RetryError
	switch {
	case errors.As(err, &retry):
		writeRetry(w, retry)
		return
	case errors.Is(err, ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "The username or password is wrong.")
		return
	case err != nil:
		h.logger.Error("sign in", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not sign you in.")
		return
	}
	h.setCookie(w, r, token, h.service.MaxAge())
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

// me returns the signed-in user. It answers 401 without a session, saying
// whether an admin exists yet, so the sign-in page can explain setup.
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeError(w, http.StatusServiceUnavailable, "my-home is starting. Try again in a moment.")
		return
	}
	if user, ok, handled := h.homeAssistantUser(w, r); handled {
		if ok {
			writeJSON(w, http.StatusOK, map[string]any{"user": user})
		}
		return
	}
	user, _, err := h.service.Authenticate(r.Context(), readToken(r))
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": user})
		return
	}
	if !errors.Is(err, ErrNotFound) {
		h.logger.Error("check session", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not check your session.")
		return
	}
	clearCookies(w, r)
	needsAdmin, err := h.service.NeedsAdmin(r.Context())
	if err != nil {
		h.logger.Error("count admins", "error", err)
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in to continue.", "needs_admin": needsAdmin})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFrom(r.Context())
	if err := h.service.Logout(r.Context(), user, SessionIDFrom(r.Context())); err != nil && !errors.Is(err, ErrNotFound) {
		h.logger.Error("sign out", "error", err)
	}
	clearCookies(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	user, _ := UserFrom(r.Context())
	err := h.service.ChangePassword(r.Context(), user, SessionIDFrom(r.Context()), body.Current, body.New)
	var retry *RetryError
	switch {
	case errors.As(err, &retry):
		writeRetry(w, retry)
	case errors.Is(err, ErrWrongPassword):
		writeError(w, http.StatusForbidden, "The current password is wrong.")
	case errors.Is(err, ErrPasswordTooShort), errors.Is(err, ErrPasswordTooLong), errors.Is(err, ErrSamePassword):
		writeError(w, http.StatusBadRequest, sentence(err))
	case err != nil:
		h.logger.Error("change password", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not change your password.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

type sessionView struct {
	Session
	Current bool `json:"current"`
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFrom(r.Context())
	sessions, err := h.service.Sessions(r.Context(), user.ID)
	if err != nil {
		h.logger.Error("list sessions", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not list your sessions.")
		return
	}
	current := SessionIDFrom(r.Context())
	views := make([]sessionView, len(sessions))
	for i, session := range sessions {
		views[i] = sessionView{Session: session, Current: session.ID == current}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": views})
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	user, _ := UserFrom(r.Context())
	id := chi.URLParam(r, "id")
	err := h.service.RevokeSession(r.Context(), user, id)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "That session has already ended.")
	case err != nil:
		h.logger.Error("end session", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not end the session.")
	default:
		if id == SessionIDFrom(r.Context()) {
			clearCookies(w, r)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Send JSON.")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "The request is not valid JSON.")
		return false
	}
	return true
}

func writeRetry(w http.ResponseWriter, retry *RetryError) {
	seconds := int(math.Ceil(retry.After.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	wait := fmt.Sprintf("%d seconds", seconds)
	if seconds >= 90 {
		wait = fmt.Sprintf("%d minutes", (seconds+59)/60)
	}
	writeError(w, http.StatusTooManyRequests, "Too many failed attempts. Try again in "+wait+".")
}

// sentence capitalizes an error message and ends it with a period.
func sentence(err error) string {
	text := err.Error()
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
