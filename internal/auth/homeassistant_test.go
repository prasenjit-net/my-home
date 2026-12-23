package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prasenjit-net/my-home/internal/addon"
)

const haID = "0123456789abcdef0123456789abcdef"

func TestHomeAssistantUser(t *testing.T) {
	service, _ := newTestService(t)
	user, err := service.HomeAssistantUser(t.Context(), haID, "prasenjit", "Prasenjit")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != "ha_"+haID || user.Username != "prasenjit" || user.DisplayName != "Prasenjit" ||
		user.Role != RoleAdmin || user.Source != SourceHomeAssistant {
		t.Errorf("user = %+v", user)
	}

	// A renamed user keeps their ID, and tasks they made show the new name.
	if _, err := service.HomeAssistantUser(t.Context(), haID, "prasenjit", "P. Purohit"); err != nil {
		t.Fatal(err)
	}
	local, _ := service.AddUser(t.Context(), "alice", "Alice", RoleUser, password, false)
	names, err := service.DisplayNames(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if names["ha_"+haID] != "P. Purohit" || names[local.ID] != "Alice" {
		t.Errorf("display names = %v", names)
	}
	if local.Source != SourceLocal {
		t.Errorf("a local account's source = %q", local.Source)
	}

	// Home Assistant may leave out the names.
	bare, err := service.HomeAssistantUser(t.Context(), "fedcba9876543210", "", "")
	if err != nil || bare.Username != "ha-fedcba98" || bare.DisplayName != "ha-fedcba98" {
		t.Errorf("user without names = %+v, %v", bare, err)
	}
	if _, err := service.HomeAssistantUser(t.Context(), " ", "x", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty ID = %v", err)
	}

	// They have no password to confirm, so nothing that needs one is theirs.
	if err := service.ConfirmPassword(t.Context(), user, ""); !errors.Is(err, ErrNoPassword) {
		t.Errorf("ConfirmPassword = %v, want ErrNoPassword", err)
	}
	// And they are not local accounts.
	if needs, _ := service.NeedsAdmin(t.Context()); !needs {
		t.Error("a Home Assistant user counted as a local admin")
	}
}

func TestHTTPHomeAssistantUser(t *testing.T) {
	service, _ := newTestService(t)
	service.AddUser(t.Context(), "alice", "Alice", RoleUser, password, false)
	router := testRouter(service)
	serve := func(r *http.Request) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, r)
		return res
	}
	login := serve(jsonRequest(http.MethodPost, "/auth/login", `{"username":"alice","password":"`+password+`"}`))
	if login.Code != http.StatusOK {
		t.Fatalf("login = %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	viaHomeAssistant := func(r *http.Request) *http.Request {
		return r.WithContext(addon.WithIngress(r.Context(), addon.Ingress{
			Prefix: "/api/hassio_ingress/abcdEFGH1234",
			User:   &addon.RemoteUser{ID: haID, Name: "prasenjit", DisplayName: "Prasenjit"},
		}))
	}

	me := serve(viaHomeAssistant(httptest.NewRequest(http.MethodGet, "/auth/me", nil)))
	var body struct{ User User }
	if err := json.Unmarshal(me.Body.Bytes(), &body); me.Code != http.StatusOK || err != nil {
		t.Fatalf("me = %d %s", me.Code, me.Body)
	}
	if body.User.Source != SourceHomeAssistant || body.User.Username != "prasenjit" || body.User.Role != RoleAdmin {
		t.Errorf("me = %+v", body.User)
	}

	// Through the sidebar Home Assistant's user is the one signed in, even
	// with a local account's cookie from before.
	private := httptest.NewRequest(http.MethodGet, "/private", nil)
	private.AddCookie(cookie)
	if res := serve(viaHomeAssistant(private)); res.Code != http.StatusOK || res.Body.String() != "prasenjit" {
		t.Errorf("private via Home Assistant = %d %q", res.Code, res.Body)
	}
	// Anywhere else the cookie decides.
	private = httptest.NewRequest(http.MethodGet, "/private", nil)
	private.AddCookie(cookie)
	if res := serve(private); res.Code != http.StatusOK || res.Body.String() != "alice" {
		t.Errorf("private with the cookie = %d %q", res.Code, res.Body)
	}
	if res := serve(httptest.NewRequest(http.MethodGet, "/private", nil)); res.Code != http.StatusUnauthorized {
		t.Errorf("private without either = %d", res.Code)
	}

	// Their account is Home Assistant's to manage.
	for _, r := range []*http.Request{
		jsonRequest(http.MethodPost, "/auth/logout", `{}`),
		jsonRequest(http.MethodPost, "/auth/password", `{"current_password":"x","new_password":"yyyyyyyyyyyy"}`),
		httptest.NewRequest(http.MethodGet, "/auth/sessions", nil),
	} {
		if res := serve(viaHomeAssistant(r)); res.Code != http.StatusConflict {
			t.Errorf("%s %s via Home Assistant = %d, want %d", r.Method, r.URL.Path, res.Code, http.StatusConflict)
		}
	}
}
