// Package space keeps todos in an atproto space: permissioned records on the
// user's own PDS, which only the user and apps they allow can read. It is
// access control, not encryption: the PDS and this server see the text.
//
// A space can list records but not search them, so this package holds each
// active user's todos in memory and answers from there. The PDS stays the
// truth: every change is written there before it counts, and the copy is
// checked against the space's revision when it has not been for a while.
package space

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/syntax"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

// Client makes requests to a user's PDS, signed in as them.
type Client interface {
	Get(ctx context.Context, endpoint syntax.NSID, params map[string]any, out any) error
	Post(ctx context.Context, endpoint syntax.NSID, body, out any) error
}

const (
	// fresh is how long the copy is used without asking the PDS. Changes made
	// through this server are in it at once; this is for other apps.
	fresh = 30 * time.Second
	// idle is when a copy nobody uses is dropped from memory.
	idle = 15 * time.Minute
	// patience bounds one operation, which may take several requests.
	patience = 60 * time.Second

	// Limits of the PDS on one applyWrites.
	maxWrites = 200
	maxBytes  = 900_000

	pageSize = 500
)

type Space struct {
	// open returns a client for a user. It is called again after Forget.
	open func(ctx context.Context, did string) (Client, error)
	now  func() time.Time
	log  *slog.Logger

	mu    sync.Mutex
	books map[string]*book
}

var _ store.Todos = (*Space)(nil)

func New(open func(ctx context.Context, did string) (Client, error), now func() time.Time, log *slog.Logger) *Space {
	return &Space{open: open, now: now, log: log, books: map[string]*book{}}
}

// book is one user's todos.
type book struct {
	mu      sync.Mutex // held for a whole operation, requests included
	client  Client
	loaded  bool
	todos   map[int64]store.Record
	foreign map[string]bool // keys of records that are not todos
	rev     string
	checked time.Time

	used time.Time // guarded by Space.mu
}

func ref(did string) string { return "at:space/" + did + "/" + Type + "/" + key }

// Forget drops what is held for a user, such as after a new sign-in.
func (s *Space) Forget(did string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.books, did)
}

// use runs fn with the user's book, up to date with the PDS.
func (s *Space) use(ctx context.Context, did string, fn func(context.Context, *book) error) error {
	// A request that is cut off half way can lose the new tokens of a
	// refreshed session, so the caller going away does not stop it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
	defer cancel()

	s.mu.Lock()
	now := time.Now()
	for d, b := range s.books {
		if now.Sub(b.used) > idle {
			delete(s.books, d)
		}
	}
	b := s.books[did]
	if b == nil {
		b = &book{}
		s.books[did] = b
	}
	b.used = now
	s.mu.Unlock()

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.client == nil {
		c, err := s.open(ctx, did)
		if err != nil {
			return err
		}
		b.client = c
	}
	if err := s.refresh(ctx, b, did); err != nil {
		return s.explain(err)
	}
	return fn(ctx, b)
}

// refresh makes the copy match the PDS.
func (s *Space) refresh(ctx context.Context, b *book, did string) error {
	if b.loaded && time.Since(b.checked) < fresh {
		return nil
	}
	params := map[string]any{"space": ref(did), "repo": did}
	var latest struct {
		Commit struct {
			Rev string `json:"rev"`
		} `json:"commit"`
	}
	start := time.Now()
	err := b.client.Get(ctx, "com.atproto.space.getLatestCommit", params, &latest)
	if isAPIError(err, "RepoNotFound", "SpaceNotFound") {
		// Nothing has been written yet.
		err = nil
	}
	if err != nil {
		return err
	}
	if b.loaded && latest.Commit.Rev == b.rev {
		b.checked = start
		return nil
	}
	b.loaded = false
	todos, foreign := map[int64]store.Record{}, map[string]bool{}
	if latest.Commit.Rev != "" {
		params["collection"], params["limit"] = Collection, pageSize
		for {
			var page struct {
				Cursor  string `json:"cursor"`
				Records []struct {
					RKey  string          `json:"rkey"`
					Value json.RawMessage `json:"value"`
				} `json:"records"`
			}
			if err := b.client.Get(ctx, "com.atproto.space.listRecords", params, &page); err != nil {
				return err
			}
			for _, r := range page.Records {
				if t, ok := decode(r.RKey, r.Value); ok {
					todos[t.ID] = t
				} else {
					foreign[r.RKey] = true
				}
			}
			if page.Cursor == "" || page.Cursor == params["cursor"] {
				break
			}
			params["cursor"] = page.Cursor
		}
	}
	// The revision was read first: a change in between shows up as a newer one
	// next time.
	b.todos, b.foreign, b.rev, b.checked, b.loaded = todos, foreign, latest.Commit.Rev, start, true
	return nil
}

type write struct {
	Type       string  `json:"$type"`
	Collection string  `json:"collection"`
	RKey       string  `json:"rkey"`
	Value      *record `json:"value,omitempty"`
}

