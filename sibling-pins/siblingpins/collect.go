// Package siblingpins checks that every revision a repository pins from a sibling
// kenn-io repository is on that repository's main branch. A pull request may
// pin a sibling's pull request build while it is open, but main may not: a
// squash merge never puts that commit on the sibling's main, and Go cannot
// download a commit reachable only through a pull request ref.
// Go programs call Collect and then GitHub.Check.
package siblingpins

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"sigs.k8s.io/yaml"
)

// Owner is the GitHub organization whose repositories count as siblings.
const Owner = "kenn-io"

// Sibling Go modules use the vanity host, where go.kenn.io/NAME/... is
// served from github.com/kenn-io/NAME, or their GitHub path directly.
var goPrefixes = []string{"go.kenn.io/", "github.com/" + Owner + "/"}

// siblingRepo returns the sibling repository and the module's directory in
// it, or ok false when modulePath is not a sibling module.
func siblingRepo(modulePath string) (repo, dir string, ok bool) {
	for _, prefix := range goPrefixes {
		if rest, found := strings.CutPrefix(modulePath, prefix); found {
			repo, dir, _ = strings.Cut(rest, "/")
			return repo, dir, true
		}
	}
	return "", "", false
}

func isSiblingModule(modulePath string) bool {
	_, _, ok := siblingRepo(modulePath)
	return ok
}

// Pin is one sibling revision named by a repository file.
type Pin struct {
	File string // path relative to the scanned root
	Repo string // repository name under Owner
	Ref  string // commit (full or abbreviated) or tag
	// Source names the file and dependency for messages, such as
	// "go.mod: go.kenn.io/forge v0.4.1-0.20261020014253-5fc3781f38fc".
	Source string
}

