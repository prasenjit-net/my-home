package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/requestctx"
)

const password = "correct horse battery"

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestService(t *testing.T) (*Service, *clock) {
	t.Helper()
	store, err := OpenStore(t.Context(), filepath.Join(t.TempDir(), "my-home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	c := &clock{now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	service, err := NewService(Options{Store: store, Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	return service, c
}

func TestPasswordHash(t *testing.T) {
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q", hash)
	}
	if ok, err := VerifyPassword(hash, password); !ok || err != nil {
		t.Errorf("the right password = %v, %v", ok, err)
	}
	if ok, _ := VerifyPassword(hash, password+"!"); ok {
		t.Error("a wrong password matched")
	}
	other, _ := HashPassword(password)
	if other == hash {
		t.Error("two hashes of one password should differ by salt")
	}
	for _, bad := range []string{"", "$bcrypt$x", "$argon2id$v=19$m=0,t=2,p=1$AAAA$AAAA", "$argon2id$v=19$m=19456,t=2,p=1$!!$AAAA"} {
		if _, err := VerifyPassword(bad, password); err == nil {
			t.Errorf("VerifyPassword(%q) should fail", bad)
		}
	}
}

func TestUsernamesAndPasswords(t *testing.T) {
	for in, want := range map[string]string{" Alice ": "alice", "bob.smith": "bob.smith", "kid_2": "kid_2"} {
		if got, err := NormalizeUsername(in); got != want || err != nil {
			t.Errorf("NormalizeUsername(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a b", "émile", strings.Repeat("a", 33), "alice@example.com"} {
		if _, err := NormalizeUsername(bad); err == nil {
			t.Errorf("NormalizeUsername(%q) should fail", bad)
		}
	}
	if ValidatePassword("eleven char") == nil || ValidatePassword(strings.Repeat("x", 257)) == nil || ValidatePassword("twelve chars") != nil {
		t.Error("passwords need 12 to 256 characters")
	}
}

func TestLoginAndSessions(t *testing.T) {
	service, c := newTestService(t)
	ctx := t.Context()
	alice, err := service.AddUser(ctx, "Alice", "", RoleAdmin, password, false)
	if err != nil || alice.Username != "alice" || alice.DisplayName != "alice" || alice.Role != RoleAdmin {
		t.Fatalf("add = %+v, %v", alice, err)
	}
	if _, err := service.AddUser(ctx, "ALICE", "", RoleUser, password, false); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("a second alice = %v", err)
	}

	if _, _, err := service.Login(ctx, "alice", "wrong password!", Client{IP: "192.0.2.1"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password = %v", err)
	}
	if _, _, err := service.Login(ctx, "nobody", password, Client{IP: "192.0.2.1"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown user = %v", err)
	}
	token, user, err := service.Login(ctx, " ALICE ", password, Client{IP: "192.0.2.1", UserAgent: "Safari"})
	if err != nil || user.ID != alice.ID || token == "" {
		t.Fatalf("login = %v, %+v", err, user)
	}

	got, session, err := service.Authenticate(ctx, token)
	if err != nil || got.ID != alice.ID || session.IP != "192.0.2.1" || session.UserAgent != "Safari" {
		t.Fatalf("authenticate = %+v %+v, %v", got, session, err)
	}
	if _, _, err := service.Authenticate(ctx, token+"x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a wrong token = %v", err)
	}

	// Use keeps a session alive; idleness or old age ends it.
	c.Advance(29 * 24 * time.Hour)
	if _, _, err := service.Authenticate(ctx, token); err != nil {
		t.Fatalf("after 29 days in use: %v", err)
	}
	c.Advance(29 * 24 * time.Hour)
	if _, _, err := service.Authenticate(ctx, token); err != nil {
		t.Fatalf("after 58 days in use: %v", err)
	}
	c.Advance(31 * 24 * time.Hour)
	if _, _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("after 31 days unused: %v", err)
	}

	token, _, _ = service.Login(ctx, "alice", password, Client{})
	for range 4 {
		c.Advance(25 * 24 * time.Hour)
		service.Authenticate(ctx, token)
	}
	if _, _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("after 100 days in use, past the 90-day limit: %v", err)
	}
}

func TestLoginSlowsDownGuessing(t *testing.T) {
	service, c := newTestService(t)
	ctx := t.Context()
	service.AddUser(ctx, "alice", "", RoleUser, password, false)
	for i := range freeUserFailures {
		if _, _, err := service.Login(ctx, "alice", "guess", Client{IP: "192.0.2.1"}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("guess %d = %v", i, err)
		}
	}
	if _, _, err := service.Login(ctx, "alice", "guess", Client{IP: "192.0.2.2"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("the first guess over the limit is still checked: %v", err)
	}
	var retry *RetryError
	if _, _, err := service.Login(ctx, "alice", password, Client{IP: "192.0.2.3"}); !errors.As(err, &retry) || retry.After != time.Second {
		t.Fatalf("even the right password waits after too many guesses: %v", err)
	}
	c.Advance(time.Second)
	if _, _, err := service.Login(ctx, "alice", password, Client{IP: "192.0.2.3"}); err != nil {
		t.Fatalf("after waiting: %v", err)
	}
	if _, _, err := service.Login(ctx, "alice", "guess", Client{IP: "192.0.2.3"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("a successful sign-in clears the count: %v", err)
	}

	// One address guessing many usernames is slowed down too.
	for i := range freeClientFailures + 1 {
		service.Login(ctx, "user"+string(rune('a'+i)), "guess", Client{IP: "198.51.100.7"})
	}
	if _, _, err := service.Login(ctx, "alice", password, Client{IP: "198.51.100.7"}); !errors.As(err, &retry) {
		t.Errorf("a guessing address = %v", err)
	}
}

func TestLimiterBacksOff(t *testing.T) {
	l := newLimiter(1)
	now := time.Now()
	waits := []time.Duration{}
	for range 13 {
		l.fail("k", now)
		waits = append(waits, l.wait("k", now))
	}
	want := []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for i, w := range want {
		if waits[i] != w {
			t.Errorf("wait after %d failures = %s, want %s", i+1, waits[i], w)
		}
	}
	if waits[12] != maxLockout {
		t.Errorf("longest wait = %s, want %s", waits[12], maxLockout)
	}
	if l.wait("k", now.Add(maxLockout)) != 0 {
		t.Error("the wait should end")
	}
	l.fail("k", now.Add(2*failureMemory))
	if l.wait("k", now.Add(2*failureMemory)) != 0 {
		t.Error("failures should be forgotten after an hour without one")
	}
}

func TestDisabledUserCannotSignIn(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	alice, _ := service.AddUser(ctx, "alice", "", RoleUser, password, false)
	token, _, _ := service.Login(ctx, "alice", password, Client{})
	if _, err := service.store.db.ExecContext(ctx, `UPDATE users SET disabled = 1 WHERE id = ?`, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("a disabled user's session = %v", err)
	}
	if _, _, err := service.Login(ctx, "alice", password, Client{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("a disabled user's sign-in = %v", err)
	}
}

func TestPasswordChangesEndOtherSessions(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	service.AddUser(ctx, "alice", "", RoleUser, password, false)
	phone, _, _ := service.Login(ctx, "alice", password, Client{})
	laptop, _, _ := service.Login(ctx, "alice", password, Client{})
	user, session, _ := service.Authenticate(ctx, laptop)

	if err := service.ChangePassword(ctx, user, session.ID, "not it at all", "a brand new password"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong current password = %v", err)
	}
	if err := service.ChangePassword(ctx, user, session.ID, password, "too short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("short password = %v", err)
	}
	if err := service.ChangePassword(ctx, user, session.ID, password, password); !errors.Is(err, ErrSamePassword) {
		t.Errorf("same password = %v", err)
	}
	if err := service.ChangePassword(ctx, user, session.ID, password, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Authenticate(ctx, laptop); err != nil {
		t.Errorf("the session that changed the password should stay: %v", err)
	}
	if _, _, err := service.Authenticate(ctx, phone); !errors.Is(err, ErrNotFound) {
		t.Errorf("other sessions should end: %v", err)
	}
	if _, _, err := service.Login(ctx, "alice", "a brand new password", Client{}); err != nil {
		t.Errorf("the new password: %v", err)
	}

	if _, err := service.ResetPassword(ctx, "alice", "reset by the admin", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Authenticate(ctx, laptop); !errors.Is(err, ErrNotFound) {
		t.Errorf("a reset ends every session: %v", err)
	}
}

func TestNeedsAdmin(t *testing.T) {
	service, _ := newTestService(t)
	ctx := t.Context()
	if needs, _ := service.NeedsAdmin(ctx); !needs {
		t.Error("a new server needs an admin")
	}
	service.AddUser(ctx, "kid", "", RoleUser, password, false)
	if needs, _ := service.NeedsAdmin(ctx); !needs {
		t.Error("a user is not an admin")
	}
	service.AddUser(ctx, "alice", "", RoleAdmin, password, false)
	if needs, _ := service.NeedsAdmin(ctx); needs {
		t.Error("an admin exists")
	}
}

func testRouter(service *Service) http.Handler {
	h := NewHandler(service, service.logger)
	r := chi.NewRouter()
	r.Route("/auth", h.Mount)
	r.With(h.RequireUser).Get("/private", func(w http.ResponseWriter, r *http.Request) {
		user, _ := UserFrom(r.Context())
		w.Write([]byte(user.Username))
	})
	return r
}

func jsonRequest(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestHTTPSignInAndOut(t *testing.T) {
	service, _ := newTestService(t)
	service.AddUser(t.Context(), "alice", "Alice", RoleUser, password, false)
	router := testRouter(service)
	serve := func(r *http.Request) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, r)
		return res
	}

	res := serve(httptest.NewRequest(http.MethodGet, "/auth/me", nil))
	var anonymous struct {
		NeedsAdmin bool `json:"needs_admin"`
	}
	if json.Unmarshal(res.Body.Bytes(), &anonymous); res.Code != http.StatusUnauthorized || !anonymous.NeedsAdmin {
		t.Errorf("me without a session = %d %s", res.Code, res.Body)
	}
	if res := serve(httptest.NewRequest(http.MethodGet, "/private", nil)); res.Code != http.StatusUnauthorized {
		t.Errorf("private without a session = %d", res.Code)
	}
	if res := serve(httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{}`))); res.Code != http.StatusUnsupportedMediaType {
		t.Errorf("sign-in without JSON = %d", res.Code)
	}
	if res := serve(jsonRequest(http.MethodPost, "/auth/login", `{"username":"alice","password":"nope"}`)); res.Code != http.StatusUnauthorized || len(res.Result().Cookies()) != 0 {
		t.Errorf("wrong password = %d", res.Code)
	}

	// Over plain HTTP the cookie cannot be Secure, so it has no __Host- prefix.
	res = serve(jsonRequest(http.MethodPost, "/auth/login", `{"username":"alice","password":"`+password+`"}`))
	cookies := res.Result().Cookies()
	if res.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatalf("sign in = %d %v", res.Code, cookies)
	}
	plain := cookies[0]
	if plain.Name != plainCookie || plain.Secure || !plain.HttpOnly || plain.SameSite != http.SameSiteLaxMode || plain.Path != "/" || plain.MaxAge != int(DefaultMaxAge.Seconds()) {
		t.Errorf("plain HTTP cookie = %+v", plain)
	}

	// Behind a trusted HTTPS proxy, it is Secure and __Host- prefixed.
	res = serve(requestctx.WithHTTPS(jsonRequest(http.MethodPost, "/auth/login", `{"username":"alice","password":"`+password+`"}`)))
	secure := res.Result().Cookies()[0]
	if secure.Name != secureCookie || !secure.Secure {
		t.Errorf("HTTPS cookie = %+v", secure)
	}

	withCookie := func(r *http.Request, c *http.Cookie) *http.Request { r.AddCookie(c); return r }
	if res := serve(withCookie(httptest.NewRequest(http.MethodGet, "/private", nil), secure)); res.Code != http.StatusOK || res.Body.String() != "alice" {
		t.Errorf("private with a session = %d %q", res.Code, res.Body)
	}
	res = serve(withCookie(httptest.NewRequest(http.MethodGet, "/auth/me", nil), plain))
	var me struct{ User User }
	if json.Unmarshal(res.Body.Bytes(), &me); res.Code != http.StatusOK || me.User.DisplayName != "Alice" {
		t.Errorf("me = %d %s", res.Code, res.Body)
	}

	res = serve(withCookie(httptest.NewRequest(http.MethodGet, "/auth/sessions", nil), plain))
	var list struct{ Sessions []sessionView }
	if json.Unmarshal(res.Body.Bytes(), &list); len(list.Sessions) != 2 {
		t.Fatalf("sessions = %s", res.Body)
	}
	var other string
	for _, s := range list.Sessions {
		if s.Current != (s.ID == hashToken(plain.Value)) {
			t.Errorf("current = %v for %s", s.Current, s.ID)
		}
		if !s.Current {
			other = s.ID
		}
	}
	if res := serve(withCookie(httptest.NewRequest(http.MethodDelete, "/auth/sessions/"+other, nil), plain)); res.Code != http.StatusNoContent {
		t.Errorf("end the other session = %d", res.Code)
	}
	if res := serve(withCookie(httptest.NewRequest(http.MethodGet, "/private", nil), secure)); res.Code != http.StatusUnauthorized {
		t.Errorf("an ended session = %d", res.Code)
	}

	res = serve(withCookie(jsonRequest(http.MethodPost, "/auth/password", `{"current_password":"`+password+`","new_password":"short"}`), plain))
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "A password needs at least 12 characters.") {
		t.Errorf("short new password = %d %s", res.Code, res.Body)
	}

	res = serve(withCookie(httptest.NewRequest(http.MethodPost, "/auth/logout", nil), plain))
	if res.Code != http.StatusNoContent || res.Result().Cookies()[0].MaxAge != -1 {
		t.Errorf("sign out = %d %v", res.Code, res.Result().Cookies())
	}
	if res := serve(withCookie(httptest.NewRequest(http.MethodGet, "/private", nil), plain)); res.Code != http.StatusUnauthorized {
		t.Errorf("after sign-out = %d", res.Code)
	}
}

func TestHTTPRetryAfter(t *testing.T) {
	service, _ := newTestService(t)
	router := testRouter(service)
	var res *httptest.ResponseRecorder
	for range freeUserFailures + 2 {
		res = httptest.NewRecorder()
		router.ServeHTTP(res, jsonRequest(http.MethodPost, "/auth/login", `{"username":"alice","password":"guess"}`))
	}
	if res.Code != http.StatusTooManyRequests || res.Header().Get("Retry-After") != "1" {
		t.Errorf("too many guesses = %d, Retry-After %q", res.Code, res.Header().Get("Retry-After"))
	}
}

func TestPasswordChecksWaitForASlot(t *testing.T) {
	service, _ := newTestService(t)
	service.AddUser(t.Context(), "alice", "", RoleUser, password, false)
	for range concurrentChecks {
		service.checks <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := service.Login(ctx, "alice", password, Client{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a sign-in with every slot busy = %v, want it to wait until the request ends", err)
	}
	<-service.checks
	if _, _, err := service.Login(t.Context(), "alice", password, Client{}); err != nil {
		t.Errorf("with a slot free: %v", err)
	}
}
