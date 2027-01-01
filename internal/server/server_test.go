package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/deep-in-apeirophobia/todoer/internal/auth"
	"github.com/deep-in-apeirophobia/todoer/internal/backend"
	"github.com/deep-in-apeirophobia/todoer/internal/notify"
	"github.com/deep-in-apeirophobia/todoer/internal/oauthtest"
	"github.com/deep-in-apeirophobia/todoer/internal/space"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

const (
	alice   = "did:plc:ewvi7nxzyoun6zhxrhs64oiz"
	bob     = "did:plc:aaaaaaaaaaaaaaaaaaaaaaaa"
	mallory = "did:plc:bbbbbbbbbbbbbbbbbbbbbbbb"
)

type app struct {
	t       *testing.T
	srv     *httptest.Server
	store   *store.Store
	cfg     Config
	handler atomic.Pointer[http.Handler]
	world   *oauthtest.World
	now     time.Time
}

// newApp runs the server on a database of its own, with a fake Bluesky.
// TEST_DATABASE_URL names a Postgres where databases may be created.
func newApp(t *testing.T, allowed string) *app {
	t.Helper()
	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL is not set")
		}
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("todoer_test_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(admin)
	u.Path = "/" + name
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	a := &app{t: t, store: st, world: oauthtest.New(), now: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)}
	st.Now = func() time.Time { return a.now }
	for _, did := range []string{alice, bob, mallory} {
		a.world.DIDs[did] = "https://pds.test"
	}
	a.world.PDSAuth["pds.test"] = "https://auth.test"

	list, err := auth.ParseAllowlist(allowed)
	if err != nil {
		t.Fatal(err)
	}
	a.srv = httptest.NewUnstartedServer(nil)
	public := "http://" + a.srv.Listener.Addr().String()
	login, err := auth.NewLogin(auth.LoginConfig{PublicURL: public, Allowed: list, SpaceScope: space.Scope, HTTPClient: a.world.Client(), PLCURL: oauthtest.PLCURL})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		log = slog.New(slog.NewTextHandler(t.Output(), nil))
	}
	back := backend.New(st, login, log)
	push, err := notify.New(ctx, st, back, "https://todo.example", pushService{}, log)
	if err != nil {
		t.Fatal(err)
	}
	push.Gather = 100 * time.Millisecond
	a.cfg = Config{Store: st, Backend: back, Notify: push, Login: login, Allowed: list, PublicURL: public,
		Files: fstest.MapFS{"index.html": {Data: []byte("<p>page")}, "assets/a.js": {Data: []byte("1")}},
		Log:   log, AppClient: &http.Client{Transport: web}}
	a.handler.Store(new(New(a.cfg)))
	a.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*a.handler.Load()).ServeHTTP(w, r) })
	a.srv.Start()
	t.Cleanup(func() {
		a.srv.CloseClientConnections()
		a.srv.Close()
		a.world.Close()
		st.Close()
		conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		conn.Close(ctx)
	})
	return a
}

// client is a browser (a cookie jar) or an agent (a token).
type client struct {
	*app
	http  *http.Client
	token string
}

