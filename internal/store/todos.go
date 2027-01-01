package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Date is a calendar day, YYYY-MM-DD. Empty means none.
type Date string

// Invalid is a problem with what the caller sent, in words for the caller.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// The lists. A day that is over is not a list anything can be moved to.
const (
	Today = "today"
	Inbox = "inbox"
)

type Subitem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

type Todo struct {
	ID           int64      `json:"id"`
	Day          Date       `json:"day"` // empty in the inbox
	Title        string     `json:"title"`
	Notes        string     `json:"notes"`
	Urgent       bool       `json:"urgent"`
	Keep         bool       `json:"keep"` // goes along to the next day until it is done
	AgentGoAhead bool       `json:"agent_goahead" jsonschema:"the user has given agents the go-ahead to work on this open task"`
	Done         bool       `json:"done"`
	DoneAt       *time.Time `json:"done_at"`
	Deadline     Date       `json:"deadline"`
	Project      string     `json:"project"`
	Source       string     `json:"source"`
	SourceURL    string     `json:"source_url"`
	AddedBy      string     `json:"added_by"`
	CreatedAt    time.Time  `json:"created_at"`
	Subitems     []Subitem  `json:"subitems"`
}

// NewTodo is what a caller may say about a todo it adds.
type NewTodo struct {
	Title     string   `json:"title" jsonschema:"what has to be done, short enough to read at a glance"`
	List      string   `json:"list,omitempty" jsonschema:"inbox (default) or today. Use today only when the user asked for it to go on today's list"`
	Notes     string   `json:"notes,omitempty" jsonschema:"context the user needs to act on it"`
	Urgent    bool     `json:"urgent,omitempty" jsonschema:"shown in red, and the user gets a notification at once. Only for things that cannot wait"`
	Keep      bool     `json:"keep,omitempty" jsonschema:"stays on today's list day after day until it is done, instead of moving to the past when the day ends. Only when the user asks for it"`
	Deadline  Date     `json:"deadline,omitempty" jsonschema:"YYYY-MM-DD"`
	Project   string   `json:"project,omitempty" jsonschema:"project or group. Reuse an existing name when one fits"`
	Subitems  []string `json:"subitems,omitempty" jsonschema:"steps, one line each"`
	Source    string   `json:"source,omitempty" jsonschema:"channel the task came from, lowercase: email, slack, telegram, asana, ..."`
	SourceRef string   `json:"source_ref,omitempty" jsonschema:"stable ID of the message or ticket in that channel. Adding the same source and source_ref again changes nothing, so a channel can be read twice"`
	SourceURL string   `json:"source_url,omitempty" jsonschema:"https link back to the message or ticket"`
	AddedBy   string   `json:"-"`
}

// Patch changes the fields that are set. An empty deadline, project, notes or
// link clears it.
type Patch struct {
	Title        *string `json:"title,omitempty"`
	List         *string `json:"list,omitempty" jsonschema:"move it: today or inbox"`
	Notes        *string `json:"notes,omitempty" jsonschema:"empty string clears"`
	Urgent       *bool   `json:"urgent,omitempty"`
	Keep         *bool   `json:"keep,omitempty" jsonschema:"whether it stays on today's list until it is done, instead of moving to the past when the day ends"`
	AgentGoAhead *bool   `json:"-"` // set by the signed-in user only, never an MCP input
	Done         *bool   `json:"done,omitempty"`
	Deadline     *Date   `json:"deadline,omitempty" jsonschema:"YYYY-MM-DD; empty string clears"`
	Project      *string `json:"project,omitempty" jsonschema:"empty string clears"`
	SourceURL    *string `json:"source_url,omitempty" jsonschema:"empty string clears"`
}

type SubPatch struct {
	Title *string `json:"title,omitempty"`
	Done  *bool   `json:"done,omitempty"`
}

// Day is one finished day.
type Day struct {
	Day   Date   `json:"day"`
	Todos []Todo `json:"todos"`
}

