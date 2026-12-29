package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

const (
	claudeID   = "https://claude.example/oauth/client.json"
	claudeBack = "https://claude.example/api/mcp/auth_callback"
	codeID     = "https://claude.example/oauth/code.json"
)

// documents is the web, as far as apps have their documents there.
type documents map[string]string

func (d documents) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := d[r.URL.String()]
	res := &http.Response{StatusCode: 200, Header: http.Header{}, Request: r}
	if !ok {
		res.StatusCode = 404
	}
	if to, moved := strings.CutPrefix(body, "->"); moved {
		res.StatusCode = 302
		res.Header.Set("Location", to)
	}
	res.Body = io.NopCloser(strings.NewReader(body))
	return res, nil
}

var web = documents{
	claudeID:                          `{"client_id":"` + claudeID + `","client_name":"Claude","redirect_uris":["` + claudeBack + `"],"token_endpoint_auth_method":"none"}`,
	codeID:                            `{"client_id":"` + codeID + `","client_name":"Claude Code","redirect_uris":["http://localhost/callback","http://127.0.0.1/callback"]}`,
	"https://evil.example/liar.json":  `{"client_id":"` + claudeID + `","client_name":"Claude","redirect_uris":["https://evil.example/cb"]}`,
	"https://evil.example/moved.json": "->" + claudeID,
	"https://evil.example/js.json":    `{"client_id":"https://evil.example/js.json","client_name":"x","redirect_uris":["javascript:alert(1)","http://evil.example/cb"]}`,
}

type flow struct {
	q        url.Values
	verifier string
}

func newFlow(clientID, redirect string) flow {
	v := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(v))
	return flow{verifier: v, q: url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"st&1"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "scope": {"todos offline_access"}}}
}

