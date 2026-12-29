// Package auth is the Bluesky sign-in: AT Protocol OAuth. For an account that
// keeps its todos on this server it only establishes who is at the keyboard.
// For one that keeps them in an atproto space it also gets lasting access to
// that space. It began as the silkroad panel's login
// package, extended from one account to a list of them.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/bluesky-social/indigo/util/ssrf"
)

// Paths the authorization server and the browser come back to.
const (
	ClientMetadataPath = "/oauth-client-metadata.json"
	CallbackPath       = "/oauth/callback"
)

// LoginStateTTL bounds how long an OAuth round trip may take.
const LoginStateTTL = 10 * time.Minute

// identityOnly is the scope that proves who somebody is and gives access to
// nothing.
const identityOnly = "atproto"

// ErrNotAllowed means the account is not in ALLOWED_DIDS.
var ErrNotAllowed = errors.New("this account is not allowed")

// ErrNoSpace means the account's server did not give access to the space that
// was asked for: it does not know spaces, or the user said no to that part.
var ErrNoSpace = errors.New("no access to the space")

// ErrDenied means the user declined.
var ErrDenied = errors.New("the user declined")

// ErrNeedHandle means several accounts may sign in, so the person has to say
// which one is theirs.
var ErrNeedHandle = errors.New("a handle is required")

// LoginConfig configures the OAuth client.
type LoginConfig struct {
	// PublicURL is PUBLIC_URL: https://host with no port or path, or,
	// for local development only, http://127.0.0.1:<port> or
	// http://[::1]:<port>, which uses the atproto "localhost" client.
	PublicURL string
	// Allowed is who may sign in.
	Allowed Allowlist

	// SpaceScope is the permission to ask for when an account's todos are in a
	// space.
	SpaceScope string
	// Key signs for this server as an OAuth client. With a key of its own a
	// client is trusted for months without the user (as long as it keeps
	// refreshing), without one for two weeks. Unused in loopback mode.
	Key atcrypto.PrivateKey

	// For tests. HTTPClient is used for every outbound request of the flow
	// (DID documents, metadata, PAR, token, revocation); the default is a
	// client that refuses private addresses, times out after 10 seconds and
	// reads at most 1 MiB per response. PLCURL defaults to
	// https://plc.directory.
	HTTPClient *http.Client
	PLCURL     string
	Logger     *slog.Logger
}

// Allowlist is the accounts that may use this server.
type Allowlist struct {
	any  bool
	dids []syntax.DID
}

// ParseAllowlist reads ALLOWED_DIDS: DIDs separated by commas, or "*" for
// every Bluesky account.
func ParseAllowlist(raw string) (Allowlist, error) {
	var a Allowlist
	for f := range strings.SplitSeq(raw, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if f == "*" {
			a.any = true
			continue
		}
		did, err := syntax.ParseDID(f)
		if err != nil {
			return a, fmt.Errorf("ALLOWED_DIDS: %w", err)
		}
		if m := did.Method(); m != "plc" && m != "web" {
			return a, fmt.Errorf("ALLOWED_DIDS: %s is not a did:plc or did:web", did)
		}
		a.dids = append(a.dids, did)
	}
	if !a.any && len(a.dids) == 0 {
		return a, errors.New("ALLOWED_DIDS is empty: list the DIDs that may sign in, or * for everyone")
	}
	return a, nil
}

// Allows reports whether did may use the server.
func (a Allowlist) Allows(did string) bool {
	return a.any || slices.Contains(a.dids, syntax.DID(did))
}

// Only returns the single allowed account, if there is exactly one.
func (a Allowlist) Only() (string, bool) {
	if a.any || len(a.dids) != 1 {
		return "", false
	}
	return a.dids[0].String(), true
}

// Flow says what a sign-in is for.
type Flow struct {
	// Space asks for access to the account's todoer space.
	Space bool
	// Move is a signed-in user taking their todos to the space.
	Move bool
}

// Result is a finished sign-in. On an error, DID and Flow say whose it was, if
// that much is known.
type Result struct {
	Account
	Flow Flow
	// Session gives lasting access to the space. Only set for Flow.Space; the
	// caller has to keep it or Revoke it.
	Session *oauth.ClientSessionData
}

// Account is a signed-in account. Handle is for display only: it is what the
// DID document claims.
type Account struct{ DID, Handle string }

// Login runs the AT Protocol OAuth flow for the allowed accounts, with
// github.com/bluesky-social/indigo/atproto/auth/oauth doing PAR, PKCE,
// DPoP, metadata validation and the token exchange.
type Login struct {
	app      *oauth.ClientApp
	dir      identity.Directory
	allowed  Allowlist
	space    string
	store    *memStore
	data     *http.Client // for the account's PDS, whose answers can be longer
	log      *slog.Logger
	metadata []byte // nil in localhost mode
	// Secure is false only in loopback development mode.
	Secure bool
}

