// Package affected decides which Go packages' tests a change can affect.
package affected

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/bmatcuk/doublestar/v4"
)

// Config is the checked-in description of what imports cannot show.
type Config struct {
	// Variants are the build configurations CI tests. Each gets its own graph.
	Variants []Variant `json:"variants"`
	// Full lists files that affect every test, beyond the built-in list.
	Full []string `json:"full,omitempty"`
	// Ignore lists files no Go test reads. It never hides Go files, and Embeds
	// and Inputs still win.
	Ignore []string `json:"ignore,omitempty"`
	// Inputs lists what a package's tests use without importing it, keyed by
	// a glob over package directories.
	Inputs map[string]Input `json:"inputs,omitempty"`
}

// Variant is one build configuration.
type Variant struct {
	Name string   `json:"name"`
	GOOS string   `json:"goos"`
	Arch string   `json:"goarch,omitempty"`
	Tags []string `json:"tags,omitempty"`
	Cgo  bool     `json:"cgo,omitempty"`
}

// Input names files and packages a test reaches at run time.
type Input struct {
	Files    []string `json:"files,omitempty"`
	Packages []string `json:"packages,omitempty"`
}

// ParseConfig reads and validates a configuration file.
func ParseConfig(data []byte) (Config, error) {
	var c Config
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("parse configuration: %w", err)
	}
	if len(c.Variants) == 0 {
		return Config{}, errors.New("configuration has no variants")
	}
	seen := map[string]bool{}
	for i, v := range c.Variants {
		if v.Name == "" || v.GOOS == "" || seen[v.Name] {
			return Config{}, fmt.Errorf("variant %d needs a unique name and a goos", i+1)
		}
		seen[v.Name] = true
		if v.Arch == "" {
			c.Variants[i].Arch = "amd64"
		}
	}
	globs := append(append([]string{}, c.Full...), c.Ignore...)
	for dir, in := range c.Inputs {
		globs = append(append(append(globs, dir), in.Files...), in.Packages...)
	}
	for _, g := range globs {
		if !doublestar.ValidatePattern(g) {
			return Config{}, fmt.Errorf("invalid pattern %q", g)
		}
	}
	return c, nil
}

// builtinFull are inputs of every build or of CI itself. Ignore cannot hide them.
var builtinFull = []string{
	"**/go.mod", "**/go.sum", "go.work", "go.work.sum", "vendor/**",
	".github/workflows/**", ".github/actions/**", ".github/affected-tests.json",
	"**/mise.toml", "**/mise.lock", "**/.mise.toml", "**/.tool-versions",
	"**/Makefile", "**/*.mk", ".gitattributes", ".gitmodules",
}

func matchAny(globs []string, name string) (string, bool) {
	for _, g := range globs {
		if ok, err := doublestar.Match(g, name); err == nil && ok {
			return g, true
		}
	}
	return "", false
}

// embeds reports whether a go:embed pattern in dir can include name. It ignores
// the rule that leaves out hidden files, so it can only match too much.
func embeds(dir, pattern, name string) bool {
	if len(pattern) > 4 && pattern[:4] == "all:" {
		pattern = pattern[4:]
	}
	full := path.Join(dir, pattern)
	for p := name; p != "."; p = path.Dir(p) {
		if ok, err := path.Match(full, p); err == nil && ok {
			return true
		}
	}
	return full == "." || full == dir && pattern == "."
}

func exists(root fs.FS, name string) bool {
	_, err := fs.Stat(root, name)
	return err == nil
}
