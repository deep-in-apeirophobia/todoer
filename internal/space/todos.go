package space

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

// The rules here are those of internal/store/todos.go. The server's tests run
// against both.

func cmpID(a, b store.Record) int { return cmp.Compare(a.ID, b.ID) }

func byPosition(a, b store.Record) int {
	return cmp.Or(cmp.Compare(a.Position, b.Position), cmpID(a, b))
}

// on returns the todos of a day (empty: the inbox), in order.
func (b *book) on(day store.Date) (ts []store.Record) {
	for _, t := range b.todos {
		if t.DeletedAt == nil && t.Day == day {
			ts = append(ts, t)
		}
	}
	slices.SortFunc(ts, byPosition)
	return ts
}

func plain(rs []store.Record) []store.Todo {
	ts := make([]store.Todo, 0, len(rs))
	for _, r := range rs {
		ts = append(ts, r.Todo)
	}
	return ts
}

func (b *book) one(id int64) (store.Record, error) {
	t, ok := b.todos[id]
	if !ok || t.DeletedAt != nil {
		return store.Record{}, store.ErrNotFound
	}
	// Changes must not reach the copy before the PDS has them.
	t.Subitems = slices.Clone(t.Subitems)
	return t, nil
}

func (b *book) withSubitem(id int64) (store.Record, int, error) {
	for _, t := range b.todos {
		if t.DeletedAt != nil {
			continue
		}
		if i := slices.IndexFunc(t.Subitems, func(s store.Subitem) bool { return s.ID == id }); i >= 0 {
			t.Subitems = slices.Clone(t.Subitems)
			return t, i, nil
		}
	}
	return store.Record{}, 0, store.ErrNotFound
}

// nextID is a number no todo or subitem has. Numbers grow with time and stay
// well within what JSON readers can represent.
func (b *book) nextID(now time.Time) int64 {
	id := now.UnixMilli()
	for _, t := range b.todos {
		id = max(id, t.ID+1)
		for _, s := range t.Subitems {
			id = max(id, s.ID+1)
		}
	}
	return id
}

func (b *book) nextPosition(day store.Date) int64 {
	p := int64(0)
	for _, t := range b.todos {
		if t.Day == day {
			p = max(p, t.Position)
		}
	}
	return p + 1
}

func (s *Space) Tidy(ctx context.Context, u store.User) error {
	return s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		changed := map[int64]store.Record{}
		for _, t := range b.carry(u.TodayAt(s.now())) {
			changed[t.ID] = t
		}
		var ps store.ProjectColors
		for id, t := range b.todos {
			if t.Project == "" || t.Color != 0 {
				continue
			}
			if ps == nil {
				ps = b.projects()
				for _, p := range ps {
					ps.Pick(p.Name) // in the order they appeared
				}
			}
			if c, ok := changed[id]; ok {
				t = c
			}
			t.Color = ps.Pick(t.Project)
			changed[id] = t
		}
		if len(changed) == 0 {
			return nil
		}
		return s.save(ctx, b, u.DID, slices.Collect(maps.Values(changed)), nil)
	})
}

// carry returns the todos to keep, moved from past days to the top of today's
// list.
func (b *book) carry(today store.Date) (kept []store.Record) {
	for _, t := range b.todos {
		if t.Keep && !t.Done && t.DeletedAt == nil && t.Day != "" && t.Day < today {
			kept = append(kept, t)
		}
	}
	slices.SortFunc(kept, func(x, y store.Record) int { return cmp.Or(cmp.Compare(x.Day, y.Day), byPosition(x, y)) })
	first := int64(1)
	for _, t := range b.todos {
		if t.Day == today {
			first = min(first, t.Position)
		}
	}
	for i := range kept {
		kept[i].Day, kept[i].Position = today, first-int64(len(kept)-i)
	}
	return kept
}

func (s *Space) One(ctx context.Context, u store.User, id int64) (t store.Todo, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		r, err := b.one(id)
		t = r.Todo
		return err
	})
	return t, err
}

func (s *Space) OnToday(ctx context.Context, u store.User) (ts []store.Todo, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		ts = plain(b.on(u.TodayAt(s.now())))
		return nil
	})
	return ts, err
}

func (s *Space) InInbox(ctx context.Context, u store.User) (ts []store.Todo, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		in := b.on("")
		slices.SortFunc(in, func(x, y store.Record) int { return cmpID(y, x) })
		ts = plain(in)
		return nil
	})
	return ts, err
}

func (s *Space) AgentGoAhead(ctx context.Context, u store.User) (ts []store.Todo, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		ts = []store.Todo{}
		for _, t := range b.todos {
			if t.DeletedAt == nil && !t.Done && t.AgentGoAhead {
				ts = append(ts, t.Todo)
			}
		}
		slices.SortFunc(ts, func(x, y store.Todo) int { return cmp.Compare(y.ID, x.ID) })
		return nil
	})
	return ts, err
}

