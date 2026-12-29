// Command todoer serves a todo list for today, its inbox and its history to
// one or more Bluesky accounts, and to their agents over MCP.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no zoneinfo

	"github.com/bluesky-social/indigo/atproto/atcrypto"

	"github.com/deep-in-apeirophobia/todoer/internal/auth"
	"github.com/deep-in-apeirophobia/todoer/internal/backend"
	"github.com/deep-in-apeirophobia/todoer/internal/notify"
	"github.com/deep-in-apeirophobia/todoer/internal/server"
	"github.com/deep-in-apeirophobia/todoer/internal/space"
	"github.com/deep-in-apeirophobia/todoer/internal/store"
	"github.com/deep-in-apeirophobia/todoer/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("todoer stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	allowed, err := auth.ParseAllowlist(os.Getenv("ALLOWED_DIDS"))
	if err != nil {
		return err
	}
	public, loopback, err := auth.ParsePublicURL(os.Getenv("PUBLIC_URL"))
	if err != nil {
		return err
	}
	dev := os.Getenv("DEV_LOGIN_DID")
	if dev != "" && !loopback {
		return errors.New("DEV_LOGIN_DID skips the sign-in, so it works only with a PUBLIC_URL on 127.0.0.1")
	}
	st, err := store.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer st.Close()

	key, err := clientKey(ctx, st)
	if err != nil {
		return err
	}
	login, err := auth.NewLogin(auth.LoginConfig{PublicURL: public, Allowed: allowed, SpaceScope: space.Scope, Key: key, Logger: log})
	if err != nil {
		return err
	}

	back := backend.New(st, login, log)
	push, err := notify.New(ctx, st, back, public, nil, log)
	if err != nil {
		return err
	}
	go push.Run(ctx)

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr: addr,
		Handler: server.New(server.Config{Store: st, Backend: back, Notify: push, Login: login, Allowed: allowed, PublicURL: public,
			DevDID: dev, Files: web.Files, Log: log}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	// Open event streams end when the process is asked to stop.
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.BaseContext = func(net.Listener) context.Context { return base }
	go func() {
		<-ctx.Done()
		cancel()
		end, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		srv.Shutdown(end)
	}()
	log.Info("todoer is up", "addr", addr, "public_url", public)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// clientKey is what this server signs its OAuth requests with. It is made on
// the first start and kept in the database: losing it only means that users
// with a space sign in again.
func clientKey(ctx context.Context, st *store.Store) (atcrypto.PrivateKey, error) {
	fresh, err := atcrypto.GeneratePrivateKeyP256()
	if err != nil {
		return nil, err
	}
	secret, err := st.Key(ctx, "oauth-client", fresh.Multibase())
	if err != nil {
		return nil, err
	}
	key, err := atcrypto.ParsePrivateMultibase(secret)
	if err != nil {
		return nil, errors.New("the stored OAuth client key is damaged")
	}
	return key, nil
}
