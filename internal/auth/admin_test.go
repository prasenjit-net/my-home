package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func ptr[T any](v T) *T { return &v }

func TestLastAdminIsKept(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	alice, _ := service.AddUser(ctx, "alice", "Alice", RoleAdmin, password, false)
	bob, _ := service.AddUser(ctx, "bob", "Bob", RoleUser, password, false)

	if _, err := service.UpdateUser(ctx, alice, alice.ID, UserUpdate{Role: ptr(RoleUser)}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demoting the only admin = %v", err)
	}
	if _, err := service.UpdateUser(ctx, alice, alice.ID, UserUpdate{Disabled: ptr(true)}); !errors.Is(err, ErrSelf) {
		t.Errorf("disabling yourself = %v", err)
	}
	if err := service.DeleteUser(ctx, alice, alice.ID); !errors.Is(err, ErrSelf) {
		t.Errorf("deleting yourself = %v", err)
	}

	if _, err := service.UpdateUser(ctx, alice, bob.ID, UserUpdate{Role: ptr(RoleAdmin)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateUser(ctx, alice, alice.ID, UserUpdate{Role: ptr(RoleUser)}); err != nil {
		t.Errorf("with bob an admin, alice may step down: %v", err)
	}
	if _, err := service.UpdateUser(ctx, alice, bob.ID, UserUpdate{Disabled: ptr(true)}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disabling the only admin = %v", err)
	}
	if err := service.DeleteUser(ctx, alice, bob.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deleting the only admin = %v", err)
	}
	if needs, _ := service.NeedsAdmin(ctx); needs {
		t.Error("an admin should remain")
	}
}

func TestAdminChanges(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	admin, _ := service.AddUser(ctx, "admin", "", RoleAdmin, password, false)

	kid, err := service.CreateUser(ctx, admin, "kid", "  The Kid  ", RoleUser, "temporary password")
	if err != nil || !kid.MustChangePassword || kid.DisplayName != "The Kid" {
		t.Fatalf("create = %+v, %v", kid, err)
	}
	if _, err := service.CreateUser(ctx, admin, "kid2", "", "owner", "temporary password"); !errors.Is(err, errInvalidRole) {
		t.Errorf("an unknown role = %v", err)
	}
	if _, err := service.UpdateUser(ctx, admin, kid.ID, UserUpdate{DisplayName: ptr("  ")}); !errors.Is(err, ErrInvalidDisplayName) {
		t.Errorf("a blank name = %v", err)
	}
	renamed, err := service.UpdateUser(ctx, admin, kid.ID, UserUpdate{DisplayName: ptr("Sam")})
	if err != nil || renamed.DisplayName != "Sam" || renamed.Role != RoleUser {
		t.Errorf("rename = %+v, %v", renamed, err)
	}

	token, _, _ := service.Login(ctx, "kid", "temporary password", Client{})
	if _, err := service.UpdateUser(ctx, admin, kid.ID, UserUpdate{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if sessions, _ := service.Sessions(ctx, kid.ID); len(sessions) != 0 {
		t.Errorf("disabling should end sessions, %d left", len(sessions))
	}
	if _, _, err := service.Login(ctx, "kid", "temporary password", Client{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("a disabled sign-in = %v", err)
	}
	service.UpdateUser(ctx, admin, kid.ID, UserUpdate{Disabled: ptr(false)})

	token, _, _ = service.Login(ctx, "kid", "temporary password", Client{})
	if err := service.SetTemporaryPassword(ctx, admin, kid.ID, "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("a short temporary password = %v", err)
	}
	if err := service.SetTemporaryPassword(ctx, admin, kid.ID, "another temporary one"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("a new temporary password signs out everywhere: %v", err)
	}
	_, user, err := service.Login(ctx, "kid", "another temporary one", Client{})
	if err != nil || !user.MustChangePassword {
		t.Errorf("sign in with the temporary password = %+v, %v", user, err)
	}

	service.Login(ctx, "kid", "another temporary one", Client{})
	list, _ := service.Users(ctx)
	if len(list) != 2 || list[1].Username != "kid" || list[1].Sessions != 2 || list[1].LastSeenAt == nil || list[0].LastSeenAt != nil {
		t.Errorf("users = %+v", list)
	}
	if err := service.EndUserSessions(ctx, admin, kid.ID); err != nil {
		t.Fatal(err)
	}
	if sessions, _ := service.Sessions(ctx, kid.ID); len(sessions) != 0 {
		t.Errorf("%d sessions after signing out everywhere", len(sessions))
	}

	if err := service.DeleteUser(ctx, admin, kid.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteUser(ctx, admin, kid.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice = %v", err)
	}
}

func TestUsersHTTP(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	service.AddUser(ctx, "admin", "Admin", RoleAdmin, password, false)
	service.AddUser(ctx, "bob", "Bob", RoleUser, password, false)
	h := NewHandler(service, service.logger)
	router := chi.NewRouter()
	router.Route("/auth", h.Mount)
	router.Group(func(r chi.Router) {
		r.Use(h.RequireUser)
		r.Route("/users", h.MountUsers)
		r.Get("/private", func(w http.ResponseWriter, r *http.Request) {})
	})
	serve := func(r *http.Request, c *http.Cookie) *httptest.ResponseRecorder {
		if c != nil {
			r.AddCookie(c)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, r)
		return res
	}
	signIn := func(username, pw string) *http.Cookie {
		res := serve(jsonRequest(http.MethodPost, "/auth/login", `{"username":"`+username+`","password":"`+pw+`"}`), nil)
		if res.Code != http.StatusOK {
			t.Fatalf("sign in %s = %d %s", username, res.Code, res.Body)
		}
		return res.Result().Cookies()[0]
	}
	admin, bob := signIn("admin", password), signIn("bob", password)

	if res := serve(httptest.NewRequest(http.MethodGet, "/users/", nil), bob); res.Code != http.StatusForbidden {
		t.Errorf("a user listing accounts = %d", res.Code)
	}
	res := serve(jsonRequest(http.MethodPost, "/users/", `{"username":"Kid","display_name":"Kid","role":"user","password":"temporary password"}`), admin)
	var created struct{ User User }
	if json.Unmarshal(res.Body.Bytes(), &created); res.Code != http.StatusCreated || created.User.Username != "kid" || !created.User.MustChangePassword {
		t.Fatalf("create = %d %s", res.Code, res.Body)
	}
	if res := serve(jsonRequest(http.MethodPost, "/users/", `{"username":"kid","role":"user","password":"temporary password"}`), admin); res.Code != http.StatusConflict {
		t.Errorf("a taken username = %d", res.Code)
	}
	if res := serve(jsonRequest(http.MethodPost, "/users/", `{"username":"x y","role":"user","password":"temporary password"}`), admin); res.Code != http.StatusBadRequest {
		t.Errorf("a bad username = %d %s", res.Code, res.Body)
	}

	// With a temporary password, only replacing it is allowed.
	kid := signIn("kid", "temporary password")
	if res := serve(httptest.NewRequest(http.MethodGet, "/private", nil), kid); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "must_change_password") {
		t.Errorf("a temporary password using the app = %d %s", res.Code, res.Body)
	}
	if res := serve(jsonRequest(http.MethodPost, "/auth/password", `{"current_password":"temporary password","new_password":"the kid's own password"}`), kid); res.Code != http.StatusNoContent {
		t.Fatalf("replacing a temporary password = %d %s", res.Code, res.Body)
	}
	if res := serve(httptest.NewRequest(http.MethodGet, "/private", nil), kid); res.Code != http.StatusOK {
		t.Errorf("after replacing it = %d", res.Code)
	}

	res = serve(httptest.NewRequest(http.MethodGet, "/users/", nil), admin)
	var list struct{ Users []UserActivity }
	if json.Unmarshal(res.Body.Bytes(), &list); res.Code != http.StatusOK || len(list.Users) != 3 {
		t.Errorf("list = %d %s", res.Code, res.Body)
	}

	id := created.User.ID
	if res := serve(jsonRequest(http.MethodPatch, "/users/"+id, `{"role":"admin","display_name":"Kid A"}`), admin); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"role":"admin"`) {
		t.Errorf("promote = %d %s", res.Code, res.Body)
	}
	if res := serve(jsonRequest(http.MethodPost, "/users/"+id+"/password", `{"password":"temporary again"}`), admin); res.Code != http.StatusNoContent {
		t.Errorf("temporary password = %d", res.Code)
	}
	if res := serve(httptest.NewRequest(http.MethodGet, "/private", nil), kid); res.Code != http.StatusUnauthorized {
		t.Errorf("after a temporary password, the old session = %d", res.Code)
	}
	if res := serve(httptest.NewRequest(http.MethodDelete, "/users/"+id+"/sessions", nil), admin); res.Code != http.StatusNoContent {
		t.Errorf("sign out everywhere = %d", res.Code)
	}
	if res := serve(httptest.NewRequest(http.MethodDelete, "/users/"+id, nil), admin); res.Code != http.StatusNoContent {
		t.Errorf("delete = %d", res.Code)
	}
	if res := serve(httptest.NewRequest(http.MethodDelete, "/users/"+id, nil), admin); res.Code != http.StatusNotFound {
		t.Errorf("delete again = %d", res.Code)
	}
	adminID := ""
	for _, u := range list.Users {
		if u.Username == "admin" {
			adminID = u.ID
		}
	}
	if res := serve(jsonRequest(http.MethodPatch, "/users/"+adminID, `{"role":"user"}`), admin); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "at least one active admin") {
		t.Errorf("demoting the last admin = %d %s", res.Code, res.Body)
	}
}

func TestOpenRequestsEndWithTheirSession(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	alice, _ := service.AddUser(ctx, "alice", "", RoleAdmin, password, false)
	bob, _ := service.AddUser(ctx, "bob", "", RoleUser, password, false)
	token, _, _ := service.Login(ctx, "bob", password, Client{})
	h := NewHandler(service, service.logger)
	h.recheck = 10 * time.Millisecond
	ended := make(chan struct{})
	stream := h.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(ended)
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/home/stream", nil)
	request.AddCookie(&http.Cookie{Name: plainCookie, Value: token})
	go stream.ServeHTTP(httptest.NewRecorder(), request)

	select {
	case <-ended:
		t.Fatal("the stream ended while its session was valid")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := service.UpdateUser(ctx, alice, bob.ID, UserUpdate{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("disabling bob should end his open stream")
	}
}
