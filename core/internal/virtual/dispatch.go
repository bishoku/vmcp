package virtual

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
)

// A dispatch can fail inside a worker. Only the request owner renders the
// failure, including a possible OAuth challenge or MCP step-up response.
type denial struct {
	status             int
	message, challenge string
	rpc                *mcp.Message
}

func rejectDispatch(status int, message string) *denial {
	return &denial{status: status, message: message}
}

func (d *denial) Error() string { return d.message }
func (d *denial) Unwrap() error { return errAuthorizationChanged }

func writeDenial(w http.ResponseWriter, err error) {
	var d *denial
	if !errors.As(err, &d) {
		http.Error(w, "authorization unavailable", 503)
		return
	}
	if d.challenge != "" {
		w.Header().Set("WWW-Authenticate", d.challenge)
	}
	if d.rpc != nil {
		writeMessage(w, d.status, d.rpc)
		return
	}
	http.Error(w, d.message, d.status)
}

func respondOwner(w http.ResponseWriter, owner Owner, d *denial) (Owner, bool) {
	if d != nil {
		writeDenial(w, d)
		return Owner{}, false
	}
	return owner, true
}

func (h *Handler) dispatchSnapshot(revision int64) (*config.Snapshot, *denial) {
	current, err := h.Snap.AuthorizedSnapshot()
	if err != nil || current == nil {
		return nil, rejectDispatch(503, "authorization configuration unavailable")
	}
	if current.Revision != revision {
		return nil, rejectDispatch(409, "configuration changed; retry")
	}
	return current, nil
}

const (
	sessionWindow = 5 * time.Second
	tokenWindow   = 50 * time.Millisecond
)

type tokenExpiryKey struct{}
type dispatchGuardKey struct{}

func invalidateDispatch(ctx context.Context) {
	if g, ok := ctx.Value(dispatchGuardKey{}).(*dispatchGuard); ok {
		g.generation.Add(1)
	}
}

// One guard per incoming request. Never share successful checks between
// requests. Serialize refreshes, allowing waiting children to cancel. Dial
// invalidation must not block on a store read or be lost when it completes.
type dispatchGuard struct {
	lock                            chan struct{}
	generation                      atomic.Uint64
	checked                         uint64
	sessionAt, credentialAt, expiry time.Time
	now                             func() time.Time
	denied                          *denial
}

func (h *Handler) dispatchContext(ctx context.Context, r *http.Request, snap *config.Snapshot, vs config.VirtualServer, owner Owner) (context.Context, *dispatchGuard) {
	expiry, _ := r.Context().Value(tokenExpiryKey{}).(time.Time)
	g := &dispatchGuard{lock: make(chan struct{}, 1), now: time.Now, expiry: expiry}
	sid := r.Header.Get("Mcp-Session-Id")
	ctx = context.WithValue(ctx, dispatchGuardKey{}, g)
	ctx = context.WithValue(ctx, authorizationGuardKey{}, func(c context.Context) error {
		select {
		case g.lock <- struct{}{}:
			defer func() { <-g.lock }()
		case <-c.Done():
			return c.Err()
		}
		for {
			if err := c.Err(); err != nil {
				return err
			}
			if g.denied != nil {
				return g.denied
			}
			gen := g.generation.Load()
			if gen != g.checked {
				g.sessionAt = time.Time{}
				g.credentialAt = time.Time{}
				g.checked = gen
			}
			d := h.checkDispatch(c, g, r, snap.Revision, vs, owner, sid)
			if err := c.Err(); err != nil {
				return err
			}
			if d != nil {
				// A denied request cannot resume dispatch. Do not repeat a failed
				// revocation lookup or denial audit for every waiting child.
				g.denied = d
				return d
			}
			// A slow credential check may have crossed the session boundary.
			if sid != "" && h.Sessions.Store != nil && g.now().Sub(g.sessionAt) >= sessionWindow {
				continue
			}
			if g.generation.Load() == gen {
				return nil
			}
		}
	})
	return ctx, g
}

func (h *Handler) checkDispatch(ctx context.Context, g *dispatchGuard, r *http.Request, revision int64, vs config.VirtualServer, owner Owner, sid string) *denial {
	current, d := h.dispatchSnapshot(revision)
	if d != nil {
		return d
	}
	validSession := func() bool {
		if sid == "" {
			return true
		}
		live := h.Sessions.Get(sid)
		return live != nil && !live.ended.Load() && live.owner == owner && live.slug == vs.Slug
	}
	if !validSession() {
		return rejectDispatch(404, "unknown session")
	}
	now := g.now()
	if sid != "" && h.Sessions.Store != nil && now.Sub(g.sessionAt) >= sessionWindow {
		live, err := h.Sessions.Resolve(ctx, sid)
		if err != nil {
			return rejectDispatch(503, "session store unavailable")
		}
		if live == nil || live.owner != owner || live.slug != vs.Slug {
			return rejectDispatch(404, "unknown session")
		}
		g.sessionAt = now
		current, d = h.dispatchSnapshot(revision)
		if d != nil {
			return d
		}
		now = g.now()
	}
	// Key expiry and assignment are local. Only JWT revocation needs a
	// database lookup. Expiry and step-up never inherit the session window.
	if owner.Mode == "oauth" && !now.Before(g.expiry) {
		return h.credentialDenial(r.WithContext(ctx), vs, current, 401, "invalid access token", "", true)
	}
	if owner.Mode != "oauth" || now.Sub(g.credentialAt) >= tokenWindow {
		verified, d := h.verifyCaller(r.WithContext(ctx), vs, current)
		if d != nil {
			return d
		}
		if verified != owner {
			return rejectDispatch(409, "authorization changed; retry")
		}
		if owner.Mode == "oauth" {
			g.credentialAt = g.now()
			if !g.credentialAt.Before(g.expiry) {
				return h.credentialDenial(r.WithContext(ctx), vs, current, 401, "invalid access token", "", true)
			}
			if _, d = h.dispatchSnapshot(revision); d != nil {
				return d
			}
			if !validSession() {
				return rejectDispatch(404, "unknown session")
			}
		}
	}
	return nil
}
