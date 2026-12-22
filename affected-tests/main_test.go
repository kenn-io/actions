package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func event(t *testing.T, name, payload string) {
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
		"pull request compares with its own base": {"pull_request", `{"pull_request": {"labels": [{"name": "bug"}]}}`, "change a", false},
		"label":            {"pull_request", `{"pull_request": {"labels": [{"name": "full-tests"}]}}`, "change a", true},
		"commit trailer":   {"pull_request", `{}`, "change a\n\nFull-Tests: true", true},
		"unreadable event": {"pull_request", `{`, "change a", true},
		"push to main":     {"push", `{}`, "change a", true},
		"merge queue":      {"merge_group", `{}`, "change a", true},
		"manual run":       {"workflow_dispatch", `{}`, "change a", true},
	} {
		t.Run(name, func(t *testing.T) {
			root := pullRequest(t, tc.message)
			event(t, tc.event, tc.payload)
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
	event(t, "pull_request", `{}`)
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
	got, err := expandReports(dir, "out/**/*.json\n\n  missing/*.json\n"+other+"\n")
	require.NoError(t, err)
	assert.ElementsMatch(t, names, got)
}

func TestAuditFailsWithoutLogs(t *testing.T) {
	root := pullRequest(t, "change a")
	args := []string{"--root", root, "--variant", "linux"}
	require.ErrorContains(t, runAudit(t.Context(), append(args, t.TempDir())), "no logs")

	logs := t.TempDir()
	log := filepath.Join(logs, "a.1.tl")
	require.NoError(t, os.WriteFile(log, []byte("# test log\nopen x.go\n"), 0o600))
	require.NoError(t, runAudit(t.Context(), append(args, logs)))

	require.NoError(t, os.WriteFile(log, []byte("# test log\nopen ../b/x.go\n"), 0o600))
	assert.ErrorContains(t, runAudit(t.Context(), append(args, logs)), "1 packages read files")
}

func TestCustomConfigurationChangeRunsEverything(t *testing.T) {
	root := pullRequest(t, "change a")
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", "custom.json"),
		[]byte(`{"variants": [{"name": "linux", "goos": "linux"}], "ignore": ["a/custom.json"]}`), 0o600))
	s, err := loadSelector(root, "./a/custom.json")
	require.NoError(t, err)
	assert.True(t, s.Select([]string{"a/custom.json"}).All)
}

func TestRecordsAddUp(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "report.json")
	require.NoError(t, os.WriteFile(report, []byte(`{"Action":"fail","Package":"m/b","Test":"TestB"}
{"Action":"fail","Package":"m/b","Elapsed":30}
{"Action":"fail","Package":"m/a","Test":"TestA"}
{"Action":"fail","Package":"m/a","Elapsed":90}
`), 0o600))
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("GITHUB_RUN_ATTEMPT", "1")
	cache := t.TempDir()
	created := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
	for i, run := range []string{"7", "8"} {
		t.Setenv("GITHUB_RUN_ID", run)
		file := filepath.Join(dir, run+".json")
		require.NoError(t, runCheck(t.Context(), []string{
			"--variant", "linux", "--skipped", `{"linux": ["m/b"]}`, "--reports", report, "--suite", "unit", "--record", file,
		}))
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		f, err := z.Create("record.json")
		require.NoError(t, err)
		_, err = f.Write(data)
		require.NoError(t, err)
		require.NoError(t, z.Close())
		a := artifact{ID: int64(i), CreatedAt: created.AddDate(0, 0, i)}
		require.NoError(t, os.WriteFile(filepath.Join(cache, cacheName(a)), archive.Bytes(), 0o600))
	}
	records, err := cachedRecords(cache, created)
	require.NoError(t, err)

	var out strings.Builder
	total(&out, records)
	assert.Equal(t, `2 runs, 2 test jobs
Selection would have run 75% of 4 minutes of test time
4 failures, of which selection would have missed 1 different ones
  m/b.TestB: run 7 attempt 1, unit; run 8 attempt 1, unit
`, out.String())

	records, err = cachedRecords(cache, created.AddDate(0, 0, 1))
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "8", records[0].Run)
}

func TestReportOnlyNeverLetsCallersSkip(t *testing.T) {
	plan := affected.Plan{Variants: map[string]affected.VariantPlan{"linux": {
		Selected: []affected.Package{{Path: "m/a", Why: "changed"}}, Skipped: []string{"m/b"},
	}}}
	for _, reportOnly := range []bool{true, false} {
		text, err := outputs(plan, reportOnly)
		require.NoError(t, err)
		values := map[string]string{}
		for line := range strings.Lines(text) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			values[k] = v
		}
		assert.Equal(t, reportOnly, values["all"] == "true")
		var skipped map[string][]string
		require.NoError(t, json.Unmarshal([]byte(values["skipped"]), &skipped))
		assert.Equal(t, map[string][]string{"linux": {"m/b"}}, skipped)
	}
}
