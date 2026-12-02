package cmdship

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	run := func(args ...string) {
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	write(t, root, "src/app.ts", "export const a = 1;\n")
	run("add", "-A")
	run("commit", "-q", "-m", "init")
	return root
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func codeCtx(root string) HookContext {
	return HookContext{Root: root, SpecName: "feat", CheckpointName: "code", Result: &Checkpoint{Name: "Code", Status: "ok"}}
}

func TestSecurityGateScansHandWrittenDiff(t *testing.T) {
	root := gitRepo(t)
	// no notes file and no change: nothing verified, and it says so
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictUnknown {
		t.Fatalf("no change: want unverified, got %+v", r)
	}
	// a clean change is now VERIFIED, not unverified
	write(t, root, "src/app.ts", "export const a = 1;\nexport const b = 2;\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictPass {
		t.Fatalf("clean diff: want pass, got %+v", r)
	}
	// a secret in a modified tracked file
	write(t, root, "src/app.ts", "export const a = 1;\nconst key = 'sk-or-v1-0123456789abcdef0123456789abcdef';\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictFail || !strings.Contains(r.Message, "src/app.ts") {
		t.Fatalf("secret in modified file: want fail naming the file, got %+v", r)
	}
	// a secret in a brand-new untracked file
	write(t, root, "src/app.ts", "export const a = 1;\n")
	write(t, root, "src/db.ts", "const url = 'postgres://app:hunter2hunter2@db.example.com/x';\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictFail || !strings.Contains(r.Message, "connection string") {
		t.Fatalf("secret in untracked file: want fail, got %+v", r)
	}
}

func TestSecurityGateIgnoresFixturesAndAmbientFiles(t *testing.T) {
	root := gitRepo(t)
	write(t, root, "src/redact.test.ts", "const fake = 'sk-or-v1-0123456789abcdef0123456789abcdef';\n")
	write(t, root, "tests/fixtures/key.ts", "const fake = 'AKIAABCDEFGHIJKLMNOP';\n")
	write(t, root, "docs/notes.md", "-----BEGIN RSA PRIVATE KEY-----\n")
	write(t, root, ".forge/x.ts", "const p = 'ghp_0123456789012345678901234567890123456789';\n")
	write(t, root, "src/ok.ts", "export const ok = true;\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictPass {
		t.Fatalf("fixtures and ambient files must not fail the gate: %+v", r)
	}
}

func TestSecurityGateWorkflowFilesAreScanned(t *testing.T) {
	root := gitRepo(t)
	write(t, root, ".github/workflows/x.yml", "env:\n  AWS: AKIAABCDEFGHIJKLMNOP\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictFail {
		t.Fatalf("a key pasted into a workflow must fail: %+v", r)
	}
}

func TestSecurityGateOutsideGitStaysUnverified(t *testing.T) {
	r := securityHygieneGate.Handler(codeCtx(t.TempDir()))
	if r.Verdict != VerdictUnknown {
		t.Fatalf("not a repo: want unverified, got %+v", r)
	}
}

func TestSelfReviewScansDiffAtCodeCheckpoint(t *testing.T) {
	root := gitRepo(t)
	write(t, root, "src/new.ts", "export const x = 1;\n")
	if r := selfReviewGate.Handler(codeCtx(root)); r.Verdict != VerdictPass {
		t.Fatalf("clean new file: want pass, got %+v", r)
	}
	write(t, root, "src/new.ts", "export const x = '<fill me>';\n")
	if r := selfReviewGate.Handler(codeCtx(root)); r.Verdict != VerdictFail {
		t.Fatalf("unfilled placeholder: want fail, got %+v", r)
	}
	// other checkpoints keep the old behaviour: no artefact, nothing scanned
	ctx := codeCtx(root)
	ctx.CheckpointName = "spec"
	if r := selfReviewGate.Handler(ctx); r.Verdict != VerdictUnknown {
		t.Fatalf("spec checkpoint without spec.md: want unverified, got %+v", r)
	}
}

func TestNotesFileStillTakesPrecedence(t *testing.T) {
	root := gitRepo(t)
	write(t, root, ".forge/specs/feat/impl-notes.md", "uses password = hunter2\n")
	write(t, root, "src/clean.ts", "export const c = 1;\n")
	if r := securityHygieneGate.Handler(codeCtx(root)); r.Verdict != VerdictFail || !strings.Contains(r.Message, "impl-notes.md") {
		t.Fatalf("notes file must still be scanned first: %+v", r)
	}
}

// --base (growila issue 14): work already committed on a branch is seen by the code checkpoint and the diff scan.
func TestBaseRefSeesCommittedWork(t *testing.T) {
	root := gitRepo(t)
	run := func(args ...string) {
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("branch", "-M", "main")
	run("checkout", "-q", "-b", "feat/x")
	write(t, root, "src/key.ts", "const k = 'sk-or-v1-0123456789abcdef0123456789abcdef';\n")
	write(t, root, "src/more.ts", "export const m = 1;\n")
	run("add", "-A")
	run("commit", "-q", "-m", "work")

	// clean working tree: without a base nothing is seen, which is the old behaviour (issue 14)
	if n := countChangedSourceFiles(root); n != 0 {
		t.Fatalf("clean tree without --base: want 0, got %d", n)
	}
	n, known := sourceChangesSince(root, "main")
	if !known || n != 2 {
		t.Fatalf("--base main: want 2 known, got %d known=%v", n, known)
	}
	if _, known := sourceChangesSince(root, "no-such-ref"); known {
		t.Fatal("an unknown base must be reported as unknown, never as zero changes")
	}
	// the diff scan covers the committed work too, so a key committed on the branch is still found
	ctx := codeCtx(root)
	if r := securityHygieneGate.Handler(ctx); r.Verdict != VerdictUnknown {
		t.Fatalf("without --base the committed key is not scanned: want unverified, got %+v", r)
	}
	ctx.BaseRef = "main"
	if r := securityHygieneGate.Handler(ctx); r.Verdict != VerdictFail || !strings.Contains(r.Message, "src/key.ts") {
		t.Fatalf("with --base main the committed key must fail the gate, got %+v", r)
	}
}
