package affected

import (
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// pkg is one package directory, named by its slash-separated path from the
// module root.
type pkg struct {
	dir         string
	hasTests    bool
	imports     []string // in-module directories
	testImports []string
	embed       []string
	testEmbed   []string
}

type graph struct {
	variant Variant
	module  string
	pkgs    map[string]*pkg
	// excluded holds directories whose Go files this variant does not build.
	excluded map[string]bool
}

// loadGraph parses package clauses, build constraints, imports, and embeds. It
// resolves nothing outside the module, so it needs no downloaded modules and
// can describe any operating system from any other.
func loadGraph(root, module string, v Variant) (*graph, error) {
	g := &graph{variant: v, module: module, pkgs: map[string]*pkg{}, excluded: map[string]bool{}}
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = v.GOOS, v.Arch, v.Cgo
	ctx.BuildTags = v.Tags
	ctx.ToolTags = toolTags(v.Arch)
	ctx.GOPATH = ""
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel != "." {
			base := d.Name()
			if base == "testdata" || base == "vendor" || base == "node_modules" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(name, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		// Cross-compiled variants must not consult the host's go command.
		p, err := ctx.ImportDir(name, build.IgnoreVendor)
		if _, ok := errors.AsType[*build.NoGoError](err); ok {
			if len(p.IgnoredGoFiles) > 0 {
				g.excluded[rel] = true
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read package %s for %s: %w", rel, v.Name, err)
		}
		g.pkgs[rel] = &pkg{
			dir:         rel,
			hasTests:    len(p.TestGoFiles)+len(p.XTestGoFiles) > 0,
			imports:     g.local(p.Imports),
			testImports: append(g.local(p.TestImports), g.local(p.XTestImports)...),
			embed:       p.EmbedPatterns,
			testEmbed:   append(append([]string{}, p.TestEmbedPatterns...), p.XTestEmbedPatterns...),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(g.pkgs) == 0 {
		return nil, fmt.Errorf("no Go packages for %s", v.Name)
	}
	return g, nil
}

// toolTags replaces the host's CPU feature tags, such as amd64.v1, with the ones
// the go command sets by default for arch.
func toolTags(arch string) []string {
	tags := slices.DeleteFunc(slices.Clone(build.Default.ToolTags), func(tag string) bool {
		return strings.HasPrefix(tag, runtime.GOARCH+".")
	})
	switch arch {
	case "amd64":
		tags = append(tags, "amd64.v1")
	case "arm64":
		tags = append(tags, "arm64.v8.0")
	}
	return tags
}

func (g *graph) local(imports []string) []string {
	var dirs []string
	for _, p := range imports {
		if p == g.module {
			dirs = append(dirs, ".")
		} else if rest, ok := strings.CutPrefix(p, g.module+"/"); ok {
			dirs = append(dirs, rest)
		}
	}
	return dirs
}

func (g *graph) importPath(dir string) string { return path.Join(g.module, dir) }

func modulePath(gomod []byte) (string, error) {
	for line := range strings.Lines(string(gomod)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`), nil
		}
	}
	return "", errors.New("go.mod has no module line")
}
