package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/actions/affected-tests/affected"
)

// pullRequest builds the merge commit GitHub checks out for a pull request
// whose base branch has moved on, and returns its checkout.
func pullRequest(t *testing.T, message string) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	write := func(name, text string) {
		t.Helper()
		name = filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
		require.NoError(t, os.WriteFile(name, []byte(text), 0o600))
	}
	run("init", "-q", "-b", "main")
	write("go.mod", "module example.com/m\n")
	write(".github/affected-tests.json", `{"variants": [{"name": "linux", "goos": "linux"}]}`)
	for _, name := range []string{"a", "b"} {
		write(name+"/x.go", "package x\n")
		write(name+"/x_test.go", "package x\n")
	}
	run("add", ".")
	run("commit", "-qm", "base")
	run("switch", "-qc", "topic")
	write("a/x.go", "package x\n\nvar A int\n")
	run("commit", "-qam", message)
	run("switch", "-q", "main")
	write("b/x.go", "package x\n\nvar B int\n")
	run("commit", "-qam", "unrelated change on main")
	run("merge", "-q", "--no-ff", "-m", "merge", "topic")
	return root
}

func writeEvent(t *testing.T, name, payload string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "event.json")
	require.NoError(t, os.WriteFile(file, []byte(payload), 0o600))
	t.Setenv("GITHUB_EVENT_NAME", name)
	t.Setenv("GITHUB_EVENT_PATH", file)
}

func TestChoose(t *testing.T) {
	for name, tc := range map[string]struct {
		event, payload, message string
		all                     bool
	}{
		"pull request compares with its own base": {"pull_request", `{"pull_request": {"head": {"sha": "HEAD"}, "labels": [{"name": "bug"}]}}`, "change a", false},
		"label":                   {"pull_request", `{"pull_request": {"head": {"sha": "HEAD"}, "labels": [{"name": "full-tests"}]}}`, "change a", true},
		"commit trailer":          {"pull_request", `{"pull_request": {"head": {"sha": "HEAD"}}}`, "change a\n\nFull-Tests: true\r", true},
		"merge of another commit": {"pull_request", `{"pull_request": {"head": {"sha": "0000"}}}`, "change a", true},
		"unreadable event":        {"pull_request", `{`, "change a", true},
		"push to main":            {"push", `{}`, "change a", true},
		"merge queue":             {"merge_group", `{}`, "change a", true},
		"manual run":              {"workflow_dispatch", `{}`, "change a", true},
	} {
		t.Run(name, func(t *testing.T) {
			root := pullRequest(t, tc.message)
			out, err := exec.CommandContext(t.Context(), "git", "-C", root, "rev-parse", "topic").Output()
			require.NoError(t, err)
			writeEvent(t, tc.event, strings.ReplaceAll(tc.payload, "HEAD", strings.TrimSpace(string(out))))
			s, err := loadSelector(root, ".github/affected-tests.json")
			require.NoError(t, err)

			plan := choose(t.Context(), s, root, "")
			assert.Equal(t, tc.all, plan.All, plan.Reasons)
			if !tc.all {
				assert.Equal(t, []affected.Package{{Path: "example.com/m/a", Why: "changed a/x.go"}}, plan.Variants["linux"].Selected)
				assert.Equal(t, []string{"example.com/m/b"}, plan.Variants["linux"].Skipped)
			}
		})
	}
}

func TestChooseRunsEverythingWithoutAMergeCommit(t *testing.T) {
	root := pullRequest(t, "change a")
	cmd := exec.CommandContext(t.Context(), "git", "-C", root, "checkout", "-q", "topic")
	require.NoError(t, cmd.Run())
	writeEvent(t, "pull_request", `{}`)
	s, err := loadSelector(root, ".github/affected-tests.json")
	require.NoError(t, err)
	assert.True(t, choose(t.Context(), s, root, "").All)
}

func TestExpandReports(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "absolute.json")
	names := []string{filepath.Join(dir, "out", "a b.json"), filepath.Join(dir, "out", "deep", "c.json"), other}
	for _, name := range names {
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
		require.NoError(t, os.WriteFile(name, nil, 0o600))
	}
	got, missing, err := expandReports(dir, "out/**/*.json\n\n  missing/*.json\n"+other+"\n")
	require.NoError(t, err)
	assert.ElementsMatch(t, names, got)
	assert.Equal(t, []string{"no test report matches missing/*.json"}, missing)

	_, _, err = expandReports(dir, "\n")
	assert.Error(t, err)
}

func TestCustomConfigurationChangeRunsEverything(t *testing.T) {
	root := pullRequest(t, "change a")
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "custom.json"),
		[]byte(`{"variants": [{"name": "linux", "goos": "linux"}], "ignore": ["a/custom.json"]}`), 0o600))
	s, err := loadSelector(root, "./a/custom.json")
	require.NoError(t, err)
	assert.True(t, s.Select([]string{"a/custom.json"}).All)
}

func TestOutputsFailWhenWindowsCannotPassThem(t *testing.T) {
	plan := affected.Plan{Variants: map[string]affected.VariantPlan{"linux": {Selected: []affected.Package{{Path: "m/a"}}}}}
	plan.Module = "m"
	plan.Variants["linux"] = affected.VariantPlan{Selected: []affected.Package{{Path: "m"}, {Path: "m/a"}}}
	text, err := outputs(plan)
	require.NoError(t, err)
	assert.Equal(t, "packages={\"linux\":[\".\",\"a\"]}\n", text)

	plan.Variants["linux"].Selected[0].Path = "m/" + strings.Repeat("a", maxOutput)
	_, err = outputs(plan)
	assert.Error(t, err)
}

func TestCheckSavesARecord(t *testing.T) {
	dir := t.TempDir()
	report, file := filepath.Join(dir, "report.json"), filepath.Join(dir, "record.json")
	require.NoError(t, os.WriteFile(report, []byte(`{"Action":"fail","Package":"m/b","Test":"TestB"}
{"Action":"fail","Package":"m/b","Elapsed":30}
{"Action":"fail","Package":"m/a","Test":"TestA"}
{"Action":"fail","Package":"m/a","Elapsed":90}
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module m\n"), 0o600))
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("GITHUB_RUN_ID", "7")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")
	t.Setenv("GITHUB_SHA", "abc")
	require.NoError(t, runCheck(t.Context(), []string{
		"--variant", "linux", "--packages", `{"linux": ["a"]}`, "--dir", dir, "--reports", report, "--suite", "unit", "--record", file,
	}))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.JSONEq(t, `{"version": 1, "run": "7", "attempt": "2", "commit": "abc", "variant": "linux", "suite": "unit",
		"selected_seconds": 90, "skipped_seconds": 30, "failed": ["m/a.TestA", "m/b.TestB"], "missed": ["m/b.TestB"], "incomplete": null,
		"selected_packages": ["m/a"]}`, string(data))

	require.NoError(t, runCheck(t.Context(), []string{
		"--variant", "linux", "--packages", `{"linux": ["a"]}`, "--dir", dir, "--reports", "none/*.json", "--record", file,
	}))
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"incomplete":["no test report matches none/*.json"]`)
}

func TestChooseRunsEverythingForAModuleInASubfolder(t *testing.T) {
	root := pullRequest(t, "change a")
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "go.mod"), []byte("module example.com/a\n"), 0o600))
	s, err := loadSelector(filepath.Join(root, "a"), "../.github/affected-tests.json")
	require.NoError(t, err)
	assert.True(t, choose(t.Context(), s, filepath.Join(root, "a"), "HEAD^1").All)
}
