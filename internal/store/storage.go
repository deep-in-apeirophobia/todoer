package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Storage is where a user's todos are.
type Storage string

const (
	// AtProto is a space on the user's own PDS.
	AtProto Storage = "atproto"
	// Server is this database.
	Server Storage = "server"
)

// Unavailable is a failure of something outside this server, in words for the
// user.
type Unavailable string

func (e Unavailable) Error() string { return string(e) }

// ErrSignInAgain means the user's PDS no longer accepts this server's access.
var ErrSignInAgain = errors.New("Bluesky ended this app's access, so the user has to sign in again")

// Todos is a user's lists, wherever they are kept.
type Todos interface {
	// Tidy brings the lists up to date with the calendar, and colors projects.
	// It runs before anything else.
	Tidy(ctx context.Context, u User) error
	One(ctx context.Context, u User, id int64) (Todo, error)
	OnToday(ctx context.Context, u User) ([]Todo, error)
	InInbox(ctx context.Context, u User) ([]Todo, error)
	AgentGoAhead(ctx context.Context, u User) ([]Todo, error)
	Past(ctx context.Context, u User, before Date, n int, query string) ([]Day, error)
	Counts(ctx context.Context, u User) (Counts, error)
	Projects(ctx context.Context, u User) ([]Project, error)
	// Export returns everything there is, deleted todos included, oldest first.
	Export(ctx context.Context, u User) ([]Record, error)
	Add(ctx context.Context, u User, n NewTodo) (t Todo, added bool, err error)
	Update(ctx context.Context, u User, id int64, p Patch) (Todo, error)
	Delete(ctx context.Context, u User, id int64) error
	Restore(ctx context.Context, u User, id int64) (Todo, error)
	Reorder(ctx context.Context, u User, ids []int64) error
	AddSubitem(ctx context.Context, u User, todo int64, title string) (Todo, error)
	UpdateSubitem(ctx context.Context, u User, id int64, p SubPatch) (Todo, error)
	DeleteSubitem(ctx context.Context, u User, id int64) (Todo, error)
}

var _ Todos = (*Store)(nil)

// Record is a todo with the parts only the storage needs.
type Record struct {
	Todo
	Position  int64
	SourceRef string
	Color     int // of the project, see ProjectColor
	DeletedAt *time.Time
}

// User returns a user who has signed in before, or ErrNotFound.
func (s *Store) User(ctx context.Context, did string) (u User, err error) {
	err = s.db.QueryRow(ctx, `SELECT did, handle, tz FROM users WHERE did = $1`, did).Scan(&u.DID, &u.Handle, &u.TZ)
	return u, notFound(err)
}

// Storage returns where a user's todos are, and whether their space may hold
// old copies.
func (s *Store) Storage(ctx context.Context, did string) (at Storage, staleSpace bool, err error) {
	err = s.db.QueryRow(ctx, `SELECT storage, stale_space FROM users WHERE did = $1`, did).Scan(&at, &staleSpace)
	return at, staleSpace, notFound(err)
}

// SetStorage says where a user without todos will keep them.
func (s *Store) SetStorage(ctx context.Context, did string, at Storage) error {
	return affected(s.db.Exec(ctx, `UPDATE users SET storage = $2 WHERE did = $1`, did, at))
}

// SpaceIsClean records that the space no longer holds old copies.
func (s *Store) SpaceIsClean(ctx context.Context, did string) error {
	return affected(s.db.Exec(ctx, `UPDATE users SET stale_space = false WHERE did = $1`, did))
}

