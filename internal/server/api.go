package server

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

type state struct {
	User     store.User      `json:"user"`
	Storage  store.Storage   `json:"storage"`
	Today    store.Date      `json:"today"`
	Todos    []store.Todo    `json:"todos"`
	Counts   store.Counts    `json:"counts"`
	Projects []store.Project `json:"projects"`
}

func (s *server) getState(r *http.Request, c caller) (any, error) {
	st := state{User: c.User, Storage: c.storage, Today: s.Store.Today(c.User)}
	var err error
	if st.Todos, err = c.todos.OnToday(r.Context(), c.User); err != nil {
		return nil, err
	}
	if st.Counts, err = c.todos.Counts(r.Context(), c.User); err != nil {
		return nil, err
	}
	st.Projects, err = c.todos.Projects(r.Context(), c.User)
	return st, err
}

func (s *server) getInbox(r *http.Request, c caller) (any, error) {
	ts, err := c.todos.InInbox(r.Context(), c.User)
	return map[string]any{"todos": ts}, err
}

func (s *server) getPast(r *http.Request, c caller) (any, error) {
	n, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil {
		n = 14
	}
	days, err := c.todos.Past(r.Context(), c.User, store.Date(r.URL.Query().Get("before")), n, r.URL.Query().Get("q"))
	return map[string]any{"days": days}, err
}

func (s *server) putOrder(r *http.Request, c caller) (any, error) {
	in, err := body[struct {
		IDs []int64 `json:"ids"`
	}](r)
	if err != nil {
		return nil, err
	}
	return nil, c.todos.Reorder(r.Context(), c.User, in.IDs)
}

func (s *server) postTodo(r *http.Request, c caller) (any, error) {
	in, err := body[store.NewTodo](r)
	if err != nil {
		return nil, err
	}
	in.AddedBy = c.Agent
	t, added, err := c.todos.Add(r.Context(), c.User, in)
	if added && c.Agent != "" {
		s.Notify.Added(c.User, t)
	}
	return map[string]any{"todo": t, "added": added}, err
}

func (s *server) patchTodo(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	in, err := body[struct {
		store.Patch
		AgentGoAhead *bool `json:"agent_goahead"`
	}](r)
	if err != nil {
		return nil, err
	}
	if in.AgentGoAhead != nil && c.Agent != "" {
		return nil, errSessionOnly
	}
	p := in.Patch
	p.AgentGoAhead = in.AgentGoAhead
	t, err := c.todos.Update(r.Context(), c.User, id, p)
	if err == nil && c.Agent != "" {
		s.Notify.Changed(c.User, t, p)
	}
	return t, err
}

func (s *server) deleteTodo(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, c.todos.Delete(r.Context(), c.User, id)
}

func (s *server) restoreTodo(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return c.todos.Restore(r.Context(), c.User, id)
}

func (s *server) postSubitem(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	in, err := body[struct {
		Title string `json:"title"`
	}](r)
	if err != nil {
		return nil, err
	}
	return c.todos.AddSubitem(r.Context(), c.User, id, in.Title)
}

func (s *server) patchSubitem(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	p, err := body[store.SubPatch](r)
	if err != nil {
		return nil, err
	}
	return c.todos.UpdateSubitem(r.Context(), c.User, id, p)
}

func (s *server) deleteSubitem(r *http.Request, c caller) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return c.todos.DeleteSubitem(r.Context(), c.User, id)
}

// Tokens are managed in the browser only: an agent must not be able to mint
// itself a second credential or cut off another agent.

func (s *server) getTokens(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	ts, err := s.Store.Tokens(r.Context(), c.DID)
	if err != nil {
		return nil, err
	}
	apps, err := s.Store.Apps(r.Context(), c.DID)
	return map[string]any{"tokens": ts, "apps": apps, "mcp_url": s.resource()}, err
}

func (s *server) postToken(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	in, err := body[struct {
		Name string `json:"name"`
	}](r)
	if err != nil {
		return nil, err
	}
	name, err := store.CleanName(in.Name)
	if err != nil {
		return nil, err
	}
	return s.Store.CreateToken(r.Context(), c.DID, name)
}

func (s *server) deleteToken(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return nil, s.Store.DeleteToken(r.Context(), c.DID, id)
}

// Notifications belong to the browser that asks, so they too are out of an
// agent's reach.

func (s *server) getPush(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	endpoint, err := s.Store.PushEndpoint(r.Context(), s.cookie(r, "session"))
	return map[string]string{"key": s.Notify.Key(), "endpoint": endpoint}, err
}

func (s *server) putPush(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	in, err := body[store.PushSubscription](r)
	if err != nil {
		return nil, err
	}
	return nil, s.Notify.Subscribe(r.Context(), c.User, s.cookie(r, "session"), in)
}

func (s *server) deletePush(r *http.Request, c caller) (any, error) {
	if c.Agent != "" {
		return nil, errSessionOnly
	}
	return nil, s.Store.RemovePush(r.Context(), s.cookie(r, "session"))
}

// hub tells open pages that something changed. There is one replica, so
// memory is enough.
type hub struct {
	mu   sync.Mutex
	subs map[chan struct{}]string // channel -> DID
}

const maxSubs = 200

func (h *hub) subscribe(did string) (chan struct{}, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= maxSubs {
		return nil, false
	}
	if h.subs == nil {
		h.subs = map[chan struct{}]string{}
	}
	ch := make(chan struct{}, 1)
	h.subs[ch] = did
	return ch, true
}

func (h *hub) unsubscribe(ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, ch)
}

func (h *hub) notify(did string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, d := range h.subs {
		if d == did {
			select {
			case ch <- struct{}{}:
			default: // one is waiting already
			}
		}
	}
}

// events streams "changed" to the page, which then reads what it shows again.
// The stream ends after a while so that a signed-out browser is noticed; the
// page's EventSource reconnects by itself.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	c, err := s.caller(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ch, ok := s.hub.subscribe(c.DID)
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer s.hub.unsubscribe(ch)
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	// The server's read timeout would end the stream.
	rc.SetReadDeadline(time.Time{})
	send := func(msg string) bool {
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err := fmt.Fprint(w, msg)
		return err == nil && rc.Flush() == nil
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	end := time.After(15 * time.Minute)
	for ok := send("retry: 3000\n: hello\n\n"); ok; {
		select {
		case <-r.Context().Done():
			return
		case <-end:
			return
		case <-ch:
			ok = send("event: changed\ndata: {}\n\n")
		case <-ping.C:
			ok = send(": ping\n\n")
		}
	}
}