// Project is a name todos are grouped under. Its color is stored with its
// todos, so it never changes.
type Project struct {
	Name  string `json:"name"`
	Color int    `json:"color"` // 0 to Colors-1
}

// Colors is how many the page has.
const Colors = 8

// Counts is what the navigation shows.
type Counts struct {
	Inbox int `json:"inbox"`
	// Leftover is how many todos of the last day that had any are still open.
	Leftover int `json:"leftover"`
}

const (
	MaxSubitems = 100
	MaxPastDays = 60
)

// ErrTooManySubitems is the answer to one more than that.
var ErrTooManySubitems = Invalid(fmt.Sprintf("a todo can have at most %d subitems", MaxSubitems))

const todoColumns = `t.id, coalesce(t.day::text, ''), t.title, t.notes, t.urgent, t.keep, t.agent_goahead, t.done_at IS NOT NULL, t.done_at,
	coalesce(t.deadline::text, ''), t.project, t.source, t.source_url, t.added_by, t.created_at,
	(SELECT coalesce(json_agg(json_build_object('id', i.id, 'title', i.title, 'done', i.done) ORDER BY i.position, i.id), '[]')
	 FROM subitems i WHERE i.todo_id = t.id)`

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func todos(ctx context.Context, q querier, where string, args ...any) ([]Todo, error) {
	rows, _ := q.Query(ctx, `SELECT `+todoColumns+` FROM todos t WHERE t.deleted_at IS NULL AND `+where, args...)
	return pgx.AppendRows([]Todo{}, rows, func(r pgx.CollectableRow) (t Todo, err error) {
		err = r.Scan(&t.ID, &t.Day, &t.Title, &t.Notes, &t.Urgent, &t.Keep, &t.AgentGoAhead, &t.Done, &t.DoneAt, &t.Deadline, &t.Project,
			&t.Source, &t.SourceURL, &t.AddedBy, &t.CreatedAt, &t.Subitems)
		return t, err
	})
}

func one(ctx context.Context, q querier, did string, id int64) (Todo, error) {
	ts, err := todos(ctx, q, `t.did = $1 AND t.id = $2`, did, id)
	if err != nil {
		return Todo{}, err
	}
	if len(ts) == 0 {
		return Todo{}, ErrNotFound
	}
	return ts[0], nil
}

// Tidy runs before anything else looks at the lists.
func (s *Store) Tidy(ctx context.Context, u User) error {
	if err := s.carry(ctx, u); err != nil {
		return err
	}
	return s.color(ctx, u)
}

// carry takes the todos to keep, and that are not done, from past days to the
// top of today's list, so that nobody sees them on a day that is over.
func (s *Store) carry(ctx context.Context, u User) error {
	_, err := s.db.Exec(ctx, `UPDATE todos t SET day = $2, position = o.n FROM (
			SELECT id, (SELECT coalesce(min(position), 1) FROM todos WHERE did = $1 AND day = $2)
				- row_number() OVER (ORDER BY day DESC, position DESC, id DESC) AS n
			FROM todos WHERE did = $1 AND day < $2 AND keep AND done_at IS NULL AND deleted_at IS NULL) o
		WHERE t.id = o.id`, u.DID, s.Today(u))
	return err
}

// One is a todo on any of the lists.
func (s *Store) One(ctx context.Context, u User, id int64) (Todo, error) {
	return one(ctx, s.db, u.DID, id)
}

// OnToday is today's list, in the user's order.
func (s *Store) OnToday(ctx context.Context, u User) ([]Todo, error) {
	return todos(ctx, s.db, `t.did = $1 AND t.day = $2 ORDER BY t.position, t.id`, u.DID, s.Today(u))
}

// InInbox is what is waiting in the inbox, newest first.
func (s *Store) InInbox(ctx context.Context, u User) ([]Todo, error) {
	return todos(ctx, s.db, `t.did = $1 AND t.day IS NULL ORDER BY t.id DESC`, u.DID)
}

