package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/deep-in-apeirophobia/todoer/internal/auth"
	"github.com/deep-in-apeirophobia/todoer/internal/backend"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

// moveTo uses the settings form, through the authorization server if it leads
// there, and returns where the browser ends up.
func (c *client) moveTo(at store.Storage) string {
	c.t.Helper()
	to := c.postForm("/auth/storage", url.Values{"to": {string(at)}})
	if !strings.HasPrefix(to, "https://auth.test/") {
		return to
	}
	q, err := c.world.Approve(to)
	if err != nil {
		c.t.Fatal(err)
	}
	return c.callback(q)
}

func (c *client) callback(q url.Values) string {
	c.t.Helper()
	res, err := c.http.Get(c.srv.URL + auth.CallbackPath + "?" + q.Encode())
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// onServer makes an account from before there were spaces.
func (a *app) onServer(did string) *client {
	a.t.Helper()
	if _, err := a.store.SignIn(a.t.Context(), did, "", store.Server); err != nil {
		a.t.Fatal(err)
	}
	return a.signedIn(did)
}

// all is everything the account has, as far as the API shows it, without the
// numbers, which change in a move.
func (c *client) all() string {
	c.t.Helper()
	var in struct{ Todos []store.Todo }
	c.call("GET", "/api/inbox", nil, &in, 200)
	var past struct{ Days []store.Day }
	c.call("GET", "/api/past?days=60", nil, &past, 200)
	st := c.state()
	lists := [][]store.Todo{st.Todos, in.Todos}
	for _, d := range past.Days {
		lists = append(lists, d.Todos)
	}
	for _, l := range lists {
		for i := range l {
			l[i].ID = 0
			l[i].CreatedAt = l[i].CreatedAt.UTC()
			for j := range l[i].Subitems {
				l[i].Subitems[j].ID = 0
			}
			if l[i].DoneAt != nil {
				d := l[i].DoneAt.UTC()
				l[i].DoneAt = &d
			}
		}
	}
	j, _ := json.Marshal([]any{lists, st.Counts, st.Projects})
	return string(j)
}

func (a *app) settle(what string, ok func() bool) {
	a.t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.t.Errorf("not so in time: %s", what)
}

func TestNewAccountsUseASpace(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	if st := c.state(); st.Storage != store.AtProto {
		t.Fatalf("storage is %s", st.Storage)
	}
	x := c.add(m{"title": "one", "list": "today", "subitems": []string{"s"}})
	var rec map[string]any
	json.Unmarshal(a.world.Spaces[alice][fmt.Sprint(x.ID)], &rec)
	if rec["$type"] != "dev.atrin.todoer.todo" || rec["title"] != "one" || rec["day"] != "2026-12-29" {
		t.Fatalf("%v", rec)
	}
	if x.ID >= 1<<53 {
		t.Error("JavaScript cannot represent the ID")
	}
}

func TestOldAccountsStayUntilTheyMove(t *testing.T) {
	a := newApp(t, alice)
	c := a.onServer(alice)
	if st := c.state(); st.Storage != store.Server {
		t.Fatalf("storage is %s", st.Storage)
	}
	a.settle("identity-only tokens are revoked", func() bool { return a.world.LiveTokens() == 0 })
}

func TestMove(t *testing.T) {
	a := newApp(t, alice)
	c := a.onServer(alice)
	bot := c.agent("laptop")
	c.add(m{"title": "yesterday", "list": "today", "project": "p1"})
	a.now = a.now.Add(24*time.Hour + 123456789*time.Nanosecond)
	for i := range 5 {
		c.add(m{"title": fmt.Sprint("today ", i), "list": "today", "urgent": i == 1, "keep": i == 2, "deadline": "2026-12-31", "notes": "n\nکار", "subitems": []string{"a", "b"}})
	}
	st := c.state()
	c.call("PUT", "/api/today/order", m{"ids": []int64{st.Todos[4].ID, st.Todos[0].ID}}, nil, 204)
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", st.Todos[0].ID), m{"agent_goahead": true}, nil, 200)
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", st.Todos[2].ID), m{"done": true}, nil, 200)
	c.call("PATCH", fmt.Sprintf("/api/subitems/%d", st.Todos[2].Subitems[1].ID), m{"done": true}, nil, 200)
	mail := m{"title": "mail", "source": "email", "source_ref": "1", "source_url": "https://mail.example/1"}
	gone := bot.add(mail)
	bot.add(m{"title": "chat", "source": "slack", "source_ref": "2"})
	bot.add(m{"title": "later"})
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", gone.ID), nil, nil, 204)
	before := c.all()

	check := func(at store.Storage) {
		t.Helper()
		if st := c.state(); st.Storage != at {
			t.Fatalf("storage is %s", st.Storage)
		}
		if got := c.all(); got != before {
			t.Fatalf("after moving to %s:\n%s\nbefore:\n%s", at, got, before)
		}
		// Dismissed mail stays dismissed, and agents keep working.
		var again struct{ Added bool }
		bot.call("POST", "/api/todos", mail, &again, 200)
		if again.Added {
			t.Fatal("a deleted task came back")
		}
	}
	for range 2 {
		if to := c.moveTo(store.AtProto); to != "/settings?moved=atproto" {
			t.Fatalf("ended at %s", to)
		}
		check(store.AtProto)
		if recs, _ := a.store.Export(t.Context(), store.User{DID: alice}); len(recs) != 0 || len(a.world.Spaces[alice]) != 9 {
			t.Fatalf("%d here, %d in the space", len(recs), len(a.world.Spaces[alice]))
		}
		if to := c.moveTo(store.Server); to != "/settings?moved=server" {
			t.Fatalf("ended at %s", to)
		}
		check(store.Server)
		if len(a.world.Spaces[alice]) != 0 {
			t.Fatal("the space is not empty")
		}
		a.settle("access is given up", func() bool { return a.world.LiveTokens() == 0 })
	}
}

func TestMoveThatFailsChangesNothing(t *testing.T) {
	a := newApp(t, alice)
	c := a.onServer(alice)
	for i := range 5 {
		c.add(m{"title": fmt.Sprint(i), "list": "today"})
	}
	before := c.all()
	still := func(why string) {
		t.Helper()
		if st := c.state(); st.Storage != store.Server || c.all() != before {
			t.Fatalf("%s: %+v", why, st)
		}
		a.settle(why+": access is given up", func() bool { return a.world.LiveTokens() == 0 })
	}

	a.world.Lock()
	a.world.Lose = 3
	a.world.Unlock()
	if to := c.moveTo(store.AtProto); to != "/settings?error=move_failed" {
		t.Fatalf("a PDS that loses todos: ended at %s", to)
	}
	still("a PDS that loses todos")
	a.world.Lock()
	a.world.Lose, a.world.Down = -1, true
	a.world.Unlock()
	if to := c.moveTo(store.AtProto); to != "/settings?error=move_failed" {
		t.Fatalf("a PDS that is down: ended at %s", to)
	}
	still("a PDS that is down")
	a.world.Lock()
	a.world.Down, a.world.NoSpaces = false, true
	a.world.Unlock()
	if to := c.moveTo(store.AtProto); to != "/settings?error=no_space" {
		t.Fatalf("a server without spaces: ended at %s", to)
	}
	still("a server without spaces")

	// The user says no.
	to := c.postForm("/auth/storage", url.Values{"to": {"atproto"}})
	q, err := a.world.Approve(to)
	a.world.Lock()
	a.world.NoSpaces = false
	a.world.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if to := c.callback(url.Values{"error": {"access_denied"}, "state": q["state"], "iss": q["iss"]}); to != "/settings?error=denied" {
		t.Fatalf("declining ended at %s", to)
	}
	still("declining")

	// What the first attempt left behind is not in the way, even though a
	// todo has changed since.
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", c.state().Todos[0].ID), m{"title": "changed"}, nil, 200)
	before = c.all()
	a.restart() // the sign-in limit has been used up
	if to := c.moveTo(store.AtProto); to != "/settings?moved=atproto" || c.all() != before {
		t.Fatalf("ended at %s with %s", to, c.all())
	}
}

func TestLeftoversInTheSpaceDoNotComeBack(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	c.add(m{"title": "keep", "list": "today"})
	c.add(m{"title": "drop", "list": "today"})
	left := a.world.Spaces[alice]
	if to := c.moveTo(store.Server); to != "/settings?moved=server" {
		t.Fatal(to)
	}
	// As if emptying the space had failed.
	a.world.Lock()
	a.world.Spaces[alice] = left
	a.world.Unlock()
	if err := a.store.MoveHere(t.Context(), store.User{DID: alice}, nil); err != nil { // marks the space as stale
		t.Fatal(err)
	}
	// Restart, so that nothing is remembered.
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", c.state().Todos[1].ID), nil, nil, 204)
	if to := c.moveTo(store.AtProto); to != "/settings?moved=atproto" || titles(c.state().Todos) != "keep" {
		t.Fatalf("%s: %s", to, titles(c.state().Todos))
	}
}

// Moving into a space another server already uses must not harm what is there.
func TestMoveIntoASpaceInUse(t *testing.T) {
	a := newApp(t, alice)
	c := a.onServer(alice)
	x := c.add(m{"title": "here", "list": "today"})
	a.world.Spaces[alice] = map[string]json.RawMessage{
		fmt.Sprint(x.ID): json.RawMessage(`{"$type":"dev.atrin.todoer.todo","title":"there","day":"2026-12-29","position":0,"createdAt":"2026-12-01T00:00:00Z"}`),
		"unrelated":      json.RawMessage(`{"$type":"dev.atrin.todoer.todo"}`),
	}
	a.world.Touch(alice)
	if to := c.moveTo(store.AtProto); to != "/settings?moved=atproto" {
		t.Fatal(to)
	}
	if got := titles(c.state().Todos); got != "there,here" || len(a.world.Spaces[alice]) != 3 {
		t.Fatalf("%s %v", got, a.world.Spaces[alice])
	}
}

func TestServerWithoutSpaces(t *testing.T) {
	a := newApp(t, alice)
	a.world.NoSpaces = true
	c := a.browser()
	// The first round is refused and leads straight into a second.
	to := c.signIn(alice)
	if !strings.HasPrefix(to, "https://auth.test/") {
		t.Fatalf("went to %s", to)
	}
	q, err := a.world.Approve(to)
	if err != nil {
		t.Fatal(err)
	}
	if to := c.callback(q); to != "/" {
		t.Fatalf("went to %s", to)
	}
	if st := c.state(); st.Storage != store.Server {
		t.Fatalf("storage is %s", st.Storage)
	}
}

func TestAccessLastsAndEnds(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	c.add(m{"title": "x", "list": "today"})

	// Access tokens run out all the time; the refreshed ones are kept across
	// a restart. No browser is involved.
	for range 3 {
		a.world.Expire(false)
		bot.add(m{"title": "y"})
		a.restart()
	}
	if st := bot.state(); titles(st.Todos) != "x" || st.Counts.Inbox != 3 {
		t.Fatalf("%+v", st)
	}
	// Parallel requests must not spoil the session by refreshing twice.
	a.world.Expire(false)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() { bot.add(m{"title": fmt.Sprint("p", i)}) })
	}
	wg.Wait()
	if n := bot.state().Counts.Inbox; n != 11 {
		t.Fatalf("%d in the inbox", n)
	}

	// The user withdraws access.
	a.world.Expire(true)
	a.restart()
	var out map[string]string
	c.call("GET", "/api/state", nil, &out, 401)
	if out["reason"] != "sign_in_again" {
		t.Fatalf("%v", out)
	}
	ses, err := bot.mcp()
	if err != nil {
		t.Fatal(err)
	}
	defer ses.Close()
	res, err := ses.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_today", Arguments: m{}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "sign in again at "+a.srv.URL) {
		t.Fatalf("%v %+v", err, res)
	}
	if to := c.signIn(alice); to != "/" || titles(c.state().Todos) != "x" {
		t.Fatalf("signing in again: %s", to)
	}
	bot.state()
}

