package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// device is a browser with notifications on, and its push service.
type device struct {
	key      *ecdh.PrivateKey
	auth     []byte
	endpoint string
	got      chan string
	gone     bool
}

var devices = map[string]*device{}

// pushService stands in for the HTTP client of the notifier.
type pushService struct{}

func (pushService) Do(r *http.Request) (*http.Response, error) {
	d := devices[r.URL.String()]
	code := 201
	if d == nil || d.gone {
		code = 410
	} else if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
		code = 403
	} else {
		body, _ := io.ReadAll(r.Body)
		d.got <- d.decrypt(body)
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}, nil
}

// decrypt is the browser's side of RFC 8291.
func (d *device) decrypt(b []byte) string {
	salt, n := b[:16], int(b[20])
	sender, text := b[21:21+n], b[21+n:]
	pub, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		return err.Error()
	}
	secret, _ := d.key.ECDH(pub)
	info := "WebPush: info\x00" + string(d.key.PublicKey().Bytes()) + string(sender)
	ikm, _ := hkdf.Key(sha256.New, secret, d.auth, info, 32)
	key, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, text, nil)
	if err != nil {
		return err.Error()
	}
	return string(bytes.TrimRight(bytes.TrimRight(plain, "\x00"), "\x02"))
}

func newDevice(t *testing.T) *device {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{key: key, auth: make([]byte, 16), endpoint: "https://push.example/" + rand.Text(), got: make(chan string, 10)}
	rand.Read(d.auth)
	devices[d.endpoint] = d
	return d
}

func (d *device) json() m {
	return m{"endpoint": d.endpoint, "expirationTime": nil, "keys": m{
		"p256dh": base64.RawURLEncoding.EncodeToString(d.key.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(d.auth)}}
}

// next waits for a notification: "title | body | url".
func (d *device) next(t *testing.T) string {
	t.Helper()
	select {
	case s := <-d.got:
		var n struct{ Title, Body, URL string }
		if err := json.Unmarshal([]byte(s), &n); err != nil {
			t.Fatalf("%v in %q", err, s)
		}
		return n.Title + " | " + n.Body + " | " + n.URL
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
	}
	return ""
}

func (d *device) quiet(t *testing.T) {
	t.Helper()
	select {
	case s := <-d.got:
		t.Fatalf("unexpected notification: %s", s)
	case <-time.After(150 * time.Millisecond):
	}
}

func (c *client) notifications(t *testing.T) *device {
	t.Helper()
	d := newDevice(t)
	c.call("PUT", "/api/push", d.json(), nil, 204)
	if got := d.next(t); !strings.HasPrefix(got, "Notifications are on") {
		t.Fatal(got)
	}
	return d
}

func TestUrgentNotifications(t *testing.T) { onBoth(t, alice, urgentNotifications) }

func urgentNotifications(t *testing.T, a *app) {
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	d := c.notifications(t)
	expect := func(want string) {
		t.Helper()
		if got := d.next(t); got != want {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
	}

	bot.add(m{"title": "whenever"})
	bot.add(m{"title": "in a while", "deadline": "2027-02-01"})
	// The user knows what they typed themselves.
	c.add(m{"title": "mine", "urgent": true, "list": "today"})
	d.quiet(t)

	mail := m{"title": "Renew the domain", "urgent": true, "deadline": "2026-12-30", "source": "email", "source_ref": "1"}
	x := bot.add(mail)
	expect("Renew the domain | Urgent, due tomorrow, from email | /inbox")
	bot.add(mail) // not added again, so nothing new
	bot.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"notes": "n"}, nil, 200)
	d.quiet(t)

	// Several at once are one notification.
	bot.add(m{"title": "a", "urgent": true, "list": "today"})
	bot.add(m{"title": "b", "deadline": "2026-12-29", "list": "today"})
	expect("2 tasks that cannot wait | a (urgent)\nb (due today) | /")

	y := bot.add(m{"title": "later"})
	bot.call("PATCH", fmt.Sprintf("/api/todos/%d", y.ID), m{"urgent": true}, nil, 200)
	expect("later | Urgent | /inbox")
	d.quiet(t)
}

func TestDeadlineReminders(t *testing.T) { onBoth(t, alice, deadlineReminders) }