// daysBefore lists the days that have todos, newest first.
func (b *book) daysBefore(day store.Date) (days []store.Date) {
	seen := map[store.Date]bool{}
	for _, t := range b.todos {
		if t.DeletedAt == nil && t.Day != "" && t.Day < day && !seen[t.Day] {
			seen[t.Day] = true
			days = append(days, t.Day)
		}
	}
	slices.SortFunc(days, func(x, y store.Date) int { return cmp.Compare(y, x) })
	return days
}

func (s *Space) Past(ctx context.Context, u store.User, before store.Date, n int, query string) (days []store.Day, err error) {
	if err := before.Check("before"); err != nil {
		return nil, err
	}
	if today := u.TodayAt(s.now()); before == "" || before > today {
		before = today
	}
	n = min(max(n, 1), store.MaxPastDays)
	query, err = store.PastQuery(query)
	if err != nil {
		return nil, err
	}
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		byDay := map[store.Date][]store.Record{}
		for _, t := range b.todos {
			if t.DeletedAt == nil && t.Day != "" && t.Day < before && matches(t.Todo, query) {
				byDay[t.Day] = append(byDay[t.Day], t)
			}
		}
		dates := slices.Sorted(maps.Keys(byDay))
		days = []store.Day{}
		for i := len(dates) - 1; i >= 0 && len(days) < n; i-- {
			d := dates[i]
			slices.SortFunc(byDay[d], byPosition)
			days = append(days, store.Day{Day: d, Todos: plain(byDay[d])})
		}
		return nil
	})
	return days, err
}

func matches(t store.Todo, query string) bool {
	if query == "" {
		return true
	}
	for _, field := range []string{t.Title, t.Notes, t.Project, t.Source, t.AddedBy} {
		if strings.Contains(strings.ToLower(field), query) {
			return true
		}
	}
	for _, step := range t.Subitems {
		if strings.Contains(strings.ToLower(step.Title), query) {
			return true
		}
	}
	return false
}

func (s *Space) Counts(ctx context.Context, u store.User) (c store.Counts, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		c.Inbox = len(b.on(""))
		if days := b.daysBefore(u.TodayAt(s.now())); len(days) > 0 {
			for _, t := range b.on(days[0]) {
				if !t.Done {
					c.Leftover++
				}
			}
		}
		return nil
	})
	return c, err
}

func (s *Space) Projects(ctx context.Context, u store.User) (ps []store.Project, err error) {
	err = s.use(ctx, u.DID, func(_ context.Context, b *book) error {
		ps = b.projects().InUse()
		return nil
	})
	return ps, err
}

func (b *book) projects() (ps store.ProjectColors) {
	at := map[string]int{}
	for _, t := range slices.SortedFunc(maps.Values(b.todos), cmpID) {
		if t.Project == "" {
			continue
		}
		i, known := at[t.Project]
		if !known {
			i = len(ps)
			at[t.Project] = i
			ps = append(ps, store.ProjectColor{Name: t.Project})
		}
		if ps[i].Color == 0 {
			ps[i].Color = t.Color
		}
		if t.DeletedAt == nil {
			ps[i].Last = t.ID
		}
	}
	return ps
}

func (s *Space) Add(ctx context.Context, u store.User, n store.NewTodo) (t store.Todo, added bool, err error) {
	if err := n.Clean(); err != nil {
		return t, false, err
	}
	err = s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		if n.SourceRef != "" {
			for _, old := range b.todos {
				if old.Source == n.Source && old.SourceRef == n.SourceRef {
					t = store.Todo{Title: n.Title, Subitems: []store.Subitem{}}
					if old.DeletedAt == nil {
						t = old.Todo
					}
					return nil
				}
			}
		}
		now := *utc(new(s.now()))
		id := b.nextID(now)
		r := store.Record{Todo: store.Todo{ID: id, Title: n.Title, Notes: n.Notes, Urgent: n.Urgent, Keep: n.Keep, Deadline: n.Deadline,
			Project: n.Project, Source: n.Source, SourceURL: n.SourceURL, AddedBy: n.AddedBy, CreatedAt: now,
			Subitems: []store.Subitem{}}, SourceRef: n.SourceRef}
		if n.List == store.Today {
			r.Day = u.TodayAt(now)
		}
		r.Position = b.nextPosition(r.Day)
		if r.Project != "" {
			ps := b.projects()
			r.Color = ps.Pick(r.Project)
		}
		for i, title := range n.Subitems {
			r.Subitems = append(r.Subitems, store.Subitem{ID: id + 1 + int64(i), Title: title})
		}
		t, added = r.Todo, true
		return s.save(ctx, b, u.DID, []store.Record{r}, nil)
	})
	return t, added, err
}