func TestPDSThatFails(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	x := c.add(m{"title": "x", "list": "today"})
	a.world.Lock()
	a.world.Down = true
	a.world.Unlock()
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"title": "y"}, nil, 502)
	c.call("GET", "/api/tokens", nil, nil, 200)
	a.world.Lock()
	a.world.Down = false
	a.world.Unlock()
	if got := titles(c.state().Todos); got != "x" {
		t.Fatalf("a change that was not stored shows: %s", got)
	}
}

// The PDS is not asked for the list again on every look at it.
func TestReadsComeFromMemory(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	c.add(m{"title": "x", "list": "today"})
	c.state()
	before := a.world.Calls["getLatestCommit"] + a.world.Calls["listRecords"]
	for range 10 {
		c.state()
	}
	if n := a.world.Calls["getLatestCommit"] + a.world.Calls["listRecords"] - before; n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestOnlyTheSignedInUserMoves(t *testing.T) {
	a := newApp(t, "*")
	c := a.onServer(alice)
	bot := c.agent("laptop")
	req, _ := http.NewRequest("POST", a.srv.URL+"/auth/storage", strings.NewReader("to=atproto"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+bot.token)
	res, err := a.browser().http.Do(req)
	if err != nil || res.Header.Get("Location") != "/login" {
		t.Fatalf("%v %v", err, res.Header)
	}
	// Bob takes over the browser before Alice's move comes back.
	q, err := a.world.Approve(c.postForm("/auth/storage", url.Values{"to": {"atproto"}}))
	if err != nil {
		t.Fatal(err)
	}
	bobs := a.signedIn(bob)
	u, _ := url.Parse(a.srv.URL)
	for _, ck := range bobs.http.Jar.Cookies(u) {
		c.http.Jar.SetCookies(u, []*http.Cookie{{Name: ck.Name, Value: ck.Value, Path: "/"}})
	}
	if to := c.callback(q); to != "/login?error=expired" {
		t.Fatalf("went to %s", to)
	}
	if at, _, _ := a.store.Storage(t.Context(), alice); at != store.Server {
		t.Fatal("moved")
	}
}

// restart replaces the backend with one that remembers nothing.
func (a *app) restart() {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a.cfg.Backend = backend.New(a.store, a.cfg.Login, log)
	a.handler.Store(new(New(a.cfg)))
}
