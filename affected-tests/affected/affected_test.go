package affected

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testConfig = `{
  "variants": [
    {"name": "linux", "goos": "linux", "tags": ["fancy"], "cgo": true},
    {"name": "windows", "goos": "windows", "cgo": true}
  ],
  "ignore": ["docs/**", "*.md", "assets/**"],
  "full": ["scripts/ci.sh"],
  "inputs": {
    "e2e": {"packages": ["cmd/app"]},
    "lint": {"files": ["**/*.go", "schema/*.sql"]}
  }
}`

var module = map[string]string{
	"go.mod":                       "module example.com/m\n\ngo 1.27\n",
	"base/base.go":                 "package base\n",
	"base/base_test.go":            "package base\n",
	"base/testdata/in.txt":         "x",
	"mid/mid.go":                   "package mid\n\nimport _ \"example.com/m/base\"\n",
	"mid/mid_test.go":              "package mid\n",
	"cmd/app/main.go":              "package main\n\nimport _ \"example.com/m/mid\"\n\nfunc main() {}\n",
	"helper/helper.go":             "package helper\n\nimport _ \"example.com/m/helper/deep\"\n",
	"helper/deep/deep.go":          "package deep\n",
	"user/user.go":                 "package user\n",
	"user/user_test.go":            "package user_test\n\nimport _ \"example.com/m/helper\"\n",
	"assets/assets.go":             "package assets\n\nimport _ \"embed\"\n\n//go:embed page.html all:dist\nvar Page string\n",
	"assets/assets_test.go":        "package assets\n",
	"assets/page.html":             "x",
	"tagged/fancy.go":              "//go:build fancy\n\npackage tagged\n\nimport _ \"example.com/m/base\"\n",
	"tagged/plain.go":              "//go:build !fancy\n\npackage tagged\n",
	"tagged/tagged_test.go":        "package tagged\n",
	"win/win_windows.go":           "package win\n",
	"win/win_windows_test.go":      "package win\n",
	"mac/mac_darwin.go":            "package mac\n",
	"e2e/e2e_test.go":              "package e2e\n",
	"left/left.go":                 "package left\n\nimport _ \"example.com/m/gone\"\n",
	"left/left_test.go":            "package left\n",
	"lint/lint_test.go":            "package lint\n",
	"migrate/migrate.go":           "package migrate\n",
	"migrate/migrate_test.go":      "package migrate\n",
	"migrate/sql/0001_init.sql":    "x",
	"tools/go.mod":                 "module example.com/tools\n",
	"tools/tool.go":                "package tools\n",
	"docs/guide.md":                "x",
	"schema/schema.sql":            "x",
	"web/app.ts":                   "x",
	"base/testdata/sample/code.go": "package broken(\n",
}

func newSelector(t *testing.T, config string) *Selector {
	t.Helper()
	return selectorFor(t, module, config)
}

func selectorFor(t *testing.T, files map[string]string, config string) *Selector {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		name = filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
		require.NoError(t, os.WriteFile(name, []byte(text), 0o600))
	}
	c, err := ParseConfig([]byte(config))
	require.NoError(t, err)
	s, err := NewSelector(root, c)
	require.NoError(t, err)
	return s
}

func selected(p Plan, variant string) string {
	var names []string
	for _, s := range p.Variants[variant].Selected {
		names = append(names, strings.TrimPrefix(s.Path, "example.com/m/"))
	}
	return strings.Join(names, " ")
}

func TestSelect(t *testing.T) {
	s := newSelector(t, testConfig)
	for name, tc := range map[string]struct {
		files          []string
		linux, windows string
	}{
		"no change":                             {nil, "", ""},
		"source reaches importers and commands": {[]string{"base/base.go"}, "base e2e lint mid tagged", "base e2e lint mid"},
		"test file stays in its package":        {[]string{"mid/mid_test.go"}, "lint mid", "lint mid"},
		"testdata stays in its package":         {[]string{"base/testdata/in.txt"}, "base", "base"},
		"Go file in testdata":                   {[]string{"base/testdata/sample/code.go"}, "base lint", "base lint"},
		"helper imported only by tests":         {[]string{"helper/deep/deep.go"}, "lint user", "lint user"},
		"embedded file":                         {[]string{"assets/page.html"}, "assets", "assets"},
		"deleted file in an embedded directory": {[]string{"assets/dist/.gone"}, "assets", "assets"},
		"source for another system":             {[]string{"win/win_windows.go"}, "lint", "lint win"},
		"migration beside its package":          {[]string{"migrate/sql/0002_new.sql"}, "migrate", "migrate"},
		"ignored":                               {[]string{"docs/guide.md", "README.md"}, "", ""},
		"declared input":                        {[]string{"schema/schema.sql"}, "lint", "lint"},
		"removed package":                       {[]string{"unused/unused.go"}, "lint", "lint"},
		"removed package still imported":        {[]string{"gone/gone.go"}, "left lint", "left lint"},
	} {
		t.Run(name, func(t *testing.T) {
			p := s.Select(tc.files)
			require.False(t, p.All, p.Reasons)
			assert.Equal(t, tc.linux, selected(p, "linux"))
			assert.Equal(t, tc.windows, selected(p, "windows"))
			for _, v := range p.Variants {
				for _, pkg := range v.Selected {
					assert.NotEmpty(t, pkg.Why, pkg.Path)
				}
			}
		})
	}
}