func (a *app) browser() *client {
	jar, _ := cookiejar.New(nil)
	return &client{app: a, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (a *app) signedIn(did string) *client {
	a.t.Helper()
	c := a.browser()
	if to := c.signIn(did); to != "/" {
		a.t.Fatalf("sign-in went to %s", to)
	}
	return c
}

// signIn goes through the whole OAuth flow and returns where it ends.
func (c *client) signIn(did string) string {
	c.t.Helper()
	to := c.postForm("/auth/login", url.Values{"handle": {did}})
	if !strings.HasPrefix(to, "https://auth.test/") {
		return to
	}
	q, err := c.world.Approve(to)
	if err != nil {
		c.t.Fatal(err)
	}
	res, err := c.http.Get(c.srv.URL + auth.CallbackPath + "?" + q.Encode())
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

func (c *client) postForm(path string, form url.Values) string {
	c.t.Helper()
	res, err := c.http.PostForm(c.srv.URL+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// call makes an API request, checks the status and decodes into out.
func (c *client) call(method, path string, in, out any, want int) {
	c.t.Helper()
	var b io.Reader
	if in != nil {
		j, _ := json.Marshal(in)
		b = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, b)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, want, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, data)
		}
	}
}

type m = map[string]any

func (c *client) add(in m) store.Todo {
	c.t.Helper()
	var out struct{ Todo store.Todo }
	c.call("POST", "/api/todos", in, &out, 200)
	return out.Todo
}

func (c *client) state() (st state) {
	c.t.Helper()
	c.call("GET", "/api/state", nil, &st, 200)
	return st
}

// onBoth runs a test with the todos in a space and in the database. Accounts
// that exist before the first sign-in keep the storage they have.
func onBoth(t *testing.T, allowed string, test func(t *testing.T, a *app)) {
	for _, at := range []store.Storage{store.AtProto, store.Server} {
		t.Run(string(at), func(t *testing.T) {
			a := newApp(t, allowed)
			for _, did := range []string{alice, bob} {
				if _, err := a.store.SignIn(t.Context(), did, "", at); err != nil {
					t.Fatal(err)
				}
			}
			test(t, a)
			for _, did := range []string{alice, bob} {
				recs, err := a.store.Export(t.Context(), store.User{DID: did})
				if err != nil {
					t.Fatal(err)
				}
				if at == store.AtProto && len(recs) != 0 || at == store.Server && len(a.world.Spaces[did]) != 0 {
					t.Error("todos ended up in the other place")
				}
			}
		})
	}
}

func titles(ts []store.Todo) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.Title)
	}
	return strings.Join(s, ",")
}

func (c *client) agent(name string) *client {
	c.t.Helper()
	var tok store.Token
	c.call("POST", "/api/tokens", m{"name": name}, &tok, 200)
	return &client{app: c.app, http: http.DefaultClient, token: tok.Secret}
}

func TestSignIn(t *testing.T) {
	a := newApp(t, alice)
	anon := a.browser()
	anon.call("GET", "/api/state", nil, nil, 401)
	anon.call("GET", "/api/events", nil, nil, 401)

	// With one account allowed, whatever is typed leads to that account.
	c := a.browser()
	if to := c.signIn(mallory); to != "/" {
		t.Fatalf("went to %s", to)
	}
	if st := c.state(); st.User.DID != alice || st.User.Handle != "owner.example" {
		t.Fatalf("signed in as %+v", st.User)
	}
	// The authorization server vouches for somebody else.
	a.world.Lock()
	a.world.Sub = mallory
	a.world.Unlock()
	if to := a.browser().signIn(alice); !strings.HasPrefix(to, "/login?error=") {
		t.Fatalf("another account got in: %s", to)
	}
	a.world.Lock()
	a.world.Sub = ""
	a.world.Unlock()

	// A callback in a browser that did not start the sign-in is refused.
	victim := a.browser()
	q, err := a.world.Approve(a.browser().postForm("/auth/login", nil))
	if err != nil {
		t.Fatal(err)
	}
	res, _ := victim.http.Get(a.srv.URL + auth.CallbackPath + "?" + q.Encode())
	if to := res.Header.Get("Location"); to != "/login?error=expired" {
		t.Fatalf("callback in another browser went to %s", to)
	}

	// Sessions slide while used, end when not, and end on sign-out.
	a.now = a.now.Add(store.SessionTTL - time.Hour)
	c.state()
	a.now = a.now.Add(store.SessionTTL - time.Hour)
	c.state()
	c.postForm("/auth/logout", nil)
	c.call("GET", "/api/state", nil, nil, 401)
	c = a.signedIn(alice)
	a.now = a.now.Add(store.SessionTTL + time.Second)
	c.call("GET", "/api/state", nil, nil, 401)
}

func TestSignInSeveralAccounts(t *testing.T) {
	a := newApp(t, alice+","+bob)
	if to := a.browser().signIn(""); to != "/login?error=handle" {
		t.Errorf("no handle: %s", to)
	}
	if to := a.browser().signIn(mallory); to != "/login?error=not_allowed" {
		t.Errorf("not allowed: %s", to)
	}
	if st := a.signedIn(bob).state(); st.User.DID != bob {
		t.Errorf("signed in as %s", st.User.DID)
	}
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	req, _ := http.NewRequest("POST", a.srv.URL+"/api/todos", strings.NewReader(`{"title":"x"}`))
	req.Header.Set("Origin", "https://evil.example")
	res, err := c.http.Do(req)
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("%v %v", res.StatusCode, err)
	}
}