func deadlineReminders(t *testing.T, a *app) {
	c := a.signedIn(alice)
	if err := a.store.SetTimezone(t.Context(), alice, "Asia/Tehran"); err != nil { // UTC+3:30
		t.Fatal(err)
	}
	c.add(m{"title": "today's", "list": "today", "deadline": "2026-12-30"})
	c.add(m{"title": "in the inbox", "deadline": "2026-12-30", "urgent": true})
	c.add(m{"title": "next", "deadline": "2026-12-31"})
	c.add(m{"title": "far", "deadline": "2027-01-20"})
	done := c.add(m{"title": "done", "list": "today", "deadline": "2026-12-30"})
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", done.ID), m{"done": true}, nil, 200)
	d := c.notifications(t) // at 15:30, so today's reminder is over
	remind := func(at string) {
		t.Helper()
		a.now, _ = time.Parse(time.RFC3339, at)
		a.cfg.Notify.Remind(context.Background())
	}
	remind("2026-12-29T17:00:00Z")
	remind("2026-12-30T05:20:00Z") // 8:50 there
	d.quiet(t)
	remind("2026-12-30T05:31:00Z") // 9:01
	if got, want := d.next(t), "2 due today, 1 tomorrow | in the inbox\ntoday's\nTomorrow: next | /"; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	remind("2026-12-30T05:32:00Z") // once a day
	d.quiet(t)
	remind("2026-12-31T08:00:00Z")
	if got := d.next(t); got != "next | Due today | /" {
		t.Fatal(got)
	}
	remind("2027-01-01T08:00:00Z") // nothing due
	d.quiet(t)
}

func TestReminderWaitsForThePDS(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	c.add(m{"title": "x", "deadline": "2026-12-30"})
	d := c.notifications(t)
	down := func(v bool) { a.world.Lock(); a.world.Down = v; a.world.Unlock() }
	at := func(h, min int) {
		a.now = time.Date(2026, 12, 30, h, min, 0, 0, time.UTC)
		a.cfg.Notify.Remind(t.Context())
	}
	down(true)
	at(9, 0)
	down(false)
	at(9, 1) // too soon to ask again
	d.quiet(t)
	at(9, 11)
	if got := d.next(t); got != "x | Due today | /" {
		t.Fatal(got)
	}
	a.world.Expire(true)
	a.now = a.now.Add(24 * time.Hour)
	a.cfg.Notify.Remind(t.Context())
	if got := d.next(t); !strings.HasPrefix(got, "Sign in to todoer again") {
		t.Fatal(got)
	}
}

func TestNotificationsBelongToTheBrowser(t *testing.T) {
	a := newApp(t, "*")
	c, other := a.signedIn(alice), a.signedIn(bob)
	bot := c.agent("laptop")
	d := c.notifications(t)
	urgent := func() { bot.add(m{"title": "u", "urgent": true}) }

	var out map[string]string
	c.call("GET", "/api/push", nil, &out, 200)
	if out["endpoint"] != d.endpoint || out["key"] == "" {
		t.Fatalf("%v", out)
	}
	other.call("GET", "/api/push", nil, &out, 200)
	if out["endpoint"] != "" {
		t.Fatal("shown to another account")
	}
	bot.call("GET", "/api/push", nil, nil, 403)
	bot.call("PUT", "/api/push", d.json(), nil, 403)
	bot.call("DELETE", "/api/push", nil, nil, 403)
	for _, bad := range []m{{}, {"endpoint": "http://push.example/x", "keys": d.json()["keys"]}, {"endpoint": "https://push.example/x", "keys": m{"p256dh": "x", "auth": "y"}}} {
		c.call("PUT", "/api/push", bad, nil, 400)
	}
	// Saying it again, as the page does on every visit, is not a new start.
	c.call("PUT", "/api/push", d.json(), nil, 204)
	d.quiet(t)

	// Another account signs in on the same browser: it gets its own only.
	other.call("PUT", "/api/push", d.json(), nil, 204)
	d.next(t)
	urgent()
	d.quiet(t)

	// Off, on again, and gone with the session.
	c.call("PUT", "/api/push", d.json(), nil, 204)
	d.next(t)
	c.call("DELETE", "/api/push", nil, nil, 204)
	urgent()
	d.quiet(t)
	c.call("PUT", "/api/push", d.json(), nil, 204)
	d.next(t)
	c.postForm("/auth/logout", nil)
	urgent()
	d.quiet(t)

	// A browser that took its subscription back is forgotten.
	c = a.signedIn(alice)
	e := c.notifications(t)
	e.gone = true
	urgent()
	a.settle("the subscription is dropped", func() bool {
		subs, _ := a.store.PushSubscriptions(t.Context(), alice)
		return len(subs) == 0
	})
}
