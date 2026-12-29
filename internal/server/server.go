// Package server is the HTTP side: sign-in, the JSON API the page and agents
// use, the MCP endpoint, and the page itself.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/deep-in-apeirophobia/todoer/internal/auth"
	"github.com/deep-in-apeirophobia/todoer/internal/backend"
	"github.com/deep-in-apeirophobia/todoer/internal/notify"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

type Config struct {
	Store   *store.Store
	Backend *backend.Backend
	Notify  *notify.Notifier
	Login   *auth.Login
	// Allowed is checked on every request, not only at sign-in.
	Allowed auth.Allowlist
	// PublicURL is the origin the app is used at.
	PublicURL string
	// DevDID, for local development only, makes the sign-in button sign this
	// account in without asking Bluesky.
	DevDID string
	Files  fs.FS
	Log    *slog.Logger
	// AppClient fetches the documents of apps that want to connect. For tests;
	// nil is one that refuses private addresses.
	AppClient *http.Client
}

type server struct {
	Config
	host   string
	hub    hub
	logins *rate.Limiter
	oauth  *oauthServer
}

func New(cfg Config) http.Handler {
	u, _ := url.Parse(cfg.PublicURL)
	s := &server{Config: cfg, host: u.Host, logins: rate.NewLimiter(rate.Every(5*time.Second), 10), oauth: newOAuthServer(cfg)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET "+auth.ClientMetadataPath, s.clientMetadata)
	mux.HandleFunc("GET "+auth.CallbackPath, s.callback)
	mux.HandleFunc("POST /auth/login", s.login)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("POST /auth/storage", s.move)
	mux.Handle("/mcp", s.mcp())
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.serverMetadata)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/revoke", s.revoke)

	api := func(pattern string, h func(*http.Request, caller) (any, error)) {
		mux.HandleFunc(pattern, s.api(h))
	}
	lists := func(pattern string, h func(*http.Request, caller) (any, error)) {
		api(pattern, func(r *http.Request, c caller) (any, error) {
			c, release, err := s.withTodos(r.Context(), c)
			if err != nil {
				return nil, err
			}
			defer release()
			return h(r, c)
		})
	}
	mux.HandleFunc("GET /api/login", s.loginInfo)
	lists("GET /api/state", s.getState)
	lists("GET /api/inbox", s.getInbox)
	lists("GET /api/past", s.getPast)
	mux.HandleFunc("GET /api/export", s.export)
	lists("PUT /api/today/order", s.putOrder)
	lists("POST /api/todos", s.postTodo)
	lists("PATCH /api/todos/{id}", s.patchTodo)
	lists("DELETE /api/todos/{id}", s.deleteTodo)
	lists("POST /api/todos/{id}/restore", s.restoreTodo)
	lists("POST /api/todos/{id}/subitems", s.postSubitem)
	lists("PATCH /api/subitems/{id}", s.patchSubitem)
	lists("DELETE /api/subitems/{id}", s.deleteSubitem)
	// These work even when the user's PDS does not.
	api("GET /api/tokens", s.getTokens)
	api("POST /api/tokens", s.postToken)
	api("DELETE /api/tokens/{id}", s.deleteToken)
	api("DELETE /api/apps/{id}", s.deleteApp)
	api("GET /api/connect/{id}", s.getConnect)
	api("POST /api/connect/{id}", s.postConnect)
	api("GET /api/push", s.getPush)
	api("PUT /api/push", s.putPush)
	api("DELETE /api/push", s.deletePush)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, store.ErrNotFound) })
	mux.HandleFunc("/", s.page)

	return s.headers(http.NewCrossOriginProtection().Handler(mux))
}

// inSignIn is true for the pages an app passes the user through to connect. If
// it does so in a pop-up window, it needs to stay in touch with that.
func inSignIn(path string) bool {
	return path == "/connect" || path == "/login" || strings.HasPrefix(path, "/oauth/") || strings.HasPrefix(path, "/auth/")
}