func TestTodayAndHistory(t *testing.T) { onBoth(t, alice, todayAndHistory) }

func todayAndHistory(t *testing.T, a *app) {
	c := a.signedIn(alice)
	x := c.add(m{"title": " one ", "list": "today", "subitems": []string{"s1", "s2"}})
	y := c.add(m{"title": "two", "list": "today", "urgent": true, "deadline": "2026-12-31", "project": "home"})
	z := c.add(m{"title": "three", "list": "today"})
	if x.Title != "one" || len(x.Subitems) != 2 || x.Day != "2026-12-29" || !y.Urgent || y.Deadline != "2026-12-31" {
		t.Fatalf("%+v %+v", x, y)
	}

	// Reordering names some, ignores strangers, and keeps the rest after.
	c.call("PUT", "/api/today/order", m{"ids": []int64{z.ID, 9999, x.ID, z.ID}}, nil, 204)
	st := c.state()
	if titles(st.Todos) != "three,one,two" || st.Projects[0].Name != "home" {
		t.Fatalf("%s %v", titles(st.Todos), st.Projects)
	}
	if n := c.add(m{"title": "four", "list": "today"}); n.ID == 0 || titles(c.state().Todos) != "three,one,two,four" {
		t.Fatal("a new todo is not last")
	}

	var got store.Todo
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", y.ID), m{"deadline": "", "project": "", "done": true}, &got, 200)
	if got.Deadline != "" || got.Project != "" || !got.Done || got.Title != "two" || !got.Urgent {
		t.Fatalf("%+v", got)
	}
	c.call("PATCH", fmt.Sprintf("/api/subitems/%d", x.Subitems[0].ID), m{"done": true}, &got, 200)
	c.call("POST", fmt.Sprintf("/api/todos/%d/subitems", x.ID), m{"title": "s3"}, &got, 200)
	c.call("DELETE", fmt.Sprintf("/api/subitems/%d", x.Subitems[1].ID), nil, &got, 200)
	if len(got.Subitems) != 2 || !got.Subitems[0].Done || got.Subitems[1].Title != "s3" {
		t.Fatalf("%+v", got.Subitems)
	}

	// Midnight.
	a.now = a.now.Add(24 * time.Hour)
	st = c.state()
	if len(st.Todos) != 0 || st.Today != "2026-12-30" || st.Counts.Leftover != 3 {
		t.Fatalf("the next day: %+v", st)
	}
	var past struct{ Days []store.Day }
	c.call("GET", "/api/past", nil, &past, 200)
	if len(past.Days) != 1 || past.Days[0].Day != "2026-12-29" || titles(past.Days[0].Todos) != "three,one,two,four" {
		t.Fatalf("%+v", past)
	}
	c.call("GET", "/api/past?before=2026-12-29", nil, &past, 200)
	if len(past.Days) != 0 {
		t.Fatal("before is not exclusive")
	}
	// Bringing one back.
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"list": "today"}, &got, 200)
	if titles(c.state().Todos) != "one" || c.state().Counts.Leftover != 2 {
		t.Fatal("not brought back")
	}

	c.call("DELETE", fmt.Sprintf("/api/todos/%d", x.ID), nil, nil, 204)
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", x.ID), nil, nil, 404)
	if len(c.state().Todos) != 0 {
		t.Fatal("still there")
	}
	c.call("POST", fmt.Sprintf("/api/todos/%d/restore", x.ID), nil, &got, 200)
	if titles(c.state().Todos) != "one" {
		t.Fatal("not restored")
	}
}

func TestProjectColors(t *testing.T) { onBoth(t, alice, projectColors) }

