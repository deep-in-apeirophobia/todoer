package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/util/ssrf"
	"golang.org/x/time/rate"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

// This file lets the user connect apps such as Claude and ChatGPT to the MCP
// endpoint without copying a token: todoer is the OAuth authorization server
// for its own /mcp, as the MCP authorization specification describes it.
//
// Apps are not registered. An app names itself by the https address of a
// document about it (Client ID Metadata Document), so the host of that address
// is what the user can trust, and what the page shows them. All apps are
// public clients: PKCE and the exact redirect address protect the code.

const (
	scopeTodos   = "todos"
	scopeOffline = "offline_access"

	pendingTTL = 10 * time.Minute
	codeTTL    = time.Minute
	maxPending = 100
)

type oauthServer struct {
	client *http.Client
	// asks limits how often strangers can make this server fetch a document.
	asks *rate.Limiter

	mu      sync.Mutex
	pending map[string]pendingApp // by ID, waiting for the user
	codes   map[string]issuedCode // by code, waiting for the app
}

type pendingApp struct {
	clientID, name string
	redirect       string // as the app sent it
	state          string
	challenge      string
	expires        time.Time
}

type issuedCode struct {
	pendingApp
	did  string
	used int64 // the app it was exchanged for
}

func newOAuthServer(cfg Config) *oauthServer {
	c := cfg.AppClient
	if c == nil {
		c = &http.Client{Timeout: 8 * time.Second, Transport: ssrf.PublicOnlyTransport()}
	}
	noRedirects := *c
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &oauthServer{client: &noRedirects, asks: rate.NewLimiter(rate.Every(2*time.Second), 20),
		pending: map[string]pendingApp{}, codes: map[string]issuedCode{}}
}

// resource is the address of the MCP endpoint, which is also the only thing
// the tokens issued here are good for.
func (s *server) resource() string { return s.PublicURL + "/mcp" }

func (s *server) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource(),
		"resource_name":            "todoer",
		"authorization_servers":    []string{s.PublicURL},
		"scopes_supported":         []string{scopeTodos, scopeOffline},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *server) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.PublicURL,
		"authorization_endpoint":                         s.PublicURL + "/oauth/authorize",
		"token_endpoint":                                 s.PublicURL + "/oauth/token",
		"revocation_endpoint":                            s.PublicURL + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{scopeTodos, scopeOffline},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// authorize is where an app sends the user. It checks the app and hands over
// to the page that asks the user (web/src/pages/Connect.svelte).
func (s *server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !s.oauth.asks.Allow() {
		redirect(w, r, "/connect?error=busy")
		return
	}
	p := pendingApp{clientID: q.Get("client_id"), redirect: q.Get("redirect_uri"), state: q.Get("state"), challenge: q.Get("code_challenge")}
	// Until both the app and the address are known to belong together, the
	// user stays here: an address cannot be trusted with even an error.
	name, addresses, err := s.oauth.describe(r.Context(), p.clientID)
	if err != nil {
		s.Log.Warn("an app could not be identified", "client_id", p.clientID, "err", err)
		redirect(w, r, "/connect?error=unknown_app")
		return
	}
	if !slices.ContainsFunc(addresses, func(a string) bool { return sameAddress(a, p.redirect) }) {
		s.Log.Warn("an app asked for an address that is not its own", "client_id", p.clientID, "redirect_uri", p.redirect)
		redirect(w, r, "/connect?error=unknown_app")
		return
	}
	p.name = name
	refuse := func(code, why string) {
		http.Redirect(w, r, s.answer(p, url.Values{"error": {code}, "error_description": {why}}), http.StatusFound)
	}
	challenge, err := base64.RawURLEncoding.DecodeString(p.challenge)
	switch {
	case q.Get("response_type") != "code":
		refuse("unsupported_response_type", "response_type must be code")
		return
	case q.Get("code_challenge_method") != "S256" || err != nil || len(challenge) != sha256.Size:
		refuse("invalid_request", "a code_challenge with the method S256 is required")
		return
	case !s.ours(q["resource"]):
		refuse("invalid_target", "resource must be "+s.resource())
		return
	}
	id, ok := s.oauth.ask(p)
	if !ok {
		redirect(w, r, "/connect?error=busy")
		return
	}
	// If the user has to sign in first, this brings them back.
	s.setCookie(w, "connect", id, pendingTTL)
	http.Redirect(w, r, "/connect?id="+id, http.StatusFound)
}

