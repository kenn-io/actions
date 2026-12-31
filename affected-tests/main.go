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
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/spf13/pflag"
	"go.kenn.io/actions/affected-tests/affected"
	"go.kenn.io/kit/consolewindow"
)

const usage = `usage:
  affected-tests select [--root DIR] [--config FILE] [--base REV]
  affected-tests check --variant NAME --packages JSON --reports GLOBS [--dir DIR] [--suite NAME --record FILE]`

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
		"select": runSelect, "check": runCheck,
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
	if err := flags.Parse(args); err != nil {
		return err
	}
	selector, err := loadSelector(*root, *config)
	if err != nil {
		return err
	}
	plan := choose(ctx, selector, *root, *base)
	report(os.Stdout, plan)
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		var summary bytes.Buffer
		summarize(&summary, plan)
		if err := appendFile(name, summary.String()); err != nil {
			return err
		}
	}
	if name := os.Getenv("GITHUB_OUTPUT"); name != "" {
		outputs, err := outputs(plan)
		if err != nil {
			return err
		}
		return appendFile(name, outputs)
	}
	return nil
}

// record is what one test job leaves behind, so that a trial can be added up.
type record struct {
	Version         int      `json:"version"`
	Run             string   `json:"run"`
	Attempt         string   `json:"attempt"`
	Commit          string   `json:"commit"`
	Variant         string   `json:"variant"`
	Suite           string   `json:"suite"`
	SelectedSeconds float64  `json:"selected_seconds"`
	SkippedSeconds  float64  `json:"skipped_seconds"`
	Failed          []string `json:"failed"`
	Missed          []string `json:"missed"`
	Incomplete      []string `json:"incomplete"`
	Selected        []string `json:"selected_packages"`
}

func writeRecord(name string, r record) error {
	r.Version = 1
	r.Run, r.Attempt = os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT")
	r.Commit = os.Getenv("GITHUB_SHA")
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o600)
}

// choose falls back to a full run whenever it cannot establish what changed.
func choose(ctx context.Context, s *affected.Selector, root, base string) affected.Plan {
	if base == "" {
		if event := os.Getenv("GITHUB_EVENT_NAME"); event != "pull_request" {
			return s.Full(fmt.Sprintf("event %q always runs every test", event))
		}
		event, err := readEvent(os.Getenv("GITHUB_EVENT_PATH"))
		if err != nil {
			return s.Full(err.Error())
		}
		for _, label := range event.PullRequest.Labels {
			if label.Name == fullLabel {
				return s.Full("the pull request has the " + fullLabel + " label")
			}
		}
		// GitHub checks out a merge of the pull request into its base, so the
		// first parent is exactly the base this run is tested against. A checkout
		// of the pull request's own branch can also be a merge, but not that one.
		head, err := git(ctx, root, "rev-parse", "HEAD^2")
		if err != nil || strings.TrimSpace(head) != event.PullRequest.Head.SHA {
			return s.Full("HEAD is not GitHub's merge of this pull request with both parents fetched")
		}
		message, err := git(ctx, root, "log", "-1", "--format=%B", "HEAD^2")
		if err != nil {
			return s.Full(err.Error())
		}
		for line := range strings.Lines(message) {
			if strings.TrimSpace(line) == fullTrailer {
				return s.Full("the last commit says " + fullTrailer)
			}
		}
		base = "HEAD^1"
	}
	// git names changed files from the top of the repository.
	if prefix, err := git(ctx, root, "rev-parse", "--show-prefix"); err != nil || strings.TrimSpace(prefix) != "" {
		return s.Full("the module is not at the top of its repository")
	}
	out, err := git(ctx, root, "diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--")
	if err != nil {
		return s.Full("cannot compare with the base: " + err.Error())
	}
	return s.Select(strings.FieldsFunc(out, func(r rune) bool { return r == 0 }))
}

type event struct {
	PullRequest struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	} `json:"pull_request"`
}

func readEvent(name string) (event, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return event{}, fmt.Errorf("read the pull request event: %w", err)
	}
	var e event
	if err := json.Unmarshal(data, &e); err != nil {
		return event{}, fmt.Errorf("parse the pull request event: %w", err)
	}
	return e, nil
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := consolewindow.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func headline(plan affected.Plan) string {
	choice := "only the tests this change can affect"
	if plan.All {
		choice = "every test"
	}
	return "Report only: every test still runs. Selection would run " + choice + "."
}

