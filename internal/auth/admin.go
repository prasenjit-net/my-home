package auth

import (
	"context"
	"errors"
	"strings"
)

// ErrSelf refuses an admin disabling or deleting their own account, which
// would lock them out.
var ErrSelf = errors.New("you cannot disable or delete your own account")

// ErrInvalidDisplayName refuses an empty or overlong name.
var ErrInvalidDisplayName = errors.New("a name is 1 to 64 characters")

var errInvalidRole = errors.New("the role must be admin or user")

// The admin operations below act for actor, an admin, and log what they do
// with who did it.

func (s *Service) Users(ctx context.Context) ([]UserActivity, error) {
	return s.store.ListUserActivity(ctx)
}

// CreateUser adds an account with a temporary password, which its owner
// must replace when they first sign in.
func (s *Service) CreateUser(ctx context.Context, actor User, username, displayName string, role Role, password string) (User, error) {
	user, err := s.AddUser(ctx, username, displayName, role, password, true)
	if err == nil {
		s.logger.Info("account created", "by", actor.Username, "user", user.Username, "role", user.Role)
	}
	return user, err
}

func (s *Service) UpdateUser(ctx context.Context, actor User, id string, update UserUpdate) (User, error) {
	if update.DisplayName != nil {
		name := strings.TrimSpace(*update.DisplayName)
		if name == "" || len([]rune(name)) > 64 {
			return User{}, ErrInvalidDisplayName
		}
		update.DisplayName = &name
	}
	if update.Role != nil && !update.Role.Valid() {
		return User{}, errInvalidRole
	}
	if update.Disabled != nil && *update.Disabled && id == actor.ID {
		return User{}, ErrSelf
	}
	user, err := s.store.UpdateUser(ctx, id, update, s.now())
	if err != nil {
		return User{}, err
	}
	attrs := []any{"by", actor.Username, "user", user.Username}
	if update.Role != nil {
		attrs = append(attrs, "role", user.Role)
	}
	if update.Disabled != nil {
		attrs = append(attrs, "disabled", user.Disabled)
	}
	if update.DisplayName != nil {
		attrs = append(attrs, "name", user.DisplayName)
	}
	s.logger.Info("account changed", attrs...)
	return user, nil
}

// SetTemporaryPassword replaces a user's password with one they must change
// when they next sign in, and signs them out everywhere.
func (s *Service) SetTemporaryPassword(ctx context.Context, actor User, id, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	user, err := s.store.UserByID(ctx, id)
	if err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.store.SetPassword(ctx, id, hash, true, "", s.now()); err != nil {
		return err
	}
	s.userLimit.reset("user:" + user.Username)
	s.logger.Info("temporary password set", "by", actor.Username, "user", user.Username)
	return nil
}

// EndUserSessions signs a user out on every device.
func (s *Service) EndUserSessions(ctx context.Context, actor User, id string) error {
	user, err := s.store.UserByID(ctx, id)
	if err != nil {
		return err
	}
	n, err := s.store.DeleteUserSessions(ctx, id)
	if err == nil {
		s.logger.Info("signed out everywhere", "by", actor.Username, "user", user.Username, "sessions", n)
	}
	return err
}

func (s *Service) DeleteUser(ctx context.Context, actor User, id string) error {
	if id == actor.ID {
		return ErrSelf
	}
	user, err := s.store.UserByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteUser(ctx, id); err != nil {
		return err
	}
	s.logger.Info("account deleted", "by", actor.Username, "user", user.Username)
	return nil
}
