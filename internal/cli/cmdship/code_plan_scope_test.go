package cmdship

import (
	"strings"
	"testing"
)

// `forge ship code --tasks T-156` used to narrow only the gates: the code-plan prompt still carried the whole spec and breakdown with no hint
// of which tasks to plan, so the host agent was asked for a plan of everything (growila issue 39).
func TestCodePlanScopeNote(t *testing.T) {
	sc, _ := parseTaskScope("T-002, S2")
	note := codePlanScopeNote(sampleTasks, sc)
	for _, want := range []string{"T-002", "T-101", "ONLY"} {
		if !strings.Contains(note, want) {
			t.Errorf("scope note should mention %q:\n%s", want, note)
		}
	}
	for _, dont := range []string{"T-001", "T-003", "T-088"} {
		if strings.Contains(note, dont) {
			t.Errorf("scope note must not list out-of-scope %q:\n%s", dont, note)
		}
	}
}

func TestCodePlanScopeNoteEmptyScopeAddsNothing(t *testing.T) {
	sc, _ := parseTaskScope("")
	if got := codePlanScopeNote(sampleTasks, sc); got != "" {
		t.Errorf("no --tasks must keep the old prompt, got %q", got)
	}
}

func TestCodePlanScopeNoteNoMatchSaysSo(t *testing.T) {
	sc, _ := parseTaskScope("T-999")
	note := codePlanScopeNote(sampleTasks, sc)
	if !strings.Contains(note, "T-999") || !strings.Contains(strings.ToLower(note), "no task") {
		t.Errorf("a scope that matches nothing must say so, got %q", note)
	}
}