// AgentGoAhead lists open tasks the user has offered to agents, including
// unfinished work from past days.
func (s *Store) AgentGoAhead(ctx context.Context, u User) ([]Todo, error) {
	return todos(ctx, s.db, `t.did = $1 AND t.agent_goahead AND t.done_at IS NULL ORDER BY t.id DESC`, u.DID)
}

// PastQuery prepares a literal, case-insensitive search.
func PastQuery(query string) (string, error) {
	q, err := text("query", query, 500, false)
	return strings.ToLower(q), err
}

// Past returns up to n finished days before the given one (empty: before
// today), newest first. Only matching tasks count toward the page of days.
func (s *Store) Past(ctx context.Context, u User, before Date, n int, query string) ([]Day, error) {
	if err := before.Check("before"); err != nil {
		return nil, err
	}
	if today := s.Today(u); before == "" || before > today {
		before = today
	}
	n = min(max(n, 1), MaxPastDays)
	query, err := PastQuery(query)
	if err != nil {
		return nil, err
	}
	// Rank the matches by day so a page never splits a day. Keep the
	// indexed lookup for ordinary browsing.
	where := `t.did = $1 AND t.day IN (
		SELECT DISTINCT day FROM todos WHERE did = $1 AND day < $2 AND deleted_at IS NULL ORDER BY day DESC LIMIT $3)`
	args := []any{u.DID, before, n}
	if query != "" {
		where = `t.did = $1 AND t.id IN (
			SELECT id FROM (
				SELECT id, dense_rank() OVER (ORDER BY day DESC) AS day_number
				FROM todos x WHERE did = $1 AND day < $2 AND deleted_at IS NULL AND (
					strpos(lower(concat_ws(chr(10), title, notes, project, source, added_by)), lower($4)) > 0
					OR EXISTS (SELECT 1 FROM subitems i WHERE i.todo_id = x.id AND strpos(lower(i.title), lower($4)) > 0))
			) matches WHERE day_number <= $3)`
		args = append(args, query)
	}
	ts, err := todos(ctx, s.db, where+` ORDER BY t.day DESC, t.position, t.id`, args...)
	if err != nil {
		return nil, err
	}
	days := []Day{}
	for _, t := range ts {
		if len(days) == 0 || days[len(days)-1].Day != t.Day {
			days = append(days, Day{Day: t.Day})
		}
		d := &days[len(days)-1]
		d.Todos = append(d.Todos, t)
	}
	return days, nil
}

