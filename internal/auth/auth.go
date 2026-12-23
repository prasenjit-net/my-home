// Package auth keeps my-home's user accounts and sign-in sessions.
package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

func (r Role) Valid() bool { return r == RoleAdmin || r == RoleUser }

// Source says where an account comes from.
type Source string

const (
	// SourceLocal is an account kept here, which signs in with a password.
	SourceLocal Source = "local"
	// SourceHomeAssistant is a Home Assistant user. Home Assistant signs them
	// in, and only requests that come through its sidebar are theirs.
	SourceHomeAssistant Source = "homeassistant"
)

// homeAssistantPrefix starts the ID of a Home Assistant user, so it can never
// be the ID of a local account, which starts with usr_.
const homeAssistantPrefix = "ha_"

// User is an account, without its password hash.
type User struct {
	ID                 string    `json:"id"`
	Username           string    `json:"username"`
	DisplayName        string    `json:"display_name"`
	Role               Role      `json:"role"`
	Source             Source    `json:"source"`
	Disabled           bool      `json:"disabled"`
	MustChangePassword bool      `json:"must_change_password"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Session is a signed-in browser or device. ID is the SHA-256 of its token.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
}

var (
	ErrInvalidCredentials = errors.New("the username or password is wrong")
	ErrUsernameTaken      = errors.New("that username is taken")
	ErrNotFound           = errors.New("not found")
	ErrInvalidUsername    = errors.New("a username is 1 to 32 lowercase letters, digits, dots, dashes, or underscores")
	ErrPasswordTooShort   = errors.New("a password needs at least 12 characters")
	ErrPasswordTooLong    = errors.New("a password can have at most 256 characters")
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{1,32}$`)

// NormalizeUsername lowercases and trims a username, and checks its form.
func NormalizeUsername(username string) (string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return "", ErrInvalidUsername
	}
	return username, nil
}

// ValidatePassword checks a new password's length in characters.
func ValidatePassword(password string) error {
	switch n := len([]rune(password)); {
	case n < 12:
		return ErrPasswordTooShort
	case n > 256:
		return ErrPasswordTooLong
	}
	return nil
}

type userKey struct{}
type sessionKey struct{}

// WithUser returns a context carrying the signed-in user and session ID.
func WithUser(ctx context.Context, user User, sessionID string) context.Context {
	return context.WithValue(context.WithValue(ctx, userKey{}, user), sessionKey{}, sessionID)
}

// UserFrom returns the signed-in user that RequireUser put in the context.
func UserFrom(ctx context.Context) (User, bool) {
	user, ok := ctx.Value(userKey{}).(User)
	return user, ok && user.ID != ""
}

// SessionIDFrom returns the ID of the session the request signed in with.
func SessionIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}