func variants(plan affected.Plan) []string {
	var names []string
	for name := range plan.Variants {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func report(w io.Writer, plan affected.Plan) {
	fmt.Fprintln(w, headline(plan))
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

func summarize(w io.Writer, plan affected.Plan) {
	fmt.Fprintf(w, "### Affected tests\n\n%s\n\n", headline(plan))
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

// maxOutput leaves room for the rest of a Windows command line, which holds at
// most 32,767 characters.
const maxOutput = 30_000

func outputs(plan affected.Plan) (string, error) {
	selected := map[string][]string{}
	for name, v := range plan.Variants {
		selected[name] = []string{}
		for _, p := range v.Selected {
			// The module name in every entry would double the size.
			dir := "."
			if rest, ok := strings.CutPrefix(p.Path, plan.Module+"/"); ok {
				dir = rest
			}
			selected[name] = append(selected[name], dir)
		}
	}
	packages, err := json.Marshal(selected)
	if err != nil {
		return "", err
	}
	if len(packages) > maxOutput {
		return "", fmt.Errorf("the choice takes %d bytes, more than Windows can pass to the check action", len(packages))
	}
	return fmt.Sprintf("packages=%s\n", packages), nil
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
	packages := flags.String("packages", "", "The packages output of select")
	reports := flags.String("reports", "", "go test -json files, one glob per line")
	dir := flags.String("dir", ".", "Directory that relative report globs start from")
	suite := flags.String("suite", "", "Name of this test job in the record")
	recordFile := flags.String("record", "", "File to write the comparison to as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var all map[string][]string
	if err := json.Unmarshal([]byte(*packages), &all); err != nil {
		return fmt.Errorf("parse --packages: %w", err)
	}
	list, ok := all[*variant]
	if !ok {
		return fmt.Errorf("no variant %q in --packages", *variant)
	}
	module, err := affected.ModulePath(*dir)
	if err != nil {
		return err
	}
	for i, d := range list {
		list[i] = path.Join(module, d)
	}
	files, missing, err := expandReports(*dir, *reports)
	if err != nil {
		return err
	}
	// A job that fails to compile its tests leaves no report. It must not look
	// like a run without failures.
	total := affected.Outcome{Incomplete: missing}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		o, err := affected.Check(list, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		total.Failed = append(total.Failed, o.Failed...)
		total.Missed = append(total.Missed, o.Missed...)
		total.Incomplete = append(total.Incomplete, o.Incomplete...)
		total.Selected += o.Selected
		total.Skipped += o.Skipped
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Affected tests, %s: selection would have run %s and skipped %s of test time.\n",
		*variant, total.Selected.Round(1e9), total.Skipped.Round(1e9))
	for _, m := range total.Missed {
		fmt.Printf("::warning title=Selection would have missed a failure::%s\n", m)
		fmt.Fprintf(&text, "- Would have missed a failure: `%s`\n", m)
	}
	for _, name := range total.Incomplete {
		fmt.Printf("::warning title=Affected tests has no complete result::%s\n", name)
		fmt.Fprintf(&text, "- No complete result: `%s`\n", name)
	}
	fmt.Print(text.String())
	if *recordFile != "" {
		if err := writeRecord(*recordFile, record{
			Variant: *variant, Suite: *suite, Selected: list,
			SelectedSeconds: total.Selected.Seconds(), SkippedSeconds: total.Skipped.Seconds(),
			Failed: total.Failed, Missed: total.Missed, Incomplete: total.Incomplete,
		}); err != nil {
			return fmt.Errorf("write record: %w", err)
		}
	}
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		return appendFile(name, text.String()+"\n")
	}
	return nil
}

// expandReports returns the files that match the globs, and a note for each glob
// that matches none.
func expandReports(dir, globs string) (files, missing []string, err error) {
	for line := range strings.Lines(globs) {
		glob := strings.TrimSpace(line)
		if glob == "" {
			continue
		}
		pattern := glob
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(dir, pattern)
		}
		matched, err := doublestar.FilepathGlob(pattern)
		if err != nil {
			return nil, nil, fmt.Errorf("report pattern %q: %w", pattern, err)
		}
		if len(matched) == 0 {
			missing = append(missing, "no test report matches "+glob)
		}
		files = append(files, matched...)
	}
	if len(files) == 0 && len(missing) == 0 {
		return nil, nil, errors.New("--reports names no file")
	}
	return files, missing, nil
}
