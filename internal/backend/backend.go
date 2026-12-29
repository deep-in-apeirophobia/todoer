// Package backend finds where a user's todos are, their atproto space or this
// server's database, and moves them between the two.
package backend

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/atproto/auth/oauth"

	"github.com/deep-in-apeirophobia/todoer/internal/auth"
	"github.com/deep-in-apeirophobia/todoer/internal/space"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

type Backend struct {
	store *store.Store
	login *auth.Login
	space *space.Space
	log   *slog.Logger

	mu    sync.Mutex
	locks map[string]*sync.RWMutex
}

func New(st *store.Store, login *auth.Login, log *slog.Logger) *Backend {
	b := &Backend{store: st, login: login, log: log, locks: map[string]*sync.RWMutex{}}
	b.space = space.New(b.open, func() time.Time { return st.Now() }, log)
	return b
}

// open signs in to a user's PDS with the session kept for it.
func (b *Backend) open(ctx context.Context, did string) (space.Client, error) {
	sess, err := b.session(ctx, did)
	if errors.Is(err, store.ErrNotFound) {
		return nil, store.ErrSignInAgain
	}
	if err != nil {
		return nil, err
	}
	return b.login.Client(sess, func(ctx context.Context, sess *oauth.ClientSessionData) {
		data, err := json.Marshal(sess)
		if err == nil {
			err = b.store.RefreshOAuth(ctx, did, sess.SessionID, data)
		}
		if err != nil {
			b.log.Error("storing refreshed tokens failed; the user will have to sign in again", "err", err)
		}
	})
}

func (b *Backend) session(ctx context.Context, did string) (*oauth.ClientSessionData, error) {
	data, err := b.store.OAuth(ctx, did)
	if err != nil {
		return nil, err
	}
	sess := new(oauth.ClientSessionData)
	return sess, json.Unmarshal(data, sess)
}

func (b *Backend) lock(did string) *sync.RWMutex {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.locks[did]
	if l == nil {
		l = &sync.RWMutex{}
		b.locks[did] = l
	}
	return l
}

// Todos returns the user's todos, wherever they are. They stay there until
// release is called.
func (b *Backend) Todos(ctx context.Context, did string) (ts store.Todos, at store.Storage, release func(), err error) {
	l := b.lock(did)
	l.RLock()
	at, _, err = b.store.Storage(ctx, did)
	if err != nil {
		l.RUnlock()
		return nil, "", nil, err
	}
	if at == store.AtProto {
		return b.space, at, l.RUnlock, nil
	}
	return b.store, at, l.RUnlock, nil
}

// Connect keeps a new OAuth session for the user's space, in place of the one
// before, and makes sure the space is there.
func (b *Backend) Connect(ctx context.Context, sess *oauth.ClientSessionData) error {
	did := sess.AccountDID.String()
	old, err := b.session(ctx, did)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	data, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	if err := b.store.SaveOAuth(ctx, did, data); err != nil {
		return err
	}
	b.space.Forget(did)
	if old != nil {
		go b.login.Revoke(old)
	}
	return b.space.Prepare(ctx, did)
}

// Disconnect gives up access to the user's space.
func (b *Backend) Disconnect(ctx context.Context, did string) error {
	sess, err := b.session(ctx, did)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	b.space.Forget(did)
	if err := b.store.DeleteOAuth(ctx, did); err != nil {
		return err
	}
	go b.login.Revoke(sess)
	return nil
}

// MoveToSpace takes the user's todos from the database to their space. The
// database's copy goes only after the PDS has returned every todo as it was
// sent. Connect comes first.
func (b *Backend) MoveToSpace(ctx context.Context, u store.User) error {
	// Not to be stopped half way by a closed tab.
	ctx = context.WithoutCancel(ctx)
	l := b.lock(u.DID)
	l.Lock()
	defer l.Unlock()
	at, stale, err := b.store.Storage(ctx, u.DID)
	if err != nil || at == store.AtProto {
		return err
	}
	recs, err := b.store.Export(ctx, u)
	if err != nil {
		return err
	}
	if err := b.space.Import(ctx, u, recs, stale); err != nil {
		return err
	}
	if err := b.store.MovedToSpace(ctx, u); err != nil {
		return err
	}
	b.log.Info("moved todos to an atproto space", "todos", len(recs))
	return nil
}

// AbandonMove gives up the access Connect got for a move that failed.
func (b *Backend) AbandonMove(ctx context.Context, did string) {
	at, _, err := b.store.Storage(ctx, did)
	if err == nil && at == store.Server {
		err = b.Disconnect(ctx, did)
	}
	if err != nil {
		b.log.Error("giving up access after a failed move failed", "err", err)
	}
}

// MoveToServer takes the user's todos from their space to the database, empties
// the space and gives up access to it.
func (b *Backend) MoveToServer(ctx context.Context, u store.User) error {
	ctx = context.WithoutCancel(ctx)
	l := b.lock(u.DID)
	l.Lock()
	defer l.Unlock()
	at, _, err := b.store.Storage(ctx, u.DID)
	if err != nil || at == store.Server {
		return err
	}
	recs, err := b.space.Export(ctx, u)
	if err != nil {
		return err
	}
	if err := b.store.MoveHere(ctx, u, recs); err != nil {
		return err
	}
	b.log.Info("moved todos from an atproto space", "todos", len(recs))
	// The todos are here now. What is left in the space is marked as stale, so
	// if this fails the next move cleans it up.
	if err := b.space.Clear(ctx, u); err != nil {
		b.log.Error("emptying the space failed", "err", err)
	} else if err := b.store.SpaceIsClean(ctx, u.DID); err != nil {
		return err
	}
	return b.Disconnect(ctx, u.DID)
}