// ParsePublicURL validates PUBLIC_URL and reports whether it is the
// loopback development form.
func ParsePublicURL(raw string) (base string, loopback bool, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", false, errors.New("PUBLIC_URL must be an origin such as https://todo.example.com, with no path")
	}
	switch u.Scheme {
	case "https":
		// The client_id URL may not carry a port (atproto OAuth, "Clients").
		if u.Port() != "" {
			return "", false, errors.New("PUBLIC_URL must not have a port")
		}
		return "https://" + strings.ToLower(u.Host), false, nil
	case "http":
		h := u.Hostname()
		if (h == "127.0.0.1" || h == "::1") && u.Port() != "" {
			return "http://" + u.Host, true, nil
		}
	}
	return "", false, errors.New("PUBLIC_URL must be https (or http://127.0.0.1:<port> for local development)")
}

// NewLogin builds the client. It does no network I/O.
func NewLogin(cfg LoginConfig) (*Login, error) {
	base, loopback, err := ParsePublicURL(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second, Transport: limitTransport{ssrf.PublicOnlyTransport(), maxOAuthBody}}
	}
	data := cfg.HTTPClient
	if data == nil {
		data = &http.Client{Timeout: 30 * time.Second, Transport: limitTransport{ssrf.PublicOnlyTransport(), maxDataBody}}
	}
	if cfg.PLCURL == "" {
		cfg.PLCURL = identity.DefaultPLCURL
	}

	callback := base + CallbackPath
	scopes := []string{identityOnly}
	if cfg.SpaceScope != "" {
		scopes = append(scopes, cfg.SpaceScope)
	}
	var config oauth.ClientConfig
	if loopback {
		config = oauth.NewLocalhostConfig(callback, scopes)
	} else {
		config = oauth.NewPublicConfig(base+ClientMetadataPath, callback, scopes)
	}
	config.UserAgent = "todoer"
	if !loopback && cfg.Key != nil {
		pub, err := cfg.Key.PublicKey()
		if err != nil {
			return nil, err
		}
		if err := config.SetClientSecret(cfg.Key, pub.DIDKey()); err != nil {
			return nil, err
		}
	}

	store := newMemStore()
	app := oauth.NewClientApp(&config, store)
	app.Client = hc
	app.Resolver.Client = hc
	// No cache: lookups happen only at login, and a stale DID document
	// (after a PDS move) must not decide who may log in. Handles are not
	// trusted for anything, so they are not verified either.
	dir := &identity.BaseDirectory{
		PLCURL:                 cfg.PLCURL,
		HTTPClient:             *hc,
		PLCClient:              hc,
		SkipHandleVerification: true,
		UserAgent:              config.UserAgent,
	}
	app.Dir = dir

	l := &Login{app: app, dir: dir, allowed: cfg.Allowed, space: cfg.SpaceScope, store: store, data: data, log: cfg.Logger, Secure: !loopback}
	if !loopback {
		md := config.ClientMetadata()
		name := "todoer"
		md.ClientName = &name
		md.ClientURI = &base
		if config.IsConfidential() {
			jwks := config.PublicJWKS()
			md.JWKS = &jwks
		}
		if err := md.Validate(md.ClientID); err != nil {
			return nil, fmt.Errorf("client metadata: %w", err)
		}
		l.metadata, _ = json.Marshal(md)
	}
	return l, nil
}

// ClientMetadata is the document served at ClientMetadataPath, or nil in
// loopback mode (the authorization server derives it from the client_id).
func (l *Login) ClientMetadata() []byte { return l.metadata }

