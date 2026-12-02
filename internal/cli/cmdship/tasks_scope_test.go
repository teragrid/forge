package cmdship

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleTasks = `# Tasks
- [x] T-001: [P1][S1] done and in slice 1
- [ ] T-002: [P1][S1] open and in slice 1
- [ ] T-003: [P2] open, not in a slice
- [x] T-088: [P5][S1] http contract
- [ ] T-088b: [P5][S1] static test
- [ ] T-090: [P9] later [post-push]
- [ ] T-101: [P9][S2] second slice
`

func TestParseTaskScope(t *testing.T) {
	for _, bad := range []string{"T-9..T-3", "weird term!", "T-1..", "S 1"} {
		if _, err := parseTaskScope(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	for _, ok := range []string{"", "S1", "[S1]", "T-037", "T-030..T-062", "S1, T-101", "t-5"} {
		if _, err := parseTaskScope(ok); err != nil {
			t.Errorf("%q should parse: %v", ok, err)
		}
	}
}

func TestCountTasks(t *testing.T) {
	cases := []struct {
		sel          string
		inScope, inc int
	}{
		{"", 6, 4},   // everything; the [post-push] task is not counted
		{"S1", 4, 2}, // T-001, T-002, T-088, T-088b
		{"S2", 1, 1},
		{"T-001..T-003", 3, 2},
		{"T-088", 1, 0}, // exact id: T-088b is a different task
		{"T-088b", 1, 1},
		{"S1,T-101", 5, 3}, // union
		{"T-500", 0, 0},    // matches nothing
	}
	for _, c := range cases {
		sc, err := parseTaskScope(c.sel)
		if err != nil {
			t.Fatal(err)
		}
		in, inc := countTasks(sampleTasks, sc)
		if in != c.inScope || inc != c.inc {
			t.Errorf("scope %q: got in=%d incomplete=%d, want in=%d incomplete=%d", c.sel, in, inc, c.inScope, c.inc)
		}
	}
}

func scopedGateRoot(t *testing.T, tasks string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, ".forge", "specs", "feat")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"tasks.md": tasks, "spec.md": "# spec\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestTaskCompletionGateHonoursScope(t *testing.T) {
	root := scopedGateRoot(t, "- [x] T-001: [S1] a\n- [ ] T-050: [S2] later\n")
	run := func(scope string) HookResult {
		return taskCompletionGate.Handler(HookContext{Root: root, SpecName: "feat", TaskScope: scope, Result: &Checkpoint{Name: "Code", Status: "pass"}})
	}
	if r := run(""); r.Verdict != VerdictFail {
		t.Fatalf("no scope: want fail, got %+v", r)
	}
	if r := run("S1"); r.Verdict != VerdictPass {
		t.Fatalf("S1 is fully ticked: want pass, got %+v", r)
	}
	if r := run("S2"); r.Verdict != VerdictFail || !strings.Contains(r.Message, "S2") {
		t.Fatalf("S2 has an open task: want fail naming the scope, got %+v", r)
	}
	if r := run("S9"); r.Verdict != VerdictFail || !strings.Contains(r.Message, "matches no task") {
		t.Fatalf("an empty scope must not pass vacuously, got %+v", r)
	}
	if r := run("bad scope!"); r.Verdict != VerdictFail {
		t.Fatalf("a bad selector must fail, got %+v", r)
	}
}

func TestAlignmentAuditHonoursScope(t *testing.T) {
	root := scopedGateRoot(t, "- [x] T-001: [S1] a\n- [ ] T-050: [S2] later\n")
	if res := auditSpecVsCodeScoped(root, "", "feat", "S1"); res.HasBlockingGaps() {
		t.Fatalf("S1 is done: %+v", res.Gaps)
	}
	if res := auditSpecVsCodeScoped(root, "", "feat", ""); !res.HasBlockingGaps() {
		t.Fatal("no scope still blocks on the open S2 task")
	}
	if res := auditSpecVsCodeScoped(root, "", "feat", "S2"); !res.HasBlockingGaps() {
		t.Fatal("S2 has an open task")
	}
}