// edit changes one todo that fn returns, and saves it.
func (s *Space) edit(ctx context.Context, u store.User, fn func(b *book) (store.Record, error)) (t store.Todo, err error) {
	err = s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		r, err := fn(b)
		if err != nil {
			return err
		}
		t = r.Todo
		if same(b.todos[r.ID], r) {
			return nil
		}
		return s.save(ctx, b, u.DID, []store.Record{r}, nil)
	})
	return t, err
}

func (s *Space) Update(ctx context.Context, u store.User, id int64, p store.Patch) (store.Todo, error) {
	if err := p.Clean(); err != nil {
		return store.Todo{}, err
	}
	return s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, err := b.one(id)
		if err != nil {
			return t, err
		}
		now := *utc(new(s.now()))
		day := t.Day
		switch {
		case p.List != nil && *p.List == store.Inbox:
			day = ""
		case p.List != nil, p.Done != nil && *p.Done && t.Day == "":
			day = u.TodayAt(now)
		}
		if day != t.Day {
			t.Day, t.Position = day, b.nextPosition(day)
		}
		set(&t.Title, p.Title)
		set(&t.Notes, p.Notes)
		set(&t.Urgent, p.Urgent)
		set(&t.Keep, p.Keep)
		if p.Project != nil && *p.Project != t.Project {
			t.Project, t.Color = *p.Project, 0
			if t.Project != "" {
				ps := b.projects()
				t.Color = ps.Pick(t.Project)
			}
		}
		set(&t.SourceURL, p.SourceURL)
		set(&t.Deadline, p.Deadline)
		if p.Done != nil && *p.Done != t.Done {
			t.Done, t.DoneAt = *p.Done, nil
			if t.Done {
				t.DoneAt = &now
			}
		}
		set(&t.AgentGoAhead, p.AgentGoAhead)
		if t.Done {
			t.AgentGoAhead = false
		}
		return t, nil
	})
}

func set[T any](field, value *T) {
	if value != nil {
		*field = *value
	}
}

func (s *Space) Delete(ctx context.Context, u store.User, id int64) error {
	_, err := s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, err := b.one(id)
		t.DeletedAt = utc(new(s.now()))
		return t, err
	})
	return err
}

func (s *Space) Restore(ctx context.Context, u store.User, id int64) (store.Todo, error) {
	return s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, ok := b.todos[id]
		if !ok {
			return t, store.ErrNotFound
		}
		t.DeletedAt = nil
		return t, nil
	})
}

func (s *Space) Reorder(ctx context.Context, u store.User, ids []int64) error {
	return s.use(ctx, u.DID, func(ctx context.Context, b *book) error {
		list := b.on(u.TodayAt(s.now()))
		rank := func(t store.Record) int {
			if i := slices.Index(ids, t.ID); i >= 0 {
				return i
			}
			return len(ids)
		}
		slices.SortStableFunc(list, func(x, y store.Record) int { return cmp.Compare(rank(x), rank(y)) })
		var changed []store.Record
		for i, t := range list {
			if p := int64(i + 1); t.Position != p {
				t.Position = p
				changed = append(changed, t)
			}
		}
		return s.save(ctx, b, u.DID, changed, nil)
	})
}

func (s *Space) AddSubitem(ctx context.Context, u store.User, todo int64, title string) (store.Todo, error) {
	title, err := store.CleanTitle(title)
	if err != nil {
		return store.Todo{}, err
	}
	return s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, err := b.one(todo)
		if err != nil {
			return t, err
		}
		if len(t.Subitems) >= store.MaxSubitems {
			return t, store.ErrTooManySubitems
		}
		t.Subitems = append(t.Subitems, store.Subitem{ID: b.nextID(s.now()), Title: title})
		return t, nil
	})
}

func (s *Space) UpdateSubitem(ctx context.Context, u store.User, id int64, p store.SubPatch) (store.Todo, error) {
	if p.Title != nil {
		title, err := store.CleanTitle(*p.Title)
		if err != nil {
			return store.Todo{}, err
		}
		p.Title = &title
	}
	return s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, i, err := b.withSubitem(id)
		if err != nil {
			return t, err
		}
		set(&t.Subitems[i].Title, p.Title)
		set(&t.Subitems[i].Done, p.Done)
		return t, nil
	})
}

func (s *Space) DeleteSubitem(ctx context.Context, u store.User, id int64) (store.Todo, error) {
	return s.edit(ctx, u, func(b *book) (store.Record, error) {
		t, i, err := b.withSubitem(id)
		if err != nil {
			return t, err
		}
		t.Subitems = slices.Delete(t.Subitems, i, i+1)
		return t, nil
	})
}