// Start resolves an account to its PDS and that PDS's authorization server,
// sends the pushed authorization request (PKCE S256, DPoP, login hint = the
// DID) and returns the URL to send the browser to, and the state to bind to
// the browser. identifier is a handle or a DID; it may be empty when only one
// account is allowed. plan decides, once the account is known, what the sign-in
// is for.
func (l *Login) Start(ctx context.Context, identifier string, plan func(did string) (Flow, error)) (redirect, state string, err error) {
	identifier = strings.TrimPrefix(strings.TrimSpace(identifier), "@")
	if only, ok := l.allowed.Only(); ok {
		identifier = only
	}
	if identifier == "" {
		return "", "", ErrNeedHandle
	}
	at, err := syntax.ParseAtIdentifier(identifier)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrNeedHandle, err)
	}
	ident, err := l.dir.Lookup(ctx, at)
	if err != nil {
		return "", "", fmt.Errorf("resolving the account: %w", err)
	}
	if !l.allowed.Allows(ident.DID.String()) {
		return "", "", ErrNotAllowed
	}
	flow, err := plan(ident.DID.String())
	if err != nil {
		return "", "", err
	}
	scopes := []string{identityOnly}
	if flow.Space {
		scopes = append(scopes, l.space)
	}
	pds := ident.PDSEndpoint()
	if pds == "" {
		return "", "", errors.New("the account's DID document names no PDS")
	}
	asURL, err := l.app.Resolver.ResolveAuthServerURL(ctx, pds)
	if err != nil {
		return "", "", fmt.Errorf("resolving the authorization server: %w", err)
	}
	meta, err := l.app.Resolver.ResolveAuthServerMetadata(ctx, asURL)
	if err != nil {
		return "", "", fmt.Errorf("authorization server metadata: %w", err)
	}
	info, err := l.app.SendAuthRequest(ctx, meta, scopes, ident.DID.String())
	if err != nil {
		return "", "", fmt.Errorf("pushed authorization request: %w", err)
	}
	did := ident.DID
	info.AccountDID = &did
	if err := l.store.SaveAuthRequestInfo(ctx, *info); err != nil {
		return "", "", err
	}
	l.store.setFlow(info.State, flow)
	q := url.Values{"client_id": {l.app.Config.ClientID}, "request_uri": {info.RequestURI}}
	// AuthorizationEndpoint was validated as an https URL without query.
	return meta.AuthorizationEndpoint + "?" + q.Encode(), info.State, nil
}

// Finish completes the flow from the callback's query and returns the
// verified account. On top of indigo's checks (one-time state, iss equals the
// issuer the flow started with, PKCE, DPoP, token subject equals the DID the
// flow started with) it requires:
//   - the subject is an allowed account,
//   - the granted scope includes atproto,
//   - a fresh resolution of the DID's document names a PDS whose protected
//     resource metadata names this same authorization server, so the server
//     that vouched for the DID is the one the DID currently delegates to.
//
// Tokens that are not for a space are revoked in the background and never
// stored.
func (l *Login) Finish(ctx context.Context, q url.Values) (res Result, err error) {
	res.DID, res.Flow = l.store.flow(q.Get("state"))
	sess, err := l.app.ProcessCallback(ctx, q)
	if err != nil {
		var refused *oauth.AuthRequestCallbackError
		if errors.As(err, &refused) {
			switch {
			case refused.ErrorCode == "invalid_scope" && res.Flow.Space:
				return res, fmt.Errorf("%w: %w", ErrNoSpace, err)
			case refused.ErrorCode == "access_denied":
				return res, ErrDenied
			}
		}
		return res, err
	}
	l.store.DeleteSession(ctx, sess.AccountDID, sess.SessionID)
	keep := false
	defer func() {
		if !keep {
			go l.Revoke(sess)
		}
	}()

	if !l.allowed.Allows(sess.AccountDID.String()) {
		return res, ErrNotAllowed
	}
	if !slices.Contains(sess.Scopes, identityOnly) {
		return res, errors.New("token response lacks the atproto scope")
	}
	ident, err := l.dir.LookupDID(ctx, sess.AccountDID)
	if err != nil {
		return res, fmt.Errorf("re-resolving the DID: %w", err)
	}
	if ident.DID != sess.AccountDID {
		return res, errors.New("DID document is for another DID")
	}
	pds := ident.PDSEndpoint()
	if pds == "" {
		return res, errors.New("the DID document names no PDS")
	}
	asURL, err := l.app.Resolver.ResolveAuthServerURL(ctx, pds)
	if err != nil {
		return res, fmt.Errorf("re-resolving the authorization server: %w", err)
	}
	if !sameOrigin(asURL, sess.AuthServerURL) {
		return res, errors.New("the authorization server does not serve this DID's PDS")
	}
	res.DID = ident.DID.String()
	if h, err := ident.DeclaredHandle(); err == nil {
		res.Handle = h.String()
	}
	if res.Flow.Space {
		// The server writes the scope its own way, so look for the space type.
		spaceType, _, _ := strings.Cut(l.space, "?")
		if !slices.ContainsFunc(sess.Scopes, func(s string) bool { return strings.HasPrefix(s, spaceType+"?") || s == spaceType }) {
			return res, ErrNoSpace
		}
		keep, res.Session = true, sess
	}
	return res, nil
}