func projectColors(t *testing.T, a *app) {
	c := a.signedIn(alice)
	old := c.add(m{"title": "x"})
	first := c.add(m{"title": "x", "project": "p0"})
	for i := 1; i < 10; i++ {
		c.add(m{"title": "x", "project": fmt.Sprint("p", i)})
	}
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", first.ID), nil, nil, 204)
	c.add(m{"title": "x", "project": "p3"})
	// p3 is the latest; p0 is gone, but has had its color.
	want := "p3:3 p9:1 p8:0 p7:7 p6:6 p5:5 p4:4 p2:2 p1:1"
	check := func(want string) {
		t.Helper()
		var got []string
		for _, p := range c.state().Projects {
			got = append(got, fmt.Sprintf("%s:%d", p.Name, p.Color))
		}
		if s := strings.Join(got, " "); s != want {
			t.Fatalf("%s, want %s", s, want)
		}
	}
	check(want)
	// Projects on older todos leave the others as they are.
	set := func(project, want string) {
		t.Helper()
		c.call("PATCH", fmt.Sprintf("/api/todos/%d", old.ID), m{"project": project}, nil, 200)
		check(want)
	}
	set("p5", want)
	set("new", want+" new:0") // the color p0 left behind
	set("p0", want+" p0:0")
	set("", want)
}

func TestPastSearch(t *testing.T) {
	onBoth(t, alice+","+bob, func(t *testing.T, a *app) {
		c := a.signedIn(alice)
		c.add(m{"title": "first", "list": "today", "notes": "Look for 50%_Off"})
		a.signedIn(bob).add(m{"title": "50%_off", "list": "today"})
		a.now = a.now.Add(24 * time.Hour)
		c.add(m{"title": "second", "list": "today", "subitems": []string{"50%_off"}})
		c.add(m{"title": "50XXoff", "list": "today"})
		c.add(m{"title": "third", "list": "today", "project": "50%_OFF"})
		gone := c.add(m{"title": "50%_off", "list": "today"})
		c.call("DELETE", fmt.Sprintf("/api/todos/%d", gone.ID), nil, nil, 204)
		for range 15 {
			a.now = a.now.Add(24 * time.Hour)
			c.add(m{"title": "skip", "list": "today"})
		}
		a.now = a.now.Add(24 * time.Hour)
		c.add(m{"title": "50%_off", "list": "today"})
		c.add(m{"title": "50%_off"})
		path := "/api/past?days=1&q=" + url.QueryEscape(" 50%_off ")
		var page struct{ Days []store.Day }
		c.call("GET", path, nil, &page, 200)
		if len(page.Days) != 1 || titles(page.Days[0].Todos) != "second,third" {
			t.Fatalf("first page: %+v", page)
		}
		c.call("GET", path+"&before="+string(page.Days[0].Day), nil, &page, 200)
		if len(page.Days) != 1 || titles(page.Days[0].Todos) != "first" {
			t.Fatalf("older matches: %+v", page)
		}
		c.call("GET", path+"&before="+string(page.Days[0].Day), nil, &page, 200)
		if len(page.Days) != 0 {
			t.Fatalf("past end: %+v", page)
		}
	})
}

func TestExport(t *testing.T) { onBoth(t, alice, export) }

