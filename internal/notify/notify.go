// Package notify sends Web Push notifications to the browsers that asked for
// them: at once when an agent finds something that cannot wait, and every
// morning for the deadlines of that day and the next.
//
// Messages are encrypted for the browser (RFC 8291), so the push services of
// Google, Apple and Mozilla that carry them cannot read them.
package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/bluesky-social/indigo/util/ssrf"

	"github.com/deep-in-apeirophobia/todoer/internal/backend"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

const (
	// morning is the hour, on the user's clock, from which they are reminded.
	morning = 9
	// gather is how long news is held back, so that an agent that adds ten
	// tasks one by one causes one notification.
	gather = 3 * time.Second
	// again is when a reminder that failed is tried once more.
	again = 10 * time.Minute

	maxLines = 5
	maxTitle = 100
)

type Notifier struct {
	store   *store.Store
	backend *backend.Backend
	url     string
	client  webpush.HTTPClient
	log     *slog.Logger
	keys    struct{ Private, Public string }

	// Gather can be shortened in tests.
	Gather time.Duration

	mu    sync.Mutex
	news  map[string][]store.Todo // DID -> not told yet
	retry map[string]time.Time    // DID -> earliest next try of a reminder
}

// New prepares the notifier. client is for tests; nil is one that refuses
// private addresses, because browsers say where to send.
func New(ctx context.Context, st *store.Store, b *backend.Backend, publicURL string, client webpush.HTTPClient, log *slog.Logger) (*Notifier, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, Transport: ssrf.PublicOnlyTransport()}
	}
	n := &Notifier{store: st, backend: b, url: publicURL, client: client, log: log, Gather: gather,
		news: map[string][]store.Todo{}, retry: map[string]time.Time{}}
	var err error
	if n.keys.Private, n.keys.Public, err = webpush.GenerateVAPIDKeys(); err != nil {
		return nil, err
	}
	fresh, _ := json.Marshal(n.keys)
	kept, err := st.Key(ctx, "push", string(fresh))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(kept), &n.keys); err != nil {
		return nil, errors.New("the stored push keys are damaged")
	}
	return n, nil
}

// Key is what a browser needs to subscribe.
func (n *Notifier) Key() string { return n.keys.Public }

// Subscribe turns notifications on for a session's browser, and shows a first
// one so that the user sees that they arrive.
func (n *Notifier) Subscribe(ctx context.Context, u store.User, session string, p store.PushSubscription) error {
	isNew, err := n.store.SavePush(ctx, session, p)
	if err != nil || !isNew {
		return err
	}
	// Somebody who turns them on in the evening has just seen the list.
	if now := n.store.Now(); u.Local(now).Hour() >= morning {
		if _, err := n.store.Reminded(ctx, u.DID, u.TodayAt(now)); err != nil {
			return err
		}
	}
	go n.sendTo(u.DID, []store.PushSubscription{p}, message{Title: "Notifications are on",
		Body: "You will hear about urgent tasks at once, and about deadlines in the morning.", URL: "/settings", Tag: "hello"})
	return nil
}

// Added tells the user about a task an agent added, if it cannot wait.
func (n *Notifier) Added(u store.User, t store.Todo) {
	if t.Done || !t.Urgent && !n.near(u, t) {
		return
	}
	n.tell(u, t)
}

// Changed does so for a task an agent has just made urgent or given a near
// deadline.
func (n *Notifier) Changed(u store.User, t store.Todo, p store.Patch) {
	if !t.Done && (p.Urgent != nil && *p.Urgent || p.Deadline != nil && n.near(u, t)) {
		n.tell(u, t)
	}
}

// near is a deadline that the next morning's reminder would be late for.
func (n *Notifier) near(u store.User, t store.Todo) bool {
	_, tomorrow := days(u, n.store.Now())
	return t.Deadline != "" && t.Deadline <= tomorrow
}

func days(u store.User, now time.Time) (today, tomorrow store.Date) {
	local := u.Local(now)
	return u.TodayAt(now), store.Date(local.AddDate(0, 0, 1).Format(time.DateOnly))
}

func (n *Notifier) tell(u store.User, t store.Todo) {
	n.mu.Lock()
	defer n.mu.Unlock()
	waiting := n.news[u.DID]
	if waiting == nil {
		time.AfterFunc(n.Gather, func() {
			n.mu.Lock()
			ts := n.news[u.DID]
			delete(n.news, u.DID)
			n.mu.Unlock()
			n.send(u.DID, n.describe(u, ts))
		})
	}
	waiting = slices.DeleteFunc(waiting, func(old store.Todo) bool { return old.ID == t.ID })
	n.news[u.DID] = append(waiting, t)
}

// message is what the service worker (web/src/sw.js) shows.
type message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	// Tag makes a message take the place of an earlier one with the same tag.
	Tag string `json:"tag"`
}

func (n *Notifier) describe(u store.User, ts []store.Todo) message {
	m := message{URL: "/inbox"}
	if !slices.ContainsFunc(ts, func(t store.Todo) bool { return t.Day == "" }) {
		m.URL = "/"
	}
	today, tomorrow := days(u, n.store.Now())
	why := func(t store.Todo) string {
		var parts []string
		if t.Urgent {
			parts = append(parts, "urgent")
		}
		switch {
		case t.Deadline == "":
		case t.Deadline < today:
			parts = append(parts, "late")
		case t.Deadline == today:
			parts = append(parts, "due today")
		case t.Deadline == tomorrow:
			parts = append(parts, "due tomorrow")
		}
		return strings.Join(parts, ", ")
	}
	if len(ts) == 1 {
		t := ts[0]
		m.Title, m.Tag = short(t.Title), fmt.Sprint("todo-", t.ID)
		m.Body = capital(why(t))
		if t.Source != "" {
			m.Body += ", from " + t.Source
		}
		return m
	}
	m.Title, m.Tag = fmt.Sprintf("%d tasks that cannot wait", len(ts)), fmt.Sprint("todo-", ts[0].ID)
	var lines []string
	for _, t := range ts {
		lines = append(lines, short(t.Title)+" ("+why(t)+")")
	}
	m.Body = join(lines)
	return m
}

