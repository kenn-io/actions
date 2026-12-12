package siblingpins

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestCollectFindsEverySiblingPinForm(t *testing.T) {
	files := fstest.MapFS{
		"go.mod": {Data: []byte(`module go.kenn.io/app-client

go 1.27

require (
	github.com/spf13/pflag v1.0.10
	go.kenn.io/forge v0.4.1-0.20261020014253-5fc3781f38fc
	go.kenn.io/kit v0.38.0
	go.kenn.io/tools/sub/v2 v2.1.0
	go.kenn.io/docbank v0.15.3-0.20261014194428-07f6238bc79c // indirect
	go.kenn.io/roborev v0.68.0
	go.kenn.io/app v0.1.3-0.20260901183326-b3485973ae0c
)

replace go.kenn.io/roborev => go.kenn.io/roborev v0.68.1-0.20260922180251-64e5f2afa0d1

replace go.kenn.io/app => github.com/kenn-io/app-server v0.2.15-0.20261009174620-bbef853d70fd
`)},
		"examples/app/go.mod": {Data: []byte(`module example

require go.kenn.io/app-client v0.0.0

replace go.kenn.io/app-client => ../..
`)},
		"web/package.json": {Data: []byte(`{"dependencies": {
  "@kenn-io/app-ui": "git+https://github.com/kenn-io/app-ui.git/#b5b99f230e62f6346ec83ae74f17bcc55cc2dfa6",
  "@kenn-io/kit-ui": "github:kenn-io/kit-ui#bccce525981be5a2afbcb95fba29952052a659e1",
  "svelte": "^5.29.0"
}}`)},
		"web/bun.lock": {Data: []byte(`{
  "workspaces": {"": {"dependencies": {
    "@kenn-io/kit-ui": "github:kenn-io/kit-ui#bccce525981be5a2afbcb95fba29952052a659e1",
  }}},
  "packages": {
    "@kenn-io/kit-ui": ["@kenn-io/kit-ui@github:kenn-io/kit-ui#bccce52", {}, "kenn-io-kit-ui-bccce52"],
    "@kenn-io/brand": ["@kenn-io/brand@git+ssh://git@github.com/kenn-io/brand.git#79dc99be", {}],
  }
}`)},
		"Makefile":        {Data: []byte("huma-check:\n\tgo run go.kenn.io/kit/cmd/huma-check@3e1f59e9011e878ec595aa04aebc8a77c5292c4d -fix=false ./...\n")},
		"tools/Makefile":  {Data: []byte("HUMA_CHECK_VERSION := v0.25.1-0.20260915220235-532a5501741e\n\nlint:\n\tgo run go.kenn.io/kit/cmd/huma-check@$(HUMA_CHECK_VERSION) ./...\n")},
		".custom-gcl.yml": {Data: []byte("version: v2.14.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    import: \"go.kenn.io/kit/lint/gclplugin\"\n    version: \"v0.35.1\"\n")},
		// A plugin built from this checkout pins nothing.
		"kit/.custom-gcl.yml":      {Data: []byte("version: v2.14.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    import: \"go.kenn.io/kit/lint/gclplugin\"\n    path: \".\"\n")},
		".github/workflows/ci.yml": {Data: []byte("jobs:\n  pins:\n    steps:\n      - uses: actions/checkout@v7\n      - uses: kenn-io/actions/sibling-pins@fc37c96bb2d4\n      - uses: \"kenn-io/forge/.github/workflows/build.yml@v0.4.0\" # reusable workflow\n")},
		// A uses: line quoted inside a script is text, not a pin.
		".github/workflows/deploy.yml": {Data: []byte("jobs:\n  prod:\n    uses: kenn-io/app-platform/.github/workflows/deploy.yml@6400ba5900e5\n  verify:\n    steps:\n      - run: |\n          pin='^(    uses: kenn-io/app-platform/\\.github/workflows/(status-)?deploy\\.yml@)[0-9a-f]{40}$'\n")},
		"tools/lint/action.yml":        {Data: []byte("runs:\n  using: composite\n  steps:\n    - uses: kenn-io/kit/actions/lint@v0.38.0\n")},
		// Installed packages are not this repository's pins.
		"web/node_modules/x/package.json": {Data: []byte(`{"dependencies": {"y": "github:kenn-io/other#deadbeef"}}`)},
	}

	pins, err := Collect(files)
	require.NoError(t, err)
	var got [][3]string
	for _, pin := range pins {
		got = append(got, [3]string{pin.File, pin.Repo, pin.Ref})
	}
	require.ElementsMatch(t, [][3]string{
		{".custom-gcl.yml", "kit", "v0.35.1"},
		{"Makefile", "kit", "3e1f59e9011e878ec595aa04aebc8a77c5292c4d"},
		{"tools/Makefile", "kit", "532a5501741e"},
		{"go.mod", "app-server", "bbef853d70fd"},
		{"go.mod", "forge", "5fc3781f38fc"},
		{"go.mod", "kit", "v0.38.0"},
		{"go.mod", "tools", "sub/v2.1.0"},
		{"go.mod", "docbank", "07f6238bc79c"},
		{"go.mod", "roborev", "64e5f2afa0d1"},
		{"web/package.json", "app-ui", "b5b99f230e62f6346ec83ae74f17bcc55cc2dfa6"},
		{"web/package.json", "kit-ui", "bccce525981be5a2afbcb95fba29952052a659e1"},
		{"web/bun.lock", "kit-ui", "bccce525981be5a2afbcb95fba29952052a659e1"},
		{"web/bun.lock", "kit-ui", "bccce52"},
		{"web/bun.lock", "brand", "79dc99be"},
		{".github/workflows/ci.yml", "actions", "fc37c96bb2d4"},
		{".github/workflows/deploy.yml", "app-platform", "6400ba5900e5"},
		{".github/workflows/ci.yml", "forge", "v0.4.0"},
		{"tools/lint/action.yml", "kit", "v0.38.0"},
	}, got)
}