func (s *server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// form-action allows https: because the sign-in form's response
		// redirects to the account's own authorization server.
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; font-src 'self'; connect-src 'self'; manifest-src 'self'; "+
			"form-action 'self' https:; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if !inSignIn(r.URL.Path) {
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		h.Set("Cache-Control", "no-store")
		if s.Login.Secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

// --- Sign-in ---

func (s *server) cookieName(base string) string {
	if s.Login.Secure {
		return "__Host-todoer_" + base
	}
	return "todoer_" + base
}

func (s *server) setCookie(w http.ResponseWriter, base, value string, ttl time.Duration) {
	age := int(ttl / time.Second)
	if value == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(base), Value: value, Path: "/", MaxAge: age,
		Secure: s.Login.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *server) cookie(r *http.Request, base string) string {
	c, err := r.Cookie(s.cookieName(base))
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *server) clientMetadata(w http.ResponseWriter, r *http.Request) {
	md := s.Login.ClientMetadata()
	if md == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(md)
}

// loginInfo tells the sign-in page whether to ask for a handle.
func (s *server) loginInfo(w http.ResponseWriter, _ *http.Request) {
	_, only := s.Allowed.Only()
	writeJSON(w, http.StatusOK, map[string]bool{"needs_handle": !only})
}

// login takes the sign-in form. On failure the page is shown again with a
// reason it knows how to word.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if !s.logins.Allow() {
		redirect(w, r, "/login?error=busy")
		return
	}
	if s.DevDID != "" {
		s.signIn(w, r, auth.Account{DID: s.DevDID, Handle: "dev.local"}, store.Server)
		return
	}
	s.start(w, r, r.PostFormValue("handle"), "/login", func(did string) (auth.Flow, error) {
		at, _, err := s.Store.Storage(r.Context(), did)
		if errors.Is(err, store.ErrNotFound) {
			at, err = store.AtProto, nil // the default for a new account
		}
		return auth.Flow{Space: at == store.AtProto}, err
	})
}

// start sends the browser to the account's authorization server, or back to
// page with a reason.
func (s *server) start(w http.ResponseWriter, r *http.Request, identifier, page string, plan func(string) (auth.Flow, error)) {
	to, state, err := s.Login.Start(r.Context(), identifier, plan)
	switch {
	case errors.Is(err, auth.ErrNeedHandle):
		redirect(w, r, page+"?error=handle")
	case errors.Is(err, auth.ErrNotAllowed):
		redirect(w, r, page+"?error=not_allowed")
	case err != nil:
		s.Log.Error("starting a sign-in failed", "err", err)
		redirect(w, r, page+"?error=failed")
	default:
		// The state is bound to this browser, so nobody can be made to
		// finish a sign-in somebody else started.
		s.setCookie(w, "login", state, auth.LoginStateTTL)
		redirect(w, r, to)
	}
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	if !s.logins.Allow() {
		redirect(w, r, "/login?error=busy")
		return
	}
	want, got := s.cookie(r, "login"), r.URL.Query().Get("state")
	s.setCookie(w, "login", "", 0)
	if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		redirect(w, r, "/login?error=expired")
		return
	}
	res, err := s.Login.Finish(r.Context(), r.URL.Query())
	page := "/login"
	if res.Flow.Move {
		page = "/settings"
	}
	if err != nil {
		s.Log.Error("finishing a sign-in failed", "err", err)
	}
	switch {
	case errors.Is(err, auth.ErrNoSpace) && !res.Flow.Move:
		s.withoutSpace(w, r, res.DID)
	case errors.Is(err, auth.ErrNoSpace):
		redirect(w, r, page+"?error=no_space")
	case errors.Is(err, auth.ErrDenied):
		redirect(w, r, page+"?error=denied")
	case errors.Is(err, auth.ErrNotAllowed):
		redirect(w, r, page+"?error=not_allowed")
	case err != nil:
		redirect(w, r, page+"?error=failed")
	case res.Flow.Move:
		s.finishMove(w, r, res)
	case res.Session != nil:
		s.signInWithSpace(w, r, res)
	default:
		s.signIn(w, r, res.Account, store.Server)
	}
}

// withoutSpace handles a sign-in whose server gave no access to a space. A new
// account signs in once more, for its identity only, and keeps its todos here.
// One whose todos are in a space cannot do without.
func (s *server) withoutSpace(w http.ResponseWriter, r *http.Request, did string) {
	_, err := s.Store.User(r.Context(), did)
	if errors.Is(err, store.ErrNotFound) {
		s.start(w, r, did, "/login", func(string) (auth.Flow, error) { return auth.Flow{}, nil })
		return
	}
	redirect(w, r, "/login?error=no_space")
}

