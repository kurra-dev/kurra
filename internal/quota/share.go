package quota

import (
	"sync"
	"time"
)

// A shared key's pulls are shared out between the tenants drawing on it. Each
// tenant's use is counted over a trailing window (ShareWindow, 6 h) in
// shareBuckets buckets; the upstream gives no window boundary, so none is
// invented. The active tenants are those that pulled or were refused in the
// last twelfth of the window (30 min), and the requester; the share is
// s = ⌈limit ÷ active⌉, and an active tenant is owed s less its use. A tenant
// under its share may pull while anything is left. One at or over it may pull
// only while what is left, less this pull, covers what every other active
// tenant is still owed, so it takes only what nobody is owed. When less is left
// than is owed (a tenant spent earlier under a larger share), the tenants under
// their share take it first come, each up to s.
const (
	shareBuckets      = 24
	defaultWindow     = 6 * time.Hour
	activeWindowParts = 12
)

// ShareWindow is the trailing window a shared key's use is counted over: 6 h,
// as Docker Hub's anonymous limit, unless a build for testing overrides it.
var ShareWindow = sync.OnceValue(func() time.Duration {
	if w, ok := windowOverride(); ok && w >= shareBuckets*time.Millisecond {
		return w
	}
	return defaultWindow
})

// tenantUse is one tenant's use of a shared key.
type tenantUse struct {
	// counts[i] is the units counted in bucket at[i].
	counts [shareBuckets]int
	at     [shareBuckets]int64
	// active is when the tenant last pulled or was refused.
	active time.Time
}

// shareClock is a window's bucket arithmetic at one moment.
type shareClock struct {
	now    time.Time
	bucket time.Duration
	cur    int64
}

func newShareClock(now time.Time, window time.Duration) shareClock {
	if window <= 0 {
		window = ShareWindow()
	}
	b := window / shareBuckets
	return shareClock{now: now, bucket: b, cur: now.UnixNano() / int64(b)}
}

// inWindow reports whether bucket n is still in the trailing window.
func (c shareClock) inWindow(n int64) bool { return n > c.cur-shareBuckets && n <= c.cur }

// activeSince is the start of the active window.
func (c shareClock) activeSince() time.Time {
	return c.now.Add(-c.bucket * shareBuckets / activeWindowParts)
}

func (u *tenantUse) used(c shareClock) int {
	n := 0
	for i, at := range u.at {
		if c.inWindow(at) {
			n += u.counts[i]
		}
	}
	return n
}

func (u *tenantUse) add(n int64) {
	i := n % shareBuckets
	if u.at[i] != n {
		u.at[i], u.counts[i] = n, 0
	}
	u.counts[i]++
}

func (u *tenantUse) remove(n int64) {
	if i := n % shareBuckets; u.at[i] == n && u.counts[i] > 0 {
		u.counts[i]--
	}
}

// below is when enough of the tenant's oldest buckets have left the window to
// bring its use below s, at most a window away.
func (u *tenantUse) below(c shareClock, s int) time.Time {
	used := u.used(c)
	latest := c.now.Add(c.bucket * shareBuckets)
	for n := c.cur - shareBuckets + 1; n <= c.cur && used >= s; n++ {
		if i := n % shareBuckets; u.at[i] == n {
			used -= u.counts[i]
		}
		if used < s {
			return time.Unix(0, (n+shareBuckets)*int64(c.bucket)).UTC()
		}
	}
	return latest
}

// share is the fair share of a key with limit units at c, and what the
// tenants other than tenant are owed. tenant is counted active.
func share(tenants map[string]*tenantUse, tenant string, limit int, c shareClock) (s, owedOthers int) {
	since := c.activeSince()
	active := 1
	for name, u := range tenants {
		if name != tenant && u.active.After(since) {
			active++
		}
	}
	s = (limit + active - 1) / active
	for name, u := range tenants {
		if name != tenant && u.active.After(since) {
			owedOthers += max(0, s-u.used(c))
		}
	}
	return s, owedOthers
}

// prune drops the tenants idle for a whole window, whose use has all expired.
func prune(tenants map[string]*tenantUse, c shareClock) {
	oldest := c.now.Add(-c.bucket * shareBuckets)
	for name, u := range tenants {
		if u.active.Before(oldest) {
			delete(tenants, name)
		}
	}
}
