package space

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

// The names of the space type and its one collection. Their lexicons are in
// lexicons/.
const (
	Type       = "dev.atrin.todoer.list"
	Collection = "dev.atrin.todoer.todo"
	key        = "self"
)

// Scope is the OAuth permission for the user's own todoer space and nothing
// else. It names the collection, so that a PDS does not have to look up the
// space type's lexicon.
const Scope = "space:" + Type + "?skey=" + key + "&collection=" + Collection + "&manage=create"

// record is a todo as it is stored in the space.
type record struct {
	Type         string     `json:"$type"`
	Title        string     `json:"title"`
	Day          store.Date `json:"day,omitempty"`
	Position     int64      `json:"position"`
	Urgent       bool       `json:"urgent,omitempty"`
	Keep         bool       `json:"keep,omitempty"`
	AgentGoAhead bool       `json:"agentGoAhead,omitempty"`
	Notes        string     `json:"notes,omitempty"`
	Deadline     store.Date `json:"deadline,omitempty"`
	Project      string     `json:"project,omitempty"`
	Color        int        `json:"projectColor,omitempty"`
	Subitems     []subitem  `json:"subitems,omitempty"`
	Source       string     `json:"source,omitempty"`
	SourceRef    string     `json:"sourceRef,omitempty"`
	SourceURL    string     `json:"sourceUrl,omitempty"`
	AddedBy      string     `json:"addedBy,omitempty"`
	DoneAt       *time.Time `json:"doneAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	DeletedAt    *time.Time `json:"deletedAt,omitempty"`
}

type subitem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done,omitempty"`
}

func rkey(id int64) string { return strconv.FormatInt(id, 10) }

func encode(t store.Record) record {
	r := record{Type: Collection, Title: t.Title, Day: t.Day, Position: t.Position, Urgent: t.Urgent, Keep: t.Keep, AgentGoAhead: t.AgentGoAhead, Notes: t.Notes,
		Deadline: t.Deadline, Project: t.Project, Source: t.Source, SourceRef: t.SourceRef, Color: t.Color, SourceURL: t.SourceURL,
		AddedBy: t.AddedBy, DoneAt: utc(t.DoneAt), CreatedAt: *utc(&t.CreatedAt), DeletedAt: utc(t.DeletedAt)}
	for _, s := range t.Subitems {
		r.Subitems = append(r.Subitems, subitem(s))
	}
	return r
}

// decode reads a record. ok is false for one that is not a todo of ours:
// other apps the user trusts may write here too.
func decode(rkey string, value json.RawMessage) (t store.Record, ok bool) {
	id, err := strconv.ParseInt(rkey, 10, 64)
	if err != nil || id <= 0 {
		return t, false
	}
	var r record
	if err := json.Unmarshal(value, &r); err != nil || r.Title == "" || r.Day.Check("day") != nil || r.Deadline.Check("deadline") != nil {
		return t, false
	}
	t = store.Record{Todo: store.Todo{ID: id, Title: r.Title, Day: r.Day, Urgent: r.Urgent, Keep: r.Keep, AgentGoAhead: r.AgentGoAhead, Notes: r.Notes, Deadline: r.Deadline,
		Project: r.Project, Source: r.Source, SourceURL: r.SourceURL, AddedBy: r.AddedBy, DoneAt: utc(r.DoneAt),
		Done: r.DoneAt != nil, CreatedAt: *utc(&r.CreatedAt), Subitems: []store.Subitem{}},
		Position: r.Position, SourceRef: r.SourceRef, Color: min(max(r.Color, 0), store.Colors), DeletedAt: utc(r.DeletedAt)}
	if store.CheckURL(r.SourceURL) != nil {
		t.SourceURL = ""
	}
	for _, s := range r.Subitems {
		t.Subitems = append(t.Subitems, store.Subitem(s))
	}
	return t, true
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC().Truncate(time.Microsecond)
	return &u
}

func same(a, b store.Record) bool {
	x, _ := json.Marshal(encode(a))
	y, _ := json.Marshal(encode(b))
	return bytes.Equal(x, y)
}
