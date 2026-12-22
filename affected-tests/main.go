// Command affected-tests picks the Go packages whose tests a pull request can
// affect, and checks that choice against runs of every test.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/spf13/pflag"
	"go.kenn.io/actions/affected-tests/affected"
)

const usage = `usage:
  affected-tests select [--root DIR] [--config FILE] [--base REV] [--report-only]
  affected-tests check --variant NAME --skipped JSON --reports GLOBS [--dir DIR] [--suite NAME --record FILE]
  affected-tests gather --repo OWNER/NAME --since YYYY-MM-DD DIR
  affected-tests audit --variant NAME [--root DIR] [--config FILE] LOG_DIR`

// fullLabel on a pull request, or fullTrailer in its last commit message,
// runs every test.
const (
	fullLabel   = "full-tests"
	fullTrailer = "Full-Tests: true"
)

func main() { os.Exit(run()) }

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	commands := map[string]func(context.Context, []string) error{
		"select": runSelect, "check": runCheck, "gather": runGather, "audit": runAudit,
	}
	command, ok := commands[args[0]]
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err := command(ctx, args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func loadSelector(root, config string) (*affected.Selector, error) {
	data, err := os.ReadFile(filepath.Join(root, config))
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	c, err := affected.ParseConfig(data)
	if err != nil {
		return nil, err
	}
	// A different choice of tests must itself be tested in full.
	c.Full = append(c.Full, filepath.ToSlash(filepath.Clean(config)))
	return affected.NewSelector(root, c)
}

func runSelect(ctx context.Context, args []string) error {
	flags := pflag.NewFlagSet("select", pflag.ContinueOnError)
	root := flags.String("root", ".", "Module root of the checkout under test")
	config := flags.String("config", ".github/affected-tests.json", "Configuration file, relative to the root")
	base := flags.String("base", "", "Revision to compare with HEAD; by default the first parent of a pull request's merge commit")
	reportOnly := flags.Bool("report-only", false, "Run everything and only report the choice")
	if err := flags.Parse(args); err != nil {
		return err
	}
	selector, err := loadSelector(*root, *config)
	if err != nil {
		return err
	}
	plan := choose(ctx, selector, *root, *base)
	report(os.Stdout, plan, *reportOnly)
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		var summary bytes.Buffer
		summarize(&summary, plan, *reportOnly)
		if err := appendFile(name, summary.String()); err != nil {
			return err
		}
	}
	if name := os.Getenv("GITHUB_OUTPUT"); name != "" {
		outputs, err := outputs(plan, *reportOnly)
		if err != nil {
			return err
		}
		return appendFile(name, outputs)
	}
	return nil
}

// choose falls back to a full run whenever it cannot establish what changed.
func choose(ctx context.Context, s *affected.Selector, root, base string) affected.Plan {
	if base == "" {
		if event := os.Getenv("GITHUB_EVENT_NAME"); event != "pull_request" {
			return s.Full(fmt.Sprintf("event %q always runs every test", event))
		}
		labeled, err := hasFullLabel(os.Getenv("GITHUB_EVENT_PATH"))
		if err != nil {
			return s.Full(err.Error())
		}
		if labeled {
			return s.Full("the pull request has the " + fullLabel + " label")
		}
		// GitHub checks out a merge of the pull request into its base, so the
		// first parent is exactly the base this run is tested against.
		message, err := git(ctx, root, "log", "-1", "--format=%B", "HEAD^2")
		if err != nil {
			return s.Full("HEAD is not a pull request merge commit with both parents fetched: " + err.Error())
		}
		if slices.Contains(strings.Split(message, "\n"), fullTrailer) {
			return s.Full("the last commit says " + fullTrailer)
		}
		base = "HEAD^1"
	}
	out, err := git(ctx, root, "diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--")
	if err != nil {
		return s.Full("cannot compare with the base: " + err.Error())
	}
	return s.Select(strings.FieldsFunc(out, func(r rune) bool { return r == 0 }))
}

