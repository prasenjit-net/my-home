package auth

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// MountUsers serves /api/users, for admins. Mount it behind RequireUser.
func (h *Handler) MountUsers(r chi.Router) {
	r.Use(h.RequireAdmin)
	r.Get("/", h.listUsers)
	r.Post("/", h.createUser)
	r.Patch("/{id}", h.updateUser)
	r.Delete("/{id}", h.deleteUser)
	r.Post("/{id}/password", h.setTemporaryPassword)
	r.Delete("/{id}/sessions", h.endUserSessions)
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.service.Users(r.Context())
	if err != nil {
		h.logger.Error("list accounts", "error", err)
		writeError(w, http.StatusInternalServerError, "Could not list accounts.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Role        Role   `json:"role"`
		Password    string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	actor, _ := UserFrom(r.Context())
	user, err := h.service.CreateUser(r.Context(), actor, body.Username, body.DisplayName, body.Role, body.Password)
	if err != nil {
		h.adminError(w, "create account", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (h *Handler) updateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName *string `json:"display_name"`
		Role        *Role   `json:"role"`
		Disabled    *bool   `json:"disabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	actor, _ := UserFrom(r.Context())
	user, err := h.service.UpdateUser(r.Context(), actor, chi.URLParam(r, "id"),
		UserUpdate{DisplayName: body.DisplayName, Role: body.Role, Disabled: body.Disabled})
	if err != nil {
		h.adminError(w, "change account", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (h *Handler) setTemporaryPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	actor, _ := UserFrom(r.Context())
	if err := h.service.SetTemporaryPassword(r.Context(), actor, chi.URLParam(r, "id"), body.Password); err != nil {
		h.adminError(w, "set temporary password", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) endUserSessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFrom(r.Context())
	if err := h.service.EndUserSessions(r.Context(), actor, chi.URLParam(r, "id")); err != nil {
		h.adminError(w, "sign out everywhere", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := UserFrom(r.Context())
	if err := h.service.DeleteUser(r.Context(), actor, chi.URLParam(r, "id")); err != nil {
		h.adminError(w, "delete account", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adminError answers with the reason a change was refused, or a generic
// failure that is logged.
func (h *Handler) adminError(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "That account no longer exists.")
	case errors.Is(err, ErrUsernameTaken):
		writeError(w, http.StatusConflict, "That username is taken.")
	case errors.Is(err, ErrLastAdmin):
		writeError(w, http.StatusConflict, "my-home needs at least one active admin. Make someone else an admin first.")
	case errors.Is(err, ErrSelf):
		writeError(w, http.StatusConflict, "You can't disable or delete your own account. Ask another admin.")
	case errors.Is(err, ErrInvalidUsername), errors.Is(err, ErrInvalidDisplayName),
		errors.Is(err, ErrPasswordTooShort), errors.Is(err, ErrPasswordTooLong), errors.Is(err, errInvalidRole):
		writeError(w, http.StatusBadRequest, sentence(err))
	default:
		h.logger.Error(action, "error", err)
		writeError(w, http.StatusInternalServerError, "Could not "+action+".")
	}
}