// signInWithSpace signs in an account that gave access to its space.
func (s *server) signInWithSpace(w http.ResponseWriter, r *http.Request, res auth.Result) {
	_, err := s.Store.User(r.Context(), res.DID)
	isNew := errors.Is(err, store.ErrNotFound)
	if err != nil && !isNew {
		s.signInFailed(w, r, err)
		go s.Login.Revoke(res.Session)
		return
	}
	secret, err := s.Store.SignIn(r.Context(), res.DID, res.Handle, store.AtProto)
	if err != nil {
		s.signInFailed(w, r, err)
		go s.Login.Revoke(res.Session)
		return
	}
	if err := s.Backend.Connect(r.Context(), res.Session); err != nil {
		if !isNew {
			s.signInFailed(w, r, err)
			return
		}
		// Their server agreed to a space and then did not make one.
		s.Log.Warn("a new account has no space, so its todos are kept here", "err", err)
		if err := errors.Join(s.Backend.Disconnect(r.Context(), res.DID), s.Store.SetStorage(r.Context(), res.DID, store.Server)); err != nil {
			s.signInFailed(w, r, err)
			return
		}
	}
	s.setCookie(w, "session", secret, store.SessionTTL)
	s.goOn(w, r)
}

// goOn leads to where the user was going when they had to sign in.
func (s *server) goOn(w http.ResponseWriter, r *http.Request) {
	to := "/"
	if id := s.cookie(r, "connect"); id != "" {
		s.setCookie(w, "connect", "", 0)
		to = "/connect?id=" + url.QueryEscape(id)
	}
	redirect(w, r, to)
}

func (s *server) signInFailed(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("opening a session failed", "err", err)
	redirect(w, r, "/login?error=failed")
}

// signIn opens a session. storage is for an account that is new.
func (s *server) signIn(w http.ResponseWriter, r *http.Request, acct auth.Account, storage store.Storage) {
	secret, err := s.Store.SignIn(r.Context(), acct.DID, acct.Handle, storage)
	if err != nil {
		s.signInFailed(w, r, err)
		return
	}
	s.setCookie(w, "session", secret, store.SessionTTL)
	s.goOn(w, r)
}

// move takes the form that says where the todos should be. Moving to a space
// goes by way of the authorization server, which asks the user to allow it.
func (s *server) move(w http.ResponseWriter, r *http.Request) {
	c, err := s.caller(w, r)
	if err != nil || c.Agent != "" {
		redirect(w, r, "/login")
		return
	}
	switch store.Storage(r.PostFormValue("to")) {
	case store.AtProto:
		if !s.logins.Allow() {
			redirect(w, r, "/settings?error=busy")
			return
		}
		s.start(w, r, c.DID, "/settings", func(string) (auth.Flow, error) { return auth.Flow{Space: true, Move: true}, nil })
	case store.Server:
		if err := s.Backend.MoveToServer(r.Context(), c.User); err != nil {
			s.moveFailed(w, r, err)
			return
		}
		s.hub.notify(c.DID)
		redirect(w, r, "/settings?moved=server")
	default:
		redirect(w, r, "/settings")
	}
}

func (s *server) finishMove(w http.ResponseWriter, r *http.Request, res auth.Result) {
	c, err := s.caller(w, r)
	if err != nil || c.DID != res.DID {
		go s.Login.Revoke(res.Session)
		redirect(w, r, "/login?error=expired")
		return
	}
	err = s.Backend.Connect(r.Context(), res.Session)
	if err == nil {
		err = s.Backend.MoveToSpace(r.Context(), c.User)
	}
	if err != nil {
		s.Backend.AbandonMove(r.Context(), c.DID)
		s.moveFailed(w, r, err)
		return
	}
	s.hub.notify(c.DID)
	redirect(w, r, "/settings?moved=atproto")
}