func (s *Store) Counts(ctx context.Context, u User) (c Counts, err error) {
	err = s.db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM todos WHERE did = $1 AND day IS NULL AND deleted_at IS NULL),
		(SELECT count(*) FROM todos WHERE did = $1 AND done_at IS NULL AND deleted_at IS NULL
			AND day = (SELECT max(day) FROM todos WHERE did = $1 AND day < $2 AND deleted_at IS NULL))`,
		u.DID, s.Today(u)).Scan(&c.Inbox, &c.Leftover)
	return c, err
}

// Projects lists the projects in use, most recent first.
func (s *Store) Projects(ctx context.Context, u User) ([]Project, error) {
	ps, err := projects(ctx, s.db, u)
	if err != nil {
		return nil, err
	}
	return ps.InUse(), nil
}

func projects(ctx context.Context, q querier, u User) (ps ProjectColors, err error) {
	rows, _ := q.Query(ctx, `SELECT project, coalesce((array_agg(color ORDER BY id) FILTER (WHERE color > 0))[1], 0),
			coalesce(max(id) FILTER (WHERE deleted_at IS NULL), 0)
		FROM todos WHERE did = $1 AND project <> '' GROUP BY project ORDER BY min(id)`, u.DID)
	return pgx.AppendRows(ps, rows, func(r pgx.CollectableRow) (p ProjectColor, err error) {
		err = r.Scan(&p.Name, &p.Color, &p.Last)
		return p, err
	})
}

// color gives a color to todos whose project is new to them.
func (s *Store) color(ctx context.Context, u User) error {
	var needed bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM todos WHERE did = $1 AND project <> '' AND color = 0)`, u.DID).
		Scan(&needed); err != nil || !needed {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		ps, err := projects(ctx, tx, u)
		if err != nil {
			return err
		}
		for _, p := range ps {
			if _, err := tx.Exec(ctx, `UPDATE todos SET color = $3 WHERE did = $1 AND project = $2 AND color = 0`,
				u.DID, p.Name, ps.Pick(p.Name)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Add puts a todo at the end of a list. With a source_ref that this source
// has used before it adds nothing: added is false, and the todo is the
// existing one, or only a title and no ID if that was deleted.
func (s *Store) Add(ctx context.Context, u User, n NewTodo) (t Todo, added bool, err error) {
	if err := n.Clean(); err != nil {
		return Todo{}, false, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		var day *Date
		if n.List == Today {
			d := s.Today(u)
			day = &d
		}
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO todos (did, day, position, title, notes, urgent, deadline, project,
				source, source_ref, source_url, added_by, keep)
			VALUES ($1, $2::date, `+nextPosition+`, $3, $4, $5, nullif($6, '')::date, $7, $8, $9, $10, $11, $12)
			ON CONFLICT (did, source, source_ref) WHERE source_ref <> '' DO NOTHING RETURNING id`,
			u.DID, day, n.Title, n.Notes, n.Urgent, string(n.Deadline), n.Project, n.Source, n.SourceRef, n.SourceURL, n.AddedBy, n.Keep).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			ts, err := todos(ctx, tx, `t.did = $1 AND t.source = $2 AND t.source_ref = $3`, u.DID, n.Source, n.SourceRef)
			if err != nil {
				return err
			}
			t = Todo{Title: n.Title, Subitems: []Subitem{}}
			if len(ts) > 0 {
				t = ts[0]
			}
			return nil
		}
		if err != nil {
			return err
		}
		added = true
		for i, title := range n.Subitems {
			if _, err := tx.Exec(ctx, `INSERT INTO subitems (todo_id, position, title) VALUES ($1, $2, $3)`, id, i, title); err != nil {
				return err
			}
		}
		t, err = one(ctx, tx, u.DID, id)
		return err
	})
	return t, added, err
}

// nextPosition is after everything on user $1's list for day $2.
const nextPosition = `(SELECT coalesce(max(position), 0) + 1 FROM todos WHERE did = $1 AND day IS NOT DISTINCT FROM $2::date)`

// lockUser makes changes to one user's lists take turns, so that two agents
// cannot read the same last position.
func lockUser(ctx context.Context, tx pgx.Tx, u User) error {
	return affected(tx.Exec(ctx, `SELECT 1 FROM users WHERE did = $1 FOR UPDATE`, u.DID))
}

// Update applies a patch. Finishing a todo that is still in the inbox files
// it under today, so that it ends up in the history like everything else.
func (s *Store) Update(ctx context.Context, u User, id int64, p Patch) (t Todo, err error) {
	if err := p.Clean(); err != nil {
		return Todo{}, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		old, err := one(ctx, tx, u.DID, id)
		if err != nil {
			return err
		}
		today := s.Today(u)
		var move bool
		var day *Date
		switch {
		case p.List != nil && *p.List == Inbox:
			move = old.Day != ""
		case p.List != nil, p.Done != nil && *p.Done && old.Day == "":
			move, day = old.Day != today, &today
		}
		if move {
			if _, err := tx.Exec(ctx, `UPDATE todos SET day = $2::date, position = `+nextPosition+` WHERE did = $1 AND id = $3`,
				u.DID, day, id); err != nil {
				return err
			}
		}
		var deadline *string
		if p.Deadline != nil {
			d := string(*p.Deadline)
			deadline = &d
		}
		if _, err := tx.Exec(ctx, `UPDATE todos SET
				title = coalesce($3, title), notes = coalesce($4, notes), urgent = coalesce($5, urgent),
				color = CASE WHEN $6 <> project THEN 0 ELSE color END, project = coalesce($6, project), source_url = coalesce($7, source_url),
				deadline = CASE WHEN $8::text IS NULL THEN deadline ELSE nullif($8, '')::date END,
				keep = coalesce($11, keep),
				agent_goahead = CASE WHEN coalesce($9, done_at IS NOT NULL) THEN false ELSE coalesce($12, agent_goahead) END,
				done_at = CASE WHEN $9::boolean IS NULL THEN done_at WHEN $9 THEN coalesce(done_at, $10) END
			WHERE did = $1 AND id = $2`,
			u.DID, id, p.Title, p.Notes, p.Urgent, p.Project, p.SourceURL, deadline, p.Done, s.Now(), p.Keep, p.AgentGoAhead); err != nil {
			return err
		}
		t, err = one(ctx, tx, u.DID, id)
		return err
	})
	return t, err
}

// Delete hides a todo; Restore brings it back.
func (s *Store) Delete(ctx context.Context, u User, id int64) error {
	return affected(s.db.Exec(ctx, `UPDATE todos SET deleted_at = $3 WHERE did = $1 AND id = $2 AND deleted_at IS NULL`, u.DID, id, s.Now()))
}

func (s *Store) Restore(ctx context.Context, u User, id int64) (Todo, error) {
	if err := affected(s.db.Exec(ctx, `UPDATE todos SET deleted_at = NULL WHERE did = $1 AND id = $2`, u.DID, id)); err != nil {
		return Todo{}, err
	}
	return one(ctx, s.db, u.DID, id)
}

// Reorder puts today's todos in the order of ids. Todos it does not name keep
// their order, after the named ones. IDs that are not on today's list are
// ignored: the list may have changed since the caller read it.
func (s *Store) Reorder(ctx context.Context, u User, ids []int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE todos t SET position = o.n FROM (
				SELECT t.id, row_number() OVER (ORDER BY g.n NULLS LAST, t.position, t.id) AS n
				FROM todos t LEFT JOIN (SELECT id, min(n) AS n FROM unnest($3::bigint[]) WITH ORDINALITY AS x(id, n) GROUP BY id) g USING (id)
				WHERE t.did = $1 AND t.day = $2) o
			WHERE t.id = o.id`, u.DID, s.Today(u), ids)
		return err
	})
}

func (s *Store) AddSubitem(ctx context.Context, u User, todo int64, title string) (t Todo, err error) {
	if title, err = CleanTitle(title); err != nil {
		return Todo{}, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, u); err != nil {
			return err
		}
		old, err := one(ctx, tx, u.DID, todo)
		if err != nil {
			return err
		}
		if len(old.Subitems) >= MaxSubitems {
			return ErrTooManySubitems
		}
		if _, err := tx.Exec(ctx, `INSERT INTO subitems (todo_id, title, position)
			SELECT $1, $2, coalesce(max(position), 0) + 1 FROM subitems WHERE todo_id = $1`, todo, title); err != nil {
			return err
		}
		t, err = one(ctx, tx, u.DID, todo)
		return err
	})
	return t, err
}

