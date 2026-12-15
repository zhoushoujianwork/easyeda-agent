package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Agents often guess a command name or put a command under the wrong group
// (`easyeda sch route` instead of `easyeda pcb route`). A bare "unknown
// command" costs a failed call plus a round of --help reads; naming the closest
// real commands lets the next call succeed. Suggestions are hints only: the
// command still fails, so nothing unexecuted is mistaken for success.

const maxCommandSuggestions = 5

// unknownCommandError reports an unknown subcommand under cmd together with the
// closest real commands: misspelled siblings first, then commands of the same
// (or nearly the same) name in other groups.
func unknownCommandError(cmd *cobra.Command, arg string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "unknown command %q for %q", arg, cmd.CommandPath())
	if paths := commandSuggestions(cmd, arg); len(paths) > 0 {
		b.WriteString("\n\nDid you mean this?")
		for _, p := range paths {
			b.WriteString("\n\t" + p)
		}
	}
	fmt.Fprintf(&b, "\n\nRun '%s --help' to list its commands.", cmd.CommandPath())
	return fmt.Errorf("%s", b.String())
}

func commandSuggestions(cmd *cobra.Command, arg string) []string {
	if arg == "" || strings.HasPrefix(arg, "-") {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		if !seen[path] && len(out) < maxCommandSuggestions {
			seen[path] = true
			out = append(out, path)
		}
	}
	// Siblings: edit distance ≤ 2, or the guess is a prefix of a real name
	// (`rout` → `route`, `routability`), or the command lists it in SuggestFor.
	lower := strings.ToLower(arg)
	type hit struct {
		path string
		dist int
	}
	var siblings []hit
	for _, child := range cmd.Commands() {
		if !child.IsAvailableCommand() {
			continue
		}
		best := -1
		for _, name := range append([]string{child.Name()}, child.Aliases...) {
			name = strings.ToLower(name)
			d := editDistance(lower, name)
			if d > 1 && len(lower) >= 3 && strings.HasPrefix(name, lower) {
				d = 1
			}
			if best < 0 || d < best {
				best = d
			}
		}
		for _, alt := range child.SuggestFor {
			if strings.EqualFold(alt, arg) {
				best = 0
			}
		}
		if best <= 2 {
			siblings = append(siblings, hit{child.CommandPath(), best})
		}
	}
	sortHits := func(hits []hit) {
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].dist != hits[j].dist {
				return hits[i].dist < hits[j].dist
			}
			if len(hits[i].path) != len(hits[j].path) {
				return len(hits[i].path) < len(hits[j].path)
			}
			return hits[i].path < hits[j].path
		})
	}
	sortHits(siblings)
	for _, h := range siblings {
		add(h.path)
	}
	// Elsewhere in the tree: exact name or alias first, then near misses.
	var hits []hit
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, child := range c.Commands() {
			if !child.IsAvailableCommand() {
				continue
			}
			best := -1
			for _, name := range append([]string{child.Name()}, child.Aliases...) {
				d := editDistance(lower, strings.ToLower(name))
				if best < 0 || d < best {
					best = d
				}
			}
			if best == 0 || (best == 1 && len(arg) >= 4) {
				hits = append(hits, hit{child.CommandPath(), best})
			}
			walk(child)
		}
	}
	walk(cmd.Root())
	sortHits(hits)
	for _, h := range hits {
		add(h.path)
	}
	return out
}

// flagSuggestionHint appends the closest real flags to an "unknown flag" error.
func flagSuggestionHint(c *cobra.Command, err error) error {
	const prefix = "unknown flag: --"
	msg := err.Error()
	if !strings.HasPrefix(msg, prefix) {
		return err
	}
	name := strings.TrimPrefix(msg, prefix)
	if i := strings.IndexAny(name, "= "); i >= 0 {
		name = name[:i]
	}
	type hit struct {
		name string
		dist int
	}
	var hits []hit
	seen := map[string]bool{}
	visit := func(f *pflag.Flag) {
		if f.Hidden || seen[f.Name] {
			return
		}
		seen[f.Name] = true
		d := editDistance(strings.ToLower(name), strings.ToLower(f.Name))
		prefixMatch := len(name) >= 3 && (strings.HasPrefix(f.Name, name) || strings.HasPrefix(name, f.Name))
		if d <= 2 || prefixMatch {
			if prefixMatch && d > 2 {
				d = 2
			}
			hits = append(hits, hit{f.Name, d})
		}
	}
	c.LocalFlags().VisitAll(visit)
	c.InheritedFlags().VisitAll(visit)
	if len(hits) == 0 {
		return fmt.Errorf("%w (run '%s --help' to list its flags)", err, c.CommandPath())
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].dist != hits[j].dist {
			return hits[i].dist < hits[j].dist
		}
		return hits[i].name < hits[j].name
	})
	if len(hits) > 3 {
		hits = hits[:3]
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = "--" + h.name
	}
	return fmt.Errorf("%w (did you mean %s? run '%s --help' to list its flags)", err, strings.Join(names, ", "), c.CommandPath())
}

// editDistance is the Levenshtein distance between a and b (byte-wise; command
// and flag names are ASCII).
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
