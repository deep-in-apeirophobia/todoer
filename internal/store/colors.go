package store

import (
	"cmp"
	"slices"
)

// ProjectColor is what a backend knows about a project.
type ProjectColor struct {
	Name  string
	Color int   // 1 to Colors, 0 if it has none yet
	Last  int64 // its latest todo that is not deleted, 0 if there is none
}

// ProjectColors is every project, deleted todos included.
type ProjectColors []ProjectColor

// Pick returns the project's color. One without gets the color that the fewest
// projects in use have.
func (ps *ProjectColors) Pick(name string) int {
	i := slices.IndexFunc(*ps, func(p ProjectColor) bool { return p.Name == name })
	if i >= 0 && (*ps)[i].Color > 0 {
		return (*ps)[i].Color
	}
	var used [Colors]int
	for _, p := range *ps {
		if p.Color > 0 && p.Last > 0 {
			used[(p.Color-1)%Colors]++
		}
	}
	color := slices.Index(used[:], slices.Min(used[:])) + 1
	if i >= 0 {
		(*ps)[i].Color = color
	}
	return color
}

// InUse lists the projects that have todos, most recent first.
func (ps ProjectColors) InUse() []Project {
	ps = slices.DeleteFunc(slices.Clone(ps), func(p ProjectColor) bool { return p.Last == 0 })
	slices.SortFunc(ps, func(x, y ProjectColor) int { return cmp.Compare(y.Last, x.Last) })
	out := []Project{}
	for _, p := range ps[:min(len(ps), 100)] {
		out = append(out, Project{Name: p.Name, Color: (max(p.Color, 1) - 1) % Colors})
	}
	return out
}
