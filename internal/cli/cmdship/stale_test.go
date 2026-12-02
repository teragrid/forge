package cmdship

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func staleRoot(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, ".forge", "specs", "feat")
	if err := os.MkdirAll(filepath.Join(dir, ".checkpoints"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func put(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointStaleFollowsSpecHash(t *testing.T) {
	root, dir := staleRoot(t)
	put(t, dir, "spec.md", "# spec v1\n")
	put(t, dir, ".checkpoints/arch.md", "# Arch checkpoint\n\nStatus: ok\nSpec-SHA: "+specSHA(root, "feat")+"\n\nbody\n")
	if checkpointStale(root, "feat", "arch") {
		t.Fatal("a record made against the current spec is not stale")
	}
	put(t, dir, "spec.md", "# spec v2, changed\n")
	if !checkpointStale(root, "feat", "arch") {
		t.Fatal("the spec changed after the record: stale")
	}
	if checkpointStale(root, "feat", "spec") {
		t.Fatal("the spec checkpoint itself is never stale")
	}
}

func TestRecordWithoutHashIsNeverCalledStale(t *testing.T) {
	root, dir := staleRoot(t)
	put(t, dir, "spec.md", "# spec\n")
	put(t, dir, ".checkpoints/arch.md", "# Arch checkpoint\n\nStatus: ok\n\nbody (written by an older forge)\n")
	if checkpointStale(root, "feat", "arch") {
		t.Fatal("forge cannot know: no hash, no stale claim")
	}
}

func TestRedoMovesArtefactsAsideAndKeepsThem(t *testing.T) {
	root, dir := staleRoot(t)
	put(t, dir, "spec.md", "# spec\n")
	put(t, dir, "tasks.md", "- [x] T-1: done\n- [ ] T-2: open\n")
	put(t, dir, "breakdown.md", "breakdown\n")
	put(t, dir, ".checkpoints/breakdown.md", "# Breakdown checkpoint\n\nStatus: ok\n")
	put(t, dir, "arch.md", "arch stays\n")

	moved, err := redoCheckpoints(root, "feat", []string{"breakdown"})
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 3 {
		t.Fatalf("want breakdown.md, tasks.md and the record moved, got %v", moved)
	}
	for _, f := range []string{"tasks.md", "breakdown.md", ".checkpoints/breakdown.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s should have been moved aside", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "arch.md")); err != nil {
		t.Error("arch.md must not be touched by --redo breakdown")
	}
	// the ticked task list survives in the backup folder
	var found string
	_ = filepath.Walk(filepath.Join(dir, ".redo"), func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Name() == "tasks.md" {
			found = p
		}
		return nil
	})
	data, err := os.ReadFile(found)
	if err != nil || !strings.Contains(string(data), "- [x] T-1: done") {
		t.Fatalf("tasks.md with its ticks must be recoverable from .redo, got %q (%v)", found, err)
	}
}

func TestRedoRefusesUnknownCheckpointAndMissingFeature(t *testing.T) {
	root, _ := staleRoot(t)
	if _, err := redoCheckpoints(root, "feat", []string{"spec"}); err == nil {
		t.Error("spec is not a downstream checkpoint")
	}
	if _, err := redoCheckpoints(root, "", []string{"arch"}); err == nil {
		t.Error("--redo needs a feature")
	}
}
