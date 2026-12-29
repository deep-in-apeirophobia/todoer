// Package store keeps users, their todos and their credentials in Postgres.
// Every call takes the account's DID and can reach only that account's rows.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound covers rows that do not exist and rows of another account alike.
var ErrNotFound = errors.New("not found")

// SessionTTL is how long a browser stays signed in after its last visit.
const SessionTTL = 30 * 24 * time.Hour

type Store struct {
	db  *pgxpool.Pool
	Now func() time.Time
}

// Open connects, waiting up to a minute for the database, and migrates it.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The error can quote the URL, and the URL holds a password.
		return nil, errors.New("DATABASE_URL is not a valid Postgres URL")
	}
	cfg.MaxConns = 4
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, Now: time.Now}
	for deadline := time.Now().Add(time.Minute); ; {
		if err = db.Ping(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			db.Close()
			return nil, err
		}
		time.Sleep(time.Second)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() { s.db.Close() }

type User struct {
	DID    string `json:"did"`
	Handle string `json:"handle"`
	TZ     string `json:"tz"`
}

// Local is a moment on the user's clock.
func (u User) Local(now time.Time) time.Time {
	loc, err := time.LoadLocation(u.TZ)
	if err != nil {
		loc = time.UTC
	}
	return now.In(loc)
}

// TodayAt is the date where the user is at a moment.
func (u User) TodayAt(now time.Time) Date { return Date(u.Local(now).Format(time.DateOnly)) }

// Today is the current date where the user is.
func (s *Store) Today(u User) Date { return u.TodayAt(s.Now()) }

// SignIn records the user and opens a session. storage is where the todos of a
// user who is new will be. It returns the session's secret, which is not
// stored.
func (s *Store) SignIn(ctx context.Context, did, handle string, storage Storage) (string, error) {
	secret := rand.Text()
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users (did, handle, storage) VALUES ($1, $2, $3)
			ON CONFLICT (did) DO UPDATE SET handle = excluded.handle`, did, handle, storage); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at < $1`, s.Now()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sessions (hash, did, expires_at) VALUES ($1, $2, $3)`,
			hash(secret), did, s.Now().Add(SessionTTL))
		return err
	})
	return secret, err
}

// Session returns the session's user. renewed is true, at most once a day,
// when the expiry moved and the cookie should be sent again.
func (s *Store) Session(ctx context.Context, secret string) (u User, renewed bool, err error) {
	var expires time.Time
	err = s.db.QueryRow(ctx, `SELECT u.did, u.handle, u.tz, s.expires_at FROM sessions s JOIN users u USING (did)
		WHERE s.hash = $1 AND s.expires_at > $2`, hash(secret), s.Now()).Scan(&u.DID, &u.Handle, &u.TZ, &expires)
	if err != nil {
		return User{}, false, notFound(err)
	}
	if next := s.Now().Add(SessionTTL); next.Sub(expires) > 24*time.Hour {
		if _, err := s.db.Exec(ctx, `UPDATE sessions SET expires_at = $2 WHERE hash = $1`, hash(secret), next); err != nil {
			return User{}, false, err
		}
		renewed = true
	}
	return u, renewed, nil
}

func (s *Store) SignOut(ctx context.Context, secret string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE hash = $1`, hash(secret))
	return err
}

func (s *Store) SetTimezone(ctx context.Context, did, tz string) error {
	_, err := s.db.Exec(ctx, `UPDATE users SET tz = $2 WHERE did = $1`, did, tz)
	return err
}

// Token is an agent's credential. The secret is shown once, on creation.
type Token struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Secret     string     `json:"secret,omitempty"`
}

const tokenPrefix = "todoer_"

func (s *Store) CreateToken(ctx context.Context, did, name string) (Token, error) {
	b := make([]byte, 32)
	rand.Read(b)
	t := Token{Name: name, Secret: tokenPrefix + base64.RawURLEncoding.EncodeToString(b)}
	err := s.db.QueryRow(ctx, `INSERT INTO tokens (did, name, hash) VALUES ($1, $2, $3) RETURNING id, created_at`,
		did, name, hash(t.Secret)).Scan(&t.ID, &t.CreatedAt)
	return t, err
}

func (s *Store) Tokens(ctx context.Context, did string) ([]Token, error) {
	rows, _ := s.db.Query(ctx, `SELECT id, name, created_at, last_used_at FROM tokens WHERE did = $1 ORDER BY id`, did)
	return pgx.AppendRows([]Token{}, rows, func(r pgx.CollectableRow) (t Token, err error) {
		err = r.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.LastUsedAt)
		return t, err
	})
}

func (s *Store) DeleteToken(ctx context.Context, did string, id int64) error {
	return affected(s.db.Exec(ctx, `DELETE FROM tokens WHERE did = $1 AND id = $2`, did, id))
}

// Token returns the user and the name of the token with this secret.
func (s *Store) Token(ctx context.Context, secret string) (u User, name string, err error) {
	err = s.db.QueryRow(ctx, `WITH t AS (UPDATE tokens SET last_used_at = $2 WHERE hash = $1 RETURNING did, name)
		SELECT u.did, u.handle, u.tz, t.name FROM t JOIN users u USING (did)`, hash(secret), s.Now()).
		Scan(&u.DID, &u.Handle, &u.TZ, &name)
	return u, name, notFound(err)
}

// The secrets are random and long, so a plain hash is enough.
func hash(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
