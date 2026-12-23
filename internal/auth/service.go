package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	// A session ends after IdleTimeout unused, and after MaxAge in any case,
	// so a wall tablet in daily use stays signed in for months.
	DefaultIdleTimeout = 30 * 24 * time.Hour
	DefaultMaxAge      = 90 * 24 * time.Hour
	// touchEvery limits how often a session's last use is written.
	touchEvery = time.Minute
	// Failed sign-ins allowed before attempts slow down: per username, and
	// per client address, which a household may share.
	freeUserFailures   = 5
	freeClientFailures = 20
	// Each password check takes argonMemory, so a burst of sign-ins could
	// exhaust a small server's memory if they all ran at once.
	concurrentChecks = 4
)

var (
	ErrWrongPassword = errors.New("the current password is wrong")
	ErrSamePassword  = errors.New("choose a password different from the current one")
	// ErrNoPassword refuses something that needs a password, asked of a Home
	// Assistant user, who has none here.
	ErrNoPassword = errors.New("a Home Assistant user has no my-home password")
)

// RetryError refuses a sign-in that came too soon after failed ones.
type RetryError struct{ After time.Duration }

func (e *RetryError) Error() string {
	return fmt.Sprintf("too many failed attempts; try again in %s", e.After.Round(time.Second))
}

// Client describes who is signing in, for the session list and logs.
type Client struct {
	IP, UserAgent string
}

type Options struct {
	Store  *Store
	Logger *slog.Logger
	// Now, IdleTimeout and MaxAge replace the defaults in tests.
	Now         func() time.Time
	IdleTimeout time.Duration
	MaxAge      time.Duration
}

type Service struct {
	store       *Store
	logger      *slog.Logger
	now         func() time.Time
	idle        time.Duration
	maxAge      time.Duration
	userLimit   *limiter
	clientLimit *limiter
	checks      chan struct{}
	// dummyHash is checked when a username is unknown, so that the time a
	// sign-in takes does not reveal which usernames exist.
	dummyHash string

	// haSeen holds the Home Assistant users recorded since start, with their
	// names then, so a request writes only when someone new comes or a name
	// changes.
	haMu   sync.Mutex
	haSeen map[string][2]string
}

func NewService(opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, errors.New("auth: a store is required")
	}
	s := &Service{
		store: opts.Store, logger: opts.Logger, now: opts.Now, idle: opts.IdleTimeout, maxAge: opts.MaxAge,
		userLimit: newLimiter(freeUserFailures), clientLimit: newLimiter(freeClientFailures),
		checks: make(chan struct{}, concurrentChecks), haSeen: map[string][2]string{},
	}
	if s.logger == nil {
		s.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.idle <= 0 {
		s.idle = DefaultIdleTimeout
	}
	if s.maxAge <= 0 {
		s.maxAge = DefaultMaxAge
	}
	dummy, err := HashPassword(rand.Text())
	if err != nil {
		return nil, err
	}
	s.dummyHash = dummy
	return s, nil
}

func (s *Service) Store() *Store { return s.store }

// Login checks a username and password and starts a session. It returns
// the session token for the cookie.
func (s *Service) Login(ctx context.Context, username, password string, client Client) (string, User, error) {
	now := s.now()
	name := strings.ToLower(strings.TrimSpace(username))
	userKey, clientKey := "user:"+name, "client:"+client.IP
	if wait := max(s.userLimit.wait(userKey, now), s.clientLimit.wait(clientKey, now)); wait > 0 {
		return "", User{}, &RetryError{After: wait}
	}
	user, hash, err := s.store.UserByUsername(ctx, name)
	known := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", User{}, err
	}
	if !known {
		hash = s.dummyHash
	}
	match, err := s.verify(ctx, hash, password)
	if err != nil && ctx.Err() != nil {
		return "", User{}, err
	}
	if err != nil {
		s.logger.Error("stored password hash is unreadable", "user", user.Username, "error", err)
	}
	if !known || !match || user.Disabled {
		s.userLimit.fail(userKey, now)
		s.clientLimit.fail(clientKey, now)
		// An unknown username is not logged: it may be a password typed
		// into the wrong field.
		s.logger.Warn("sign-in failed", "user", user.Username, "known", known, "disabled", user.Disabled, "remote", client.IP)
		return "", User{}, ErrInvalidCredentials
	}
	s.userLimit.reset(userKey)
	if err := s.store.PruneSessions(ctx, now, s.idle); err != nil {
		s.logger.Warn("prune sessions", "error", err)
	}
	token := rand.Text()
	session := Session{
		ID: hashToken(token), UserID: user.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(s.maxAge),
		IP: client.IP, UserAgent: truncate(client.UserAgent, 256),
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return "", User{}, err
	}
	s.logger.Info("signed in", "user", user.Username, "remote", client.IP)
	return token, user, nil
}

// MaxAge is how long a new session lasts at most, for the cookie.
func (s *Service) MaxAge() time.Duration { return s.maxAge }

// Authenticate returns the user and session a token belongs to, and ends a
// session that is expired or whose user is disabled.
func (s *Service) Authenticate(ctx context.Context, token string) (User, Session, error) {
	if token == "" {
		return User{}, Session{}, ErrNotFound
	}
	session, user, err := s.store.SessionWithUser(ctx, hashToken(token))
	if err != nil {
		return User{}, Session{}, err
	}
	now := s.now()
	if !now.Before(session.ExpiresAt) || now.Sub(session.LastSeenAt) >= s.idle || user.Disabled {
		_ = s.store.DeleteSession(ctx, user.ID, session.ID)
		return User{}, Session{}, ErrNotFound
	}
	if now.Sub(session.LastSeenAt) >= touchEvery {
		if err := s.store.TouchSession(ctx, session.ID, now); err != nil {
			s.logger.Warn("record session use", "error", err)
		}
		session.LastSeenAt = now
	}
	return user, session, nil
}