func TestSelectRunsEverythingWhenUnsure(t *testing.T) {
	s := newSelector(t, testConfig)
	for _, file := range []string{
		"go.mod", "go.sum", "tools/go.mod", "vendor/x/x.go", ".github/workflows/ci.yml", "mise.toml", "Makefile",
		".github/affected-tests.json", "scripts/ci.sh", "web/app.ts", "Dockerfile",
		"tools/deleted.txt", "scripts/new.sh", "mac/mac_darwin.go", "tools/testdata.json",
	} {
		t.Run(file, func(t *testing.T) {
			p := s.Select([]string{"docs/guide.md", file})
			assert.True(t, p.All)
			require.Len(t, p.Reasons, 1)
			assert.Contains(t, p.Reasons[0], file)
			assert.Equal(t, "assets base e2e left lint mid migrate tagged user", selected(p, "linux"))
			assert.Empty(t, p.Variants["linux"].Skipped)
		})
	}
}

func TestSelectUsesCPUFeaturesOfTheTargetArchitecture(t *testing.T) {
	s := selectorFor(t, map[string]string{
		"go.mod":          "module example.com/m\n",
		"arm/arm.go":      "package arm\n",
		"amd/amd.go":      "package amd\n",
		"use/use.go":      "package use\n",
		"use/arm.go":      "//go:build arm64.v8.0\n\npackage use\n\nimport _ \"example.com/m/arm\"\n",
		"use/amd.go":      "//go:build amd64.v1\n\npackage use\n\nimport _ \"example.com/m/amd\"\n",
		"use/use_test.go": "package use\n",
	}, `{"variants": [
		{"name": "arm", "goos": "linux", "goarch": "arm64"}, {"name": "amd", "goos": "linux", "goarch": "amd64"}]}`)

	p := s.Select([]string{"arm/arm.go"})
	assert.Equal(t, "use", selected(p, "arm"))
	assert.Empty(t, selected(p, "amd"))
	p = s.Select([]string{"amd/amd.go"})
	assert.Empty(t, selected(p, "arm"))
	assert.Equal(t, "use", selected(p, "amd"))
}

func TestSelectFindsImportersOfAPackageRemovedFromOneBuild(t *testing.T) {
	// The change deleted lib/lib_linux.go and cmd/tool/tool_linux.go.
	s := selectorFor(t, map[string]string{
		"go.mod":                   "module example.com/m\n",
		"lib/lib_windows.go":       "package lib\n",
		"use/use.go":               "package use\n\nimport _ \"example.com/m/lib\"\n",
		"use/use_test.go":          "package use\n",
		"cmd/tool/tool_windows.go": "package main\n",
		"e2e/e2e_test.go":          "package e2e\n",
		"other/other_test.go":      "package other\n",
	}, `{"variants": [{"name": "linux", "goos": "linux"}, {"name": "windows", "goos": "windows"}],
		"inputs": {"e2e": {"packages": ["cmd/tool"]}}}`)
	assert.Equal(t, "use", selected(s.Select([]string{"lib/lib_linux.go"}), "linux"))
	assert.Equal(t, "e2e", selected(s.Select([]string{"cmd/tool/tool_linux.go"}), "linux"))
}

func TestSelectRunsTheTopLevelPackageBesideDeclaredReaders(t *testing.T) {
	s := selectorFor(t, map[string]string{
		"go.mod":              "module example.com/m\n",
		"root_test.go":        "package m\n",
		"reader/r_test.go":    "package reader\n",
		"other/other_test.go": "package other\n",
	}, `{"variants": [{"name": "linux", "goos": "linux"}],
		"inputs": {"reader": {"files": ["testdata/shared.json", "schema.json"]}}}`)
	for _, file := range []string{"testdata/shared.json", "schema.json"} {
		p := s.Select([]string{file})
		assert.False(t, p.All)
		assert.Equal(t, "example.com/m reader", selected(p, "linux"), file)
	}
	assert.True(t, s.Select([]string{"testdata/undeclared.json"}).All)
}

