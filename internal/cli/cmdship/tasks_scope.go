package cmdship

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Task scope (`forge ship --tasks <selector>`).
//
// The task-completion and spec-code-alignment gates used to count EVERY unticked
// line of tasks.md, so a build done in slices (milestones, MVP-0 first) could
// never get a clean `code` checkpoint until the whole list was finished: the
// number of incomplete tasks was the only thing that moved and the gate was
// permanently red for a reason that had nothing to do with the change being
// shipped. A scope narrows the gates to the tasks that belong to this change.
//
// Selector grammar, comma separated, any term matching puts a line in scope:
//
//	S1             a tag: lines containing "[S1]"
//	T-030..T-062   an inclusive id range (numeric part; a letter suffix such as T-088b sorts after T-088)
//	T-037          one id (T-088 does not match T-088b)
//
// An empty selector keeps the old behaviour (every task).
type taskScope struct {
	tags   []string
	ranges []idRange
	ids    map[string]bool
	raw    string
}

type idRange struct{ lo, hi int }

var (
	taskIDRe    = regexp.MustCompile(`(?i)\bT-(\d+)([a-z]?)\b`)
	rangeTermRe = regexp.MustCompile(`(?i)^T-(\d+)\.\.T-(\d+)$`)
	idTermRe    = regexp.MustCompile(`(?i)^T-(\d+)([a-z]?)$`)
	tagTermRe   = regexp.MustCompile(`^\[?([A-Za-z][A-Za-z0-9_-]*)\]?$`)
)

// parseTaskScope parses a selector. It returns an error for a term it does not understand
// rather than ignoring it: a typo that silently widened or emptied the scope would make the gate lie.
func parseTaskScope(sel string) (taskScope, error) {
	s := taskScope{ids: map[string]bool{}, raw: strings.TrimSpace(sel)}
	if s.raw == "" {
		return s, nil
	}
	for _, term := range strings.Split(s.raw, ",") {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		switch {
		case rangeTermRe.MatchString(term):
			m := rangeTermRe.FindStringSubmatch(term)
			lo, _ := strconv.Atoi(m[1])
			hi, _ := strconv.Atoi(m[2])
			if lo > hi {
				return s, fmt.Errorf("task scope %q: range start is after its end", term)
			}
			s.ranges = append(s.ranges, idRange{lo, hi})
		case idTermRe.MatchString(term):
			s.ids[strings.ToUpper(term)] = true
		case tagTermRe.MatchString(term):
			s.tags = append(s.tags, "["+tagTermRe.FindStringSubmatch(term)[1]+"]")
		default:
			return s, fmt.Errorf("task scope %q: expected a tag (S1), an id (T-037) or a range (T-030..T-062)", term)
		}
	}
	return s, nil
}

func (s taskScope) empty() bool { return s.raw == "" }

// includes reports whether a tasks.md line is in scope.
func (s taskScope) includes(line string) bool {
	if s.empty() {
		return true
	}
	for _, t := range s.tags {
		if strings.Contains(line, t) {
			return true
		}
	}
	m := taskIDRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	if s.ids[strings.ToUpper("T-"+m[1]+m[2])] {
		return true
	}
	n, _ := strconv.Atoi(m[1])
	for _, r := range s.ranges {
		if n >= r.lo && n <= r.hi {
			return true
		}
	}
	return false
}

// countTasks returns how many task lines are in scope and how many of those are unticked.
// A [post-push] task is skipped: it can only happen after the push that follows the gate.
func countTasks(content string, scope taskScope) (inScope, incomplete int) {
	for _, raw := range strings.Split(content, "\n") {
		l := strings.TrimSpace(raw)
		open := strings.HasPrefix(l, "- [ ]") || strings.HasPrefix(l, "* [ ]")
		done := strings.HasPrefix(l, "- [x]") || strings.HasPrefix(l, "- [X]") || strings.HasPrefix(l, "* [x]") || strings.HasPrefix(l, "* [X]")
		if !open && !done {
			continue
		}
		if !scope.includes(l) {
			continue
		}
		if open && strings.Contains(strings.ToLower(l), "[post-push]") {
			continue
		}
		inScope++
		if open {
			incomplete++
		}
	}
	return inScope, incomplete
}
