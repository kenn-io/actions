package affected

import (
	"bufio"
	"bytes"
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
// that failed and then passed on a rerun counts as passed. A package outside
// selected counts as skipped, even one the plan never saw.
func Check(selected []string, events io.Reader) (Outcome, error) {
	type key struct{ pkg, test string }
	last := map[key]string{}
	// failed counts named failures in a package's current run, and running holds
	// tests that have not finished. A package failure that no named test
	// explains, or that cut a test off, stands: no rerun can clear it.
	failed := map[string]int{}
	running := map[key]bool{}
	broken := map[string]bool{}
	var out Outcome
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
		if e.Test != "" {
			k := key{e.Package, e.Test}
			switch e.Action {
			case "run":
				running[k] = true
			case "fail", "pass":
				last[k] = e.Action
				if e.Action == "fail" {
					failed[e.Package]++
				}
				delete(running, k)
			case "skip":
				delete(running, k)
			}
			continue
		}
		if e.Action != "pass" && e.Action != "fail" {
			continue
		}
		cutOff := false
		for k := range running {
			if k.pkg == e.Package {
				cutOff = true
				delete(running, k)
			}
		}
		if e.Action == "fail" && (failed[e.Package] == 0 || cutOff) {
			broken[e.Package] = true
		}
		delete(failed, e.Package)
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
