package affected

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"
)

// Outcome compares a plan with a run that executed every test.
type Outcome struct {
	// Failed are all tests that failed for good.
	Failed []string
	// Missed are the failed ones in packages the plan would have skipped.
	Missed []string
	// Incomplete are packages whose report stops before their result, or a note
	// that a report names none, so nothing is known about the rest.
	Incomplete []string
	// Selected and Skipped are summed package test times.
	Selected, Skipped time.Duration
}

// packageRun is one run of a package's tests that has not ended yet.
type packageRun struct {
	failed  map[string]bool
	running map[string]bool
}

// Check reads go test -json events, possibly from several runs in a row. A test
// that failed and then passed in a later run counts as passed. A package outside
// selected counts as skipped, even one the plan never saw.
func Check(selected []string, events io.Reader) (Outcome, error) {
	type key struct{ pkg, test string }
	last := map[key]string{}
	runs := map[string]*packageRun{}
	// broken holds packages with a failure that no named test explains, or that
	// cut a test off. It stands: no rerun can clear it.
	broken, incomplete := map[string]bool{}, map[string]bool{}
	var out Outcome
	seen := false
	scan := bufio.NewScanner(events)
	scan.Buffer(nil, 64<<20)
	for scan.Scan() {
		if len(bytes.TrimSpace(scan.Bytes())) == 0 {
			continue
		}
		var e struct {
			Action, Package, Test string
			Elapsed               float64
		}
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return Outcome{}, fmt.Errorf("parse test event: %w", err)
		}
		if e.Package == "" {
			continue // Build output names no package.
		}
		seen = true
		run := runs[e.Package]
		if e.Action == "start" && run != nil {
			incomplete[e.Package] = true
			run = nil
		}
		if run == nil {
			run = &packageRun{map[string]bool{}, map[string]bool{}}
			runs[e.Package] = run
		}
		if e.Test != "" {
			switch e.Action {
			case "run":
				run.running[e.Test] = true
			case "fail":
				run.failed[e.Test] = true
				last[key{e.Package, e.Test}] = e.Action
				delete(run.running, e.Test)
			case "pass":
				// With -count, a pass does not undo a failure in the same run.
				if !run.failed[e.Test] {
					last[key{e.Package, e.Test}] = e.Action
				}
				delete(run.running, e.Test)
			case "skip":
				delete(run.running, e.Test)
			}
			continue
		}
		if e.Action != "pass" && e.Action != "fail" && e.Action != "skip" {
			continue
		}
		if e.Action == "fail" && (len(run.failed) == 0 || len(run.running) > 0) {
			broken[e.Package] = true
		}
		delete(runs, e.Package)
		d := time.Duration(e.Elapsed * float64(time.Second))
		if slices.Contains(selected, e.Package) {
			out.Selected += d
		} else {
			out.Skipped += d
		}
	}
	if err := scan.Err(); err != nil {
		return Outcome{}, fmt.Errorf("read test events: %w", err)
	}
	for pkg := range runs {
		incomplete[pkg] = true
	}
	out.Incomplete = slices.Sorted(maps.Keys(incomplete))
	if !seen {
		// gotestsum creates its report before the tests start.
		out.Incomplete = []string{"empty test report"}
	}
	fail := func(pkg, name string) {
		out.Failed = append(out.Failed, name)
		if !slices.Contains(selected, pkg) {
			out.Missed = append(out.Missed, name)
		}
	}
	for pkg := range broken {
		fail(pkg, pkg)
	}
	for k, action := range last {
		if action == "fail" {
			fail(k.pkg, k.pkg+"."+k.test)
		}
	}
	slices.Sort(out.Failed)
	slices.Sort(out.Missed)
	return out, nil
}