func export(t *testing.T, a *app) {
	c := a.signedIn(alice)
	a.browser().call("GET", "/api/export?format=json", nil, nil, 401)
	c.call("GET", "/api/export?format=xml", nil, nil, 400)
	x := c.add(m{"title": `one, "two"`, "list": "today", "subitems": []string{"a", "b"}, "notes": "n\nکار", "deadline": "2026-12-31"})
	c.call("PATCH", fmt.Sprintf("/api/subitems/%d", x.Subitems[0].ID), m{"done": true}, nil, 200)
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"agent_goahead": true}, nil, 200)
	gone := c.add(m{"title": "gone"})
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", gone.ID), nil, nil, 204)
	a.now = a.now.Add(24 * time.Hour)
	c.add(m{"title": "=HYPERLINK(1)", "source": "email", "source_ref": "7", "source_url": "https://mail.example/7", "subitems": []string{"-1"}})

	get := func(format string) string {
		t.Helper()
		res, err := c.http.Get(a.srv.URL + "/api/export?format=" + format)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if d := res.Header.Get("Content-Disposition"); d != `attachment; filename="todoer-2026-12-30.`+format+`"` {
			t.Fatal(d)
		}
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	var j struct {
		Account string
		Todos   []struct {
			List, Day, Title, Notes string
			SourceRef               string `json:"source_ref"`
			Subitems                []store.Subitem
		}
	}
	if err := json.Unmarshal([]byte(get("json")), &j); err != nil {
		t.Fatal(err)
	}
	if j.Account != alice || len(j.Todos) != 2 || j.Todos[0].List != "past" || j.Todos[0].Notes != "n\nکار" || !j.Todos[0].Subitems[0].Done ||
		j.Todos[1].List != "inbox" || j.Todos[1].Title != "=HYPERLINK(1)" || j.Todos[1].SourceRef != "7" {
		t.Fatalf("%+v", j)
	}
	file, bom := strings.CutPrefix(get("csv"), "\xef\xbb\xbf")
	rows, err := csv.NewReader(strings.NewReader(file)).ReadAll()
	if err != nil || !bom || len(rows) != 3 {
		t.Fatalf("%v %v", err, rows)
	}
	if r := rows[1]; r[0] != "past" || r[1] != "2026-12-29" || r[2] != `one, "two"` || r[8] != "[x] a\n[ ] b" || r[len(r)-1] != "true" {
		t.Fatalf("%q", r)
	}
	// A spreadsheet must not run what a stranger's email says.
	if r := rows[2]; r[2] != "'=HYPERLINK(1)" {
		t.Fatalf("%q", r)
	}
}

func TestKeepUntilDone(t *testing.T) { onBoth(t, alice, keepUntilDone) }

func keepUntilDone(t *testing.T, a *app) {
	c := a.signedIn(alice)
	patch := func(id int64, p m) {
		t.Helper()
		c.call("PATCH", fmt.Sprintf("/api/todos/%d", id), p, nil, 200)
	}
	past := func() string {
		t.Helper()
		var out struct{ Days []store.Day }
		c.call("GET", "/api/past", nil, &out, 200)
		var s []string
		for _, d := range out.Days {
			s = append(s, string(d.Day)[8:]+":"+titles(d.Todos))
		}
		return strings.Join(s, " ")
	}
	k1 := c.add(m{"title": "k1", "list": "today", "keep": true})
	c.add(m{"title": "plain", "list": "today"})
	k2 := c.add(m{"title": "k2", "list": "today"})
	done := c.add(m{"title": "done", "list": "today", "keep": true})
	gone := c.add(m{"title": "gone", "list": "today", "keep": true})
	c.add(m{"title": "waiting", "keep": true})
	patch(k2.ID, m{"keep": true})
	patch(done.ID, m{"done": true})
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", gone.ID), nil, nil, 204)

	// Two days later, with a todo added before anybody looks at the list.
	a.now = a.now.Add(48 * time.Hour)
	c.add(m{"title": "new", "list": "today"})
	st := c.state()
	if titles(st.Todos) != "k1,k2,new" || !st.Todos[0].Keep || st.Todos[0].Day != "2026-12-31" || st.Counts.Leftover != 1 || st.Counts.Inbox != 1 {
		t.Fatalf("%s %+v", titles(st.Todos), st.Counts)
	}
	if got := past(); got != "29:plain,done" {
		t.Fatal(got)
	}
	// Done, it stays on the day it was done.
	patch(k1.ID, m{"done": true})
	patch(k2.ID, m{"keep": false})
	a.now = a.now.Add(24 * time.Hour)
	if got := titles(c.state().Todos); got != "" {
		t.Fatal(got)
	}
	if got := past(); got != "31:k1,k2,new 29:plain,done" {
		t.Fatal(got)
	}
	// Keeping one from a past day brings it back.
	patch(k2.ID, m{"keep": true})
	if got := titles(c.state().Todos); got != "k2" {
		t.Fatal(got)
	}
}

func TestDayFollowsTheUsersTimezone(t *testing.T) { onBoth(t, alice, dayFollowsTheUsersTimezone) }