// A replacement for one version does not cover a requirement that moved on.
func TestCollectChecksRequirementsAStaleReplacementMisses(t *testing.T) {
	pins, err := Collect(fstest.MapFS{"go.mod": {Data: []byte(`module m

require go.kenn.io/forge v0.4.1-0.20261019233853-b83608df900b

replace go.kenn.io/forge v0.4.0 => go.kenn.io/forge v0.4.1-0.20261020014253-5fc3781f38fc
`)}})
	require.NoError(t, err)
	var refs []string
	for _, pin := range pins {
		refs = append(refs, pin.Ref)
	}
	require.ElementsMatch(t, []string{"5fc3781f38fc", "b83608df900b"}, refs)
}

func TestCollectRejectsPinsItCannotCheck(t *testing.T) {
	singlePluginGCL := []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    import: \"go.kenn.io/kit/lint/gclplugin\"\n    version: \"v0.64.0\"\n")
	twoPluginGCL := []byte("version: v2.15.0\nplugins:\n  - module: \"go.uber.org/nilaway\"\n    version: \"v0.0.0-20261202182446-ebc0be1f5d12\"\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")
	kitGoMod := []byte("module m\n\nrequire go.kenn.io/kit v0.64.0\n")

	for name, files := range map[string]fstest.MapFS{
		"fork replacement": {"go.mod": {Data: []byte(`module m

require go.kenn.io/forge v0.4.0

replace go.kenn.io/forge => github.com/someone/forge v0.4.1-0.20261020014253-5fc3781f38fc
`)}},
		"ref that would rewrite the comparison": {"package.json": {Data: []byte(`{"dependencies": {"a": "github:kenn-io/kit-ui#main...evil"}}`)}},
		"Makefile variable assigned elsewhere":  {"Makefile": {Data: []byte("lint:\n\tgo run go.kenn.io/kit/cmd/huma-check@$(HUMA_CHECK_VERSION) ./...\n")}},
		"Makefile duplicate variable assignment": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.1-0.20261204120028-deadbeefcafe\nKIT_VERSION ?= v0.64.0\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile append variable assignment": {
			"Makefile": {Data: []byte("KIT_VERSION += v0.64.0\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile tab-indented conditional reassignment": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0\nifdef CI\n\tKIT_VERSION := deadbeefdeadbeef\nendif\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell assignment operator reassignment": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0\nKIT_VERSION != echo deadbeef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile stacked modifiers reassignment": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0\noverride export KIT_VERSION := deadbeef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile private modifier reassignment": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0\nprivate KIT_VERSION := deadbeef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile target-specific variable override": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0\nlint: KIT_VERSION := deadbeef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile space-indented target-specific variable override": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\n  lint: KIT_VERSION := deadbeef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile double-colon target-specific variable override": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nlint:: KIT_VERSION := deadbeefcafe\nlint::\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile tab-indented conditional override after rule and global assignment": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("all:\n\t@echo ok\nKIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nifdef CI\n\tKIT_VERSION=deadbeef\nendif\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile tab-indented override inside colon conditional before rule": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nifeq (a:b,a:b)\n\tKIT_VERSION=deadbeef\nendif\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile define block redefinition": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\ndefine KIT_VERSION\ndeadbeef\nendef\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile define block redefinition with header comment": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\ndefine KIT_VERSION # tool revision\ndeadbeef\nendef # done\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile include overrides shell version": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\ninclude tools.mk\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile include overrides literal version and module": {
			"Makefile": {Data: []byte("KIT_MODULE := go.kenn.io/kit\nKIT_VERSION := v0.64.0\ninclude tools.mk\nlint:\n\tgo run $(KIT_MODULE)/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile immediate assignment forward reference": {
			"Makefile": {Data: []byte("KIT_VERSION := v0.64.0$(SUFFIX)\nSUFFIX := -0.20261204120028-0123456789ab\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile immediate assignment transitive forward reference": {
			"Makefile": {Data: []byte("BASE = v0.64.0$(SUFFIX)\nKIT_VERSION := $(BASE)\nSUFFIX := -0.20261204120028-0123456789ab\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile duplicate composed host module variable": {
			"Makefile": {Data: []byte("HOST := go.kenn.io\nKIT_MODULE := $(HOST)/kit\nKIT_MODULE := $(HOST)/kit\nTOOL = go run $(KIT_MODULE)/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile duplicate bare host variable": {
			"Makefile": {Data: []byte("HOST := go.kenn.io\nHOST := go.kenn.io\nTOOL = go run $(HOST)/kit/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile cyclic literal variable": {
			"Makefile": {Data: []byte("A := $(A)$(A)\nB0 := x\nB1 := x\nB2 := x\nB3 := x\nB4 := x\nB5 := x\nB6 := x\nB7 := x\nB8 := x\nB9 := x\nB10 := x\nB11 := x\nB12 := x\nB13 := x\nB14 := x\nB15 := x\nB16 := x\nB17 := x\nB18 := x\nB19 := x\nB20 := x\nB21 := x\nB22 := x\nB23 := x\nB24 := x\nB25 := x\nB26 := x\nB27 := x\nB28 := x\nB29 := x\nlint:\n\tgo run go.kenn.io/kit/cmd/kennlint@$(A)\n")},
		},
		"Makefile duplicate module variable assignment": {
			"Makefile": {Data: []byte("KIT_MODULE := go.kenn.io/kit\nKIT_MODULE := go.kenn.io/kit\nTOOL = go run $(KIT_MODULE)/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile duplicate module variable with subpath variable": {
			"Makefile": {Data: []byte("KIT_MODULE := go.kenn.io/kit\nKIT_MODULE := go.kenn.io/kit\nCMD := cmd/kennlint\nTOOL = go run $(KIT_MODULE)/$(CMD)@deadbeefcafe\n")},
		},
		"Makefile unambiguous module variable with duplicate subpath variable": {
			"Makefile": {Data: []byte("KIT_MODULE := go.kenn.io/kit\nCMD := cmd/a\nCMD := cmd/b\nTOOL = go run $(KIT_MODULE)/$(CMD)@deadbeefcafe\n")},
		},
		"Makefile module variable with single-char make expansion": {
			"Makefile": {Data: []byte("R := kit\nKIT_MODULE := go.kenn.io/$R\nTOOL = go run $(KIT_MODULE)/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile nested duplicate module variable assignment": {
			"Makefile": {Data: []byte("BASE := go.kenn.io/kit\nBASE := go.kenn.io/kit\nKIT_MODULE := $(BASE)\nTOOL = go run $(KIT_MODULE)/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile target-only module variable assignment": {
			"Makefile": {Data: []byte("lint: KIT_MODULE := go.kenn.io/kit\nlint:\n\tgo run $(KIT_MODULE)/cmd/kennlint@deadbeefcafe\n")},
		},
		"Makefile shell fallback operator": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml || echo deadbeef)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell and operator": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml && echo deadbeef)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell command list": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml; echo deadbeef)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell pipeline rewriting output": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit | sed 's/.*/deadbeef/')\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell comment smuggling": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell echo deadbeef # .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell interpreter command": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell python3 -c 'print(\"deadbeef\")' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed constant replacement": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n '1s/.*/deadbeef/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed top-level version": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^version: //p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed matching both top-level and plugin version": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: *\\(.*\\)/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed against quoted top-level version": {
			".custom-gcl.yml": {Data: []byte("plugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\nversion: \"v2.15.0\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed capturing trailing yaml comment": {
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\" # deadbeefcafe\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \".*\" # \\(.*\\)/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed capturing comment line": {
			".custom-gcl.yml": {Data: []byte("# deadbeefcafe version:\nversion: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^[#] \\(.*\\) version:/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed unanchored pattern": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed extra input file": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml pr.txt)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed multi-plugin custom-gcl": {
			".custom-gcl.yml": {Data: twoPluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell sed optional unmatched capture group": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \\(x\\)\\?/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell expansion inside single quotes": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"$(BAD)]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell single-char make expansion in single quotes": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("X := 0\nKIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"$X]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell parameter expansion in double quotes": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("export X := 0\nKIT_VERSION := $(shell sed -n \"s/^ *version: \\\"\\(v[^\\\"$$X]*\\)\\\"/\\1/p\" .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell subshell": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' $$(echo .custom-gcl.yml))\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell unclosed quote": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell env-var traversal path": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' $$HOME/../.custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell path escaping repo root": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' ../.custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell reading missing custom-gcl": {
			"Makefile": {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell reading local path custom-gcl": {
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    path: \".\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list constant format": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f deadbeef go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list update flag": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -u -f '{{.Update.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list GOFLAGS override": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell GOFLAGS=-modfile=other.mod go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile exported GOFLAGS modfile override": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("export GOFLAGS := -modfile=tools.mod\nKIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = GOFLAGS= go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile exported GOFLAGS unresolved alias": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("FLAGS := -trimpath -modfile=tools.mod\nexport GOFLAGS := $(FLAGS)\nKIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = GOFLAGS= go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile continued exported GOFLAGS modfile override": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("export GOFLAGS := -trimpath \\\n\t-modfile=tools.mod\nKIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = GOFLAGS= go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile tab-indented continued exported GOFLAGS modfile override": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("ifdef CI\n\texport GOFLAGS := -trimpath \\\n\t\t-modfile=tools.mod\nendif\nKIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = GOFLAGS= go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile exported GOWORK override": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("export GOWORK := ci.work\nKIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list double-dash modfile": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m --modfile=other.mod -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list for wrong sibling": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/forge v0.4.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/forge)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list for submodule": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/kit/sub v0.64.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit/sub)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list with sibling replace": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/kit v0.64.1-0.20261204120028-deadbeefcafe\n\nreplace go.kenn.io/kit => go.kenn.io/kit v0.64.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile shell go list with directory replace": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/kit v0.0.0\n\nreplace go.kenn.io/kit => ../kit\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Collect(files)
			require.Error(t, err)
		})
	}
}

func TestCollectResolvesMakefileShellPins(t *testing.T) {
	t.Run("from custom-gcl.yml", func(t *testing.T) {
		files := fstest.MapFS{
			".custom-gcl.yml": {Data: []byte(`version: v2.15.0
plugins:
  - module: "go.kenn.io/kit"
    import: "go.kenn.io/kit/lint/gclplugin"
    version: "v0.64.0"
`)},
			"Makefile": {Data: []byte(`KIT_LINT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KENNLINT = GOFLAGS=-trimpath GOTOOLCHAIN=local go run go.kenn.io/kit/cmd/kennlint@$(KIT_LINT_VERSION)

test:
	KIT_LINT_VERSION=local ./run-tests.sh
`)},
			"sub/.custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.63.1-0.20261204120028-0123456789ab\"\n")},
			"sub/Makefile": {Data: []byte(`KIT_VER := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
lint:
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_VER) config -check
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		var got [][3]string
		for _, pin := range pins {
			got = append(got, [3]string{pin.File, pin.Repo, pin.Ref})
		}
		require.ElementsMatch(t, [][3]string{
			{".custom-gcl.yml", "kit", "v0.64.0"},
			{"Makefile", "kit", "v0.64.0"},
			{"sub/.custom-gcl.yml", "kit", "0123456789ab"},
			{"sub/Makefile", "kit", "0123456789ab"},
		}, got)
	})

	t.Run("from go.mod via go list and module variable", func(t *testing.T) {
		files := fstest.MapFS{
			"go.mod": {Data: []byte(`module go.kenn.io/example

go 1.27

require go.kenn.io/kit v0.65.0
`)},
			"Makefile": {Data: []byte(`GOFLAGS := $(shell go env GOFLAGS)
override GOFLAGS += -trimpath
export GOFLAGS
KIT_MODULE := go.kenn.io/kit
KIT_VERSION := $(shell go list -m -f '{{.Version}}' $(KIT_MODULE))
KENNLINT := go run $(KIT_MODULE)/cmd/kennlint@$(KIT_VERSION)
`)},
			"sub/go.mod": {Data: []byte(`module go.kenn.io/example/sub

go 1.27

require go.kenn.io/kit v0.65.1-0.20261204120028-0123456789ab
`)},
			"sub/Makefile": {Data: []byte(`KIT_VERSION ?= $(shell go list -m -f={{.Version}} go.kenn.io/kit)
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
			"v2/go.mod": {Data: []byte(`module go.kenn.io/example/v2

go 1.27

require go.kenn.io/kit/v2 v2.1.0
`)},
			"v2/Makefile": {Data: []byte(`KIT_V2_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit/v2)
KENNLINT = go run go.kenn.io/kit/v2/cmd/kennlint@$(KIT_V2_VERSION)
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		var got [][3]string
		for _, pin := range pins {
			got = append(got, [3]string{pin.File, pin.Repo, pin.Ref})
		}
		require.ElementsMatch(t, [][3]string{
			{"go.mod", "kit", "v0.65.0"},
			{"Makefile", "kit", "v0.65.0"},
			{"sub/go.mod", "kit", "0123456789ab"},
			{"sub/Makefile", "kit", "0123456789ab"},
			{"v2/go.mod", "kit", "v2.1.0"},
			{"v2/Makefile", "kit", "v2.1.0"},
		}, got)
	})

	t.Run("expands module variable with literal version", func(t *testing.T) {
		files := fstest.MapFS{
			"Makefile": {Data: []byte(`UNUSED_CYCLE := $(UNUSED_CYCLE)$(UNUSED_CYCLE)
BASE_MODULE := go.kenn.io/kit
KIT_MODULE := $(BASE_MODULE)
CMD_SUBPATH := cmd/kennlint
KIT_VERSION = v0.63.1$(KIT_SUFFIX)
KIT_SUFFIX := -0.20261204120028-0123456789ab
KENNLINT := go run $(KIT_MODULE)/$(CMD_SUBPATH)@$(KIT_VERSION)
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		require.Len(t, pins, 1)
		require.Equal(t, Pin{
			File:   "Makefile",
			Repo:   "kit",
			Ref:    "0123456789ab",
			Source: "Makefile: go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)",
		}, pins[0])
	})
}

type twoPassListingFS struct {
	fstest.MapFS
	names *[]string
}

func (f twoPassListingFS) ReadFile(name string) ([]byte, error) {
	*f.names = append(*f.names, name)
	return nil, nil
}

func TestCollectTwoPassDiscoverySupportsCrossFileMakefilePins(t *testing.T) {
	source := fstest.MapFS{
		".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
		"go.mod":          {Data: []byte("module go.kenn.io/example\n\nrequire go.kenn.io/kit v0.65.0\n")},
		"Makefile": {Data: []byte(`KIT_LINT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KIT_MOD_VERSION ?= $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
lint-config:
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_LINT_VERSION) config -check
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_MOD_VERSION) workflow-retries
`)},
		"README.md": {Data: []byte("ignored\n")},
	}
	skeleton := fstest.MapFS{}
	for name := range source {
		skeleton[name] = &fstest.MapFile{}
	}
	var discovered []string
	_, _ = Collect(twoPassListingFS{MapFS: skeleton, names: &discovered})
	require.ElementsMatch(t, []string{".custom-gcl.yml", "go.mod", "Makefile"}, discovered)

	loaded := fstest.MapFS{}
	for _, name := range discovered {
		loaded[name] = source[name]
	}
	pins, err := Collect(loaded)
	require.NoError(t, err)
	require.Len(t, pins, 4)
}
