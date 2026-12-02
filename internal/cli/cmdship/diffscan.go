package cmdship

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Diff scan for hand-written code (forge ship issue 22).
//
// self-review-gate and security-hygiene-gate used to read only the notes forge's own code step writes
// (impl-notes.md / code-plan.md). When the implementation is written by hand or by another assistant those
// files never exist, so both gates said "UNVERIFIED" on every run and nothing was ever scanned. When there is
// no notes file the gates now scan the lines the change actually ADDS: modified tracked files (git diff against HEAD)
// and new untracked files. Ambient paths (.forge/, docs/, node_modules) and test/fixture files are left out of the
// security scan, because fixtures legitimately contain fake keys.

type addedFile struct {
	Path  string
	Lines []string
}

const maxScanBytes = 1 << 20 // a new file larger than this is skipped (generated or vendored)

// scanOnlyExts are scanned for secrets (a workflow or script is where a key gets pasted) but are not counted as "source" by the code checkpoint.
var scanOnlyExts = map[string]bool{".mjs": true, ".cjs": true, ".yml": true, ".yaml": true, ".toml": true}

var scanExcludedPrefixes = []string{".forge/", "docs/", "growth/", "node_modules/", "vendor/", "dist/", ".next/"}

func ambientPath(p string) bool {
	p = filepath.ToSlash(p)
	for _, pre := range scanExcludedPrefixes {
		if strings.HasPrefix(p, pre) || strings.Contains(p, "/"+pre) {
			return true
		}
	}
	return false
}

func isTestOrFixture(p string) bool {
	p = strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(p)
	return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") || strings.Contains(p, "/test/") || strings.Contains(p, "/tests/") ||
		strings.Contains(p, "/__tests__/") || strings.Contains(p, "/fixtures/") || strings.HasPrefix(p, "tests/") || strings.HasPrefix(p, "test/")
}

func gitOut(root string, args ...string) ([]byte, bool) {
	// git is a fixed binary; args are literals from this file and root is the project directory forge already operates on
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...) //nolint:gosec
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

// changedAddedLines returns, per changed source file, the lines the working tree adds relative to HEAD.
// ok is false when git cannot answer (not a repository, no commits), in which case callers stay UNVERIFIED.
func changedAddedLines(root, baseRef string) (files []addedFile, ok bool) {
	if _, isRepo := gitOut(root, "rev-parse", "--git-dir"); !isRepo {
		return nil, false
	}
	byPath := map[string]*addedFile{}
	order := []string{}
	add := func(path, line string) {
		f, seen := byPath[path]
		if !seen {
			f = &addedFile{Path: path}
			byPath[path] = f
			order = append(order, path)
		}
		f.Lines = append(f.Lines, line)
	}
	// With --base the committed work since that ref is scanned too (merge-base diff against the working tree).
	diffArgs := []string{"diff", "HEAD", "--no-color", "-U0", "--no-ext-diff"}
	if baseRef != "" {
		if mb, okm := gitOut(root, "merge-base", baseRef, "HEAD"); okm && strings.TrimSpace(string(mb)) != "" {
			diffArgs = []string{"diff", strings.TrimSpace(string(mb)), "--no-color", "-U0", "--no-ext-diff"}
		}
	}
	if diff, okd := gitOut(root, diffArgs...); okd {
		cur := ""
		for _, ln := range strings.Split(string(diff), "\n") {
			switch {
			case strings.HasPrefix(ln, "+++ b/"):
				cur = strings.TrimPrefix(ln, "+++ b/")
			case strings.HasPrefix(ln, "+++ "):
				cur = ""
			case cur != "" && strings.HasPrefix(ln, "+") && !strings.HasPrefix(ln, "+++"):
				add(cur, ln[1:])
			}
		}
	} else if _, hasHead := gitOut(root, "rev-parse", "--verify", "HEAD"); !hasHead {
		return nil, false
	}
	if list, okl := gitOut(root, "ls-files", "--others", "--exclude-standard", "-z"); okl {
		for _, p := range strings.Split(string(list), "\x00") {
			if p == "" || byPath[p] != nil {
				continue
			}
			abs := filepath.Join(root, p)
			if st, err := os.Stat(abs); err != nil || st.IsDir() || st.Size() > maxScanBytes {
				continue
			}
			data, err := os.ReadFile(abs)
			if err != nil || bytes.IndexByte(data, 0) >= 0 { // binary
				continue
			}
			for _, ln := range strings.Split(string(data), "\n") {
				add(p, ln)
			}
		}
	}
	for _, p := range order {
		ext := strings.ToLower(filepath.Ext(p))
		if ambientPath(p) || !(sourceLikeExts[ext] || scanOnlyExts[ext]) {
			continue
		}
		files = append(files, *byPath[p])
	}
	return files, true
}

var diffSecretPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"private key block", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"AWS access key id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`)},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`)},
	{"model/API key", regexp.MustCompile(`\bsk-(?:or-v1-|ant-)?[A-Za-z0-9_-]{24,}\b`)},
	{"hard-coded credential", regexp.MustCompile(`(?i)\b(?:password|passwd|secret|api[_-]?key|access[_-]?token|private[_-]?key)\b\s*[:=]\s*["'][^"'\s$<{]{12,}["']`)},
	{"connection string with password", regexp.MustCompile(`\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqp)://[^:\s/@]+:[^@\s${}]{3,}@[^\s'"]+`)},
}

var diffShellPatterns = []string{"shell=True", "os.system(", `exec.Command("sh",`, `exec.Command("bash",`, "child_process.exec(", "execSync(`"}

// scanAddedForSecrets returns the first finding as "file:line: what", or "".
func scanAddedForSecrets(files []addedFile) string {
	for _, f := range files {
		if isTestOrFixture(f.Path) {
			continue
		}
		for i, ln := range f.Lines {
			for _, p := range diffSecretPatterns {
				if p.re.MatchString(ln) {
					return f.Path + ": " + p.name + " (added line " + itoa(i+1) + ")"
				}
			}
			for _, s := range diffShellPatterns {
				if strings.Contains(ln, s) {
					return f.Path + ": shell-injection risk " + s + " (added line " + itoa(i+1) + ")"
				}
			}
		}
	}
	return ""
}

var diffPlaceholderRe = regexp.MustCompile(`<fill[^>]*>|\bTBD\b`)

// scanAddedForPlaceholders returns the first unfilled-placeholder finding, or "".
func scanAddedForPlaceholders(files []addedFile) string {
	for _, f := range files {
		if isTestOrFixture(f.Path) {
			continue
		}
		for i, ln := range f.Lines {
			if m := diffPlaceholderRe.FindString(ln); m != "" {
				return f.Path + ": placeholder " + m + " (added line " + itoa(i+1) + ")"
			}
		}
	}
	return ""
}

func itoa(n int) string { return strconv.Itoa(n) }
