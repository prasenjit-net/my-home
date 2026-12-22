package backup

import (
	"errors"
	"os"
)

// ErrLocked means another my-home process, a server or a command-line
// restore, holds the database.
var ErrLocked = errors.New("another my-home process is using this database")

// Lock is held on a database by the server while it runs and by a
// command-line restore, so a restore never runs under a server.
type Lock struct{ file *os.File }

// LockDatabase takes the lock on the database at path, or returns ErrLocked
// at once if another process holds it. The lock lives in a file next to the
// database, and the operating system releases it if the process dies.
func LockDatabase(path string) (*Lock, error) {
	file, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		file.Close()
		if errors.Is(err, errLockHeld) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return &Lock{file: file}, nil
}

// Release gives the lock up. It is safe to call on a nil lock.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	if closeErr := l.file.Close(); err == nil {
		err = closeErr
	}
	l.file = nil
	return err
}
