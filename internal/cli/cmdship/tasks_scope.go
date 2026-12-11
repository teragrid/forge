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
//	T-030..T-062   an inclusive id range (numeric part; a letter suffix such as T-088b sorts after T-088); any
//	               prefix of 1 to 5 letters works the same way (CA-21..CA-29), and both ends must share the prefix
//	T-037          one id (T-088 does not match T-088b); CA-07 and other prefixes too
//
// An empty selector keeps the old behaviour (every task).
type taskScope struct {
	tags   []string
	ranges []idRange
	ids    map[string]bool
	raw    string
}

type idRange struct {
	prefix string
	lo, hi int
}

var (
	taskIDRe    = regexp.MustCompile(`\b([A-Za-z]{1,5})-(\d+)([a-z]?)\b`)
	rangeTermRe = regexp.MustCompile(`^([A-Za-z]{1,5})-(\d+)\.\.([A-Za-z]{1,5})-(\d+)$`)
	idTermRe    = regexp.MustCompile(`^([A-Za-z]{1,5})-(\d+)([a-z]?)$`)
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
			if !strings.EqualFold(m[1], m[3]) {
				return s, fmt.Errorf("task scope %q: both ends of a range need the same prefix", term)
			}
			lo, _ := strconv.Atoi(m[2])
			hi, _ := strconv.Atoi(m[4])
			if lo > hi {
				return s, fmt.Errorf("task scope %q: range start is after its end", term)
			}
			s.ranges = append(s.ranges, idRange{strings.ToUpper(m[1]), lo, hi})
		case idTermRe.MatchString(term):
			m := idTermRe.FindStringSubmatch(term)
			s.ids[strings.ToUpper(m[1])+"-"+m[2]+strings.ToUpper(m[3])] = true
		case tagTermRe.MatchString(term):
			s.tags = append(s.tags, "["+tagTermRe.FindStringSubmatch(term)[1]+"]")
		default:
			return s, fmt.Errorf("task scope %q: expected a tag (S1), an id (T-037, CA-07) or a range (T-030..T-062)", term)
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
	// the line's own id is the first id-shaped token after the checkbox
	m := taskIDRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	prefix := strings.ToUpper(m[1])
	if s.ids[prefix+"-"+m[2]+strings.ToUpper(m[3])] {
		return true
	}
	n, _ := strconv.Atoi(m[2])
	for _, r := range s.ranges {
		if prefix == r.prefix && n >= r.lo && n <= r.hi {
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

// codePlanScopeNote is the instruction added to the code-plan prompt when --tasks narrows the run: it lists the in-scope task lines and tells the
// planner to cover only those. Without it the prompt carried the whole spec and breakdown and the plan was asked for everything (growila issue 39).
// An empty scope returns "" so a run without --tasks is unchanged.
func codePlanScopeNote(tasksMD string, scope taskScope) string {
	if scope.empty() {
		return ""
	}
	var lines []string
	for _, raw := range strings.Split(tasksMD, "\n") {
		l := strings.TrimSpace(raw)
		if !(strings.HasPrefix(l, "- [") || strings.HasPrefix(l, "* [")) {
			continue
		}
		if scope.includes(l) {
			lines = append(lines, l)
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Scope (--tasks %s): plan ONLY the tasks below. The spec and breakdown that follow are background; do not plan any other task.\n", scope.raw)
	if len(lines) == 0 {
		fmt.Fprintf(&sb, "No task in tasks.md matches this scope. Say so and plan nothing.\n")
	}
	for _, l := range lines {
		sb.WriteString(l + "\n")
	}
	sb.WriteString("\n")
	return sb.String()
}
