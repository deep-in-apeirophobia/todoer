package store

import (
	"context"
	"encoding/base64"
	"net/url"

	"github.com/jackc/pgx/v5"
)

// PushSubscription is what a browser hands out to be sent notifications, in
// the shape of its PushSubscription.toJSON().
type PushSubscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	ExpirationTime *float64 `json:"expirationTime"`
}

func (p PushSubscription) check() error {
	u, err := url.Parse(p.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(p.Endpoint) > 2000 {
		return Invalid("endpoint must be an https link")
	}
	key, err1 := base64.RawURLEncoding.DecodeString(p.Keys.P256dh)
	auth, err2 := base64.RawURLEncoding.DecodeString(p.Keys.Auth)
	if err1 != nil || err2 != nil || len(key) != 65 || len(auth) != 16 {
		return Invalid("keys are not those of a push subscription")
	}
	return nil
}

// SavePush sets where the notifications of a session's browser go. isNew is
// true if it had none before.
func (s *Store) SavePush(ctx context.Context, session string, p PushSubscription) (isNew bool, err error) {
	if err := p.check(); err != nil {
		return false, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The same browser after another sign-in.
		if _, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1 AND session <> $2`, p.Endpoint, hash(session)); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO push_subscriptions (session, endpoint, p256dh, auth) VALUES ($1, $2, $3, $4)
			ON CONFLICT (session) DO UPDATE SET endpoint = excluded.endpoint, p256dh = excluded.p256dh, auth = excluded.auth
			RETURNING xmax = 0`, hash(session), p.Endpoint, p.Keys.P256dh, p.Keys.Auth).Scan(&isNew)
	})
	return isNew, err
}

// PushEndpoint returns where a session's notifications go, or "".
func (s *Store) PushEndpoint(ctx context.Context, session string) (endpoint string, err error) {
	err = s.db.QueryRow(ctx, `SELECT coalesce((SELECT endpoint FROM push_subscriptions WHERE session = $1), '')`, hash(session)).Scan(&endpoint)
	return endpoint, err
}

func (s *Store) RemovePush(ctx context.Context, session string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE session = $1`, hash(session))
	return err
}

// DropPush forgets an endpoint that no longer exists.
func (s *Store) DropPush(ctx context.Context, endpoint string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
	return err
}

// PushSubscriptions returns the browsers of a user that are signed in and want
// notifications.
func (s *Store) PushSubscriptions(ctx context.Context, did string) ([]PushSubscription, error) {
	rows, _ := s.db.Query(ctx, `SELECT p.endpoint, p.p256dh, p.auth FROM push_subscriptions p JOIN sessions s ON s.hash = p.session
		WHERE s.did = $1 AND s.expires_at > $2`, did, s.Now())
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (p PushSubscription, err error) {
		err = r.Scan(&p.Endpoint, &p.Keys.P256dh, &p.Keys.Auth)
		return p, err
	})
}

// Reminder is a user who wants notifications, and the last day they were
// reminded of deadlines.
type Reminder struct {
	User
	Last Date
}

func (s *Store) Reminders(ctx context.Context) ([]Reminder, error) {
	rows, _ := s.db.Query(ctx, `SELECT did, handle, tz, coalesce(reminded_on::text, '') FROM users WHERE did IN
		(SELECT s.did FROM push_subscriptions p JOIN sessions s ON s.hash = p.session WHERE s.expires_at > $1)`, s.Now())
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (m Reminder, err error) {
		err = r.Scan(&m.DID, &m.Handle, &m.TZ, &m.Last)
		return m, err
	})
}

// Reminded records that a user is being reminded of a day's deadlines. first
// is false if that was done before, perhaps by another process.
func (s *Store) Reminded(ctx context.Context, did string, day Date) (first bool, err error) {
	tag, err := s.db.Exec(ctx, `UPDATE users SET reminded_on = $2 WHERE did = $1 AND (reminded_on IS NULL OR reminded_on < $2)`, did, day)
	return tag.RowsAffected() > 0, err
}
