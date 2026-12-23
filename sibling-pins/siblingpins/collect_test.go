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
	kitGoMod := []byte("module m\n\nrequire go.kenn.io/kit v0.64.0\n")

	for name, files := range map[string]fstest.MapFS{
		"fork replacement": {"go.mod": {Data: []byte(`module m

require go.kenn.io/forge v0.4.0

replace go.kenn.io/forge => github.com/someone/forge v0.4.1-0.20261020014253-5fc3781f38fc
`)}},
		"ref that would rewrite the comparison": {"package.json": {Data: []byte(`{"dependencies": {"a": "github:kenn-io/kit-ui#main...evil"}}`)}},
		"Makefile variable assigned elsewhere":  {"Makefile": {Data: []byte("lint:\n\tgo run go.kenn.io/kit/cmd/huma-check@$(HUMA_CHECK_VERSION) ./...\n")}},
		"Makefile unrecognized shell command": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml || echo deadbeef)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed against multi-plugin custom-gcl": {
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.uber.org/nilaway\"\n    version: \"v0.0.0-20261202182446-ebc0be1f5d12\"\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed against quoted top-level version": {
			".custom-gcl.yml": {Data: []byte("plugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\nversion: \"v2.15.0\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed against commented quoted top-level version": {
			".custom-gcl.yml": {Data: []byte("version: \"v2.15.0\" # lint version\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed against commented plugin version": {
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\" # pin\n")},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed reading missing custom-gcl": {
			"Makefile": {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' .custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile sed path escaping repo root": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile":        {Data: []byte("KIT_VERSION := $(shell sed -n 's/^ *version: \"\\(v[^\"]*\\)\"/\\1/p' ../.custom-gcl.yml)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile go list for wrong sibling": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/forge v0.4.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/forge)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile go list for submodule": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/kit/sub v0.64.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit/sub)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile go list with replaced module": {
			"go.mod":   {Data: []byte("module m\n\nrequire go.kenn.io/kit v0.64.1-0.20261204120028-deadbeefcafe\n\nreplace go.kenn.io/kit => go.kenn.io/kit v0.64.0\n")},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile go list with non-version format": {
			"go.mod":   {Data: kitGoMod},
			"Makefile": {Data: []byte("KIT_VERSION := $(shell go list -m -f deadbeef go.kenn.io/kit)\nKENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)\n")},
		},
		"Makefile go list reassigned to unrecognized shell command": {
			"go.mod": {Data: kitGoMod},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KIT_VERSION := $(shell echo 0123456789ab)
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile sed reassigned to unrecognized shell command": {
			".custom-gcl.yml": {Data: singlePluginGCL},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KIT_VERSION = $(shell echo 0123456789ab)
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile shell assignment reassigned with shell operator": {
			"go.mod": {Data: kitGoMod},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KIT_VERSION != echo 0123456789ab
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile shell assignment appended with plus-equals": {
			"go.mod": {Data: kitGoMod},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KIT_VERSION += -dirty
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile literal reassigned to unrecognized shell command": {
			"Makefile": {Data: []byte(`KIT_VERSION := v0.64.0
KIT_VERSION := $(shell echo 0123456789ab)
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile unsupported assignment preserved over conditional shell default": {
			"go.mod": {Data: kitGoMod},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell echo 0123456789ab)
KIT_VERSION ?= $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
`)},
		},
		"Makefile unknown variable inside call expression": {
			"Makefile": {Data: []byte("check:\n\t$(call go_run_pinned,go.kenn.io/kit/cmd/tool@$(UNKNOWN_VERSION),tool,-flag=false)\n")},
		},
		"Makefile unrecognized shell suffix inside call expression": {
			"Makefile": {Data: []byte("check:\n\t$(call go_run_pinned,go.kenn.io/kit/cmd/tool@v0.65.0$(shell echo -dirty),tool)\n")},
		},
		"Makefile mismatched variable delimiter inside call expression": {
			"Makefile": {Data: []byte("VER := v0.65.0\ncheck:\n\t${call go_run_pinned,tool,go.kenn.io/kit/cmd/tool@$(VER}}\n")},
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
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    import: \"go.kenn.io/kit/lint/gclplugin\"\n    version: \"v0.64.0\"\n")},
			"Makefile": {Data: []byte(`KIT_LINT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KENNLINT = GOFLAGS=-trimpath GOTOOLCHAIN=local go run go.kenn.io/kit/cmd/kennlint@$(KIT_LINT_VERSION)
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
			"go.mod": {Data: []byte("module go.kenn.io/example\n\nrequire go.kenn.io/kit v0.65.0\n")},
			"Makefile": {Data: []byte(`KIT_MODULE := go.kenn.io/kit
KIT_VERSION := $(shell go list -m -f '{{.Version}}' $(KIT_MODULE))
KENNLINT := go run $(KIT_MODULE)/cmd/kennlint@$(KIT_VERSION)
`)},
			"v2/go.mod": {Data: []byte("module go.kenn.io/example/v2\n\nrequire go.kenn.io/kit/v2 v2.1.0\n")},
			"v2/Makefile": {Data: []byte(`KIT_VERSION ?= $(shell go list -m -f={{.Version}} go.kenn.io/kit/v2)
KENNLINT = go run go.kenn.io/kit/v2/cmd/kennlint@$(KIT_VERSION)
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
			{"v2/go.mod", "kit", "v2.1.0"},
			{"v2/Makefile", "kit", "v2.1.0"},
		}, got)
	})

	t.Run("later literal assignment overrides earlier shell assignment", func(t *testing.T) {
		files := fstest.MapFS{
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KIT_VERSION := 0123456789ab
KENNLINT = go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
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
			{"Makefile", "kit", "0123456789ab"},
		}, got)
	})

	t.Run("conditional default preserves earlier literal and shell pins", func(t *testing.T) {
		files := fstest.MapFS{
			"go.mod":          {Data: []byte("module go.kenn.io/example\n\nrequire go.kenn.io/kit v0.65.0\n")},
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile": {Data: []byte(`KIT_GO_LIST := 0123456789ab
KIT_GO_LIST ?= $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KIT_SED := fedcba987654
KIT_SED ?= $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
KIT_SHELL_FIRST := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
KIT_SHELL_FIRST ?= deadbeef1234
lint:
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_GO_LIST)
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_SED)
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_SHELL_FIRST)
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
			{".custom-gcl.yml", "kit", "v0.64.0"},
			{"Makefile", "kit", "0123456789ab"},
			{"Makefile", "kit", "fedcba987654"},
			{"Makefile", "kit", "v0.65.0"},
		}, got)
	})

	t.Run("recipe env command does not invalidate global variable and override wins", func(t *testing.T) {
		files := fstest.MapFS{
			"go.mod":          {Data: []byte("module go.kenn.io/example\n\nrequire go.kenn.io/kit v0.65.0\n")},
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile": {Data: []byte(`KIT_VERSION := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)
override KIT_PINNED := 0123456789ab
KIT_PINNED := $(shell go list -m -f '{{.Version}}' go.kenn.io/kit)
check:
	KIT_VERSION=dev ./scripts/check
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)
	go run go.kenn.io/kit/cmd/kennlint@$(KIT_PINNED)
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
			{".custom-gcl.yml", "kit", "v0.64.0"},
			{"Makefile", "kit", "v0.64.0"},
			{"Makefile", "kit", "0123456789ab"},
		}, got)
	})

	t.Run("expands module variable with literal version", func(t *testing.T) {
		files := fstest.MapFS{
			"Makefile": {Data: []byte(`KIT_MODULE := go.kenn.io/kit
KIT_VERSION := v0.63.1-0.20261204120028-0123456789ab
KENNLINT := go run $(KIT_MODULE)/cmd/kennlint@$(KIT_VERSION)
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		require.Equal(t, []Pin{{
			File:   "Makefile",
			Repo:   "kit",
			Ref:    "0123456789ab",
			Source: "Makefile: go.kenn.io/kit/cmd/kennlint@$(KIT_VERSION)",
		}}, pins)
	})
}

func TestCollectStopsMakefilePinAtMakeAndShellDelimiters(t *testing.T) {
	t.Run("pinned package variable expanded inside call expressions", func(t *testing.T) {
		files := fstest.MapFS{
			"Makefile": {Data: []byte(`TOOL_PKG := go.kenn.io/kit/cmd/tool@0123456789abcdef0123456789abcdef01234567

check:
	$(call go_run_pinned,$(TOOL_PKG),tool,-flag=false ./...)
	$(call go_run_pinned,tool,$(TOOL_PKG))
	${call go_run_pinned,tool,${TOOL_PKG}}
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		require.Equal(t, []Pin{{
			File:   "Makefile",
			Repo:   "kit",
			Ref:    "0123456789abcdef0123456789abcdef01234567",
			Source: "Makefile: go.kenn.io/kit/cmd/tool@0123456789abcdef0123456789abcdef01234567",
		}}, pins)
	})

	t.Run("version variables preserved inside call expressions", func(t *testing.T) {
		files := fstest.MapFS{
			"go.mod":          {Data: []byte("module go.kenn.io/example\n\nrequire go.kenn.io/kit v0.65.0\n")},
			".custom-gcl.yml": {Data: []byte("version: v2.15.0\nplugins:\n  - module: \"go.kenn.io/kit\"\n    version: \"v0.64.0\"\n")},
			"Makefile": {Data: []byte(`KIT_MODULE := go.kenn.io/kit
TOOL_VER := v0.66.0
MOD_VER := $(shell go list -m -f '{{.Version}}' $(KIT_MODULE))
GCL_VER := $(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)

check:
	$(call go_run_pinned,go.kenn.io/kit/cmd/tool@$(TOOL_VER),tool,-flag=false)
	$(call go_run_pinned,tool,go.kenn.io/kit/cmd/tool@$(TOOL_VER))
	${call go_run_pinned,tool,go.kenn.io/kit/cmd/tool@${TOOL_VER}}
	$(call go_run_pinned,$(KIT_MODULE)/cmd/tool@$(MOD_VER),tool,-flag=false)
	$(call go_run_pinned,tool,go.kenn.io/kit/cmd/tool@$(GCL_VER))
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
			{".custom-gcl.yml", "kit", "v0.64.0"},
			{"Makefile", "kit", "v0.66.0"},
			{"Makefile", "kit", "v0.66.0"},
			{"Makefile", "kit", "v0.65.0"},
			{"Makefile", "kit", "v0.64.0"},
		}, got)
	})

	t.Run("shell delimiters and valid revision formats", func(t *testing.T) {
		files := fstest.MapFS{
			"Makefile": {Data: []byte(`check:
	$(call run,go.kenn.io/kit/cmd/tool@v2.1.0+incompatible,arg)
	$(call run,go.kenn.io/kit/cmd/tool@v0.25.1-0.20260915220235-532a5501741e,arg)
	(go run go.kenn.io/kit/cmd/tool@release/v1.2)
	go run go.kenn.io/kit/cmd/tool@v0.65.0; echo done
	go run go.kenn.io/kit/cmd/tool@v0.65.1&&echo ok
	go run go.kenn.io/kit/cmd/tool@v0.65.2|cat
	go run go.kenn.io/kit/cmd/tool@v0.65.3>/dev/null
	go run "go.kenn.io/kit/cmd/tool@v0.65.4"
	go run 'go.kenn.io/kit/cmd/tool@v0.65.5'
`)},
		}
		pins, err := Collect(files)
		require.NoError(t, err)
		var got [][3]string
		for _, pin := range pins {
			got = append(got, [3]string{pin.File, pin.Repo, pin.Ref})
		}
		require.ElementsMatch(t, [][3]string{
			{"Makefile", "kit", "v2.1.0"},
			{"Makefile", "kit", "532a5501741e"},
			{"Makefile", "kit", "release/v1.2"},
			{"Makefile", "kit", "v0.65.0"},
			{"Makefile", "kit", "v0.65.1"},
			{"Makefile", "kit", "v0.65.2"},
			{"Makefile", "kit", "v0.65.3"},
			{"Makefile", "kit", "v0.65.4"},
			{"Makefile", "kit", "v0.65.5"},
		}, got)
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
