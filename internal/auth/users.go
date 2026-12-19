package auth

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/store"
)

const minPasswordLength = 8

func argumentError(msg, param string) error {
	return dotnet.NewException("ArgumentException", msg+" (Parameter '"+param+"')")
}

// Users is UserService.
type Users struct{ st *store.Store }

func NewUsers(st *store.Store) *Users { return &Users{st: st} }

func (u *Users) AnyUsersExist(ctx context.Context) (bool, error) { return u.st.AnyUser(ctx) }

// CreateUser throws ArgumentException when the username is empty or taken, or the password is
// shorter than 8 UTF-16 code units.
func (u *Users) CreateUser(ctx context.Context, username, password string) (*domain.User, error) {
	username = domain.Trim(username)
	if username == "" {
		return nil, argumentError("Username is required.", "username")
	}
	if dotnet.Len16(password) < minPasswordLength {
		return nil, argumentError("Password must be at least "+strconv.Itoa(minPasswordLength)+" characters.", "password")
	}
	taken, err := u.st.UserExists(ctx, username)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, argumentError("That username is already taken.", "username")
	}
	user := &domain.User{Username: username, CreatedAt: dotnet.UtcNow()}
	user.PasswordHash = HashPassword(password)
	w := u.st.Begin()
	w.InsertUser(user)
	if err := w.Save(ctx); err != nil {
		return nil, err
	}
	return user, nil
}

// ValidateCredentials returns nil for an unknown user or a wrong password.
func (u *Users) ValidateCredentials(ctx context.Context, username, password string) (*domain.User, error) {
	username = domain.Trim(username)
	user, err := u.st.UserByName(ctx, username)
	if err != nil || user == nil {
		return nil, err
	}
	res, err := VerifyHashedPassword(user.PasswordHash, password)
	if err != nil {
		return nil, err
	}
	if res == Failed {
		return nil, nil
	}
	orig := *user
	if res == SuccessRehashNeeded {
		user.PasswordHash = HashPassword(password)
	}
	now := dotnet.UtcNow()
	user.LastLoginAt = &now
	w := u.st.Begin()
	w.UpdateUser(&orig, user)
	if err := w.Save(ctx); err != nil {
		return nil, err
	}
	return user, nil
}

// ChangePassword throws ArgumentException for a short new password and
// InvalidOperationException for a wrong current one.
func (u *Users) ChangePassword(ctx context.Context, userID int, current, newPassword string) error {
	if dotnet.Len16(newPassword) < minPasswordLength {
		return argumentError("Password must be at least "+strconv.Itoa(minPasswordLength)+" characters.", "newPassword")
	}
	user, err := u.st.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	res, err := VerifyHashedPassword(user.PasswordHash, current)
	if err != nil {
		return err
	}
	if res == Failed {
		return dotnet.InvalidOperation("Current password is incorrect.")
	}
	orig := *user
	user.PasswordHash = HashPassword(newPassword)
	w := u.st.Begin()
	w.UpdateUser(&orig, user)
	return w.Save(ctx)
}

// SetupState is SetupStateAccessor (a process-wide latch once setup is seen complete).
type SetupState struct{ complete atomic.Bool }

func (s *SetupState) IsSetupComplete(ctx context.Context, st *store.Store) (bool, error) {
	if s.complete.Load() {
		return true, nil
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return false, err
	}
	if settings.SetupCompleted {
		s.complete.Store(true)
	}
	return settings.SetupCompleted, nil
}

func (s *SetupState) MarkComplete() { s.complete.Store(true) }

// ParallelismLevel is ParallelismSettingsProvider.GetLevelAsync.
func ParallelismLevel(ctx context.Context, st *store.Store) (domain.ParallelismLevel, error) {
	settings, err := st.Settings(ctx)
	if err != nil {
		return 0, err
	}
	return settings.ParallelismLevel, nil
}