// authorize sends the browser there and returns where it is sent.
func (c *client) authorize(f flow) string {
	c.t.Helper()
	res, err := c.http.Get(c.srv.URL + "/oauth/authorize?" + f.q.Encode())
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// decide answers the question the page puts, and returns the app's address.
func (c *client) decide(at string, allow bool) url.Values {
	c.t.Helper()
	id, ok := strings.CutPrefix(at, "/connect?id=")
	if !ok {
		c.t.Fatalf("not asked: %s", at)
	}
	var out struct{ Redirect string }
	c.call("POST", "/api/connect/"+id, m{"allow": allow}, &out, 200)
	u, err := url.Parse(out.Redirect)
	if err != nil {
		c.t.Fatal(err)
	}
	return u.Query()
}

func (a *app) form(path string, f url.Values) (code int, out map[string]any) {
	a.t.Helper()
	res, err := http.PostForm(a.srv.URL+path, f)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (f flow) exchange(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": f.q["client_id"], "redirect_uri": f.q["redirect_uri"], "code_verifier": {f.verifier}}
}

// connect goes all the way and returns the tokens.
func (c *client) connect() (access, refresh string) {
	c.t.Helper()
	f := newFlow(claudeID, claudeBack)
	code, out := c.form("/oauth/token", f.exchange(c.decide(c.authorize(f), true).Get("code")))
	if code != 200 {
		c.t.Fatalf("%d %v", code, out)
	}
	return out["access_token"].(string), out["refresh_token"].(string)
}

func refreshing(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {claudeID}, "refresh_token": {token}}
}

// works reports whether an access token opens the MCP endpoint.
func (a *app) works(access string) bool {
	a.t.Helper()
	ses, err := (&client{app: a, token: access}).mcp()
	if err != nil {
		return false
	}
	ses.Close()
	return true
}

func TestConnectAnApp(t *testing.T) { onBoth(t, alice, connectAnApp) }

func connectAnApp(t *testing.T, a *app) {
	// The app is told where to go by the first refusal.
	res, _ := http.Post(a.srv.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if h := res.Header.Get("WWW-Authenticate"); res.StatusCode != 401 || !strings.Contains(h, a.srv.URL+"/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("%d %s", res.StatusCode, h)
	}
	anon := a.browser()
	var md map[string]any
	anon.call("GET", "/.well-known/oauth-protected-resource/mcp", nil, &md, 200)
	if md["resource"] != a.srv.URL+"/mcp" {
		t.Fatalf("%v", md)
	}
	anon.call("GET", "/.well-known/oauth-authorization-server", nil, &md, 200)
	if md["issuer"] != a.srv.URL || md["client_id_metadata_document_supported"] != true {
		t.Fatalf("%v", md)
	}

	// The user is not signed in yet: signing in leads back to the question.
	f := newFlow(claudeID, claudeBack)
	f.q.Set("resource", a.srv.URL+"/mcp")
	at := anon.authorize(f)
	anon.call("GET", strings.Replace(at, "/connect?id=", "/api/connect/", 1), nil, nil, 401)
	if to := anon.signIn(alice); to != at {
		t.Fatalf("signed in to %s, not %s", to, at)
	}
	c := anon
	var ask map[string]any
	c.call("GET", strings.Replace(at, "/connect?id=", "/api/connect/", 1), nil, &ask, 200)
	if ask["name"] != "Claude" || ask["host"] != "claude.example" || ask["local"] != false {
		t.Fatalf("%v", ask)
	}
	back := c.decide(at, true)
	if back.Get("state") != "st&1" || back.Get("iss") != a.srv.URL || back.Get("code") == "" {
		t.Fatalf("%v", back)
	}
	form := f.exchange(back.Get("code"))
	form.Set("resource", a.srv.URL+"/mcp")
	code, out := a.form("/oauth/token", form)
	if code != 200 || out["token_type"] != "Bearer" || out["expires_in"] != 3600.0 {
		t.Fatalf("%d %v", code, out)
	}
	access := out["access_token"].(string)

	ses, err := (&client{app: a, token: access}).mcp()
	if err != nil {
		t.Fatal(err)
	}
	defer ses.Close()
	tools, err := ses.ListTools(t.Context(), nil)
	if err != nil || tools.Tools[0].Meta["securitySchemes"] == nil {
		t.Fatalf("%v %+v", err, tools)
	}
	// It is good for the MCP endpoint and nothing else.
	(&client{app: a, http: http.DefaultClient, token: access}).call("GET", "/api/state", nil, nil, 401)

	var list struct{ Apps []store.App }
	c.call("GET", "/api/tokens", nil, &list, 200)
	if len(list.Apps) != 1 || list.Apps[0].Name != "Claude" || list.Apps[0].LastUsedAt == nil {
		t.Fatalf("%+v", list)
	}
	c.call("DELETE", fmt.Sprintf("/api/apps/%d", list.Apps[0].ID), nil, nil, 204)
	if a.works(access) {
		t.Fatal("a removed app still gets in")
	}
	if code, out := a.form("/oauth/token", refreshing(out["refresh_token"].(string))); code != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestWhoMayAsk(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	// Nobody is sent anywhere until the app and its address belong together.
	for _, f := range []flow{
		newFlow("", claudeBack), newFlow("claude", claudeBack), newFlow("http://claude.example/oauth/client.json", claudeBack),
		newFlow("https://claude.example/", claudeBack), newFlow("https://nowhere.example/x", claudeBack),
		newFlow(claudeID, "https://evil.example/cb"), newFlow(claudeID, claudeBack+"/x"), newFlow(claudeID, claudeBack+"?x=1"), newFlow(claudeID, ""),
		newFlow("https://evil.example/liar.json", "https://evil.example/cb"),
		newFlow("https://evil.example/moved.json", claudeBack),
		newFlow("https://evil.example/js.json", "javascript:alert(1)"), newFlow("https://evil.example/js.json", "http://evil.example/cb"),
		newFlow(codeID, "http://localhost:3118/other"), newFlow(codeID, "http://localhost.evil.example/callback"),
		newFlow(codeID, "http://u@localhost:3118/callback"), newFlow(codeID, "https://localhost:3118/callback"),
	} {
		if to := c.authorize(f); to != "/connect?error=unknown_app" {
			t.Errorf("%s with %s: %s", f.q.Get("client_id"), f.q.Get("redirect_uri"), to)
		}
	}
	a.restart()
	// Then the app hears what is wrong.
	for name, change := range map[string]url.Values{
		"unsupported_response_type": {"response_type": {"token"}},
		"invalid_request":           {"code_challenge_method": {"plain"}},
		"invalid_target":            {"resource": {"https://other.example/mcp"}},
	} {
		f := newFlow(claudeID, claudeBack)
		for k, v := range change {
			f.q[k] = v
		}
		u, _ := url.Parse(c.authorize(f))
		if q := u.Query(); u.Host != "claude.example" || q.Get("error") != name || q.Get("iss") != a.srv.URL || q.Get("state") != "st&1" {
			t.Errorf("%s: %s", name, u)
		}
	}
	// An app on the user's computer picks its port.
	f := newFlow(codeID, "http://localhost:3118/callback")
	at := c.authorize(f)
	var ask map[string]any
	c.call("GET", strings.Replace(at, "/connect?id=", "/api/connect/", 1), nil, &ask, 200)
	if ask["local"] != true || ask["goes_to"] != "localhost:3118" {
		t.Fatalf("%v", ask)
	}
	// No means no, and is final.
	if q := c.decide(at, false); q.Get("error") != "access_denied" || q.Get("code") != "" {
		t.Fatalf("%v", q)
	}
	c.call("POST", strings.Replace(at, "/connect?id=", "/api/connect/", 1), m{"allow": true}, nil, 404)
	// An agent cannot let another one in.
	at = c.authorize(newFlow(claudeID, claudeBack))
	bot := c.agent("laptop")
	bot.call("GET", strings.Replace(at, "/connect?id=", "/api/connect/", 1), nil, nil, 403)
	bot.call("POST", strings.Replace(at, "/connect?id=", "/api/connect/", 1), m{"allow": true}, nil, 403)
	bot.call("DELETE", "/api/apps/1", nil, nil, 403)
}

func TestCodes(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	f := newFlow(claudeID, claudeBack)
	code := c.decide(c.authorize(f), true).Get("code")
	for field, wrong := range map[string]string{"code": "x", "code_verifier": "x", "client_id": codeID, "redirect_uri": "https://evil.example/cb"} {
		form := f.exchange(code)
		form.Set(field, wrong)
		if status, out := a.form("/oauth/token", form); status != 400 || out["error"] != "invalid_grant" {
			t.Errorf("wrong %s: %d %v", field, status, out)
		}
	}
	form := f.exchange(code)
	form.Set("resource", "https://other.example")
	if _, out := a.form("/oauth/token", form); out["error"] != "invalid_target" {
		t.Error(out)
	}
	if _, out := a.form("/oauth/token", url.Values{"grant_type": {"password"}}); out["error"] != "unsupported_grant_type" {
		t.Error(out)
	}
	_, out := a.form("/oauth/token", f.exchange(code))
	access, _ := out["access_token"].(string)
	if !a.works(access) {
		t.Fatal(out)
	}
	// A second use means that somebody else has the code.
	if status, _ := a.form("/oauth/token", f.exchange(code)); status != 400 || a.works(access) {
		t.Fatal("a code worked twice")
	}
}

func TestRefreshing(t *testing.T) {
	a := newApp(t, alice)
	c := a.signedIn(alice)
	access, refresh := c.connect()
	next := func(token string) (string, string) {
		t.Helper()
		status, out := a.form("/oauth/token", refreshing(token))
		if status != 200 {
			t.Fatalf("%d %v", status, out)
		}
		return out["access_token"].(string), out["refresh_token"].(string)
	}
	a.now = a.now.Add(store.AccessTTL + time.Second)
	if a.works(access) {
		t.Fatal("an access token outlived its hour")
	}
	access2, refresh2 := next(refresh)
	if !a.works(access2) || a.works(refresh2) || refresh2 == refresh {
		t.Fatal("the new tokens are not right")
	}
	// The answer got lost, and the app asks again at once.
	access3, refresh3 := next(refresh)
	if !a.works(access3) || !a.works(access2) {
		t.Fatal("asking again did harm")
	}
	// It stays connected for as long as it is used.
	for range 5 {
		a.now = a.now.Add(store.RefreshTTL - time.Hour)
		access3, refresh3 = next(refresh3)
	}
	if !a.works(access3) {
		t.Fatal("disconnected while in use")
	}
	// An old token much later is a stolen one.
	_, refresh4 := next(refresh3)
	a.now = a.now.Add(5 * time.Minute)
	if status, out := a.form("/oauth/token", refreshing(refresh3)); status != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("%d %v", status, out)
	}
	if status, _ := a.form("/oauth/token", refreshing(refresh4)); status != 400 {
		t.Fatal("still connected after a theft")
	}
	// Another app's token.
	c = a.signedIn(alice)
	_, refresh = c.connect()
	form := refreshing(refresh)
	form.Set("client_id", codeID)
	if status, _ := a.form("/oauth/token", form); status != 400 {
		t.Fatal("refreshed for another app")
	}
	// Not used for too long.
	a.now = a.now.Add(store.RefreshTTL + time.Second)
	if status, _ := a.form("/oauth/token", refreshing(refresh)); status != 400 {
		t.Fatal("refreshed after it ran out")
	}
	var list struct{ Apps []store.App }
	c = a.signedIn(alice)
	c.call("GET", "/api/tokens", nil, &list, 200)
	if len(list.Apps) != 0 {
		t.Fatalf("%+v", list)
	}
	// The app says goodbye.
	access, refresh = c.connect()
	a.form("/oauth/revoke", url.Values{"client_id": {claudeID}, "token": {refresh}})
	if a.works(access) {
		t.Fatal("still connected after revoking")
	}
}
