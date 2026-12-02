package cmdship

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Stale downstream checkpoints (growila issue 4).
//
// arch, test, breakdown and code are generated from spec.md. When the spec changes afterwards, a rerun used to find the old
// artefacts, report "found", and carry on: nothing said that the architecture, tests or tasks no longer matched the spec.
// Each checkpoint record now stores the hash of spec.md it was recorded against ("Spec-SHA"), and a record whose hash differs
// from the current spec.md is STALE: `forge ship status` shows it, a run annotates the checkpoint, and `--redo <name>` moves
// the old artefacts aside (never deletes) so the checkpoint regenerates.

var specSHARe = regexp.MustCompile(`(?m)^Spec-SHA: ([0-9a-f]{64})$`)

// downstreamArtefacts lists the files each downstream checkpoint produces; --redo moves them aside.
var downstreamArtefacts = map[string][]string{
	"arch":      {"arch.md", "adr.md", "openapi.yaml"},
	"test":      {"test.md", "tests.md", "test-stubs.md", "test-artifacts.json"},
	"breakdown": {"breakdown.md", "tasks.md"},
	"code":      {"code-plan.md", "impl-notes.md"},
}

func specSHA(root, slug string) string {
	data, err := os.ReadFile(filepath.Join(root, ".forge", "specs", slug, "spec.md"))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// recordedSpecSHA returns the spec hash stored in a checkpoint record, or "" for a record from an older forge.
func recordedSpecSHA(root, slug, name string) string {
	data, err := os.ReadFile(checkpointRecordPath(root, slug, name))
	if err != nil {
		return ""
	}
	if m := specSHARe.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

// checkpointStale reports whether the checkpoint was recorded against a different spec.md than the current one.
// A record without a hash (older forge) is never reported stale: forge cannot know.
func checkpointStale(root, slug, name string) bool {
	if name == "spec" || slug == "" {
		return false
	}
	rec := recordedSpecSHA(root, slug, name)
	cur := specSHA(root, slug)
	return rec != "" && cur != "" && rec != cur
}

// redoOperationPrefixes maps checkpoint names to the agent-mode operations that produce them.
func redoOperationPrefixes(names []string) []string {
	var out []string
	for _, raw := range names {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "arch":
			out = append(out, "ship:arch:", "arch-parallel-debate")
		case "test":
			out = append(out, "ship:test:")
		case "breakdown":
			out = append(out, "ship:breakdown:")
		case "code":
			out = append(out, "ship:code:")
		}
	}
	return out
}

// redoCheckpoints moves the artefacts and the record of the named checkpoints into .forge/specs/<slug>/.redo/<timestamp>/
// so the next run regenerates them. Nothing is deleted: a tasks.md with ticks can be restored from there.
func redoCheckpoints(root, slug string, names []string) ([]string, error) {
	if slug == "" {
		return nil, fmt.Errorf("--redo needs a feature (-n <slug>)")
	}
	dir := filepath.Join(root, ".forge", "specs", slug)
	backup := filepath.Join(dir, ".redo", time.Now().UTC().Format("20060102T150405Z"))
	var moved []string
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		files, ok := downstreamArtefacts[name]
		if !ok {
			return moved, fmt.Errorf("--redo %q: expected one of arch, test, breakdown, code", raw)
		}
		files = append(append([]string{}, files...), filepath.Join(".checkpoints", name+".md"))
		for _, f := range files {
			src := filepath.Join(dir, f)
			if _, err := os.Stat(src); err != nil {
				continue
			}
			dst := filepath.Join(backup, f)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return moved, err
			}
			if err := os.Rename(src, dst); err != nil {
				return moved, err
			}
			moved = append(moved, f)
		}
	}
	return moved, nil
}
