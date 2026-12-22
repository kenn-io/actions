package affected

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Plan says which packages' tests to run, and why.
type Plan struct {
	// All is set when every test must run. Selected then lists every package.
	All      bool                   `json:"all"`
	Reasons  []string               `json:"reasons,omitempty"`
	Files    []File                 `json:"files,omitempty"`
	Variants map[string]VariantPlan `json:"variants"`
}

// File records what one changed file means for the choice.
type File struct {
	Path   string `json:"path"`
	Effect string `json:"effect"`
}

// VariantPlan is the choice for one build configuration, by import path.
type VariantPlan struct {
	Selected []Package `json:"selected"`
	Skipped  []string  `json:"skipped"`
}

// Package is a package to test and the shortest reason found for it.
type Package struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// Selector answers which tests a set of changed files can affect.
type Selector struct {
	root   string
	config Config
	graphs []*graph
}

// NewSelector reads the module checked out at root.
func NewSelector(root string, config Config) (*Selector, error) {
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("read module: %w", err)
	}
	module, err := modulePath(gomod)
	if err != nil {
		return nil, err
	}
	s := &Selector{root: root, config: config}
	for _, v := range config.Variants {
		g, err := loadGraph(root, module, v)
		if err != nil {
			return nil, err
		}
		s.graphs = append(s.graphs, g)
	}
	return s, s.checkInputs()
}

// checkInputs rejects an entry that names no package, so a rename cannot
// silently drop a declared dependency.
func (s *Selector) checkInputs() error {
	for dir, in := range s.config.Inputs {
		for _, want := range append([]string{dir}, in.Packages...) {
			if !slices.ContainsFunc(s.graphs, func(g *graph) bool {
				for d := range g.pkgs {
					if _, ok := matchAny([]string{want}, d); ok {
						return true
					}
				}
				return false
			}) {
				return fmt.Errorf("inputs entry %q matches no package", want)
			}
		}
	}
	return nil
}

// Full returns a plan that runs everything.
func (s *Selector) Full(reasons ...string) Plan {
	p := Plan{All: true, Reasons: reasons, Variants: map[string]VariantPlan{}}
	for _, g := range s.graphs {
		vp := VariantPlan{Selected: []Package{}, Skipped: []string{}}
		for _, dir := range slices.Sorted(maps.Keys(g.pkgs)) {
			if g.pkgs[dir].hasTests {
				vp.Selected = append(vp.Selected, Package{g.importPath(dir), "full run"})
			}
		}
		p.Variants[g.variant.Name] = vp
	}
	return p
}

// change is what the changed files do to one graph.
type change struct {
	built map[string]string // package whose build changed, and why
	tests map[string]string // package whose tests alone changed, and why
}

// Select returns the plan for changed files, given as slash-separated paths
// from the module root.
func (s *Selector) Select(files []string) Plan {
	changes := make([]change, len(s.graphs))
	for i := range changes {
		changes[i] = change{map[string]string{}, map[string]string{}}
	}
	var reasons []string
	var effects []File
	for _, f := range files {
		effect, err := s.apply(f, changes)
		if err != nil {
			reasons = append(reasons, f+": "+err.Error())
			effect = "runs everything: " + err.Error()
		}
		effects = append(effects, File{f, effect})
	}
	if len(reasons) > 0 {
		p := s.Full(reasons...)
		p.Files = effects
		return p
	}
	p := Plan{Files: effects, Variants: map[string]VariantPlan{}}
	for i, g := range s.graphs {
		p.Variants[g.variant.Name] = s.resolve(g, changes[i])
	}
	return p
}

// apply records the effect of one file. An error means the file could affect
// any test.
func (s *Selector) apply(f string, changes []change) (string, error) {
	if g, ok := matchAny(builtinFull, f); ok {
		return "", fmt.Errorf("matches built-in pattern %s", g)
	}
	if g, ok := matchAny(s.config.Full, f); ok {
		return "", fmt.Errorf("matches full pattern %s", g)
	}
	var effects []string
	note := func(e string) {
		if !slices.Contains(effects, e) {
			effects = append(effects, e)
		}
	}
	for i, g := range s.graphs {
		for dir, p := range g.pkgs {
			for _, e := range p.embed {
				if embeds(dir, e, f) {
					changes[i].built[dir] = "embeds " + f
					note("embedded by " + dir)
				}
			}
			for _, e := range p.testEmbed {
				if embeds(dir, e, f) {
					changes[i].tests[dir] = "tests embed " + f
					note("embedded by tests of " + dir)
				}
			}
			for key, in := range s.config.Inputs {
				if _, ok := matchAny([]string{key}, dir); !ok {
					continue
				}
				if _, ok := matchAny(in.Files, f); ok {
					changes[i].tests[dir] = "tests read " + f
					note("read by tests of " + dir)
				}
			}
		}
	}
	if g, ok := matchAny(s.config.Ignore, f); ok && !strings.HasSuffix(f, ".go") {
		note("otherwise ignored by " + g)
	} else if err := s.own(f, changes, note); err != nil {
		if len(effects) == 0 || !errors.Is(err, errUnowned) {
			return "", err
		}
	}
	return strings.Join(effects, "; "), nil
}

