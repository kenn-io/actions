package affected

import (
	"bufio"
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
	// Selected and Skipped are summed package test times.
	Selected, Skipped time.Duration
}

// Check reads go test -json events. A test that failed and then passed on a
// rerun counts as passed.
func Check(plan VariantPlan, events io.Reader) (Outcome, error) {
	type key struct{ pkg, test string }
	last := map[key]string{}
	var out Outcome
	scan := bufio.NewScanner(events)
	scan.Buffer(nil, 64<<20)
	for scan.Scan() {
		var e struct {
			Action, Package, Test, ImportPath string
			Elapsed                           float64
		}
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return Outcome{}, fmt.Errorf("parse test event: %w", err)
		}
		switch e.Action {
		case "pass", "fail":
			last[key{e.Package, e.Test}] = e.Action
			if e.Test != "" {
				continue
			}
			d := time.Duration(e.Elapsed * float64(time.Second))
			if slices.Contains(plan.Skipped, e.Package) {
				out.Skipped += d
			} else {
				out.Selected += d
			}
		}
	}
	if err := scan.Err(); err != nil {
		return Outcome{}, fmt.Errorf("read test events: %w", err)
	}
	for k, action := range last {
		if action != "fail" {
			continue
		}
		name := k.pkg
		if k.test != "" {
			name += "." + k.test
		} else if slices.ContainsFunc(slices.Collect(maps.Keys(last)), func(t key) bool {
			return t.pkg == k.pkg && t.test != "" && last[t] == "fail"
		}) {
			continue // The package failed because of a test counted on its own.
		}
		out.Failed = append(out.Failed, name)
		if slices.Contains(plan.Skipped, k.pkg) {
			out.Missed = append(out.Missed, name)
		}
	}
	slices.Sort(out.Failed)
	slices.Sort(out.Missed)
	return out, nil
}
