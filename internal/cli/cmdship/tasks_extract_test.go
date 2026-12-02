package cmdship

import (
	"strings"
	"testing"
)

const tableBreakdown = "# Breakdown: x\n\nEffort scale: XS, S, M.\n\n## P0: Prerequisites\n\n| ID | Title | Effort | Depends | Acceptance |\n|---|---|---|---|---|\n| CA-01 | Pin `@langchain/core` versions | S | — | A19 |\n| CA-02 | Start-up guard | XS | CA-01 | A13 |\n\n## P1: Data\n\n| ID | Title | Effort | Depends | Acceptance |\n|---|---|---|---|---|\n| CA-04 | Migration: coach slug | M | — | D1 |\n| T-088b | Static D11 test | XS | — | D11 |\n\n## Effort\n\n| Phase | Hours |\n|---|---|\n| P0 | 6 |\n\n## OpenAPI\n\nNo operations.\n"

func TestExtractTasksFromTablesKeepsIdsPhaseAndEffort(t *testing.T) {
	got := extractTasksMD("x", tableBreakdown)
	want := []string{
		"- [ ] CA-01: [P0] Pin @langchain/core versions (S)",
		"- [ ] CA-02: [P0] Start-up guard (XS)",
		"- [ ] CA-04: [P1] Migration: coach slug (M)",
		"- [ ] T-088b: [P1] Static D11 test (XS)",
	}
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	// section headings and the effort table are not tasks (growila issue 35)
	for _, bad := range []string{"Effort", "OpenAPI", "T-001", "Prerequisites"} {
		if strings.Contains(got, ": "+bad) || strings.Contains(got, bad+"\n") && strings.Contains(got, "T-001") {
			t.Errorf("%q must not become a task:\n%s", bad, got)
		}
	}
	if n := strings.Count(got, "- [ ] "); n != 4 {
		t.Errorf("want 4 tasks, got %d:\n%s", n, got)
	}
}

func TestExtractTasksKeepsTicksOnRegeneration(t *testing.T) {
	prev := "# Tasks: x\n\n- [x] CA-01: old title\n- [ ] CA-02: old\n- [x] CA-99: removed from the breakdown\n"
	got := extractTasksMDKeepingTicks("x", tableBreakdown, prev)
	if !strings.Contains(got, "- [x] CA-01: [P0]") {
		t.Errorf("CA-01 was ticked and must stay ticked:\n%s", got)
	}
	if !strings.Contains(got, "- [ ] CA-02: [P0]") {
		t.Errorf("CA-02 was open and must stay open:\n%s", got)
	}
	if strings.Contains(got, "CA-99") {
		t.Errorf("a task no longer in the breakdown is not resurrected:\n%s", got)
	}
}

func TestExtractTasksFromIdListsAndOldFormats(t *testing.T) {
	list := "## Tasks\n- **CA-10**: Coach resolver\n- [ ] CA-11: Tools\nCA-12. Graph runner\n"
	got := extractTasksMD("x", list)
	for _, w := range []string{"CA-10: Coach resolver", "CA-11: Tools", "CA-12: Graph runner"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	// the old numbered format still works and is renumbered
	old := extractTasksMD("x", "1. First\n2. Second\n")
	if !strings.Contains(old, "- [ ] T-001: First") || !strings.Contains(old, "- [ ] T-002: Second") {
		t.Errorf("numbered fallback broke:\n%s", old)
	}
}

func TestTaskScopeAcceptsAnyShortPrefix(t *testing.T) {
	content := "- [x] CA-21: a\n- [ ] CA-22: b\n- [ ] CA-30: c\n- [x] T-021: other feature id\n"
	cases := []struct {
		sel          string
		inScope, inc int
	}{
		{"CA-21", 1, 0},
		{"CA-21..CA-29", 2, 1}, // T-021 is a different prefix and must not match the range
		{"ca-22", 1, 1},
		{"T-021", 1, 0},
	}
	for _, c := range cases {
		sc, err := parseTaskScope(c.sel)
		if err != nil {
			t.Fatalf("%s: %v", c.sel, err)
		}
		in, inc := countTasks(content, sc)
		if in != c.inScope || inc != c.inc {
			t.Errorf("%s: got in=%d incomplete=%d, want %d/%d", c.sel, in, inc, c.inScope, c.inc)
		}
	}
	if _, err := parseTaskScope("CA-1..T-9"); err == nil {
		t.Error("a range across prefixes must be refused")
	}
}
