package store

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// AccessTTL is how long an app can work before it has to refresh.
	AccessTTL = time.Hour
	// RefreshTTL is how long an app stays connected without being used.
	RefreshTTL = 90 * 24 * time.Hour
	// refreshGrace is how long a refresh token can be used again, for an app
	// that did not get the answer the first time.
	refreshGrace = time.Minute
)

// App is an app the user connected. ClientID is the address of the document
// that describes it, so its host says whose app it is.
type App struct {
	ID         int64      `json:"id"`
	ClientID   string     `json:"client_id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// AppTokens are the secrets an app gets. They are not stored.
type AppTokens struct{ Access, Refresh string }

// ConnectApp gives an app access to a user's todos.
func (s *Store) ConnectApp(ctx context.Context, did, clientID, name string) (id int64, t AppTokens, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Apps whose last token has run out are no longer connected.
		if _, err := tx.Exec(ctx, `DELETE FROM app_tokens WHERE expires_at < $1`, s.Now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM apps a WHERE NOT EXISTS (SELECT 1 FROM app_tokens t WHERE t.app = a.id)`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO apps (did, client_id, name, created_at) VALUES ($1, $2, $3, $4) RETURNING id`,
			did, clientID, name, s.Now()).Scan(&id); err != nil {
			return err
		}
		t, err = s.issue(ctx, tx, id)
		return err
	})
	return id, t, err
}

func (s *Store) issue(ctx context.Context, tx pgx.Tx, app int64) (AppTokens, error) {
	t := AppTokens{Access: "todoer_at_" + rand.Text(), Refresh: "todoer_rt_" + rand.Text()}
	_, err := tx.Exec(ctx, `INSERT INTO app_tokens (hash, app, refresh, expires_at) VALUES ($1, $3, false, $4), ($2, $3, true, $5)`,
		hash(t.Access), hash(t.Refresh), app, s.Now().Add(AccessTTL), s.Now().Add(RefreshTTL))
	return t, err
}

// RefreshApp exchanges a refresh token for new tokens. The old one is then
// spent: if it turns up again later, somebody has a copy, and the app is
// disconnected.
func (s *Store) RefreshApp(ctx context.Context, clientID, refresh string) (t AppTokens, did string, err error) {
	stolen := false
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var app int64
		var used *time.Time
		if err := tx.QueryRow(ctx, `SELECT a.id, a.did, t.used_at FROM app_tokens t JOIN apps a ON a.id = t.app
			WHERE t.hash = $1 AND t.refresh AND t.expires_at > $2 AND a.client_id = $3 FOR UPDATE`,
			hash(refresh), s.Now(), clientID).Scan(&app, &did, &used); err != nil {
			return notFound(err)
		}
		if used != nil && s.Now().Sub(*used) > refreshGrace {
			stolen = true
			_, err := tx.Exec(ctx, `DELETE FROM apps WHERE id = $1`, app)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE app_tokens SET used_at = coalesce(used_at, $2) WHERE hash = $1`, hash(refresh), s.Now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM app_tokens WHERE app = $1 AND expires_at < $2`, app, s.Now()); err != nil {
			return err
		}
		t, err = s.issue(ctx, tx, app)
		return err
	})
	if err == nil && stolen {
		err = ErrNotFound
	}
	return t, did, err
}

// AppUser returns the user an access token is for, and the app's name.
func (s *Store) AppUser(ctx context.Context, access string) (u User, app string, err error) {
	err = s.db.QueryRow(ctx, `WITH a AS (UPDATE apps SET last_used_at = $2
			WHERE id = (SELECT app FROM app_tokens WHERE hash = $1 AND NOT refresh AND expires_at > $2) RETURNING did, name)
		SELECT u.did, u.handle, u.tz, a.name FROM a JOIN users u USING (did)`, hash(access), s.Now()).
		Scan(&u.DID, &u.Handle, &u.TZ, &app)
	return u, app, notFound(err)
}

// Apps lists the connected apps.
func (s *Store) Apps(ctx context.Context, did string) ([]App, error) {
	rows, _ := s.db.Query(ctx, `SELECT id, client_id, name, created_at, last_used_at FROM apps a WHERE did = $1
		AND EXISTS (SELECT 1 FROM app_tokens t WHERE t.app = a.id AND t.expires_at > $2) ORDER BY id`, did, s.Now())
	return pgx.AppendRows([]App{}, rows, func(r pgx.CollectableRow) (a App, err error) {
		err = r.Scan(&a.ID, &a.ClientID, &a.Name, &a.CreatedAt, &a.LastUsedAt)
		return a, err
	})
}

func (s *Store) DisconnectApp(ctx context.Context, did string, id int64) error {
	return affected(s.db.Exec(ctx, `DELETE FROM apps WHERE did = $1 AND id = $2`, did, id))
}

// RevokeAppToken disconnects the app a token belongs to. An unknown token is
// no error: it is as good as revoked.
func (s *Store) RevokeAppToken(ctx context.Context, clientID, token string) error {
	err := affected(s.db.Exec(ctx, `DELETE FROM apps WHERE client_id = $1 AND id = (SELECT app FROM app_tokens WHERE hash = $2)`, clientID, hash(token)))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