// Run reminds users of deadlines, until ctx ends.
func (n *Notifier) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		n.Remind(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Remind sends the reminders that are due now.
func (n *Notifier) Remind(ctx context.Context) {
	users, err := n.store.Reminders(ctx)
	if err != nil {
		if ctx.Err() == nil {
			n.log.Error("reading whom to remind failed", "err", err)
		}
		return
	}
	for _, r := range users {
		now := n.store.Now()
		today := r.TodayAt(now)
		if r.Last >= today || r.Local(now).Hour() < morning {
			continue
		}
		n.mu.Lock()
		wait := now.Before(n.retry[r.DID])
		n.mu.Unlock()
		if wait {
			continue
		}
		m, err := n.reminder(ctx, r.User)
		if errors.Is(err, store.ErrSignInAgain) {
			// Agents cannot reach the list either, so this is worth a word.
			m, err = &message{Title: "Sign in to todoer again",
				Body: "Bluesky ended its access to your todos. Until then agents cannot reach them.", URL: "/login?error=sign_in_again", Tag: "sign-in"}, nil
		}
		if err != nil {
			n.log.Error("a reminder failed", "err", err)
			n.mu.Lock()
			n.retry[r.DID] = now.Add(again)
			n.mu.Unlock()
			continue
		}
		first, err := n.store.Reminded(ctx, r.DID, today)
		if err != nil {
			n.log.Error("recording a reminder failed", "err", err)
			continue
		}
		if first && m != nil {
			n.send(r.DID, *m)
		}
	}
}

// reminder is today's message for a user, or nil if nothing is due.
func (n *Notifier) reminder(ctx context.Context, u store.User) (*message, error) {
	todos, _, release, err := n.backend.Todos(ctx, u.DID)
	if err != nil {
		return nil, err
	}
	// Everything counts, on whatever list: a past day or the inbox is where a
	// deadline is forgotten.
	recs, err := todos.Export(ctx, u)
	release()
	if err != nil {
		return nil, err
	}
	today, tomorrow := days(u, n.store.Now())
	var now, next []string
	recs = slices.DeleteFunc(recs, func(r store.Record) bool { return r.Done || r.DeletedAt != nil })
	slices.SortStableFunc(recs, func(a, b store.Record) int { return -cmp.Compare(rank(a), rank(b)) })
	for _, r := range recs {
		switch r.Deadline {
		case today:
			now = append(now, short(r.Title))
		case tomorrow:
			next = append(next, short(r.Title))
		}
	}
	m := &message{URL: "/", Tag: "deadlines"}
	switch {
	case len(now)+len(next) == 0:
		return nil, nil
	case len(now) == 1 && len(next) == 0:
		m.Title, m.Body = now[0], "Due today"
	case len(next) == 1 && len(now) == 0:
		m.Title, m.Body = next[0], "Due tomorrow"
	case len(next) == 0:
		m.Title, m.Body = fmt.Sprintf("%d due today", len(now)), join(now)
	case len(now) == 0:
		m.Title, m.Body = fmt.Sprintf("%d due tomorrow", len(next)), join(next)
	default:
		m.Title = fmt.Sprintf("%d due today, %d tomorrow", len(now), len(next))
		for i := range next {
			next[i] = "Tomorrow: " + next[i]
		}
		m.Body = join(append(now, next...))
	}
	return m, nil
}

func rank(r store.Record) int {
	if r.Urgent {
		return 1
	}
	return 0
}

func short(s string) string {
	if r := []rune(s); len(r) > maxTitle {
		return strings.TrimSpace(string(r[:maxTitle-1])) + "…"
	}
	return s
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func join(lines []string) string {
	if more := len(lines) - maxLines; more > 0 {
		lines = append(slices.Clone(lines[:maxLines]), fmt.Sprintf("and %d more", more))
	}
	return strings.Join(lines, "\n")
}

func (n *Notifier) send(did string, m message) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subs, err := n.store.PushSubscriptions(ctx, did)
	if err != nil {
		n.log.Error("reading push subscriptions failed", "err", err)
		return
	}
	n.sendTo(did, subs, m)
}

func (n *Notifier) sendTo(did string, subs []store.PushSubscription, m message) {
	body, err := json.Marshal(m)
	if err != nil {
		return
	}
	for _, p := range subs {
		if err := n.push(p, body); err != nil {
			n.log.Error("a notification was not sent", "err", err)
		}
	}
}

func (n *Notifier) push(p store.PushSubscription, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := webpush.SendNotificationWithContext(ctx, body,
		&webpush.Subscription{Endpoint: p.Endpoint, Keys: webpush.Keys{P256dh: p.Keys.P256dh, Auth: p.Keys.Auth}},
		&webpush.Options{HTTPClient: n.client, Subscriber: n.url, VAPIDPublicKey: n.keys.Public, VAPIDPrivateKey: n.keys.Private,
			TTL: 12 * 60 * 60, Urgency: webpush.UrgencyHigh})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		// The browser took it back.
		return n.store.DropPush(ctx, p.Endpoint)
	case res.StatusCode >= 300:
		why, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("the push service answered %d: %s", res.StatusCode, why)
	}
	return nil
}