func TestRejectsConfigurationThatWouldHideTests(t *testing.T) {
	for name, config := range map[string]string{
		"unknown field":     `{"variants": [{"name": "a", "goos": "linux"}], "ignored": ["docs/**"]}`,
		"no variants":       `{}`,
		"duplicate variant": `{"variants": [{"name": "a", "goos": "linux"}, {"name": "a", "goos": "windows"}]}`,
		"bad pattern":       `{"variants": [{"name": "a", "goos": "linux"}], "full": ["[a"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConfig([]byte(config))
			assert.Error(t, err)
		})
	}

	c, err := ParseConfig([]byte(`{"variants": [{"name": "a", "goos": "linux"}], "inputs": {"renamed": {"files": ["x"]}}}`))
	require.NoError(t, err)
	s := newSelector(t, testConfig)
	_, err = NewSelector(s.root, c)
	assert.ErrorContains(t, err, `"renamed" matches no package`)
}

func TestAuditFindsUndeclaredReads(t *testing.T) {
	s := newSelector(t, testConfig)
	missed, err := s.Audit("linux", []Read{
		{"base", "base/testdata/in.txt"},    // own testdata
		{"mid", "base/base.go"},             // an import
		{"mid", "web/app.ts"},               // nobody owns it, so it runs everything
		{"lint", "schema/schema.sql"},       // declared
		{"user", "schema/schema.sql"},       // declared for another package only
		{"user", "base/base.go"},            // unrelated source
		{"base", "migrate/sql/" + NewEntry}, // lists another package's directory
		{"win", "docs/guide.md"},            // not part of this variant
	})
	require.NoError(t, err)
	assert.Equal(t, []MissedRead{
		{"base", []string{"migrate/sql/" + NewEntry}},
		{"user", []string{"base/base.go", "schema/schema.sql"}},
	}, missed)

	_, err = s.Audit("typo", nil)
	assert.ErrorContains(t, err, `no variant "typo"`)
}

func TestReadsFromLogs(t *testing.T) {
	s := newSelector(t, testConfig)
	root := s.root
	logs := t.TempDir()
	testlog := filepath.Join(logs, "a.tl")
	require.NoError(t, os.WriteFile(testlog, []byte("# test log\ngetenv HOME\nopen testdata/in.txt\nopen testdata/missing\nopen "+
		filepath.Join(root, "docs")+"\nchdir "+filepath.Join(root, "mid")+"\nopen ../schema/schema.sql\nopen "+filepath.Join(logs, "a.tl")+"\n"), 0o600))
	reads, err := ReadsFromTestlog(root, "base", testlog)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Read{{"base", "base/testdata/in.txt"}, {"base", "docs/" + NewEntry}, {"base", "schema/schema.sql"}}, reads)

	strace := filepath.Join(logs, "a.st")
	require.NoError(t, os.WriteFile(strace, []byte(
		`12 openat(AT_FDCWD<`+root+`/e2e>, "../web/app.ts", O_RDONLY|O_CLOEXEC) = 3<`+root+"/web/app.ts>\n"+
			`12 openat(AT_FDCWD<`+root+`>, "nope", O_RDONLY) = -1 ENOENT (No such file or directory)`+"\n"+
			`13 execve("/usr/bin/git", ["git", "status"], 0x1 /* 9 vars */) = 0`+"\n"+
			`13 openat(AT_FDCWD<`+root+`>, "docs/guide.md", O_RDONLY) = 3<`+root+"/docs/guide.md>\n"+
			`12 <... openat resumed>) = 4<`+root+"/schema/schema.sql>\n"), 0o600))
	reads, err = ReadsFromStrace(root, "e2e", strace)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Read{{"e2e", "web/app.ts"}, {"e2e", "schema/schema.sql"}}, reads)
}

func TestCheck(t *testing.T) {
	plan := VariantPlan{Skipped: []string{"m/skipped", "m/flaky"}}
	out, err := Check(plan, strings.NewReader(`{"Action":"fail","Package":"m/skipped","Test":"TestReal"}
{"Action":"fail","Package":"m/skipped","Elapsed":2.5}
{"Action":"fail","Package":"m/flaky","Test":"TestFlaky"}
{"Action":"fail","Package":"m/flaky","Elapsed":1}
{"Action":"pass","Package":"m/flaky","Test":"TestFlaky"}
{"Action":"pass","Package":"m/flaky","Elapsed":1}
{"Action":"fail","Package":"m/run","Test":"TestKnown"}
{"Action":"fail","Package":"m/run","Elapsed":4}
`))
	require.NoError(t, err)
	assert.Equal(t, Outcome{Failed: []string{"m/run.TestKnown", "m/skipped.TestReal"}, Missed: []string{"m/skipped.TestReal"}, Selected: 4 * time.Second, Skipped: 4500 * time.Millisecond}, out)

	_, err = Check(plan, strings.NewReader("not json\n"))
	assert.Error(t, err)
}