// Export returns everything a user has here, deleted todos included, oldest
// first.
func (s *Store) Export(ctx context.Context, u User) ([]Record, error) {
	rows, _ := s.db.Query(ctx, `SELECT `+todoColumns+`, t.position, t.source_ref, t.deleted_at, t.color FROM todos t WHERE t.did = $1 ORDER BY t.id`, u.DID)
	return pgx.AppendRows([]Record{}, rows, func(r pgx.CollectableRow) (t Record, err error) {
		err = r.Scan(&t.ID, &t.Day, &t.Title, &t.Notes, &t.Urgent, &t.Keep, &t.AgentGoAhead, &t.Done, &t.DoneAt, &t.Deadline, &t.Project,
			&t.Source, &t.SourceURL, &t.AddedBy, &t.CreatedAt, &t.Subitems, &t.Position, &t.SourceRef, &t.DeletedAt, &t.Color)
		return t, err
	})
}

// MovedToSpace deletes the todos here, once their copies are in the space.
func (s *Store) MovedToSpace(ctx context.Context, u User) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM todos WHERE did = $1`, u.DID); err != nil {
			return err
		}
		return affected(tx.Exec(ctx, `UPDATE users SET storage = 'atproto', stale_space = false WHERE did = $1`, u.DID))
	})
}

// MoveHere stores copies of what the space holds and makes this the place
// where the user's todos are, all or nothing. The todos get new IDs, in the
// same order.
func (s *Store) MoveHere(ctx context.Context, u User, recs []Record) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		for _, r := range recs {
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO todos (did, day, position, title, notes, urgent, deadline, project,
					source, source_ref, source_url, added_by, done_at, created_at, deleted_at, keep, color, agent_goahead)
				VALUES ($1, nullif($2, '')::date, $3, $4, $5, $6, nullif($7, '')::date, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
				RETURNING id`, u.DID, string(r.Day), r.Position, r.Title, r.Notes, r.Urgent, string(r.Deadline), r.Project,
				r.Source, r.SourceRef, r.SourceURL, r.AddedBy, r.DoneAt, r.CreatedAt, r.DeletedAt, r.Keep, r.Color, r.AgentGoAhead).Scan(&id); err != nil {
				return err
			}
			for i, sub := range r.Subitems {
				if _, err := tx.Exec(ctx, `INSERT INTO subitems (todo_id, position, title, done) VALUES ($1, $2, $3, $4)`,
					id, i, sub.Title, sub.Done); err != nil {
					return err
				}
			}
		}
		return affected(tx.Exec(ctx, `UPDATE users SET storage = 'server', stale_space = true WHERE did = $1`, u.DID))
	})
}

// SaveOAuth keeps a user's OAuth session, replacing the one before.
func (s *Store) SaveOAuth(ctx context.Context, did string, data []byte) error {
	_, err := s.db.Exec(ctx, `INSERT INTO oauth_sessions (did, data) VALUES ($1, $2)
		ON CONFLICT (did) DO UPDATE SET data = excluded.data`, did, data)
	return err
}

// RefreshOAuth stores the new tokens of a session, unless another session has
// replaced it.
func (s *Store) RefreshOAuth(ctx context.Context, did, sessionID string, data []byte) error {
	_, err := s.db.Exec(ctx, `UPDATE oauth_sessions SET data = $3 WHERE did = $1 AND data->>'session_id' = $2`, did, sessionID, data)
	return err
}

func (s *Store) OAuth(ctx context.Context, did string) (data []byte, err error) {
	err = s.db.QueryRow(ctx, `SELECT data FROM oauth_sessions WHERE did = $1`, did).Scan(&data)
	return data, notFound(err)
}

func (s *Store) DeleteOAuth(ctx context.Context, did string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM oauth_sessions WHERE did = $1`, did)
	return err
}

// Key returns the server's key with this name, storing the given one if there
// is none yet.
func (s *Store) Key(ctx context.Context, name, fresh string) (secret string, err error) {
	if _, err := s.db.Exec(ctx, `INSERT INTO server_keys VALUES ($1, $2) ON CONFLICT DO NOTHING`, name, fresh); err != nil {
		return "", err
	}
	err = s.db.QueryRow(ctx, `SELECT secret FROM server_keys WHERE name = $1`, name).Scan(&secret)
	return secret, err
}