func dayFollowsTheUsersTimezone(t *testing.T, a *app) {
	c := a.signedIn(alice)
	a.now = time.Date(2026, 12, 29, 21, 0, 0, 0, time.UTC)
	req, _ := http.NewRequest("GET", a.srv.URL+"/api/state", nil)
	req.Header.Set("X-Timezone", "Asia/Tehran") // UTC+3:30
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if st := c.state(); st.Today != "2026-12-30" || st.User.TZ != "Asia/Tehran" {
		t.Fatalf("%s %s", st.Today, st.User.TZ)
	}
}

func TestInbox(t *testing.T) { onBoth(t, alice, inbox) }

func inbox(t *testing.T, a *app) {
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	mail := m{"title": "reply to Sam", "source": "Email", "source_ref": "<1@x>", "source_url": "https://mail.example/1"}
	got := bot.add(mail)
	if got.Source != "email" || got.AddedBy != "laptop" || got.Day != "" {
		t.Fatalf("%+v", got)
	}
	var again struct {
		Todo  store.Todo
		Added bool
	}
	bot.call("POST", "/api/todos", mail, &again, 200)
	if again.Added || again.Todo.ID != got.ID {
		t.Fatalf("added twice: %+v", again)
	}
	// Deleted stays deleted.
	c.call("DELETE", fmt.Sprintf("/api/todos/%d", got.ID), nil, nil, 204)
	bot.call("POST", "/api/todos", mail, &again, 200)
	if again.Added || again.Todo.ID != 0 || c.state().Counts.Inbox != 0 {
		t.Fatalf("came back: %+v", again)
	}

	x, y := bot.add(m{"title": "x"}), bot.add(m{"title": "y"})
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"list": "today"}, nil, 200)
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", y.ID), m{"done": true}, nil, 200)
	if st := c.state(); titles(st.Todos) != "x,y" || st.Counts.Inbox != 0 || !st.Todos[1].Done {
		t.Fatalf("%+v", st)
	}
	c.call("PATCH", fmt.Sprintf("/api/todos/%d", x.ID), m{"list": "inbox"}, nil, 200)
	var in struct{ Todos []store.Todo }
	c.call("GET", "/api/inbox", nil, &in, 200)
	if titles(in.Todos) != "x" {
		t.Fatalf("%+v", in)
	}
}

func TestBadInput(t *testing.T) { onBoth(t, alice, badInput) }

func badInput(t *testing.T, a *app) {
	c := a.signedIn(alice)
	for _, in := range []m{
		{}, {"title": "  "}, {"title": strings.Repeat("a", 501)}, {"title": "a\x00b"},
		{"title": "x", "list": "yesterday"}, {"title": "x", "deadline": "tomorrow"}, {"title": "x", "deadline": "2026-02-30"},
		{"title": "x", "source_url": "javascript:alert(1)"}, {"title": "x", "subitems": []string{""}},
		{"title": "x", "nonsense": 1},
	} {
		c.call("POST", "/api/todos", in, nil, 400)
	}
	c.call("GET", "/api/past?before=x", nil, nil, 400)
	c.call("PATCH", "/api/todos/abc", m{}, nil, 404)
	c.call("GET", "/api/nope", nil, nil, 404)
}

// Every route that takes an ID must refuse another account's.
func TestAccountsAreSeparate(t *testing.T) { onBoth(t, "*", accountsAreSeparate) }

func accountsAreSeparate(t *testing.T, a *app) {
	al, bo := a.signedIn(alice), a.signedIn(bob)
	x := al.add(m{"title": "secret", "list": "today", "subitems": []string{"s"}, "source": "email", "source_ref": "1"})
	todo, sub := fmt.Sprintf("/api/todos/%d", x.ID), fmt.Sprintf("/api/subitems/%d", x.Subitems[0].ID)
	var tok store.Token
	al.call("POST", "/api/tokens", m{"name": "n"}, &tok, 200)

	bo.call("PATCH", todo, m{"title": "mine"}, nil, 404)
	bo.call("DELETE", todo, nil, nil, 404)
	bo.call("POST", todo+"/restore", nil, nil, 404)
	bo.call("POST", todo+"/subitems", m{"title": "x"}, nil, 404)
	bo.call("PATCH", sub, m{"done": true}, nil, 404)
	bo.call("DELETE", sub, nil, nil, 404)
	bo.call("DELETE", fmt.Sprintf("/api/tokens/%d", tok.ID), nil, nil, 404)
	bo.call("PUT", "/api/today/order", m{"ids": []int64{x.ID}}, nil, 204)
	if st := bo.state(); len(st.Todos) != 0 || len(st.Projects) != 0 {
		t.Fatalf("%+v", st)
	}
	// The same source_ref is another message in another account.
	if y := bo.add(m{"title": "bob's", "source": "email", "source_ref": "1"}); y.Title != "bob's" {
		t.Fatalf("%+v", y)
	}
	if st := al.state(); titles(st.Todos) != "secret" || len(st.Todos[0].Subitems) != 1 || st.Todos[0].Subitems[0].Done {
		t.Fatalf("%+v", st)
	}
}