func (s *Service) Logout(ctx context.Context, user User, sessionID string) error {
	err := s.store.DeleteSession(ctx, user.ID, sessionID)
	if err == nil {
		s.logger.Info("signed out", "user", user.Username)
	}
	return err
}

// ChangePassword replaces the signed-in user's password and ends their
// other sessions.
func (s *Service) ChangePassword(ctx context.Context, user User, sessionID, current, next string) error {
	if err := s.ConfirmPassword(ctx, user, current); err != nil {
		return err
	}
	if err := ValidatePassword(next); err != nil {
		return err
	}
	if next == current {
		return ErrSamePassword
	}
	newHash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.store.SetPassword(ctx, user.ID, newHash, false, sessionID, s.now()); err != nil {
		return err
	}
	s.logger.Info("password changed", "user", user.Username)
	return nil
}

// ConfirmPassword checks the signed-in user's password before something
// that cannot be undone, such as restoring a backup. Wrong passwords count
// toward the same limit as failed sign-ins.
func (s *Service) ConfirmPassword(ctx context.Context, user User, password string) error {
	if user.Source == SourceHomeAssistant {
		return ErrNoPassword
	}
	now := s.now()
	key := "user:" + user.Username
	if wait := s.userLimit.wait(key, now); wait > 0 {
		return &RetryError{After: wait}
	}
	hash, err := s.store.PasswordHash(ctx, user.ID)
	if err != nil {
		return err
	}
	match, err := s.verify(ctx, hash, password)
	if err != nil && ctx.Err() != nil {
		return err
	}
	if !match {
		s.userLimit.fail(key, now)
		return ErrWrongPassword
	}
	return nil
}

func (s *Service) Sessions(ctx context.Context, userID string) ([]Session, error) {
	return s.store.ListSessions(ctx, userID)
}

func (s *Service) RevokeSession(ctx context.Context, user User, id string) error {
	err := s.store.DeleteSession(ctx, user.ID, id)
	if err == nil {
		s.logger.Info("session ended", "user", user.Username)
	}
	return err
}

// NeedsAdmin reports whether no active admin exists yet, so the sign-in
// page can say how to create one.
func (s *Service) NeedsAdmin(ctx context.Context) (bool, error) {
	n, err := s.store.CountActiveAdmins(ctx)
	return n == 0, err
}

// AddUser creates an account.
func (s *Service) AddUser(ctx context.Context, username, displayName string, role Role, password string, mustChange bool) (User, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if !role.Valid() {
		return User{}, errInvalidRole
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	displayName = truncate(strings.TrimSpace(displayName), 64)
	if displayName == "" {
		displayName = name
	}
	return s.store.CreateUser(ctx, NewUser{
		ID: "usr_" + strings.ToLower(rand.Text()), Username: name, DisplayName: displayName,
		PasswordHash: hash, Role: role, MustChangePassword: mustChange,
	}, s.now())
}

// ResetPassword sets a user's password and ends all of their sessions.
func (s *Service) ResetPassword(ctx context.Context, username, password string, mustChange bool) (User, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	user, _, err := s.store.UserByUsername(ctx, name)
	if err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	if err := s.store.SetPassword(ctx, user.ID, hash, mustChange, "", s.now()); err != nil {
		return User{}, err
	}
	s.userLimit.reset("user:" + name)
	return s.store.UserByID(ctx, user.ID)
}

// DisplayNames maps user IDs to display names, to say who created a task.
func (s *Service) DisplayNames(ctx context.Context) (map[string]string, error) {
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.store.HomeAssistantDisplayNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, user := range users {
		names[user.ID] = user.DisplayName
	}
	return names, nil
}

// HomeAssistantUser returns the user for someone Home Assistant signed in,
// who opened my-home through its sidebar, and records their names. id is
// Home Assistant's ID for them; username and displayName may be empty.
//
// They are admins: the add-on's panel_admin shows the sidebar entry to Home
// Assistant's admins only, so no one else reaches my-home that way.
func (s *Service) HomeAssistantUser(ctx context.Context, id, username, displayName string) (User, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return User{}, ErrNotFound
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "ha-" + truncate(id, 8)
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	names := [2]string{username, displayName}
	s.haMu.Lock()
	defer s.haMu.Unlock()
	if s.haSeen[id] != names {
		if err := s.store.SaveHomeAssistantUser(ctx, id, username, displayName, s.now()); err != nil {
			return User{}, err
		}
		if _, seen := s.haSeen[id]; !seen {
			s.logger.Info("signed in through Home Assistant", "user", username)
		}
		s.haSeen[id] = names
	}
	return User{
		ID: homeAssistantPrefix + id, Username: username, DisplayName: displayName,
		Role: RoleAdmin, Source: SourceHomeAssistant,
	}, nil
}

// verify checks a password once one of the concurrentChecks slots is free.
func (s *Service) verify(ctx context.Context, hash, password string) (bool, error) {
	select {
	case s.checks <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-s.checks }()
	return VerifyPassword(hash, password)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func truncate(value string, limit int) string {
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}
