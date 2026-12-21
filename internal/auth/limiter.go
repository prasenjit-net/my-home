package auth

import (
	"sync"
	"time"
)

// limiter slows down guessing. After a few failed sign-ins for one key, such
// as a username or a client address, each further attempt waits twice as
// long as the last, up to maxLockout. A key forgets its failures after
// failureMemory without one.
type limiter struct {
	mu      sync.Mutex
	free    int
	entries map[string]*failures
}

type failures struct {
	count int
	last  time.Time
	until time.Time
}

const (
	maxLockout    = 15 * time.Minute
	failureMemory = time.Hour
)

func newLimiter(free int) *limiter {
	return &limiter{free: free, entries: map[string]*failures{}}
}

// wait returns how long key must wait before its next attempt.
func (l *limiter) wait(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.entries[key]
	if entry == nil || now.After(entry.until) {
		return 0
	}
	return entry.until.Sub(now)
}

func (l *limiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) > 10000 {
		for k, e := range l.entries {
			if now.Sub(e.last) > failureMemory {
				delete(l.entries, k)
			}
		}
	}
	entry := l.entries[key]
	if entry == nil || now.Sub(entry.last) > failureMemory {
		entry = &failures{}
		l.entries[key] = entry
	}
	entry.count++
	entry.last = now
	if over := entry.count - l.free; over > 0 {
		lockout := maxLockout
		if over <= 10 {
			lockout = min(time.Second<<(over-1), maxLockout)
		}
		entry.until = now.Add(lockout)
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
