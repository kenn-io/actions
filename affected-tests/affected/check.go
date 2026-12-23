package affected

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

// Outcome compares a plan with a run that executed every test.
type Outcome struct {
	// Failed are all tests that failed for good.
	Failed []string
	// Missed are the failed ones in packages the plan would have skipped.
	Missed []string
	// Selected and Skipped are summed package test times.
	Selected, Skipped time.Duration
}

// Check reads go test -json events, possibly from several runs in a row. A test
// that failed and then passed on a rerun counts as passed.
func Check(plan VariantPlan, events io.Reader) (Outcome, error) {
	type key struct{ pkg, test string }
	last := map[key]string{}
	// explained marks a package whose current run has a failed test. Without
	// one, a package failure stands: no rerun can clear it.
	explained := map[string]bool{}
	broken := map[string]bool{}
	var out Outcome
	scan := bufio.NewScanner(events)
	scan.Buffer(nil, 64<<20)
	for scan.Scan() {
		var e struct {
			Action, Package, Test string
			Elapsed               float64
		}
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return Outcome{}, fmt.Errorf("parse test event: %w", err)
		}
		if e.Action != "pass" && e.Action != "fail" {
			continue
		}
		failed := e.Action == "fail"
		if e.Test != "" {
			last[key{e.Package, e.Test}] = e.Action
			explained[e.Package] = explained[e.Package] || failed
			continue
		}
		if failed && !explained[e.Package] {
			broken[e.Package] = true
		}
		delete(explained, e.Package)
		d := time.Duration(e.Elapsed * float64(time.Second))
		if slices.Contains(plan.Skipped, e.Package) {
			out.Skipped += d
		} else {
			out.Selected += d
		}
	}
	if err := scan.Err(); err != nil {
		return Outcome{}, fmt.Errorf("read test events: %w", err)
	}
	fail := func(pkg, name string) {
		out.Failed = append(out.Failed, name)
		if slices.Contains(plan.Skipped, pkg) {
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