// ownSubitem limits a statement on subitems to user $1's subitem $2.
const ownSubitem = ` WHERE id = $2 AND todo_id IN (SELECT id FROM todos WHERE did = $1 AND deleted_at IS NULL)`

func (s *Store) UpdateSubitem(ctx context.Context, u User, id int64, p SubPatch) (Todo, error) {
	if p.Title != nil {
		title, err := CleanTitle(*p.Title)
		if err != nil {
			return Todo{}, err
		}
		p.Title = &title
	}
	var todo int64
	if err := s.db.QueryRow(ctx, `UPDATE subitems SET title = coalesce($3, title), done = coalesce($4, done)`+ownSubitem+
		` RETURNING todo_id`, u.DID, id, p.Title, p.Done).Scan(&todo); err != nil {
		return Todo{}, notFound(err)
	}
	return one(ctx, s.db, u.DID, todo)
}

func (s *Store) DeleteSubitem(ctx context.Context, u User, id int64) (Todo, error) {
	var todo int64
	if err := s.db.QueryRow(ctx, `DELETE FROM subitems`+ownSubitem+` RETURNING todo_id`, u.DID, id).Scan(&todo); err != nil {
		return Todo{}, notFound(err)
	}
	return one(ctx, s.db, u.DID, todo)
}