func hasFullLabel(eventPath string) (bool, error) {
	data, err := os.ReadFile(eventPath)
	if err != nil {
		return false, fmt.Errorf("read the pull request event: %w", err)
	}
	var event struct {
		PullRequest struct {
			Labels []struct{ Name string } `json:"labels"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return false, fmt.Errorf("parse the pull request event: %w", err)
	}
	for _, label := range event.PullRequest.Labels {
		if label.Name == fullLabel {
			return true, nil
		}
	}
	return false, nil
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func headline(plan affected.Plan, reportOnly bool) string {
	text := "Running only the tests this change can affect."
	if plan.All {
		text = "Running every test."
	}
	if reportOnly {
		text = "Report only, so every test still runs. Selection would choose: " + strings.ToLower(text[:1]) + text[1:]
	}
	return text
}

func variants(plan affected.Plan) []string {
	var names []string
	for name := range plan.Variants {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func report(w io.Writer, plan affected.Plan, reportOnly bool) {
	fmt.Fprintln(w, headline(plan, reportOnly))
	for _, r := range plan.Reasons {
		fmt.Fprintln(w, "  because", r)
	}
	if len(plan.Files) > 0 {
		fmt.Fprintf(w, "::group::Changed files (%d)\n", len(plan.Files))
		for _, f := range plan.Files {
			fmt.Fprintf(w, "%s: %s\n", f.Path, f.Effect)
		}
		fmt.Fprintln(w, "::endgroup::")
	}
	for _, name := range variants(plan) {
		v := plan.Variants[name]
		fmt.Fprintf(w, "%s: %d of %d packages selected\n", name, len(v.Selected), len(v.Selected)+len(v.Skipped))
		if plan.All {
			continue
		}
		fmt.Fprintf(w, "::group::%s: selected (%d)\n", name, len(v.Selected))
		for _, p := range v.Selected {
			fmt.Fprintf(w, "%s: %s\n", p.Path, p.Why)
		}
		fmt.Fprintf(w, "::endgroup::\n::group::%s: skipped (%d), no changed file reaches them\n", name, len(v.Skipped))
		for _, p := range v.Skipped {
			fmt.Fprintln(w, p)
		}
		fmt.Fprintln(w, "::endgroup::")
	}
}

func summarize(w io.Writer, plan affected.Plan, reportOnly bool) {
	fmt.Fprintf(w, "### Affected tests\n\n%s\n\n", headline(plan, reportOnly))
	for i, r := range plan.Reasons {
		if i == 10 {
			fmt.Fprintf(w, "- and %d more\n", len(plan.Reasons)-i)
			break
		}
		fmt.Fprintf(w, "- %s\n", r)
	}
	fmt.Fprint(w, "\n| Build | Selected | Skipped |\n| --- | ---: | ---: |\n")
	for _, name := range variants(plan) {
		fmt.Fprintf(w, "| %s | %d | %d |\n", name, len(plan.Variants[name].Selected), len(plan.Variants[name].Skipped))
	}
}

func outputs(plan affected.Plan, reportOnly bool) (string, error) {
	selected, skipped := map[string][]string{}, map[string][]string{}
	for name, v := range plan.Variants {
		selected[name] = []string{}
		for _, p := range v.Selected {
			selected[name] = append(selected[name], p.Path)
		}
		skipped[name] = v.Skipped
	}
	packages, err := json.Marshal(selected)
	if err != nil {
		return "", err
	}
	rest, err := json.Marshal(skipped)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("all=%t\npackages=%s\nskipped=%s\n", plan.All || reportOnly, packages, rest), nil
}

func appendFile(name, text string) error {
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

func runCheck(_ context.Context, args []string) error {
	flags := pflag.NewFlagSet("check", pflag.ContinueOnError)
	variant := flags.String("variant", "", "Build configuration the reports came from")
	skipped := flags.String("skipped", "", "The skipped output of select")
	reports := flags.String("reports", "", "go test -json files, one glob per line")
	dir := flags.String("dir", ".", "Directory that relative report globs start from")
	suite := flags.String("suite", "", "Name of this test job in the record")
	recordFile := flags.String("record", "", "File to write the comparison to as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var all map[string][]string
	if err := json.Unmarshal([]byte(*skipped), &all); err != nil {
		return fmt.Errorf("parse --skipped: %w", err)
	}
	list, ok := all[*variant]
	if !ok {
		return fmt.Errorf("no variant %q in --skipped", *variant)
	}
	files, err := expandReports(*dir, *reports)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Println("No test reports match, so there is nothing to compare.")
		return nil
	}
	var total affected.Outcome
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		o, err := affected.Check(affected.VariantPlan{Skipped: list}, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		total.Failed = append(total.Failed, o.Failed...)
		total.Missed = append(total.Missed, o.Missed...)
		total.Selected += o.Selected
		total.Skipped += o.Skipped
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Affected tests, %s: selected packages took %s and skippable packages took %s of test time.\n",
		*variant, total.Selected.Round(1e9), total.Skipped.Round(1e9))
	for _, m := range total.Missed {
		fmt.Printf("::warning title=Selection would have missed a failure::%s\n", m)
		fmt.Fprintf(&text, "- Would have missed a failure: `%s`\n", m)
	}
	fmt.Print(text.String())
	if *recordFile != "" {
		if err := writeRecord(*recordFile, record{
			Variant: *variant, Suite: *suite, SkippedPackages: list,
			SelectedSeconds: total.Selected.Seconds(), SkippedSeconds: total.Skipped.Seconds(),
			Failed: total.Failed, Missed: total.Missed,
		}); err != nil {
			return fmt.Errorf("write record: %w", err)
		}
	}
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		return appendFile(name, text.String()+"\n")
	}
	return nil
}

func expandReports(dir, globs string) ([]string, error) {
	var files []string
	for line := range strings.Lines(globs) {
		pattern := strings.TrimSpace(line)
		if pattern == "" {
			continue
		}
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(dir, pattern)
		}
		matched, err := doublestar.FilepathGlob(pattern)
		if err != nil {
			return nil, fmt.Errorf("report pattern %q: %w", pattern, err)
		}
		files = append(files, matched...)
	}
	return files, nil
}

// runAudit reads logs named <package directory with / as %>.<pid>.tl or .st.
func runAudit(_ context.Context, args []string) error {
	flags := pflag.NewFlagSet("audit", pflag.ContinueOnError)
	root := flags.String("root", ".", "Module root the tests ran in")
	config := flags.String("config", ".github/affected-tests.json", "Configuration file, relative to the root")
	variant := flags.String("variant", "", "Build configuration the tests ran with")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New(usage)
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	selector, err := loadSelector(abs, *config)
	if err != nil {
		return err
	}
	logs, err := filepath.Glob(filepath.Join(flags.Arg(0), "*"))
	if err != nil {
		return err
	}
	if len(logs) == 0 {
		return fmt.Errorf("no logs in %s", flags.Arg(0))
	}
	var reads []affected.Read
	for _, name := range logs {
		// Only the last two dots are ours; a directory name can hold others.
		stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
		stem = strings.TrimSuffix(stem, filepath.Ext(stem))
		dir := strings.ReplaceAll(stem, "%", "/")
		if dir == "ROOT" {
			dir = "."
		}
		parse := affected.ReadsFromTestlog
		if filepath.Ext(name) == ".st" {
			parse = affected.ReadsFromStrace
		}
		r, err := parse(abs, dir, name)
		if err != nil {
			return err
		}
		reads = append(reads, r...)
	}
	missed, err := selector.Audit(*variant, reads)
	if err != nil {
		return err
	}
	for _, m := range missed {
		fmt.Printf("%s: tests read %d files that would not select them\n", m.Dir, len(m.Files))
		for i, f := range m.Files {
			if i == 12 {
				fmt.Printf("  and %d more\n", len(m.Files)-i)
				break
			}
			if listed, ok := strings.CutSuffix(f, affected.NewEntry); ok {
				f = listed + "* (the test lists this directory)"
			}
			fmt.Println("  " + f)
		}
	}
	if len(missed) > 0 {
		return fmt.Errorf("%d packages read files the configuration does not list; add them to inputs", len(missed))
	}
	fmt.Printf("Checked %d reads from %d logs; every one is accounted for\n", len(reads), len(logs))
	return nil
}
