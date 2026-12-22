package affected

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Read is a repository file that a package's tests opened.
type Read struct {
	Dir  string // package directory
	File string // slash-separated path from the module root
}

// MissedRead is a read that selection does not know about: a change to File
// alone would skip the tests that read it.
type MissedRead struct {
	Dir   string
	Files []string
}

// Audit replays every read as a one-file change and returns the packages whose
// tests that change would have skipped.
func (s *Selector) Audit(variant string, reads []Read) ([]MissedRead, error) {
	if !slices.ContainsFunc(s.graphs, func(g *graph) bool { return g.variant.Name == variant }) {
		return nil, fmt.Errorf("no variant %q in the configuration", variant)
	}
	byFile := map[string][]string{}
	for _, r := range reads {
		byFile[r.File] = append(byFile[r.File], r.Dir)
	}
	missed := map[string][]string{}
	for file, dirs := range byFile {
		plan := s.Select([]string{file})
		if plan.All {
			continue
		}
		skipped := plan.Variants[variant].Skipped
		for _, dir := range dirs {
			for _, g := range s.graphs {
				if g.variant.Name == variant && slices.Contains(skipped, g.importPath(dir)) && !slices.Contains(missed[dir], file) {
					missed[dir] = append(missed[dir], file)
				}
			}
		}
	}
	var out []MissedRead
	for _, dir := range slices.Sorted(maps.Keys(missed)) {
		slices.Sort(missed[dir])
		out = append(out, MissedRead{dir, missed[dir]})
	}
	return out, nil
}

// NewEntry stands for a file that could appear in a directory a test lists.
const NewEntry = "affected-tests-new-entry"

// ReadsFromTestlog returns the module files in a log written by a test binary's
// -test.testlogfile flag, which records what the test process itself opens.
func ReadsFromTestlog(root, dir, logPath string) ([]Read, error) {
	f, err := os.Open(logPath)
	if err != nil {
		return nil, fmt.Errorf("open test log: %w", err)
	}
	defer f.Close()
	cwd := filepath.Join(root, filepath.FromSlash(dir))
	seen := map[Read]bool{}
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		op, name, ok := strings.Cut(scan.Text(), " ")
		if !ok {
			continue
		}
		switch op {
		case "chdir":
			cwd = name
		case "open":
			if !filepath.IsAbs(name) {
				name = filepath.Join(cwd, name)
			}
			addRead(seen, root, dir, name)
		}
	}
	if err := scan.Err(); err != nil {
		return nil, fmt.Errorf("read test log: %w", err)
	}
	return slices.Collect(maps.Keys(seen)), nil
}

var (
	// straceOpen matches a successful openat whose result strace -y resolved.
	straceOpen = regexp.MustCompile(`^(\d+) .*= \d+<([^>]*)>$`)
	straceExec = regexp.MustCompile(`^(\d+) execve\("([^"]*)"`)
)

// ReadsFromStrace returns the module files in a log written by
// strace -f -y -e trace=openat,execve, which also covers child processes. It
// leaves out files git opens, because git rereads the whole checkout to refresh
// its index whenever a test runs the go command.
func ReadsFromStrace(root, dir, logPath string) ([]Read, error) {
	f, err := os.Open(logPath)
	if err != nil {
		return nil, fmt.Errorf("open strace log: %w", err)
	}
	defer f.Close()
	seen := map[Read]bool{}
	isGit := map[string]bool{}
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		if m := straceExec.FindStringSubmatch(scan.Text()); m != nil {
			isGit[m[1]] = path.Base(m[2]) == "git"
		} else if m := straceOpen.FindStringSubmatch(scan.Text()); m != nil && !isGit[m[1]] {
			addRead(seen, root, dir, m[2])
		}
	}
	if err := scan.Err(); err != nil {
		return nil, fmt.Errorf("read strace log: %w", err)
	}
	return slices.Collect(maps.Keys(seen)), nil
}

func addRead(seen map[Read]bool, root, dir, name string) {
	rel, err := filepath.Rel(root, name)
	if err != nil || !filepath.IsLocal(rel) {
		return
	}
	rel = filepath.ToSlash(rel)
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return
	}
	info, err := os.Stat(name)
	if err != nil {
		return // The test created and removed it.
	}
	if info.IsDir() {
		rel = path.Join(rel, NewEntry)
	}
	seen[Read{dir, rel}] = true
}