func TestTokens(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	bot.state()
	// An agent cannot manage tokens.
	bot.call("GET", "/api/tokens", nil, nil, 403)
	bot.call("POST", "/api/tokens", m{"name": "x"}, nil, 403)
	bot.call("DELETE", "/api/tokens/1", nil, nil, 403)
	var out struct{ Tokens []store.Token }
	c.call("GET", "/api/tokens", nil, &out, 200)
	if len(out.Tokens) != 1 || out.Tokens[0].Secret != "" || out.Tokens[0].LastUsedAt == nil {
		t.Fatalf("%+v", out)
	}
	c.call("DELETE", fmt.Sprintf("/api/tokens/%d", out.Tokens[0].ID), nil, nil, 204)
	bot.call("GET", "/api/state", nil, nil, 401)
	if _, err := bot.mcp(); err == nil {
		t.Fatal("a deleted token still works for MCP")
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func (c *client) mcp() (*mcp.ClientSession, error) {
	cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return cl.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: c.srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer(c.token)}, DisableStandaloneSSE: true}, nil)
}

func TestMCP(t *testing.T) { onBoth(t, alice, mCP) }

func mCP(t *testing.T, a *app) {
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	ses, err := bot.mcp()
	if err != nil {
		t.Fatal(err)
	}
	defer ses.Close()
	call := func(name string, in m, out any) string {
		t.Helper()
		res, err := ses.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: in})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			return res.Content[0].(*mcp.TextContent).Text
		}
		j, _ := json.Marshal(res.StructuredContent)
		if out != nil {
			if err := json.Unmarshal(j, out); err != nil {
				t.Fatal(err)
			}
		}
		return ""
	}
	var added struct {
		Results []struct {
			Added bool
			Todo  store.Todo
		}
	}
	if e := call("add_tasks", m{"tasks": []m{{"title": "a", "source": "slack", "source_ref": "1", "subitems": []string{"s"}}, {"title": "b", "list": "today"}}}, &added); e != "" {
		t.Fatal(e)
	}
	if len(added.Results) != 2 || !added.Results[0].Added || added.Results[0].Todo.AddedBy != "laptop" {
		t.Fatalf("%+v", added)
	}
	id := added.Results[0].Todo.ID
	path := fmt.Sprintf("/api/todos/%d", id)
	var ready struct{ Todos []store.Todo }
	checkReady := func(want string) {
		t.Helper()
		if e := call("get_agent_goahead", m{}, &ready); e != "" || titles(ready.Todos) != want {
			t.Fatal(e, ready)
		}
	}
	checkReady("")
	bot.call("POST", "/api/todos", m{"title": "not allowed", "agent_goahead": true}, nil, 400)
	bot.call("PATCH", path, m{"agent_goahead": true}, nil, 403)
	if res, err := ses.CallTool(t.Context(), &mcp.CallToolParams{Name: "update_task", Arguments: m{"id": id, "agent_goahead": true}}); err == nil && !res.IsError {
		t.Fatal("MCP accepted a go-ahead from an agent")
	}
	checkReady("")
	c.call("PATCH", path, m{"agent_goahead": true}, nil, 200)
	var got struct{ Todo store.Todo }
	if e := call("get_task", m{"id": id}, &got); e != "" || got.Todo.ID != id || got.Todo.Title != "a" || len(got.Todo.Subitems) != 1 {
		t.Fatal(e, got)
	}
	checkReady("a")
	if !ready.Todos[0].AgentGoAhead || ready.Todos[0].Day != "" {
		t.Fatal(ready)
	}
	c.call("PATCH", path, m{"agent_goahead": false}, nil, 200)
	checkReady("")
	c.call("PATCH", path, m{"agent_goahead": true}, nil, 200)
	var one struct{ Todo store.Todo }
	if e := call("update_task", m{"id": id, "list": "today", "urgent": true, "deadline": "2026-12-30"}, &one); e != "" || !one.Todo.Urgent {
		t.Fatal(e, one)
	}
	if e := call("edit_subitem", m{"action": "update", "subitem_id": one.Todo.Subitems[0].ID, "done": true}, &one); e != "" || !one.Todo.Subitems[0].Done {
		t.Fatal(e, one)
	}
	var list struct {
		Today string
		Todos []store.Todo
	}
	if e := call("reorder_today", m{"ids": []int64{id}}, &list); e != "" || titles(list.Todos) != "a,b" {
		t.Fatal(e, list)
	}
	if e := call("get_today", m{}, &list); e != "" || titles(list.Todos) != "a,b" || list.Today != "2026-12-29" {
		t.Fatal(e, list)
	}
	if e := call("get_inbox", m{}, &list); e != "" || len(list.Todos) != 0 {
		t.Fatal(e, list)
	}
	checkReady("a")
	a.now = a.now.Add(24 * time.Hour)
	checkReady("a")
	if e := call("update_task", m{"id": id, "done": true}, &one); e != "" || one.Todo.AgentGoAhead {
		t.Fatal(e, one)
	}
	checkReady("")
	if e := call("update_task", m{"id": id, "done": false}, &one); e != "" {
		t.Fatal(e)
	}
	checkReady("")
	c.call("PATCH", path, m{"agent_goahead": true}, nil, 200)
	if e := call("delete_task", m{"id": id}, nil); e != "" {
		t.Fatal(e)
	}
	checkReady("")
	if e := call("get_task", m{"id": id}, nil); e != "not found" {
		t.Fatalf("got %q for a deleted task", e)
	}
	if e := call("get_past", m{}, nil); e != "" {
		t.Fatal(e)
	}
	if e := call("update_task", m{"id": 12345, "done": true}, nil); e != "not found" {
		t.Fatalf("got %q", e)
	}
	if e := call("add_tasks", m{"tasks": []m{{"title": "ok"}, {"title": ""}}}, nil); !strings.Contains(e, "title is empty") {
		t.Fatalf("got %q", e)
	}
}