var (
	// Bun and npm spell GitHub dependencies several ways:
	//   git+https://github.com/kenn-io/app-ui.git/#<ref>
	//   git+ssh://git@github.com/kenn-io/app-ui.git#<ref>
	//   github:kenn-io/kit-ui#<ref>
	gitPin = regexp.MustCompile(`(?:github\.com[/:]|github:)` + Owner + `/([A-Za-z0-9._-]+?)(?:\.git)?/?#([^"'\s,]+)`)
	// go run and go install name a tool as PACKAGE@VERSION.
	goRunPin = regexp.MustCompile(`go\.kenn\.io/([A-Za-z0-9._-]+)[A-Za-z0-9._/-]*@([^\s"'` + "`" + `]+)`)
	// A step or job that uses a kenn-io action or reusable workflow. Only a
	// uses: key at the start of a line counts, not the same text in a script.
	actionUse = regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]+)?uses:[ \t]*["']?` + Owner + `/([A-Za-z0-9._-]+)(?:/[A-Za-z0-9._/-]*)?@([^\s"'#]+)`)
	// A Makefile variable assignment line (including optional modifiers and all
	// GNU Make assignment operators).
	makeAssignmentLine = regexp.MustCompile(`^([ \t]*)(?:(?:override|export|private)[ \t]+)*([A-Za-z0-9_]+)([ \t]*)(:{1,3}=|\?=|\+=|!=|=)[ \t]*([^\r\n]*?)[ \t]*$`)
	// A target-specific variable override such as `lint: KIT_VERSION := ...`
	// or double-colon `lint:: KIT_VERSION := ...`.
	makeTargetVarLine = regexp.MustCompile(`^ *[^ \t#:=][^:#=\r\n]*:{1,2}[ \t]*(?:(?:override|export|private)[ \t]+)*([A-Za-z0-9_]+)[ \t]*(:{1,3}=|\?=|\+=|!=|=)[ \t]*([^\r\n]*?)[ \t]*$`)
	// A Make rule line (target: prerequisites) so tab-indented shell recipes
	// following a rule are distinguished from tab-indented conditional assignments.
	makeRuleLine = regexp.MustCompile(`^ *[^ \t#:=][^=\r\n]*:(?:[^=]|$)`)
	// Make conditional directives that may appear inside a rule's recipe without
	// ending the rule.
	makeConditionalLine = regexp.MustCompile(`^ *(?:ifeq|ifneq|ifdef|ifndef|else|endif)(?:[ \t(]|$)`)
	// Make include directives that can define or override variables outside this file.
	makeIncludeLine = regexp.MustCompile(`^ *(?:-?include|sinclude)[ \t]+`)
	// GNU Make multi-line variable definitions (`define VAR ... endef`).
	makeDefineLine = regexp.MustCompile(`^ *(?:(?:override|export|private)[ \t]+)*define[ \t]+([A-Za-z0-9_]+)(?:[ \t]*(?::{1,3}=|\?=|\+=|=))?[ \t]*(?:#.*)?$`)
	makeEndefLine  = regexp.MustCompile(`^ *endef(?:[ \t#]|$)`)
	makeReference  = regexp.MustCompile(`\$[({]([A-Za-z0-9_]+)[)}]`)
	makeExactRef   = regexp.MustCompile(`^\$[({]([A-Za-z0-9_]+)[)}]$`)
	// A Make variable used anywhere in the package path before @VERSION.
	makeModuleRunRef = regexp.MustCompile(`(?:\$[({]([A-Za-z0-9_]+)[)}]|\$([A-Za-z0-9_]))[^\s"'` + "`" + `]*@`)
	// A whitespace-delimited token starting with go.kenn.io/ and containing @.
	goRunToken = regexp.MustCompile(`go\.kenn\.io/[^\s"'` + "`" + `]*@`)
	safeRef    = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	safeRepo   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// Collect walks fsys and returns every sibling pin named by go.mod,
// package.json, bun.lock, Makefile, and .custom-gcl.yml files. Pins that
// cannot be checked, such as a sibling module replaced by a fork, are
// returned as errors.
func Collect(fsys fs.FS) ([]Pin, error) {
	var pins []Pin
	var problems []error
	var makefiles []makefileEntry
	index := pinIndex{
		customGCL: map[string]customGCLPin{},
		goMod:     uniqueValues{},
	}
	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == "node_modules" || entry.Name() == ".git") {
			return fs.SkipDir
		}
		parse := parserFor(name)
		if parse == nil || !entry.Type().IsRegular() {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		if path.Base(name) == "Makefile" {
			makefiles = append(makefiles, makefileEntry{name: name, data: data})
			return nil
		}
		found, problem := parse(name, data, &index)
		for i := range found {
			found[i].File = name
		}
		pins = append(pins, found...)
		if problem != nil {
			problems = append(problems, problem)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan repository files: %w", err)
	}
	for _, mf := range makefiles {
		found, problem := goRunPins(mf.name, mf.data, &index)
		for i := range found {
			found[i].File = mf.name
		}
		pins = append(pins, found...)
		if problem != nil {
			problems = append(problems, problem)
		}
	}
	return pins, errors.Join(problems...)
}

type (
	fileParser    func(name string, data []byte, index *pinIndex) ([]Pin, error)
	makefileEntry struct {
		name string
		data []byte
	}
	customGCLPin struct {
		repo    string
		version string
		data    []byte
	}
	uniqueValues map[[2]string][]string
	pinIndex     struct {
		// customGCL maps single-plugin .custom-gcl.yml paths to their raw bytes
		// and parsed sibling plugin pin.
		customGCL map[string]customGCLPin
		// goMod maps (file, module path) to raw unreplaced require version strings.
		goMod uniqueValues
	}
)

func (m uniqueValues) add(file, key, value string) {
	k := [2]string{file, key}
	if !slices.Contains(m[k], value) {
		m[k] = append(m[k], value)
	}
}

func (m uniqueValues) unique(file, key string) (string, bool) {
	values := m[[2]string{file, key}]
	if len(values) != 1 {
		return "", false
	}
	return values[0], true
}

var parsers = map[string]fileParser{
	"go.mod":          goModPins,
	"package.json":    gitPins,
	"bun.lock":        gitPins,
	"Makefile":        goRunPins,
	".custom-gcl.yml": golangciPins,
	"action.yml":      actionPins,
	"action.yaml":     actionPins,
}

// parserFor returns the parser for a file, or nil. Workflows live under
// .github/workflows with any name.
func parserFor(name string) fileParser {
	if path.Dir(name) == ".github/workflows" && (path.Ext(name) == ".yml" || path.Ext(name) == ".yaml") {
		return actionPins
	}
	return parsers[path.Base(name)]
}

// actionPins finds kenn-io actions a workflow or composite action uses, such
// as kenn-io/actions/sibling-pins@<commit>.
func actionPins(name string, data []byte, _ *pinIndex) ([]Pin, error) {
	var pins pinList
	for _, match := range actionUse.FindAllSubmatch(data, -1) {
		pins.add(newPin(string(match[1]), string(match[2]), fmt.Sprintf("%s: %s", name, match[0])))
	}
	return pins.pins, errors.Join(pins.problems...)
}

func goModPins(name string, data []byte, index *pinIndex) ([]Pin, error) {
	file, err := modfile.Parse(name, data, nil)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	// A replacement without an old version covers every version of the path;
	// one with a version covers only that version.
	replaced := make(map[module.Version]bool, len(file.Replace))
	var pins pinList
	for _, replace := range file.Replace {
		replaced[replace.Old] = true
		switch {
		case replace.New.Version == "":
			// A directory replacement builds from this checkout, which this
			// check already scans.
		case isSiblingModule(replace.New.Path):
			pins.add(goModulePin(name, replace.New))
		case isSiblingModule(replace.Old.Path):
			pins.problems = append(pins.problems, fmt.Errorf(
				"%s: replace %s => %s %s: a sibling module must come from its own repository, not a fork",
				name, replace.Old.Path, replace.New.Path, replace.New.Version))
		}
	}
	for _, require := range file.Require {
		if replaced[require.Mod] || replaced[module.Version{Path: require.Mod.Path}] ||
			!isSiblingModule(require.Mod.Path) {
			continue
		}
		pin, err := goModulePin(name, require.Mod)
		pins.add(pin, err)
		if err == nil {
			index.goMod.add(name, require.Mod.Path, require.Mod.Version)
		}
	}
	return pins.pins, errors.Join(pins.problems...)
}

// goModulePin maps a sibling module version to the GitHub revision it
// names. A pseudo-version names a commit; any other version names a tag,
// prefixed by the module's directory when the module is not at the
// repository root.
func goModulePin(name string, version module.Version) (Pin, error) {
	source := fmt.Sprintf("%s: %s %s", name, version.Path, version.Version)
	prefix, _, ok := module.SplitPathVersion(version.Path)
	if !ok {
		return Pin{}, fmt.Errorf("%s: invalid module path", source)
	}
	repo, dir, _ := siblingRepo(prefix)
	ref, err := goRef(version.Version)
	if err != nil {
		return Pin{}, fmt.Errorf("%s: %w", source, err)
	}
	if dir != "" && !module.IsPseudoVersion(version.Version) {
		ref = path.Join(dir, ref)
	}
	return newPin(repo, ref, source)
}

// goRef returns the commit a pseudo-version names, or version itself, which
// is then a tag or a commit hash.
func goRef(version string) (string, error) {
	if module.IsPseudoVersion(version) {
		return module.PseudoVersionRev(version)
	}
	return strings.TrimSuffix(version, "+incompatible"), nil
}

type (
	literalAssign struct {
		value     string
		order     int
		immediate bool
	}
	shellAssign struct {
		cmd       string
		order     int
		immediate bool
	}
)

func isImmediateMakeOp(op string) bool {
	return op == ":=" || op == "::=" || op == ":::="
}

func endsWithContinuation(line string) bool {
	n := 0
	for i := len(line) - 1; i >= 0 && line[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// goRunPins finds go run and go install pins. The version is resolved against
// the repository root, which is where every kenn-io module lives. A version
// may name a variable that the same Makefile assigns once, either literally or
// via a recognized $(shell ...) expression reading .custom-gcl.yml or go.mod.
func goRunPins(name string, data []byte, index *pinIndex) ([]Pin, error) {
	literalVars := map[string]literalAssign{}
	shellVars := map[string]shellAssign{}
	seenVars := map[string]bool{}
	rawAssignments := map[string][]string{}
	invalidateVar := func(key string) {
		seenVars[key] = true
		delete(literalVars, key)
		delete(shellVars, key)
	}

	inRecipe := false
	hasInclude := false
	defineVar := ""
	assignOrder := 0
	lines := strings.Split(string(data), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if defineVar != "" {
			if makeEndefLine.MatchString(line) {
				defineVar = ""
				continue
			}
			rawAssignments[defineVar] = append(rawAssignments[defineVar], strings.TrimSpace(line))
			continue
		}
		// Join backslash-continued non-recipe logical lines (GNU Make collapses
		// `\<newline>[ \t]*` to a single space outside recipes).
		if !inRecipe || !strings.HasPrefix(line, "\t") {
			for endsWithContinuation(line) && i+1 < len(lines) {
				i++
				next := strings.TrimLeft(strings.TrimSuffix(lines[i], "\r"), " \t")
				line = strings.TrimRight(line[:len(line)-1], " \t") + " " + next
			}
		}
		if match := makeDefineLine.FindStringSubmatch(line); match != nil {
			defineVar = match[1]
			invalidateVar(defineVar)
			inRecipe = false
			continue
		}
		if makeIncludeLine.MatchString(line) {
			hasInclude = true
			inRecipe = false
			continue
		}
		if makeConditionalLine.MatchString(line) {
			continue
		}
		if match := makeTargetVarLine.FindStringSubmatch(line); match != nil {
			rawAssignments[match[1]] = append(rawAssignments[match[1]], match[3])
			invalidateVar(match[1])
			inRecipe = false
			continue
		}
		if match := makeAssignmentLine.FindStringSubmatch(line); match != nil {
			indent, key, preOpSpace, op, value := match[1], match[2], match[3], match[4], match[5]
			isTabIndented := strings.Contains(indent, "\t")
			// After a rule line, a tab-indented `VAR=val cmd` with no space
			// before `=` is a shell recipe command rather than a Make assignment.
			if isTabIndented && inRecipe && op == "=" && preOpSpace == "" {
				continue
			}
			rawAssignments[key] = append(rawAssignments[key], value)
			if !isTabIndented {
				inRecipe = false
			}
			if isTabIndented || seenVars[key] || op == "+=" || op == "!=" {
				invalidateVar(key)
				continue
			}
			seenVars[key] = true
			assignOrder++
			switch cmd, isShell := parseMakeShell(value); {
			case isShell:
				shellVars[key] = shellAssign{cmd: cmd, order: assignOrder, immediate: isImmediateMakeOp(op)}
			case value != "" && !strings.ContainsAny(value, " \t"):
				literalVars[key] = literalAssign{value: value, order: assignOrder, immediate: isImmediateMakeOp(op)}
			}
			continue
		}
		if makeRuleLine.MatchString(line) {
			inRecipe = true
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(line, "\t") && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			inRecipe = false
		}
	}

	resolvedLiterals := resolveLiteralVars(literalVars)
	goModOverride := hasGoModSelectionOverride(rawAssignments, resolvedLiterals)

	isSiblingPrefix := func(v string) bool {
		return v == "go.kenn.io" || strings.HasPrefix(v, "go.kenn.io/")
	}

	moduleVars := map[string]string{}
	siblingModuleVars := map[string]bool{}
	for k, v := range resolvedLiterals {
		if isSiblingPrefix(v) && !strings.Contains(v, "$") {
			moduleVars[k] = v
			siblingModuleVars[k] = true
		}
	}
	for k, values := range rawAssignments {
		for _, v := range values {
			if isSiblingPrefix(v) || isSiblingPrefix(expandLiteralVars(v, resolvedLiterals)) {
				siblingModuleVars[k] = true
				break
			}
		}
	}
	for range len(rawAssignments) {
		changed := false
		for k, values := range rawAssignments {
			if siblingModuleVars[k] {
				continue
			}
			for _, v := range values {
				if referencesAnyVar(v, siblingModuleVars) {
					siblingModuleVars[k] = true
					changed = true
					break
				}
			}
		}
		if !changed {
			break
		}
	}

	// An unscanned include can override any Make variable, so reject all
	// variable-derived module paths and versions while still checking literal pins.
	if hasInclude {
		moduleVars = nil
		resolvedLiterals = nil
		shellVars = nil
	}

	expanded := data
	if len(moduleVars) > 0 {
		expanded = []byte(expandLiteralVars(string(data), moduleVars))
	}
	// Expand literal subpath variables inside go.kenn.io/...@ package prefixes
	// while keeping the @VERSION portion intact for Source and shell resolution.
	if len(resolvedLiterals) > 0 {
		expanded = goRunToken.ReplaceAllFunc(expanded, func(token []byte) []byte {
			pkg := string(token[:len(token)-1])
			return []byte(expandLiteralVars(pkg, resolvedLiterals) + "@")
		})
	}

	makefileDir := path.Dir(name)
	var pins pinList
	// Reject ambiguous sibling module-path variables referenced in a @VERSION pin,
	// as well as any remaining unresolved variable in a go.kenn.io/...@ package path.
	for _, match := range makeModuleRunRef.FindAllSubmatch(expanded, -1) {
		key := string(match[1])
		if key == "" {
			key = string(match[2])
		}
		if siblingModuleVars[key] {
			pins.add(Pin{}, fmt.Errorf("%s: ambiguous sibling module variable %q in %s", name, key, match[0]))
		}
	}
	for _, token := range goRunToken.FindAll(expanded, -1) {
		pkg := string(token[:len(token)-1])
		if strings.Contains(pkg, "$") {
			pins.add(Pin{}, fmt.Errorf("%s: unsupported variable in package path %q", name, pkg))
		}
	}
	for _, match := range goRunPin.FindAllSubmatch(expanded, -1) {
		repo := string(match[1])
		rawVersion := string(match[2])
		source := fmt.Sprintf("%s: %s", name, match[0])
		var version string
		if refMatch := makeExactRef.FindStringSubmatch(rawVersion); refMatch != nil {
			if sa, ok := shellVars[refMatch[1]]; ok {
				cmdVars := resolvedLiterals
				if sa.immediate {
					cmdVars = priorResolvedLiterals(literalVars, resolvedLiterals, sa.order)
				}
				resolved, ok := resolveShellVersion(makefileDir, repo, expandLiteralVars(sa.cmd, cmdVars), goModOverride, index)
				if !ok {
					pins.add(Pin{}, fmt.Errorf("%s: unsupported revision %q from $(shell %s)", source, rawVersion, sa.cmd))
					continue
				}
				version = resolved
			} else {
				version = expandLiteralVars(rawVersion, resolvedLiterals)
			}
		} else {
			version = expandLiteralVars(rawVersion, resolvedLiterals)
		}
		ref, err := goRef(version)
		if err != nil {
			pins.add(Pin{}, fmt.Errorf("%s: %w", source, err))
			continue
		}
		pins.add(newPin(repo, ref, source))
	}
	return pins.pins, errors.Join(pins.problems...)
}

func priorResolvedLiterals(literalVars map[string]literalAssign, resolved map[string]string, order int) map[string]string {
	out := make(map[string]string, len(resolved))
	for k, v := range resolved {
		if entry, ok := literalVars[k]; ok && entry.order < order {
			out[k] = v
		}
	}
	return out
}

// resolveLiteralVars expands acyclic single-token literal Make variables with
// cycle detection, immediate-assignment ordering checks (including transitive
// references through earlier recursive `=` variables), and an expansion size
// cap so cyclic or doubling assignments cannot exhaust memory.
func resolveLiteralVars(literalVars map[string]literalAssign) map[string]string {
	const maxExpandedLen = 4096
	type resolveKey struct {
		key   string
		limit int // 0 = unbounded; >0 = referenced vars must have order < limit
	}
	memo := make(map[resolveKey]string, len(literalVars))
	state := make(map[resolveKey]uint8, len(literalVars)) // 1=visiting, 2=done, 3=invalid
	var resolve func(string, int) (string, bool)
	resolve = func(key string, limit int) (string, bool) {
		rk := resolveKey{key: key, limit: limit}
		switch state[rk] {
		case 1, 3:
			state[rk] = 3
			return "", false
		case 2:
			return memo[rk], true
		}
		entry, ok := literalVars[key]
		if !ok {
			return "", false
		}
		nextLimit := limit
		if entry.immediate && (nextLimit == 0 || entry.order < nextLimit) {
			nextLimit = entry.order
		}
		raw := entry.value
		state[rk] = 1
		var b strings.Builder
		for i := 0; i < len(raw); {
			if raw[i] != '$' {
				b.WriteByte(raw[i])
				i++
			} else if i+1 < len(raw) && raw[i+1] == '$' {
				b.WriteString("$$")
				i += 2
			} else if loc := makeReference.FindStringSubmatchIndex(raw[i:]); loc != nil && loc[0] == 0 {
				ref := raw[i+loc[2] : i+loc[3]]
				if refEntry, exists := literalVars[ref]; exists {
					if nextLimit > 0 && refEntry.order >= nextLimit {
						state[rk] = 3
						return "", false
					}
					val, ok := resolve(ref, nextLimit)
					if !ok {
						state[rk] = 3
						return "", false
					}
					b.WriteString(val)
				} else {
					b.WriteString(raw[i : i+loc[1]])
				}
				i += loc[1]
			} else {
				b.WriteByte(raw[i])
				i++
			}
			if b.Len() > maxExpandedLen {
				state[rk] = 3
				return "", false
			}
		}
		val := b.String()
		memo[rk] = val
		state[rk] = 2
		return val, true
	}
	resolved := make(map[string]string, len(literalVars))
	for key := range literalVars {
		if val, ok := resolve(key, 0); ok {
			resolved[key] = val
		}
	}
	return resolved
}

func referencesAnyVar(s string, vars map[string]bool) bool {
	for i := 0; i < len(s); {
		if s[i] != '$' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			i += 2
			continue
		}
		if loc := makeReference.FindStringSubmatchIndex(s[i:]); loc != nil && loc[0] == 0 {
			if vars[s[i+loc[2]:i+loc[3]]] {
				return true
			}
			i += loc[1]
			continue
		}
		if i+1 < len(s) && vars[s[i+1:i+2]] {
			return true
		}
		i++
	}
	return false
}

func hasGoModSelectionOverride(rawAssignments map[string][]string, resolvedLiterals map[string]string) bool {
	for _, value := range rawAssignments["GOWORK"] {
		expanded := strings.TrimSpace(expandLiteralVars(value, resolvedLiterals))
		if expanded != "" && expanded != "off" {
			return true
		}
	}
	for _, value := range rawAssignments["GOFLAGS"] {
		expanded := strings.TrimSpace(expandLiteralVars(value, resolvedLiterals))
		if expanded == "$(shell go env GOFLAGS)" {
			continue
		}
		if strings.Contains(expanded, "$") || strings.Contains(expanded, "-modfile") || strings.Contains(expanded, "-overlay") {
			return true
		}
	}
	return false
}

// parseMakeShell extracts the inner command from a $(shell ...) or ${shell ...}
// assignment value, rejecting trailing text or unbalanced delimiters.
func parseMakeShell(value string) (string, bool) {
	var openDelim, closeDelim byte
	var rest string
	switch {
	case strings.HasPrefix(value, "$(shell ") || strings.HasPrefix(value, "$(shell\t"):
		openDelim, closeDelim = '(', ')'
		rest = value[len("$(shell"):]
	case strings.HasPrefix(value, "${shell ") || strings.HasPrefix(value, "${shell\t"):
		openDelim, closeDelim = '{', '}'
		rest = value[len("${shell"):]
	default:
		return "", false
	}
	depth := 1
	for i := range len(rest) {
		switch rest[i] {
		case openDelim:
			depth++
		case closeDelim:
			depth--
			if depth == 0 {
				if i != len(rest)-1 {
					return "", false
				}
				return strings.TrimSpace(rest[:i]), true
			}
		}
	}
	return "", false
}

// expandLiteralVars replaces single-token Make variable references while
// preserving Make-escaped $$ sequences.
func expandLiteralVars(s string, vars map[string]string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteString("$$")
			i += 2
			continue
		}
		if loc := makeReference.FindStringSubmatchIndex(s[i:]); loc != nil && loc[0] == 0 {
			name := s[i+loc[2] : i+loc[3]]
			if value, ok := vars[name]; ok {
				b.WriteString(value)
			} else {
				b.WriteString(s[i : i+loc[1]])
			}
			i += loc[1]
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// hasMakeExpansion reports whether s contains any unescaped $ (such as $X,
// $@, $(...), or ${...}). GNU Make expands all of these before invoking the
// shell, including inside single quotes.
func hasMakeExpansion(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			i++
			continue
		}
		return true
	}
	return false
}

// splitShellWords tokenizes a single simple shell command. It fails closed on
// pipelines, command lists (;, &&, ||), subshells, redirections, comments,
// unclosed quotes, Make expansions, or shell variable expansions outside
// single quotes.
func splitShellWords(cmd string) ([]string, bool) {
	if hasMakeExpansion(cmd) {
		return nil, false
	}
	var words []string
	var token strings.Builder
	inToken := false
	flush := func() {
		if inToken {
			words = append(words, token.String())
			token.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(cmd); {
		ch := cmd[i]
		switch ch {
		case ' ', '\t':
			flush()
			i++
		case '|', ';', '&', '`', '<', '>', '(', ')', '#', '$', '\n', '\r':
			return nil, false
		case '\'':
			inToken = true
			i++
			closed := false
			for i < len(cmd) {
				if cmd[i] == '\'' {
					i++
					closed = true
					break
				}
				// GNU Make reduces $$ to a literal $ before /bin/sh sees the
				// single-quoted string.
				if cmd[i] == '$' && i+1 < len(cmd) && cmd[i+1] == '$' {
					token.WriteByte('$')
					i += 2
					continue
				}
				token.WriteByte(cmd[i])
				i++
			}
			if !closed {
				return nil, false
			}
		case '"':
			inToken = true
			i++
			closed := false
			for i < len(cmd) {
				c := cmd[i]
				if c == '"' {
					i++
					closed = true
					break
				}
				if c == '`' || c == '$' {
					return nil, false
				}
				if c == '\\' && i+1 < len(cmd) {
					next := cmd[i+1]
					if next == '"' || next == '\\' || next == '$' || next == '`' {
						token.WriteByte(next)
						i += 2
						continue
					}
				}
				token.WriteByte(c)
				i++
			}
			if !closed {
				return nil, false
			}
		case '\\':
			if i+1 >= len(cmd) {
				return nil, false
			}
			inToken = true
			token.WriteByte(cmd[i+1])
			i += 2
		default:
			inToken = true
			token.WriteByte(ch)
			i++
		}
	}
	flush()
	if len(words) == 0 {
		return nil, false
	}
	return words, true
}

func resolveShellVersion(makefileDir, repo, cmd string, goModOverride bool, index *pinIndex) (string, bool) {
	words, ok := splitShellWords(cmd)
	if !ok {
		return "", false
	}
	if !goModOverride {
		if version, ok := resolveGoListVersion(makefileDir, repo, words, index); ok {
			return version, true
		}
	}
	return resolveCustomGCLVersion(makefileDir, repo, words, index)
}

// resolveGoListVersion recognizes `go list -m -f '{{.Version}}' <module>`
// reading go.mod in makefileDir when the module is an unreplaced root sibling.
func resolveGoListVersion(makefileDir, repo string, words []string, index *pinIndex) (string, bool) {
	if len(words) < 4 || words[0] != "go" || words[1] != "list" {
		return "", false
	}
	var hasM bool
	var format string
	var hasFormat bool
	var positional []string
	for i := 2; i < len(words); {
		arg := words[i]
		switch {
		case arg == "-m":
			hasM = true
			i++
		case arg == "-f" && i+1 < len(words):
			if hasFormat {
				return "", false
			}
			format = words[i+1]
			hasFormat = true
			i += 2
		case strings.HasPrefix(arg, "-f="):
			if hasFormat {
				return "", false
			}
			format = strings.TrimPrefix(arg, "-f=")
			hasFormat = true
			i++
		case strings.HasPrefix(arg, "-"):
			return "", false
		default:
			positional = append(positional, arg)
			i++
		}
	}
	if !hasM || format != "{{.Version}}" || len(positional) != 1 {
		return "", false
	}
	modPath := positional[0]
	prefix, _, ok := module.SplitPathVersion(modPath)
	if !ok {
		return "", false
	}
	modRepo, modDir, ok := siblingRepo(prefix)
	if !ok || modRepo != repo || modDir != "" {
		return "", false
	}
	return index.goMod.unique(path.Join(makefileDir, "go.mod"), modPath)
}

// resolveCustomGCLVersion recognizes `sed -n 's/<pattern>/\1/p' <path>` reading
// a single-plugin .custom-gcl.yml and verifies that running the substitution on
// the actual file prints only the parsed plugin version.
func resolveCustomGCLVersion(makefileDir, repo string, words []string, index *pinIndex) (string, bool) {
	if len(words) != 4 || words[0] != "sed" || words[1] != "-n" {
		return "", false
	}
	re, ok := parseCustomGCLSed(words[2])
	if !ok {
		return "", false
	}
	target, ok := safeRelativeFile(makefileDir, words[3])
	if !ok || path.Base(target) != ".custom-gcl.yml" {
		return "", false
	}
	entry, ok := index.customGCL[target]
	if !ok || entry.repo != repo {
		return "", false
	}
	var outputs []string
	for line := range strings.SplitSeq(string(entry.data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		loc := re.FindStringSubmatchIndex(line)
		if loc == nil {
			continue
		}
		if len(loc) < 4 || loc[2] < 0 || loc[3] < 0 {
			return "", false
		}
		outputs = append(outputs, line[:loc[0]]+line[loc[2]:loc[3]]+line[loc[1]:])
	}
	if len(outputs) != 1 || outputs[0] != entry.version {
		return "", false
	}
	return entry.version, true
}

// parseCustomGCLSed parses a single `s<delim><BRE><delim>\1<delim>p` expression
// and compiles its BRE pattern into a Go regular expression with one capture group.
func parseCustomGCLSed(expr string) (*regexp.Regexp, bool) {
	if len(expr) < 6 || expr[0] != 's' {
		return nil, false
	}
	delim := expr[1]
	if delim == '\\' || delim == ' ' || delim == '\t' ||
		(delim >= 'a' && delim <= 'z') || (delim >= 'A' && delim <= 'Z') || (delim >= '0' && delim <= '9') {
		return nil, false
	}
	var parts []string
	var cur strings.Builder
	for i := 2; i < len(expr); i++ {
		if expr[i] == '\\' && i+1 < len(expr) {
			cur.WriteByte(expr[i])
			cur.WriteByte(expr[i+1])
			i++
			continue
		}
		if expr[i] == delim {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(expr[i])
	}
	parts = append(parts, cur.String())
	if len(parts) != 3 || parts[1] != `\1` || parts[2] != "p" {
		return nil, false
	}
	return breToRegexp(parts[0])
}

// breToRegexp converts a POSIX BRE pattern with one `\(...\)` capture group
// into an RE2 regexp. Unsupported BRE features fail closed.
func breToRegexp(pattern string) (*regexp.Regexp, bool) {
	var b strings.Builder
	groups := 0
	depth := 0
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '\\':
			if i+1 >= len(pattern) {
				return nil, false
			}
			next := pattern[i+1]
			i++
			switch next {
			case '(':
				groups++
				depth++
				b.WriteByte('(')
			case ')':
				if depth == 0 {
					return nil, false
				}
				depth--
				b.WriteByte(')')
			case '+', '?':
				b.WriteByte(next)
			case 's':
				b.WriteString(`\s`)
			case '.', '*', '[', ']', '^', '$', '\\':
				b.WriteByte('\\')
				b.WriteByte(next)
			case '"', '/', '|':
				b.WriteString(regexp.QuoteMeta(string(next)))
			default:
				return nil, false
			}
		case '[':
			b.WriteByte('[')
			i++
			if i < len(pattern) && pattern[i] == '^' {
				b.WriteByte('^')
				i++
			}
			if i < len(pattern) && pattern[i] == ']' {
				b.WriteByte(']')
				i++
			}
			closed := false
			for i < len(pattern) {
				if pattern[i] == '[' && i+1 < len(pattern) && pattern[i+1] == ':' {
					end := strings.Index(pattern[i+2:], ":]")
					if end < 0 {
						return nil, false
					}
					b.WriteString(pattern[i : i+2+end+2])
					i += 2 + end + 2
					continue
				}
				b.WriteByte(pattern[i])
				if pattern[i] == ']' {
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, false
			}
		case '(', ')', '+', '?', '|', '{', '}':
			b.WriteByte('\\')
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	if groups != 1 || depth != 0 {
		return nil, false
	}
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, false
	}
	return re, true
}

// safeRelativeFile resolves rel relative to baseDir while rejecting absolute
// paths, shell variable expansions, and any `..` traversal segment.
func safeRelativeFile(baseDir, rel string) (string, bool) {
	if rel == "" || path.IsAbs(rel) || strings.Contains(rel, "$") {
		return "", false
	}
	if slices.Contains(strings.Split(rel, "/"), "..") {
		return "", false
	}
	return path.Join(baseDir, rel), true
}

// golangciPins reads the module plugins golangci-lint builds into custom-gcl.
func golangciPins(name string, data []byte, index *pinIndex) ([]Pin, error) {
	var config struct {
		Plugins []struct {
			Module  string `json:"module"`
			Version string `json:"version"`
			Path    string `json:"path"`
		} `json:"plugins"`
	}
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var pins pinList
	var versionedPlugins int
	var singleRepo, singleVersion string
	for _, plugin := range config.Plugins {
		if plugin.Version != "" {
			versionedPlugins++
		}
		// A plugin with a path builds from this checkout.
		if plugin.Path == "" && isSiblingModule(plugin.Module) {
			pin, err := goModulePin(name, module.Version{Path: plugin.Module, Version: plugin.Version})
			pins.add(pin, err)
			if err == nil {
				singleRepo = pin.Repo
				singleVersion = plugin.Version
			}
		}
	}
	// Only index single-plugin configs so line-oriented sed patterns cannot
	// ambiguously match another plugin's version line.
	if versionedPlugins == 1 && singleRepo != "" {
		index.customGCL[name] = customGCLPin{
			repo:    singleRepo,
			version: singleVersion,
			data:    data,
		}
	}
	return pins.pins, errors.Join(pins.problems...)
}

func gitPins(name string, data []byte, _ *pinIndex) ([]Pin, error) {
	var pins pinList
	for _, match := range gitPin.FindAllSubmatch(data, -1) {
		pins.add(newPin(string(match[1]), string(match[2]), fmt.Sprintf("%s: %s", name, match[0])))
	}
	return pins.pins, errors.Join(pins.problems...)
}

// newPin validates repo and ref before they go into a GitHub API path.
// Neither may contain URL syntax, and ref may not contain ".." because the
// check builds a "main...REF" comparison from it.
func newPin(repo, ref, source string) (Pin, error) {
	if !safeRepo.MatchString(repo) {
		return Pin{}, fmt.Errorf("%s: unsupported repository name %q", source, repo)
	}
	if !safeRef.MatchString(ref) || strings.Contains(ref, "..") {
		return Pin{}, fmt.Errorf("%s: unsupported revision %q", source, ref)
	}
	return Pin{Repo: repo, Ref: ref, Source: source}, nil
}

// pinList gathers one file's pins and problems. package.json and bun.lock
// repeat each dependency, so it keeps one copy of each.
type pinList struct {
	pins     []Pin
	problems []error
}

func (l *pinList) add(pin Pin, err error) {
	switch {
	case err != nil:
		l.problems = append(l.problems, err)
	case !slices.Contains(l.pins, pin):
		l.pins = append(l.pins, pin)
	}
}