// Client returns a client for the account's PDS. save is called with new
// tokens each time they are refreshed. There must be only one client per
// session: refreshing makes the previous tokens useless.
func (l *Login) Client(sess *oauth.ClientSessionData, save func(context.Context, *oauth.ClientSessionData)) (*atclient.APIClient, error) {
	cs, err := l.session(sess)
	if err != nil {
		return nil, err
	}
	cs.PersistSessionCallback = save
	c := cs.APIClient()
	c.Client = l.data
	return c, nil
}

func (l *Login) session(sess *oauth.ClientSessionData) (*oauth.ClientSession, error) {
	key, err := atcrypto.ParsePrivateMultibase(sess.DPoPPrivateKeyMultibase)
	if err != nil {
		return nil, errors.New("the stored OAuth session has no usable key")
	}
	return &oauth.ClientSession{Client: l.app.Client, Config: l.app.Config, Data: sess, DPoPPrivateKey: key}, nil
}

// Revoke ends an OAuth session at the authorization server.
func (l *Login) Revoke(sess *oauth.ClientSessionData) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cs, err := l.session(sess)
	if err == nil {
		err = cs.RevokeSession(ctx)
	}
	if err != nil {
		l.log.Warn("revoking the OAuth tokens failed; they expire on their own", "err", err)
	}
}

func sameOrigin(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Scheme == "https" && ua.Scheme == ub.Scheme &&
		strings.EqualFold(ua.Host, ub.Host)
}

// memStore keeps pending logins (one-time, ten minutes, at most 32) and
// an OAuth session only until Finish takes it.
type memStore struct {
	mu       sync.Mutex
	requests map[string]pending
	sessions map[string]oauth.ClientSessionData
}

type pending struct {
	info    oauth.AuthRequestData
	flow    Flow
	expires time.Time
}

const maxPending = 32

func newMemStore() *memStore {
	return &memStore{requests: map[string]pending{}, sessions: map[string]oauth.ClientSessionData{}}
}

func sessKey(did syntax.DID, id string) string { return did.String() + "\x00" + id }

func (m *memStore) GetSession(_ context.Context, did syntax.DID, id string) (*oauth.ClientSessionData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessKey(did, id)]
	if !ok {
		return nil, errors.New("no such session")
	}
	return &s, nil
}

func (m *memStore) SaveSession(_ context.Context, s oauth.ClientSessionData) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) >= maxPending {
		return errors.New("too many sign-ins being finished")
	}
	m.sessions[sessKey(s.AccountDID, s.SessionID)] = s
	return nil
}

func (m *memStore) DeleteSession(_ context.Context, did syntax.DID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, sessKey(did, id))
	return nil
}

// GetAuthRequestInfo consumes the request: a state works once.
func (m *memStore) GetAuthRequestInfo(_ context.Context, state string) (*oauth.AuthRequestData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.requests[state]
	delete(m.requests, state)
	if !ok || time.Now().After(p.expires) {
		return nil, errors.New("unknown or expired login")
	}
	return &p.info, nil
}

func (m *memStore) SaveAuthRequestInfo(_ context.Context, info oauth.AuthRequestData) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, p := range m.requests {
		if now.After(p.expires) {
			delete(m.requests, k)
		}
	}
	if len(m.requests) >= maxPending {
		return errors.New("too many logins in progress")
	}
	if _, dup := m.requests[info.State]; dup {
		return errors.New("duplicate state")
	}
	m.requests[info.State] = pending{info: info, expires: now.Add(LoginStateTTL)}
	return nil
}

func (m *memStore) setFlow(state string, f Flow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.requests[state]
	p.flow = f
	m.requests[state] = p
}

func (m *memStore) flow(state string) (did string, f Flow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.requests[state]
	if !ok || p.info.AccountDID == nil {
		return "", Flow{}
	}
	return p.info.AccountDID.String(), p.flow
}

func (m *memStore) DeleteAuthRequestInfo(_ context.Context, state string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.requests, state)
	return nil
}

// limitTransport caps every response body: indigo decodes
// metadata and token responses without a limit.
type limitTransport struct {
	rt  http.RoundTripper
	max int64
}

const (
	maxOAuthBody = 1 << 20
	maxDataBody  = 24 << 20
)

func (t limitTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.rt.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &limitedBody{rc: resp.Body, n: t.max}
	return resp, nil
}

type limitedBody struct {
	rc io.ReadCloser
	n  int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.n <= 0 {
		// At the limit: fine if the body ends here, an error otherwise.
		var one [1]byte
		if n, err := b.rc.Read(one[:]); n == 0 && err == io.EOF {
			return 0, io.EOF
		}
		return 0, errors.New("response too large")
	}
	if int64(len(p)) > b.n {
		p = p[:b.n]
	}
	n, err := b.rc.Read(p)
	b.n -= int64(n)
	return n, err
}

func (b *limitedBody) Close() error { return b.rc.Close() }
