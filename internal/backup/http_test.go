package backup

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/auth"
)

// testAPI serves the handler as the signed-in admin as, the way the API
// router does after RequireUser and RequireAdmin.
type testAPI struct {
	t       *testing.T
	server  *server
	handler *Handler
	as      auth.User
}

func newTestAPI(t *testing.T, s *server, as auth.User) *testAPI {
	handler := NewHandler(s.manager, s.users, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(handler.Close)
	return &testAPI{t: t, server: s, handler: handler, as: as}
}

func (a *testAPI) do(method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	a.t.Helper()
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(auth.WithUser(req.Context(), a.as, "session")))
		})
	})
	a.handler.Mount(r)
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}

func (a *testAPI) upload(data []byte) (int, stageResponse, string) {
	a.t.Helper()
	res := a.do(http.MethodPost, "/restore", "application/json", data)
	var body stageResponse
	if res.Code == http.StatusOK {
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			a.t.Fatal(err)
		}
	}
	return res.Code, body, res.Body.String()
}

func (a *testAPI) confirm(token, password string) *httptest.ResponseRecorder {
	a.t.Helper()
	body, _ := json.Marshal(map[string]string{"password": password})
	return a.do(http.MethodPost, "/restore/"+token, "application/json", body)
}

func TestDownloadIsAnAttachment(t *testing.T) {
	s := populated(t)
	alice, _, _ := s.users.Store().UserByUsername(t.Context(), "alice")
	res := newTestAPI(t, s, alice).do(http.MethodGet, "/backup", "", nil)
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/zip" ||
		res.Header().Get("Content-Disposition") != `attachment; filename="my-home-backup-20261221-103000.zip"` {
		t.Fatalf("download = %d %v", res.Code, res.Header())
	}
	if doc := decode(t, unzip(t, res.Body.Bytes())); doc["created_by"] != "alice" {
		t.Fatalf("created_by = %v", doc["created_by"])
	}
}

func TestRestoreOnAnEmptyServerNeedsNoPassword(t *testing.T) {
	data := populated(t).export(t)
	s := newServer(t)
	admin := s.addUser(t, "newadmin", auth.RoleAdmin)
	s.signIn(t, "newadmin")
	api := newTestAPI(t, s, admin)

	code, staged, raw := api.upload(data)
	if code != http.StatusOK || staged.Mode != "empty" || staged.RequiresPassword || staged.Admins != 1 || staged.Backup.Counts["users"] != 2 {
		t.Fatalf("upload = %d %+v %s", code, staged, raw)
	}
	res := api.confirm(staged.Token, "")
	if res.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", res.Code, res.Body)
	}
	if s.count(t, "sessions") != 0 || s.count(t, "users") != 2 {
		t.Fatal("the restore must replace the accounts and end every session")
	}
	if res := api.confirm(staged.Token, ""); res.Code != http.StatusNotFound {
		t.Fatalf("a token restores once, got %d", res.Code)
	}
}

func TestRestoreOverDataNeedsThePassword(t *testing.T) {
	data := populated(t).export(t)
	s := newServer(t)
	admin := s.addUser(t, "bob", auth.RoleAdmin)
	s.addUser(t, "dave", auth.RoleUser)
	api := newTestAPI(t, s, admin)

	code, staged, raw := api.upload(data)
	if code != http.StatusOK || staged.Mode != "replace" || !staged.RequiresPassword || staged.Current["users"] != 2 {
		t.Fatalf("upload = %d %+v %s", code, staged, raw)
	}
	if res := api.confirm(staged.Token, ""); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "requires_password") {
		t.Fatalf("no password = %d %s", res.Code, res.Body)
	}
	if res := api.confirm(staged.Token, "not the password"); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "wrong") {
		t.Fatalf("wrong password = %d %s", res.Code, res.Body)
	}
	if s.count(t, "users") != 2 {
		t.Fatal("a refused restore must change nothing")
	}
	other := *api
	other.as = auth.User{ID: "usr_someone_else", Username: "eve", Role: auth.RoleAdmin}
	if res := other.confirm(staged.Token, testPassword); res.Code != http.StatusNotFound {
		t.Fatalf("another admin's token = %d", res.Code)
	}
	if res := api.confirm(staged.Token, testPassword); res.Code != http.StatusOK {
		t.Fatalf("right password = %d %s", res.Code, res.Body)
	}
	if _, _, err := s.users.Store().UserByUsername(t.Context(), "dave"); err == nil {
		t.Fatal("the restore must replace the accounts")
	}
}

func TestDataAddedAfterUploadNeedsThePassword(t *testing.T) {
	data := populated(t).export(t)
	s := newServer(t)
	admin := s.addUser(t, "newadmin", auth.RoleAdmin)
	api := newTestAPI(t, s, admin)
	_, staged, _ := api.upload(data)
	if staged.Mode != "empty" {
		t.Fatalf("mode = %q", staged.Mode)
	}
	s.addUser(t, "latecomer", auth.RoleUser)
	if res := api.confirm(staged.Token, ""); res.Code != http.StatusForbidden {
		t.Fatalf("confirm after data appeared = %d %s", res.Code, res.Body)
	}
}

func TestUploadRefusals(t *testing.T) {
	s := newServer(t)
	admin := s.addUser(t, "newadmin", auth.RoleAdmin)
	api := newTestAPI(t, s, admin)
	if code, _, raw := api.upload([]byte("not json")); code != http.StatusUnprocessableEntity || !strings.Contains(raw, "not valid JSON") {
		t.Fatalf("not JSON = %d %s", code, raw)
	}
	if res := api.do(http.MethodPost, "/restore", "application/zip", makeZip(t)); res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty zip = %d", res.Code)
	}
	if res := api.do(http.MethodPost, "/restore", "text/plain", []byte("{}")); res.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text upload = %d", res.Code)
	}

	// A backup whose only account is not an admin would lock everyone out.
	source := newServer(t)
	source.addUser(t, "carol", auth.RoleUser)
	if code, _, raw := api.upload(source.export(t)); code != http.StatusUnprocessableEntity || !strings.Contains(raw, "no admin") {
		t.Fatalf("no admin = %d %s", code, raw)
	}
	if left := leftovers(s.manager.Dir()); len(left) != 0 {
		t.Fatalf("refused uploads left %v", left)
	}
}

func TestCancelDiscardsTheUpload(t *testing.T) {
	data := populated(t).export(t)
	s := newServer(t)
	admin := s.addUser(t, "newadmin", auth.RoleAdmin)
	api := newTestAPI(t, s, admin)
	_, staged, _ := api.upload(data)
	if left := leftovers(s.manager.Dir()); len(left) != 1 {
		t.Fatalf("staged files = %v", left)
	}
	if res := api.do(http.MethodDelete, "/restore/"+staged.Token, "", nil); res.Code != http.StatusNoContent {
		t.Fatalf("cancel = %d", res.Code)
	}
	if left := leftovers(s.manager.Dir()); len(left) != 0 {
		t.Fatalf("cancel left %v", left)
	}
	if res := api.confirm(staged.Token, ""); res.Code != http.StatusNotFound {
		t.Fatalf("confirm after cancel = %d", res.Code)
	}
}
