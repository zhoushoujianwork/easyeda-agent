package daemon

import (
	"sort"
	"sync"
	"time"
)

// maxRejectedOrigins caps how many distinct rejected origins /health keeps, so
// a page hammering the port with random Origin values cannot grow it unbounded.
const maxRejectedOrigins = 8

// RejectedOrigin is one connector handshake origin the daemon refused
// (easyeda-agent#520): /health reports it so `easyeda health` can tell "no
// window connected" apart from "a window tried but its Origin is not allowed".
type RejectedOrigin struct {
	Origin string    `json:"origin"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

type rejectedOriginTracker struct {
	mu   sync.Mutex
	byID map[string]*RejectedOrigin
}

func newRejectedOriginTracker() *rejectedOriginTracker {
	return &rejectedOriginTracker{byID: map[string]*RejectedOrigin{}}
}

func (t *rejectedOriginTracker) record(origin string, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if r, ok := t.byID[origin]; ok {
		r.Count++
		r.LastAt = at
		return
	}
	if len(t.byID) >= maxRejectedOrigins {
		var oldest string
		for k, r := range t.byID {
			if oldest == "" || r.LastAt.Before(t.byID[oldest].LastAt) {
				oldest = k
			}
		}
		delete(t.byID, oldest)
	}
	t.byID[origin] = &RejectedOrigin{Origin: origin, Count: 1, LastAt: at}
}

// all returns the rejected origins, most recent first; nil when there are none.
func (t *rejectedOriginTracker) all() []RejectedOrigin {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.byID) == 0 {
		return nil
	}
	out := make([]RejectedOrigin, 0, len(t.byID))
	for _, r := range t.byID {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	return out
}
