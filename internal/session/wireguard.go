package session

import (
	"sync"
	"time"
)

// WireGuard has no connection state of its own: a "session" is derived from
// the peer's latest handshake, which WireGuard refreshes every ~2 minutes.
// Using that handshake timestamp as Since made the panel's online time reset
// on every rekey, with no connect/disconnect event ever emitted. Track the
// first time each peer was seen instead and drop the entry once the peer's
// handshake goes stale (it then disappears from the active list).
var wireGuardSinceTracker = struct {
	mu    sync.Mutex
	since map[string]time.Time
}{since: map[string]time.Time{}}

// WireGuardSessionSince returns the first-seen time for a peer public key.
func WireGuardSessionSince(pubkey string, now time.Time) time.Time {
	wireGuardSinceTracker.mu.Lock()
	defer wireGuardSinceTracker.mu.Unlock()
	if t, ok := wireGuardSinceTracker.since[pubkey]; ok {
		return t
	}
	wireGuardSinceTracker.since[pubkey] = now
	return now
}

// WireGuardSessionsPrune forgets peers that are no longer present.
func WireGuardSessionsPrune(seen map[string]bool) {
	wireGuardSinceTracker.mu.Lock()
	defer wireGuardSinceTracker.mu.Unlock()
	for k := range wireGuardSinceTracker.since {
		if !seen[k] {
			delete(wireGuardSinceTracker.since, k)
		}
	}
}