func affected(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Clean trims and checks what a caller sent. Both backends call it first.
func (n *NewTodo) Clean() (err error) {
	switch n.List {
	case "":
		n.List = Inbox
	case Today, Inbox:
	default:
		return Invalid("list must be today or inbox")
	}
	n.Source = strings.ToLower(n.Source)
	for _, f := range []struct {
		name     string
		v        *string
		max      int
		required bool
	}{
		{"title", &n.Title, 500, true}, {"notes", &n.Notes, 10000, false}, {"project", &n.Project, 80, false},
		{"source", &n.Source, 40, false}, {"source_ref", &n.SourceRef, 500, false}, {"source_url", &n.SourceURL, 2000, false},
	} {
		if *f.v, err = text(f.name, *f.v, f.max, f.required); err != nil {
			return err
		}
	}
	if len(n.Subitems) > MaxSubitems {
		return ErrTooManySubitems
	}
	for i := range n.Subitems {
		if n.Subitems[i], err = text("subitem", n.Subitems[i], 500, true); err != nil {
			return err
		}
	}
	if err := CheckURL(n.SourceURL); err != nil {
		return err
	}
	return n.Deadline.Check("deadline")
}

// Clean trims and checks what a caller sent.
func (p *Patch) Clean() error {
	if p.List != nil && *p.List != Today && *p.List != Inbox {
		return Invalid("list must be today or inbox")
	}
	for _, f := range []struct {
		name     string
		v        **string
		max      int
		required bool
	}{
		{"title", &p.Title, 500, true}, {"notes", &p.Notes, 10000, false},
		{"project", &p.Project, 80, false}, {"source_url", &p.SourceURL, 2000, false},
	} {
		if *f.v == nil {
			continue
		}
		s, err := text(f.name, **f.v, f.max, f.required)
		if err != nil {
			return err
		}
		*f.v = &s
	}
	if p.SourceURL != nil {
		if err := CheckURL(*p.SourceURL); err != nil {
			return err
		}
	}
	if p.Deadline != nil {
		return p.Deadline.Check("deadline")
	}
	return nil
}

// Check reports a date that is not one.
func (d Date) Check(field string) error {
	if d == "" {
		return nil
	}
	if t, err := time.Parse(time.DateOnly, string(d)); err != nil || t.Year() < 1 {
		return Invalid(field + " must be a date like 2026-12-31")
	}
	return nil
}

func text(field, s string, limit int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case required && s == "":
		return "", Invalid(field + " is empty")
	case !utf8.ValidString(s) || strings.ContainsRune(s, 0):
		return "", Invalid(field + " is not valid text")
	case utf8.RuneCountInString(s) > limit:
		return "", Invalid(fmt.Sprintf("%s is longer than %d characters", field, limit))
	}
	return s, nil
}

// CheckURL keeps javascript: and the like out of links the page renders.
func CheckURL(s string) error {
	if s == "" {
		return nil
	}
	if u, err := url.Parse(s); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return Invalid("source_url must be an http or https link")
	}
	return nil
}

// CleanTitle checks the title of a todo or a subitem.
func CleanTitle(s string) (string, error) { return text("title", s, 500, true) }

// CleanName checks the name of an agent token.
func CleanName(s string) (string, error) { return text("name", s, 60, true) }