// ours checks the resource parameter. There is only one thing to ask for, so
// leaving it out is no problem.
func (s *server) ours(resources []string) bool {
	for _, res := range resources {
		if res = strings.TrimSuffix(res, "/"); res != s.resource() && res != s.PublicURL {
			return false
		}
	}
	return true
}

// answer is the app's address with the outcome.
func (s *server) answer(p pendingApp, out url.Values) string {
	u, _ := url.Parse(p.redirect) // checked in describe
	q := u.Query()
	for k, v := range out {
		q[k] = v
	}
	if p.state != "" {
		q.Set("state", p.state)
	}
	q.Set("iss", s.PublicURL)
	u.RawQuery = q.Encode()
	return u.String()
}

// describe fetches the document an app names itself by.
func (o *oauthServer) describe(ctx context.Context, clientID string) (name string, addresses []string, err error) {
	u, err := url.Parse(clientID)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(clientID) > 500 ||
		u.Path == "" || u.Path == "/" || strings.Contains(u.Path, "/.") {
		return "", nil, errors.New("client_id is not the https address of a client metadata document")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", clientID, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "todoer")
	res, err := o.client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("its document answered %d", res.StatusCode)
	}
	var doc struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&doc); err != nil {
		return "", nil, errors.New("its document is not JSON")
	}
	if doc.ClientID != clientID {
		return "", nil, errors.New("its document is about another client")
	}
	for _, a := range doc.RedirectURIs {
		if u, err := url.Parse(a); err == nil && u.Fragment == "" && u.User == nil && u.Host != "" &&
			(u.Scheme == "https" || u.Scheme == "http" && loopback(u)) {
			addresses = append(addresses, a)
		}
	}
	if name, err = store.CleanName(doc.ClientName); err != nil {
		name = u.Host
	}
	return name, addresses, nil
}