var errUnowned = errors.New("belongs to no Go package")

// own attributes a file to the package whose directory holds it.
func (s *Selector) own(f string, changes []change, note func(string)) error {
	dir, inTestdata := path.Dir(f), false
	if before, _, ok := strings.Cut("/"+f, "/testdata/"); ok {
		dir, inTestdata = path.Clean(strings.TrimPrefix(before, "/")), true
	}
	if strings.HasSuffix(f, ".go") && !inTestdata {
		// Mark every build, even one that no longer has the package: an importer
		// left behind there does not compile. A mark nobody imports does nothing.
		kind := "source of "
		owned, excluded := false, false
		for i, g := range s.graphs {
			if strings.HasSuffix(f, "_test.go") {
				kind = "tests of "
				changes[i].tests[dir] = "tests changed in " + f
			} else {
				changes[i].built[dir] = "changed " + f
			}
			owned = owned || g.pkgs[dir] != nil
			excluded = excluded || g.excluded[dir]
		}
		switch {
		case owned:
			note(kind + dir)
		case excluded:
			return errors.New("no configured variant builds it")
		case exists(os.DirFS(s.root), f) || s.outsideModule(dir):
			return errUnowned
		default:
			note("its package was removed")
		}
		return nil
	}
	// The module root holds too many unrelated files to own them, but a package
	// there may read them, so it runs beside any package that declares them.
	if path.Dir(f) == "." || strings.HasPrefix(f, "testdata/") {
		for i := range changes {
			changes[i].tests["."] = "may read " + f
		}
	}
	for ; dir != "."; dir = path.Dir(dir) {
		owned := false
		for i, g := range s.graphs {
			if g.pkgs[dir] == nil {
				continue
			}
			owned = true
			if inTestdata {
				changes[i].tests[dir] = "testdata changed in " + f
			} else {
				changes[i].built[dir] = "changed " + f
			}
		}
		if owned {
			note("data of " + dir)
			return nil
		}
	}
	return errUnowned
}

// outsideModule reports whether the go command leaves dir out of the module's
// packages.
func (s *Selector) outsideModule(dir string) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		base := path.Base(dir)
		if strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") || base == "node_modules" ||
			exists(os.DirFS(s.root), path.Join(dir, "go.mod")) {
			return true
		}
	}
	return false
}

// resolve follows imports from the changed packages to every test that can
// reach them.
func (s *Selector) resolve(g *graph, c change) VariantPlan {
	importers, testers := map[string][]string{}, map[string][]string{}
	for dir, p := range g.pkgs {
		for _, d := range p.imports {
			importers[d] = append(importers[d], dir)
		}
		for _, d := range p.testImports {
			testers[d] = append(testers[d], dir)
		}
		for key, in := range s.config.Inputs {
			if _, ok := matchAny([]string{key}, dir); !ok {
				continue
			}
			for _, dirs := range []iter.Seq[string]{maps.Keys(g.pkgs), maps.Keys(c.built)} {
				for d := range dirs {
					if _, ok := matchAny(in.Packages, d); ok {
						testers[d] = append(testers[d], dir)
					}
				}
			}
		}
	}
	built := maps.Clone(c.built)
	queue := slices.Sorted(maps.Keys(built))
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		next := importers[dir]
		slices.Sort(next)
		for _, d := range next {
			if _, ok := built[d]; !ok {
				built[d] = "imports " + dir
				queue = append(queue, d)
			}
		}
	}
	why := maps.Clone(built)
	for _, dir := range slices.Sorted(maps.Keys(built)) {
		for _, d := range testers[dir] {
			if _, ok := why[d]; !ok {
				why[d] = "tests use " + dir
			}
		}
	}
	for dir, reason := range c.tests {
		if _, ok := why[dir]; !ok {
			why[dir] = reason
		}
	}
	vp := VariantPlan{Selected: []Package{}, Skipped: []string{}}
	for _, dir := range slices.Sorted(maps.Keys(g.pkgs)) {
		if !g.pkgs[dir].hasTests {
			continue
		}
		if reason, ok := why[dir]; ok {
			vp.Selected = append(vp.Selected, Package{g.importPath(dir), reason})
		} else {
			vp.Skipped = append(vp.Skipped, g.importPath(dir))
		}
	}
	return vp
}