func TestEventsReachThePageWhenAnAgentWrites(t *testing.T) {
	onBoth(t, alice, eventsReachThePageWhenAnAgentWrites)
}

func eventsReachThePageWhenAnAgentWrites(t *testing.T, a *app) {
	c := a.signedIn(alice)
	bot := c.agent("laptop")
	res, err := c.http.Get(a.srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() && lines.Text() != ": hello" {
	}
	bot.add(m{"title": "x"})
	timeout := time.AfterFunc(5*time.Second, func() { res.Body.Close() })
	defer timeout.Stop()
	for lines.Scan() {
		if lines.Text() == "event: changed" {
			return
		}
	}
	t.Fatal("no event")
}

func TestPage(t *testing.T) {
	a := newApp(t, alice)
	c := a.browser()
	get := func(path, host string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", a.srv.URL+path, nil)
		if host != "" {
			req.Host = host
		}
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	for _, p := range []string{"/", "/inbox", "/past", "/login"} {
		if res, b := get(p, ""); res.StatusCode != 200 || b != "<p>page" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d %q", p, res.StatusCode, b)
		}
	}
	if res, _ := get("/assets/a.js", ""); !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Error("assets are not cached")
	}
	if res, _ := get("/assets/gone.js", ""); res.StatusCode != 404 {
		t.Error("a missing asset is not a 404")
	}
	if res, _ := get("/inbox", "svc.tailnet.example"); res.Header.Get("Location") != a.srv.URL+"/inbox" {
		t.Errorf("tailnet address: %s", res.Header.Get("Location"))
	}
}