func loopback(u *url.URL) bool {
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// sameAddress compares a redirect address with one from the app's document:
// exactly, except that an app on the user's computer picks its port as it
// starts (RFC 8252).
func sameAddress(known, asked string) bool {
	if known == asked {
		return true
	}
	k, err1 := url.Parse(known)
	a, err2 := url.Parse(asked)
	return err1 == nil && err2 == nil && k.Scheme == "http" && a.Scheme == "http" && loopback(k) &&
		k.Hostname() == a.Hostname() && k.Path == a.Path && k.RawQuery == a.RawQuery && a.Fragment == "" && a.User == nil
}

// --- Asking the user ---

func (o *oauthServer) ask(p pendingApp) (id string, ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	for id, p := range o.pending {
		if now.After(p.expires) {
			delete(o.pending, id)
		}
	}
	if len(o.pending) >= maxPending {
		return "", false
	}
	p.expires = now.Add(pendingTTL)
	id = rand.Text()
	o.pending[id] = p
	return id, true
}

func (o *oauthServer) find(id string, take bool) (pendingApp, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	p, ok := o.pending[id]
	if !ok || time.Now().After(p.expires) {
		return p, store.ErrNotFound
	}
	if take {
		delete(o.pending, id)
	}
	return p, nil
}

// getConnect says who is asking.
func (s *server) getConnect(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	p, err := s.oauth.find(r.PathValue("id"), false)
	if err != nil {
		return nil, err
	}
	client, _ := url.Parse(p.clientID)
	to, _ := url.Parse(p.redirect)
	return map[string]any{"name": p.name, "host": client.Host, "goes_to": to.Host, "local": loopback(to)}, nil
}

// postConnect takes the user's answer and says where to go with it.
func (s *server) postConnect(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	in, err := body[struct {
		Allow bool `json:"allow"`
	}](r)
	if err != nil {
		return nil, err
	}
	p, err := s.oauth.find(r.PathValue("id"), true)
	if err != nil {
		return nil, err
	}
	out := url.Values{"error": {"access_denied"}}
	if in.Allow {
		out = url.Values{"code": {s.oauth.code(p, c.DID)}}
	}
	return map[string]string{"redirect": s.answer(p, out)}, nil
}

func (s *server) deleteApp(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.Store.DisconnectApp(r.Context(), c.DID, id)
}

// --- Tokens ---

func (o *oauthServer) code(p pendingApp, did string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	for c, i := range o.codes {
		// Spent codes stay a while, to notice one that is used twice.
		if now.After(i.expires.Add(pendingTTL)) {
			delete(o.codes, c)
		}
	}
	p.expires = now.Add(codeTTL)
	code := rand.Text()
	o.codes[code] = issuedCode{pendingApp: p, did: did}
	return code
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	fail := func(code, why string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": code, "error_description": why})
	}
	if err := r.ParseForm(); err != nil {
		fail("invalid_request", "the body is not a form")
		return
	}
	f := r.PostForm
	if !s.ours(f["resource"]) {
		fail("invalid_target", "resource must be "+s.resource())
		return
	}
	var t store.AppTokens
	var err error
	switch f.Get("grant_type") {
	case "authorization_code":
		t, err = s.redeem(r.Context(), f)
	case "refresh_token":
		var did string
		t, did, err = s.Store.RefreshApp(r.Context(), f.Get("client_id"), f.Get("refresh_token"))
		if err == nil && !s.Allowed.Allows(did) {
			err = store.ErrNotFound
		}
	default:
		fail("unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		fail("invalid_grant", "it is unknown, has run out, was used before, or belongs to another app")
		return
	}
	if err != nil {
		s.Log.Error("issuing tokens failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": t.Access, "token_type": "Bearer",
		"expires_in": int(store.AccessTTL / time.Second), "refresh_token": t.Refresh, "scope": scopeTodos + " " + scopeOffline})
}

// redeem exchanges a code. A code works once: on a second use the app it
// connected is disconnected, because one of the two is not that app.
func (s *server) redeem(ctx context.Context, f url.Values) (t store.AppTokens, err error) {
	o := s.oauth
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := o.codes[f.Get("code")]
	if !ok {
		return t, store.ErrNotFound
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	proof := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(proof), []byte(c.challenge)) != 1 || c.clientID != f.Get("client_id") || c.redirect != f.Get("redirect_uri") {
		return t, store.ErrNotFound
	}
	if c.used != 0 {
		if err := s.Store.DisconnectApp(ctx, c.did, c.used); err != nil && !errors.Is(err, store.ErrNotFound) {
			return t, err
		}
		return t, store.ErrNotFound
	}
	if time.Now().After(c.expires) || !s.Allowed.Allows(c.did) {
		return t, store.ErrNotFound
	}
	id, t, err := s.Store.ConnectApp(ctx, c.did, c.clientID, c.name)
	if err != nil {
		return t, err
	}
	c.used = id
	o.codes[f.Get("code")] = c
	return t, nil
}

func (s *server) revoke(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RevokeAppToken(r.Context(), r.PostFormValue("client_id"), r.PostFormValue("token")); err != nil {
		s.Log.Error("revoking a token failed", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// appCaller finds the user a connected app acts for.
func (s *server) appCaller(ctx context.Context, access string) (caller, error) {
	u, name, err := s.Store.AppUser(ctx, access)
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.Allowed.Allows(u.DID) {
		return caller{}, errSignedOut
	}
	return caller{User: u, Agent: name}, err
}