// save writes changed todos and deletes others, in as few commits as the PDS
// allows, and then changes the copy. One user action is always one commit.
func (s *Space) save(ctx context.Context, b *book, did string, put []store.Record, del []int64) error {
	const op = "com.atproto.space.applyWrites#"
	var batch []write
	size := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := b.client.Post(ctx, "com.atproto.space.applyWrites", map[string]any{"space": ref(did), "repo": did, "writes": batch}, nil)
		if err != nil {
			// It may have been applied all the same: read again next time.
			b.loaded = false
			return s.explain(err)
		}
		batch, size = nil, 0
		return nil
	}
	add := func(w write) error {
		j, err := json.Marshal(w)
		if err != nil {
			return err
		}
		if len(batch) == maxWrites || size+len(j) > maxBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		batch, size = append(batch, w), size+len(j)
		return nil
	}
	for _, t := range put {
		w := write{Type: op + "create", Collection: Collection, RKey: rkey(t.ID)}
		if _, exists := b.todos[t.ID]; exists {
			w.Type = op + "update"
		}
		r := encode(t)
		w.Value = &r
		if err := add(w); err != nil {
			return err
		}
	}
	for _, id := range del {
		if err := add(write{Type: op + "delete", Collection: Collection, RKey: rkey(id)}); err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	for _, t := range put {
		b.todos[t.ID] = t
	}
	for _, id := range del {
		delete(b.todos, id)
	}
	return nil
}

func isAPIError(err error, names ...string) bool {
	var e *atclient.APIError
	return errors.As(err, &e) && slices.Contains(names, e.Name)
}

// explain turns a failed request into something to tell the user, and logs
// what happened.
func (s *Space) explain(err error) error {
	var e *atclient.APIError
	switch {
	case errors.Is(err, store.ErrSignInAgain):
		return err
	case strings.Contains(err.Error(), "invalid_grant"),
		errors.As(err, &e) && (e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden):
		s.log.Warn("a PDS refused this server's access", "err", err)
		return store.ErrSignInAgain
	case errors.As(err, &e) && e.StatusCode == http.StatusTooManyRequests:
		return store.Unavailable("Your Bluesky server says there were too many changes for now. Try again in an hour")
	}
	s.log.Error("a request to a PDS failed", "err", err)
	return store.Unavailable("Your Bluesky server did not answer as expected. Try again in a moment")
}

// Prepare makes sure the user's space exists. It fails if their PDS does not
// support spaces.
func (s *Space) Prepare(ctx context.Context, did string) error {
	c, err := s.open(ctx, did)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
	defer cancel()
	err = c.Post(ctx, "com.atproto.space.createSpace", map[string]any{"spaceType": Type, "skey": key,
		"policy": map[string]string{"$type": "com.atproto.personalspace.policy"}}, nil)
	if err != nil && !isAPIError(err, "SpaceAlreadyExists") {
		return s.explain(err)
	}
	return nil
}

// Export returns everything in the space, read again from the PDS, oldest
// first.
func (s *Space) Export(ctx context.Context, u store.User) (recs []store.Record, err error) {
	s.Forget(u.DID)
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		recs = slices.SortedFunc(maps.Values(b.todos), func(x, y store.Record) int { return cmpID(x, y) })
		return nil
	})
	return recs, err
}

// Import copies todos into the space, reads them back from the PDS and fails
// if one is not there as it was sent. With stale, todos the space holds that
// are not in recs are old copies, and go. Otherwise they stay: the space may
// be in use through another server.
func (s *Space) Import(ctx context.Context, u store.User, recs []store.Record, stale bool) error {
	s.Forget(u.DID)
	want := make([]store.Record, len(recs))
	err := s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		var put []store.Record
		var del []int64
		next := b.nextID(s.now())
		sent := map[int64]bool{}
		for i, r := range recs {
			// The same number on another todo.
			if old, taken := b.todos[r.ID]; taken && !stale && !old.CreatedAt.Equal(*utc(&r.CreatedAt)) || b.foreign[rkey(r.ID)] {
				r.ID = next
				next++
			}
			want[i], sent[r.ID] = r, true
			if old, ok := b.todos[r.ID]; !ok || !same(old, r) {
				put = append(put, r)
			}
		}
		if stale {
			for id := range b.todos {
				if !sent[id] {
					del = append(del, id)
				}
			}
		}
		return s.save(ctx, b, u.DID, put, del)
	})
	if err != nil {
		return err
	}
	s.Forget(u.DID)
	return s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		for _, r := range want {
			if got, ok := b.todos[r.ID]; !ok || !same(got, r) {
				s.log.Error("a todo is not in the space as it was sent", "id", r.ID, "missing", !ok)
				return store.Unavailable("Your Bluesky server did not store every todo, so nothing was moved")
			}
		}
		return nil
	})
}

// Clear deletes the todos from the space. The empty space stays.
func (s *Space) Clear(ctx context.Context, u store.User) error {
	s.Forget(u.DID)
	return s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		return s.save(ctx, b, u.DID, nil, slices.Collect(maps.Keys(b.todos)))
	})
}
