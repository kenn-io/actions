package affected

import (
	"errors"
	"fmt"
	"go/build"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
)

// pkg is one package directory, named by its slash-separated path from the
// module root.
type pkg struct {
	dir         string
	listed      bool     // whether ./... matches it
	imports     []string // in-module directories
	testImports []string
	embed       []string
	testEmbed   []string
}

type graph struct {
	variant Variant
	module  string
	pkgs    map[string]*pkg
	// compiled holds every file this variant builds into a package or its tests.
	compiled map[string]bool
}

// loadGraph parses package clauses, build constraints, imports, and embeds. It
// resolves nothing outside the module, so it needs no downloaded modules and
// can describe any operating system from any other.
func loadGraph(root, module string, v Variant) (*graph, error) {
	g := &graph{variant: v, module: module, pkgs: map[string]*pkg{}, compiled: map[string]bool{}}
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
		return g.load(ctx, root, rel)
	})
	if err != nil {
		return nil, err
	}
	// The go command leaves testdata out of ./..., but a package there can be
	// imported like any other.
	for queue := slices.Collect(maps.Values(g.pkgs)); len(queue) > 0; queue = queue[1:] {
		for _, dir := range slices.Concat(queue[0].imports, queue[0].testImports) {
			if g.pkgs[dir] != nil || !exists(os.DirFS(root), dir) || inNestedModule(os.DirFS(root), dir+"/x") {
				continue
			}
			if err := g.load(ctx, root, dir); err != nil {
				return nil, err
			}
			if p := g.pkgs[dir]; p != nil {
				p.listed = false
				queue = append(queue, p)
			}
		}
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

// load reads the package in dir, if this variant builds one there.
func (g *graph) load(ctx build.Context, root, dir string) error {
	p, err := ctx.ImportDir(filepath.Join(root, filepath.FromSlash(dir)), build.IgnoreVendor)
	if _, ok := errors.AsType[*build.NoGoError](err); ok {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read package %s for %s: %w", dir, g.variant.Name, err)
	}
	for _, names := range [][]string{
		p.GoFiles, p.CgoFiles, p.TestGoFiles, p.XTestGoFiles, p.CFiles, p.CXXFiles, p.MFiles,
		p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles,
	} {
		for _, name := range names {
			g.compiled[path.Join(dir, name)] = true
		}
	}
	g.pkgs[dir] = &pkg{
		dir:         dir,
		listed:      true,
		imports:     g.local(p.Imports),
		testImports: append(g.local(p.TestImports), g.local(p.XTestImports)...),
		embed:       p.EmbedPatterns,
		testEmbed:   slices.Concat(p.TestEmbedPatterns, p.XTestEmbedPatterns),
	}
	return nil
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

// ModulePath returns the path of the module whose go.mod is in root.
func ModulePath(root string) (string, error) {
	mod, err := readModule(root)
	if err != nil {
		return "", err
	}
	return mod.Module.Mod.Path, nil
}

func readModule(root string) (*modfile.File, error) {
	name := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("read module: %w", err)
	}
	mod, err := modfile.Parse(name, data, nil)
	if err != nil {
		return nil, err
	}
	if mod.Module == nil {
		return nil, errors.New("go.mod has no module line")
	}
	return mod, nil
}

// inNestedModule reports whether f belongs to another module, which this
// module's packages neither include nor embed.
func inNestedModule(root fs.FS, f string) bool {
	for dir := path.Dir(f); dir != "."; dir = path.Dir(dir) {
		if exists(root, path.Join(dir, "go.mod")) {
			return true
		}
	}
	return false
}
