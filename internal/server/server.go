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
	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

type Config struct {
	Store *store.Store
	Login *auth.Login
	// Allowed is checked on every request, not only at sign-in.
	Allowed auth.Allowlist
	// PublicURL is the origin the app is used at.
	PublicURL string
	// DevDID, for local development only, makes the sign-in button sign this
	// account in without asking Bluesky.
	DevDID string
	Files  fs.FS
	Log    *slog.Logger
}

type server struct {
	Config
	host   string
	hub    hub
	logins *rate.Limiter
}

func New(cfg Config) http.Handler {
	u, _ := url.Parse(cfg.PublicURL)
	s := &server{Config: cfg, host: u.Host, logins: rate.NewLimiter(rate.Every(5*time.Second), 10)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET "+auth.ClientMetadataPath, s.clientMetadata)
	mux.HandleFunc("GET "+auth.CallbackPath, s.callback)
	mux.HandleFunc("POST /auth/login", s.login)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.Handle("/mcp", s.mcp())

	api := func(pattern string, h func(*http.Request, caller) (any, error)) {
		mux.HandleFunc(pattern, s.api(h))
	}
	mux.HandleFunc("GET /api/login", s.loginInfo)
	api("GET /api/state", s.getState)
	api("GET /api/inbox", s.getInbox)
	api("GET /api/past", s.getPast)
	api("PUT /api/today/order", s.putOrder)
	api("POST /api/todos", s.postTodo)
	api("PATCH /api/todos/{id}", s.patchTodo)
	api("DELETE /api/todos/{id}", s.deleteTodo)
	api("POST /api/todos/{id}/restore", s.restoreTodo)
	api("POST /api/todos/{id}/subitems", s.postSubitem)
	api("PATCH /api/subitems/{id}", s.patchSubitem)
	api("DELETE /api/subitems/{id}", s.deleteSubitem)
	api("GET /api/tokens", s.getTokens)
	api("POST /api/tokens", s.postToken)
	api("DELETE /api/tokens/{id}", s.deleteToken)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { writeError(w, store.ErrNotFound) })
	mux.HandleFunc("/", s.page)

	return s.headers(http.NewCrossOriginProtection().Handler(mux))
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
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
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
	fail := func(reason string) { http.Redirect(w, r, "/login?error="+reason, http.StatusSeeOther) }
	if !s.logins.Allow() {
		fail("busy")
		return
	}
	if s.DevDID != "" {
		s.signIn(w, r, auth.Account{DID: s.DevDID, Handle: "dev.local"})
		return
	}
	to, state, err := s.Login.Start(r.Context(), r.PostFormValue("handle"))
	switch {
	case errors.Is(err, auth.ErrNeedHandle):
		fail("handle")
	case errors.Is(err, auth.ErrNotAllowed):
		fail("not_allowed")
	case err != nil:
		s.Log.Error("starting a sign-in failed", "err", err)
		fail("failed")
	default:
		// The state is bound to this browser, so nobody can be made to
		// finish a sign-in somebody else started.
		s.setCookie(w, "login", state, auth.LoginStateTTL)
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	fail := func(reason string) { http.Redirect(w, r, "/login?error="+reason, http.StatusSeeOther) }
	if !s.logins.Allow() {
		fail("busy")
		return
	}
	want, got := s.cookie(r, "login"), r.URL.Query().Get("state")
	s.setCookie(w, "login", "", 0)
	if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		fail("expired")
		return
	}
	acct, err := s.Login.Finish(r.Context(), r.URL.Query())
	if err != nil {
		s.Log.Error("finishing a sign-in failed", "err", err)
		if errors.Is(err, auth.ErrNotAllowed) {
			fail("not_allowed")
		} else {
			fail("failed")
		}
		return
	}
	s.signIn(w, r, acct)
}

func (s *server) signIn(w http.ResponseWriter, r *http.Request, acct auth.Account) {
	secret, err := s.Store.SignIn(r.Context(), acct.DID, acct.Handle)
	if err != nil {
		s.Log.Error("opening a session failed", "err", err)
		http.Redirect(w, r, "/login?error=failed", http.StatusSeeOther)
		return
	}
	s.setCookie(w, "session", secret, store.SessionTTL)
	http.Redirect(w, r, "/", http.StatusSeeOther)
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
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest
	case errors.Is(err, errSignedOut):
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
	writeJSON(w, code, map[string]string{"error": msg})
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
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, s.Files, name)
}
