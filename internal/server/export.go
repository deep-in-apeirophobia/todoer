package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/deep-in-apeirophobia/todoer/internal/store"
)

type exported struct {
	List string `json:"list"` // today, inbox or past
	store.Todo
	SourceRef string `json:"source_ref"`
}

// export answers with everything the account has, deleted todos aside, as a
// file to keep.
func (s *server) export(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format != "json" && format != "csv" {
		writeError(w, store.Invalid("format must be json or csv"))
		return
	}
	c, err := s.caller(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, release, err := s.withTodos(r.Context(), c)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	recs, err := c.todos.Export(r.Context(), c.User)
	release()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	today := s.Store.Today(c.User)
	out := []exported{}
	for _, rec := range recs {
		if rec.DeletedAt != nil {
			continue
		}
		e := exported{List: "past", Todo: rec.Todo, SourceRef: rec.SourceRef}
		if rec.Day == "" {
			e.List = store.Inbox
		} else if rec.Day >= today {
			e.List = store.Today
		}
		out = append(out, e)
	}

	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="todoer-%s.%s"`, today, format))
	if format == "json" {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		enc.Encode(map[string]any{"account": c.DID, "exported_at": s.Store.Now().UTC().Truncate(time.Second), "todos": out})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Write([]byte("\xef\xbb\xbf")) // Excel reads the file as UTF-8 only with this
	cw := csv.NewWriter(w)
	cw.Write([]string{"list", "day", "title", "done", "urgent", "keep", "deadline", "project", "subitems", "notes",
		"source", "source_url", "added_by", "created_at", "done_at", "agent_goahead"})
	for _, t := range out {
		var steps []string
		for _, sub := range t.Subitems {
			box := "[ ] "
			if sub.Done {
				box = "[x] "
			}
			steps = append(steps, box+sub.Title)
		}
		doneAt := ""
		if t.DoneAt != nil {
			doneAt = t.DoneAt.UTC().Format(time.RFC3339)
		}
		cw.Write([]string{t.List, string(t.Day), cell(t.Title), strconv.FormatBool(t.Done), strconv.FormatBool(t.Urgent),
			strconv.FormatBool(t.Keep), string(t.Deadline), cell(t.Project), strings.Join(steps, "\n"), cell(t.Notes),
			cell(t.Source), t.SourceURL, cell(t.AddedBy), t.CreatedAt.UTC().Format(time.RFC3339), doneAt, strconv.FormatBool(t.AgentGoAhead)})
	}
	cw.Flush()
}

// cell keeps a spreadsheet from taking text for a formula. Titles and notes
// can come from strangers.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