func (s *server) moveFailed(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("moving todos failed", "err", err)
	if errors.Is(err, store.ErrSignInAgain) {
		redirect(w, r, "/login?error=sign_in_again")
		return
	}
	redirect(w, r, "/settings?error=move_failed")
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c := s.cookie(r, "session"); c != "" {
		if err := s.Store.SignOut(r.Context(), c); err != nil {
			s.Log.Error("signing out failed", "err", err)
			writeError(w, err)
			return
		}
	}
	s.setCookie(w, "session", "", 0)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Who is calling ---

// caller is the account a request acts for. Agent is the token's name when
// the request came with one, empty in the browser.
type caller struct {
	store.User
	Agent string
	// todos is where the account's todos are. Set by withTodos.
	todos   store.Todos
	storage store.Storage
}

var (
	errSignedOut   = errors.New("sign in first")
	errSessionOnly = errors.New("only the signed-in user can do this, not an agent")
)

func (s *server) tokenCaller(ctx context.Context, secret string) (caller, error) {
	u, name, err := s.Store.Token(ctx, secret)
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.Allowed.Allows(u.DID) {
		return caller{}, errSignedOut
	}
	return caller{User: u, Agent: name}, err
}

func (s *server) caller(w http.ResponseWriter, r *http.Request) (caller, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, secret, _ := strings.Cut(h, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return caller{}, errSignedOut
		}
		return s.tokenCaller(r.Context(), strings.TrimSpace(secret))
	}
	c := s.cookie(r, "session")
	if c == "" {
		return caller{}, errSignedOut
	}
	u, renewed, err := s.Store.Session(r.Context(), c)
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.Allowed.Allows(u.DID) {
		return caller{}, errSignedOut
	}
	if err != nil {
		return caller{}, err
	}
	if renewed {
		s.setCookie(w, "session", c, store.SessionTTL)
	}
	// The browser knows where the user is; days start and end there.
	if tz := r.Header.Get("X-Timezone"); tz != "" && tz != u.TZ && tz != "Local" {
		if _, err := time.LoadLocation(tz); err == nil {
			if err := s.Store.SetTimezone(r.Context(), u.DID, tz); err != nil {
				return caller{}, err
			}
			u.TZ = tz
		}
	}
	return caller{User: u}, nil
}

// withTodos finds the caller's todos, which do not move until release.
func (s *server) withTodos(ctx context.Context, c caller) (_ caller, release func(), err error) {
	c.todos, c.storage, release, err = s.Backend.Todos(ctx, c.DID)
	if err != nil {
		return c, nil, err
	}
	if err := c.todos.Tidy(ctx, c.User); err != nil {
		release()
		return c, nil, err
	}
	return c, release, nil
}

// --- JSON ---

func (s *server) api(h func(*http.Request, caller) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.caller(w, r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		v, err := h(r, c)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if r.Method != http.MethodGet {
			s.hub.notify(c.DID)
		}
		if v == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if status(err) == http.StatusInternalServerError && r.Context().Err() == nil {
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	writeError(w, err)
}

func status(err error) int {
	var invalid store.Invalid
	var unavailable store.Unavailable
	switch {
	case errors.As(err, &unavailable):
		return http.StatusBadGateway
	case errors.As(err, &invalid):
		return http.StatusBadRequest
	case errors.Is(err, errSignedOut), errors.Is(err, store.ErrSignInAgain):
		return http.StatusUnauthorized
	case errors.Is(err, errSessionOnly):
		return http.StatusForbidden
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, err error) {
	code := status(err)
	msg := err.Error()
	if code == http.StatusInternalServerError {
		msg = "something went wrong"
	}
	out := map[string]string{"error": msg}
	if errors.Is(err, store.ErrSignInAgain) {
		out["reason"] = "sign_in_again"
	}
	writeJSON(w, code, out)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func body[T any](r *http.Request) (v T, err error) {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return v, store.Invalid("bad JSON body: " + err.Error())
	}
	return v, nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// --- The page ---

func (s *server) page(w http.ResponseWriter, r *http.Request) {
	// Sign-in works only at the public address, so send people there from the
	// tailnet one.
	if r.Host != s.host {
		http.Redirect(w, r, s.PublicURL+r.URL.Path, http.StatusFound)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if f, err := fs.Stat(s.Files, name); err != nil || f.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if name != "sw.js" {
		// The service worker stays no-store: Cloudflare keeps scripts for
		// hours on no-cache, and with them the old offline copy.
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, s.Files, name)
}
