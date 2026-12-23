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
  "ignore": ["docs/**", "**/*.md", "assets/**", "native/**"],
  "full": ["scripts/ci.sh"],
  "inputs": {
    "e2e": {"packages": ["cmd/app"]},
    "lint": {"files": ["**/*.go", "schema/*.sql"]}
  }
}`

var module = map[string]string{
	"go.mod":                                   "module example.com/m\n\ngo 1.27\n",
	"base/base.go":                             "package base\n",
	"base/base_test.go":                        "package base\n",
	"base/testdata/in.md":                      "x",
	"mid/mid.go":                               "package mid\n\nimport _ \"example.com/m/base\"\n",
	"mid/mid_test.go":                          "package mid\n",
	"cmd/app/main.go":                          "package main\n\nimport _ \"example.com/m/mid\"\n\nfunc main() {}\n",
	"helper/helper.go":                         "package helper\n\nimport _ \"example.com/m/helper/deep\"\n",
	"helper/deep/deep.go":                      "package deep\n",
	"user/user.go":                             "package user\n",
	"user/user_test.go":                        "package user_test\n\nimport _ \"example.com/m/helper\"\n",
	"assets/assets.go":                         "package assets\n\nimport _ \"embed\"\n\n//go:embed page.html all:dist\nvar Page string\n",
	"assets/assets_test.go":                    "package assets\n",
	"assets/page.html":                         "x",
	"tagged/fancy.go":                          "//go:build fancy\n\npackage tagged\n\nimport _ \"example.com/m/base\"\n",
	"tagged/plain.go":                          "//go:build !fancy\n\npackage tagged\n",
	"tagged/tagged_test.go":                    "package tagged\n",
	"win/win_windows.go":                       "package win\n",
	"win/win_windows_test.go":                  "package win\n",
	"mac/mac_darwin.go":                        "package mac\n",
	"e2e/e2e_test.go":                          "package e2e\n",
	"left/left.go":                             "package left\n\nimport _ \"example.com/m/gone\"\n",
	"left/left_test.go":                        "package left\n",
	"lint/lint_test.go":                        "package lint\n",
	"migrate/migrate.go":                       "package migrate\n",
	"migrate/migrate_test.go":                  "package migrate\n",
	"migrate/sql/0001_init.sql":                "x",
	"tools/go.mod":                             "module example.com/tools\n",
	"tools/tool.go":                            "package tools\n",
	"docs/guide.md":                            "x",
	"schema/schema.sql":                        "x",
	"web/app.ts":                               "x",
	"base/testdata/sample/code.go":             "package broken(\n",
	"helper/testdata/seed.json":                "x",
	"helper/testdata/fix/fix.go":               "package fix\n\nimport _ \"example.com/m/fixdep\"\n",
	"fixdep/fixdep.go":                         "package fixdep\n",
	"uses/uses_test.go":                        "package uses\n\nimport _ \"example.com/m/helper/testdata/fix\"\n",
	"everything/all.go":                        "package everything\n\nimport _ \"embed\"\n\n//go:embed all:.\nvar FS string\n",
	"everything/all_test.go":                   "package everything\n",
	"native/native.go":                         "package native\n\nimport \"C\"\n",
	"native/impl.c":                            "x",
	"native/native_test.go":                    "package native\n",
	"helper/testdata/fix/fix_test.go":          "package fix\n",
	"helper/testdata/fix/testdata/nested.json": "x",
	"mixed/_hidden.go":                         "package mixed\n",
	"mixed/mixed.go":                           "package mixed\n",
	"mixed/mixed_test.go":                      "package mixed\n",
	"mixed/slow_test.go":                       "//go:build slow\n\npackage mixed\n",
	"mixed/run.sh":                             "x",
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
		"source reaches importers and commands": {[]string{"base/base.go"}, "base cmd/app e2e lint mid tagged", "base cmd/app e2e lint mid"},
		"test file stays in its package":        {[]string{"mid/mid_test.go"}, "lint mid", "lint mid"},
		"testdata beats ignore":                 {[]string{"base/testdata/in.md"}, "base cmd/app e2e mid tagged", "base cmd/app e2e mid"},
		"testdata of a shared test helper":      {[]string{"helper/testdata/seed.json"}, "helper user", "helper user"},
		"Go file in testdata":                   {[]string{"base/testdata/sample/code.go"}, "base cmd/app e2e lint mid tagged", "base cmd/app e2e lint mid"},
		"package in testdata":                   {[]string{"helper/testdata/fix/fix.go"}, "helper lint user uses", "helper lint user uses"},
		"test file in a testdata package":       {[]string{"helper/testdata/fix/fix_test.go"}, "helper lint user", "helper lint user"},
		"testdata of a testdata package":        {[]string{"helper/testdata/fix/testdata/nested.json"}, "helper user uses", "helper user uses"},
		"removed from a testdata package":       {[]string{"helper/testdata/fix/gone.go"}, "helper lint user uses", "helper lint user uses"},
		"C source beats ignore":                 {[]string{"native/impl.c"}, "native", "native"},
		"import of a package in testdata":       {[]string{"fixdep/fixdep.go"}, "fixdep lint uses", "fixdep lint uses"},
		"helper imported only by tests":         {[]string{"helper/deep/deep.go"}, "helper helper/deep lint user", "helper helper/deep lint user"},
		"embedded file":                         {[]string{"assets/page.html"}, "assets", "assets"},
		"deleted file in an embedded directory": {[]string{"assets/dist/.gone"}, "assets", "assets"},
		"source for another system":             {[]string{"win/win_windows.go"}, "lint", "lint win"},
		"ignored":                               {[]string{"docs/guide.md", "README.md", "mid/notes.md"}, "", ""},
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
		"tools/deleted.txt", "scripts/new.sh", "mac/mac_darwin.go", "tools/tool.go",
		"mixed/run.sh", "mixed/slow_test.go", "mixed/_hidden.go", "migrate/sql/0002_new.sql",
	} {
		t.Run(file, func(t *testing.T) {
			p := s.Select([]string{"docs/guide.md", file})
			assert.True(t, p.All)
			require.Len(t, p.Reasons, 1)
			assert.Contains(t, p.Reasons[0], file)
			assert.Equal(t, "assets base cmd/app e2e everything fixdep helper helper/deep left lint mid migrate mixed native tagged user uses", selected(p, "linux"))
			assert.Empty(t, p.Variants["linux"].Skipped)
		})
	}
}

func TestSelectFollowsDeclaredInputsLikeImports(t *testing.T) {
	s := selectorFor(t, map[string]string{
		"go.mod":              "module example.com/m\n",
		"schema.sql":          "x",
		"dbtest/dbtest.go":    "package dbtest\n",
		"tool/main.go":        "package main\n",
		"user/user_test.go":   "package user\n\nimport _ \"example.com/m/dbtest\"\n",
		"other/other_test.go": "package other\n",
	}, `{"variants": [{"name": "linux", "goos": "linux"}],
		"inputs": {"dbtest": {"files": ["schema.sql"], "packages": ["tool"]}}}`)
	assert.Equal(t, "dbtest user", selected(s.Select([]string{"schema.sql"}), "linux"))
	assert.Equal(t, "dbtest tool user", selected(s.Select([]string{"tool/main.go"}), "linux"))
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
	assert.Equal(t, "arm use", selected(p, "arm"))
	assert.Equal(t, "arm", selected(p, "amd"))
	p = s.Select([]string{"amd/amd.go"})
	assert.Equal(t, "amd", selected(p, "arm"))
	assert.Equal(t, "amd use", selected(p, "amd"))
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

func TestSelectRunsEverythingWithALocalModule(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"replacement": {"go.mod": "module example.com/m\n\nreplace example.com/bridge => \"./bridge\"\n"},
		"workspace":   {"go.mod": "module example.com/m\n", "go.work": "go 1.27\n"},
	} {
		t.Run(name, func(t *testing.T) {
			files["a/a_test.go"] = "package a\n"
			s := selectorFor(t, files, `{"variants": [{"name": "linux", "goos": "linux"}]}`)
			assert.True(t, s.Select([]string{"a/a_test.go"}).All)
		})
	}
}

func TestSelectLeavesNestedModulesOut(t *testing.T) {
	s := selectorFor(t, map[string]string{
		"go.mod":      "module example.com/m\n",
		"sub/go.mod":  "module example.com/m/sub\n",
		"sub/p/p.go":  "package broken(\n",
		"a/a_test.go": "package a\n\nimport _ \"example.com/m/sub/p\"\n",
	}, `{"variants": [{"name": "linux", "goos": "linux"}]}`)
	assert.True(t, s.Select([]string{"sub/p/p.go"}).All)
}

func TestRejectsConfigurationThatWouldHideTests(t *testing.T) {
	for name, config := range map[string]string{
		"unknown field":     `{"variants": [{"name": "a", "goos": "linux"}], "ignored": ["docs/**"]}`,
		"no variants":       `{}`,
		"duplicate variant": `{"variants": [{"name": "a", "goos": "linux"}, {"name": "a", "goos": "windows"}]}`,
		"unknown system":    `{"variants": [{"name": "a", "goos": "windwos"}]}`,
		"unknown processor": `{"variants": [{"name": "a", "goos": "linux", "goarch": "arm"}]}`,
		"bad pattern":       `{"variants": [{"name": "a", "goos": "linux"}], "full": ["[a"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConfig([]byte(config))
			assert.Error(t, err)
		})
	}

	root := newSelector(t, testConfig).root
	for input, want := range map[string]string{
		`"renamed": {"files": ["docs/guide.md"]}`: `"renamed" matches no package`,
		`"base": {"packages": ["renamed"]}`:       `"renamed" matches no package`,
		`"base": {"files": ["docs/moved.md"]}`:    `"docs/moved.md" matches no file`,
		`"{base,renamed}": {}`:                    "list each package on its own",
	} {
		c, err := ParseConfig([]byte(`{"variants": [{"name": "a", "goos": "linux"}], "inputs": {` + input + `}}`))
		require.NoError(t, err)
		_, err = NewSelector(root, c)
		assert.ErrorContains(t, err, want)
	}
}

func TestCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		events string
		want   Outcome
	}{
		"times and failures": {`{"Action":"fail","Package":"m/run","Test":"TestKnown"}
{"Action":"fail","Package":"m/run","Elapsed":4}

{"Action":"fail","Package":"m/skipped","Test":"TestReal"}
{"Action":"fail","Package":"m/skipped","Elapsed":2.5}
`, Outcome{Failed: []string{"m/run.TestKnown", "m/skipped.TestReal"}, Missed: []string{"m/skipped.TestReal"}, Selected: 4 * time.Second, Skipped: 2500 * time.Millisecond}},
		"passed on a rerun": {`{"Action":"run","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"fail","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"fail","Package":"m/skipped"}
{"Action":"run","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"pass","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"pass","Package":"m/skipped"}
`, Outcome{}},
		"failed and passed in one run with -count": {`{"Action":"fail","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"pass","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"fail","Package":"m/skipped"}
`, Outcome{Failed: []string{"m/skipped.TestFlaky"}, Missed: []string{"m/skipped.TestFlaky"}}},
		"empty report": {"\n", Outcome{Incomplete: []string{"empty test report"}}},
		"report with only build output": {`{"ImportPath":"m/skipped","Action":"build-output","Output":"broken"}
`, Outcome{Incomplete: []string{"empty test report"}}},
		"report stops early": {`{"Action":"start","Package":"m/skipped"}
{"Action":"run","Package":"m/skipped","Test":"TestA"}
`, Outcome{Incomplete: []string{"m/skipped"}}},
		"one shard stops early, the next passes": {`{"Action":"start","Package":"m/skipped"}
{"Action":"run","Package":"m/skipped","Test":"TestA"}
{"Action":"start","Package":"m/skipped"}
{"Action":"pass","Package":"m/skipped"}
`, Outcome{Incomplete: []string{"m/skipped"}}},
		"crash in one shard, pass in the next": {`{"Action":"pass","Package":"m/skipped","Test":"TestA"}
{"Action":"fail","Package":"m/skipped"}
{"Action":"pass","Package":"m/skipped","Test":"TestB"}
{"Action":"pass","Package":"m/skipped"}
`, Outcome{Failed: []string{"m/skipped"}, Missed: []string{"m/skipped"}}},
		"crash after a flaky failure": {`{"Action":"run","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"fail","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"run","Package":"m/skipped","Test":"TestCrash"}
{"Action":"fail","Package":"m/skipped"}
{"Action":"pass","Package":"m/skipped","Test":"TestFlaky"}
{"Action":"pass","Package":"m/skipped"}
`, Outcome{Failed: []string{"m/skipped"}, Missed: []string{"m/skipped"}}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := Check([]string{"m/run"}, strings.NewReader(tc.events))
			require.NoError(t, err)
			assert.Equal(t, tc.want, out)
		})
	}

	_, err := Check(nil, strings.NewReader("not json\n"))
	assert.Error(t, err)
}
