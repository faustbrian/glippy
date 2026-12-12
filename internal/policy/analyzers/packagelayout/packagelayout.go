// Package packagelayout checks the files, subpackages, and file contents of
// packages that match a structural package pattern.
package packagelayout

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const ruleID = "architecture/package-layout"

// maxEntries bounds the configured layouts and each layout's lists.
const maxEntries = 1024

// Rule is the stable metadata for package layout policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryArchitecture,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Code outside the agreed package layout scatters responsibilities that the layout keeps in known places.",
	Remediation: "Move or rename the code to fit the configured layout, or change the layout deliberately.",
	IntroducedVersion: "1.2.0",
}

type compiledContent struct {
	files string
	require []string
	deny []string
}

type compiledLayout struct {
	pattern policy.PackagePattern
	required []string
	optional []string
	requiredSubpackages []string
	subpackages []string
	closed bool
	contents []compiledContent
}

type packageFile struct {
	name string
	path string
	syntax *ast.File
}

// New validates the package-layouts policy and constructs an analyzer.
func New(entries []policy.PackageLayoutPolicy) (*analysis.Analyzer, error) {
	if len(entries) > maxEntries {
		return nil, fmt.Errorf("package-layouts accepts at most %d entries", maxEntries)
	}
	layouts := make([]compiledLayout, 0, len(entries))
	for index, entry := range entries {
		layout, err := compileLayout(entry)
		if err != nil {
			return nil, fmt.Errorf("package-layouts entry %d: %w", index, err)
		}
		layouts = append(layouts, layout)
	}
	// Each analysis run constructs its own analyzer, so the reader's memo and
	// read set never outlive one run's view of the file system.
	shared := &directoryReader{}
	return &analysis.Analyzer{
		Name: "packagelayout",
		Doc: Rule.Rationale,
		ResultType: reflect.TypeFor[*ReadSet](),
		Run: func(pass *analysis.Pass) (any, error) {
			reader := &passReader{shared: shared, reads: make(map[string]cache.Digest)}
			if len(layouts) == 0 {
				return reader.readSet(), nil
			}
			files := packageFiles(pass)
			if len(files) == 0 {
				return reader.readSet(), nil
			}
			for _, layout := range layouts {
				if err := checkLayout(pass, layout, files, reader); err != nil {
					return nil, err
				}
				checkSubpackage(pass, layout, files[0])
				if err := checkAncestorSubpackages(pass, layout, files[0], reader);
					err != nil {
					return nil, err
				}
			}
			return reader.readSet(), nil
		},
	}, nil
}

// ReadSet is the analyzer's result for one package: every directory its
// findings rest on, with a digest of what was read there. The package's
// findings, including whether it reports for a directory without Go files,
// depend on the file system only through these listings, so they stay valid
// while every listed directory still has the same digest, which
// [ListingDigest] recomputes. The set includes the listings behind answers
// the run memoized while checking an earlier package. A directory the
// findings read with two different listings carries a digest no listing
// produces, so a result holding it is never current.
type ReadSet struct {
	listings map[string]cache.Digest
}

// DirectoryReads returns the listed directories and their digests.
func (r *ReadSet) DirectoryReads() map[string]cache.Digest {
	if r == nil {
		return map[string]cache.Digest{}
	}
	return maps.Clone(r.listings)
}

// ListingDigest lists directory as the analyzer does and returns the digest
// of what it reads there: the sorted package subdirectory names and whether
// the directory holds a Go file the go command would build.
func ListingDigest(directory string) (cache.Digest, error) {
	listing, err := listDirectory(directory)
	if err != nil {
		return cache.Digest{}, err
	}
	return listing.digest(), nil
}

func compileLayout(entry policy.PackageLayoutPolicy) (compiledLayout, error) {
	pattern, err := policy.ParsePackagePattern(entry.Pattern)
	if err != nil {
		return compiledLayout{}, fmt.Errorf("pattern %q: %w", entry.Pattern, err)
	}
	layout := compiledLayout{pattern: pattern, closed: entry.Closed}
	for _, list := range
		[]struct {
			key string
			values []string
			target *[]string
			goFile bool
		}{
			{"required-files", entry.RequiredFiles, &layout.required, true},
			{"optional-files", entry.OptionalFiles, &layout.optional, true},
			{
				"required-subpackages",
				entry.RequiredSubpackages,
				&layout.requiredSubpackages,
				false,
			},
			{"subpackages", entry.Subpackages, &layout.subpackages, false},
		} {
		if len(list.values) > maxEntries {
			return compiledLayout{}, fmt.Errorf(
				"%s accepts at most %d entries",
				list.key,
				maxEntries,
			)
		}
		for _, value := range list.values {
			err := validateName(value, pattern, list.goFile)
			if err == nil && list.target == &layout.requiredSubpackages {
				err = validateRequiredSubpackage(value)
			}
			if err != nil {
				return compiledLayout{}, fmt.Errorf(
					"%s %q: %w",
					list.key,
					value,
					err,
				)
			}
		}
		*list.target = slices.Clone(list.values)
	}
	if len(entry.Contents) > maxEntries {
		return compiledLayout{}, fmt.Errorf(
			"contents accepts at most %d entries",
			maxEntries,
		)
	}
	for index, content := range entry.Contents {
		compiled, err := compileContent(content, pattern)
		if err != nil {
			return compiledLayout{}, fmt.Errorf("contents entry %d: %w", index, err)
		}
		layout.contents = append(layout.contents, compiled)
	}
	if !layout.closed &&
		len(layout.required) == 0 &&
		len(layout.requiredSubpackages) == 0 &&
		len(layout.contents) == 0 {
		return compiledLayout{}, errors.New(
			"layout has no enforceable policy; set required-files, required-subpackages, contents, or closed",
		)
	}
	if pattern.Tree() &&
		(layout.closed ||
			len(layout.required) != 0 ||
			len(layout.requiredSubpackages) != 0) {
		return compiledLayout{}, errors.New(
			"a /... pattern takes only contents; required-files, required-subpackages, and closed apply to one package level",
		)
	}
	if !layout.closed && (len(layout.optional) != 0 || len(layout.subpackages) != 0) {
		return compiledLayout{}, errors.New(
			"optional-files and subpackages only apply to a closed layout",
		)
	}
	return layout, nil
}

func compileContent(
	content policy.PackageLayoutContentPolicy,
	pattern policy.PackagePattern,
) (compiledContent, error) {
	if err := validateName(content.Files, pattern, true); err != nil {
		return compiledContent{}, fmt.Errorf("files %q: %w", content.Files, err)
	}
	if len(content.Require) == 0 && len(content.Deny) == 0 {
		return compiledContent{}, errors.New("contents entry needs require or deny text")
	}
	if len(content.Require) > maxEntries || len(content.Deny) > maxEntries {
		return compiledContent{}, fmt.Errorf(
			"require and deny accept at most %d entries",
			maxEntries,
		)
	}
	for _, text := range slices.Concat(content.Require, content.Deny) {
		if text == "" {
			return compiledContent{}, errors.New(
				"require and deny text must not be empty",
			)
		}
		if strings.Contains(text, policy.PackagePlaceholder) && !pattern.Captures() {
			return compiledContent{}, fmt.Errorf(
				"text %q names {package}, which the layout pattern does not capture",
				text,
			)
		}
	}
	return compiledContent{
		files: content.Files,
		require: slices.Clone(content.Require),
		deny: slices.Clone(content.Deny),
	}, nil
}

// validateName checks one file or subpackage name pattern. File patterns
// must end in .go, because the rule sees only Go files.
func validateName(name string, pattern policy.PackagePattern, goFile bool) error {
	if name == "" || strings.Contains(name, "/") {
		return errors.New("must be a non-empty name without a slash")
	}
	if goFile && !strings.HasSuffix(name, ".go") {
		return errors.New("must end in .go, because only Go files are checked")
	}
	if strings.Contains(name, policy.PackagePlaceholder) && !pattern.Captures() {
		return errors.New("names {package}, which the layout pattern does not capture")
	}
	if _, err := path.Match(strings.ReplaceAll(name, policy.PackagePlaceholder, "x"), "");
		err != nil {
		return fmt.Errorf("is not a valid path.Match pattern: %w", err)
	}
	return nil
}

// validateRequiredSubpackage rejects a name that no package directory can
// have, which would report every matching package forever.
func validateRequiredSubpackage(name string) error {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" {
		return errors.New(
			"can never match, because the go command ignores directories named testdata or starting with . or _",
		)
	}
	return nil
}

func packageFiles(pass *analysis.Pass) []packageFile {
	files := make([]packageFile, 0, len(pass.Files))
	for _, syntax := range pass.Files {
		filename := pass.Fset.File(syntax.Pos()).Name()
		// An augmented test variant stands in for a package whose ordinary
		// variant was not loaded; its test files are not part of the layout.
		if strings.HasSuffix(filename, "_test.go") {
			continue
		}
		files = append(
			files,
			packageFile{name: filepath.Base(filename), path: filename, syntax: syntax},
		)
	}
	slices.SortFunc(
		files,
		func(left, right packageFile) int {
			return strings.Compare(left.name, right.name)
		},
	)
	return files
}

// expand substitutes the captured segment into each name pattern.
func expand(names []string, captured string) []string {
	expanded := make([]string, len(names))
	for index, name := range names {
		expanded[index] = strings.ReplaceAll(name, policy.PackagePlaceholder, captured)
	}
	return expanded
}

// matchesAny reports whether name matches one of the validated patterns.
func matchesAny(patterns []string, name string) bool {
	return slices.ContainsFunc(
		patterns,
		func(pattern string) bool {
			matched, _ := path.Match(pattern, name)
			return matched
		},
	)
}

func checkLayout(
	pass *analysis.Pass,
	layout compiledLayout,
	files []packageFile,
	reader *passReader,
) error {
	captured, ok := layout.pattern.Match(pass.Pkg.Path())
	if !ok {
		return nil
	}
	required := expand(layout.required, captured)
	for _, pattern := range required {
		if !slices.ContainsFunc(
			files,
			func(file packageFile) bool {
				matched, _ := path.Match(pattern, file.name)
				return matched
			},
		) {
			reportAt(
				pass,
				files[0].syntax.Name,
				"%s: package %s has no file matching %s, as layout %s requires",
				ruleID,
				pass.Pkg.Path(),
				pattern,
				layout.pattern,
			)
		}
	}
	if layout.closed {
		expected := slices.Concat(required, expand(layout.optional, captured))
		for _, file := range files {
			if !matchesAny(expected, file.name) {
				reportAt(
					pass,
					file.syntax.Name,
					"%s: %s is not a file that closed layout %s expects",
					ruleID,
					file.name,
					layout.pattern,
				)
			}
		}
	}
	if len(layout.requiredSubpackages) != 0 {
		directory := filepath.Dir(files[0].path)
		listing, err := reader.list(directory)
		if err != nil {
			return err
		}
		reportMissingSubpackages(
			pass,
			layout,
			captured,
			pass.Pkg.Path(),
			listing.subdirectories,
			files[0],
		)
	}
	for _, content := range layout.contents {
		if err := checkContent(pass, content, captured, files); err != nil {
			return err
		}
	}
	return nil
}

// reportMissingSubpackages reports each required-subpackages pattern that
// matches none of subdirectories, the listing of packagePath's directory,
// at the package name of anchor. Any directory the go command could hold a
// package in counts, with or without Go files of its own, so a required
// subpackage may hold only deeper packages. The package directory's
// listing is part of the editor cache's identity, and every other directory
// the rule lists is recorded in the run's ReadSet, which the editor cache
// re-lists before it reuses a result.
func reportMissingSubpackages(
	pass *analysis.Pass,
	layout compiledLayout,
	captured string,
	packagePath string,
	subdirectories []string,
	anchor packageFile,
) {
	for _, pattern := range expand(layout.requiredSubpackages, captured) {
		if slices.ContainsFunc(
			subdirectories,
			func(name string) bool {
				matched, _ := path.Match(pattern, name)
				return matched
			},
		) {
			continue
		}
		reportAt(
			pass,
			anchor.syntax.Name,
			"%s: package %s has no subpackage directory matching %s, as layout %s requires",
			ruleID,
			packagePath,
			pattern,
			layout.pattern,
		)
	}
}

// directoryListing is what the rule reads of one directory.
type directoryListing struct {
	subdirectories []string
	goFiles bool
}

// digest identifies a listing; names cannot contain a NUL byte.
func (l directoryListing) digest() cache.Digest {
	parts := append(slices.Clone(l.subdirectories), strconv.FormatBool(l.goFiles))
	return cache.DigestOf([]byte(strings.Join(parts, "\x00")))
}

// listDirectory lists a directory's package subdirectories, sorted, and
// whether it holds a Go file the go command would build: one that is not a
// test file and whose name does not begin with a dot or an underscore.
func listDirectory(directory string) (directoryListing, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return directoryListing{}, fmt.Errorf(
			"list package directory %s: %w",
			directory,
			err,
		)
	}
	listing := directoryListing{subdirectories: packageSubdirectories(entries)}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() &&
			strings.HasSuffix(name, ".go") &&
			!strings.HasSuffix(name, "_test.go") &&
			!strings.HasPrefix(name, ".") &&
			!strings.HasPrefix(name, "_") {
			listing.goFiles = true
		}
	}
	return listing, nil
}

// checkAncestorSubpackages checks the required subpackages of each ancestor
// directory that matches the layout but holds no Go file the go command
// would build, so it is not a package that could report itself. One package
// reports for it: the one reached by descending from the ancestor into the
// first subdirectory, in name order, that leads to such a file, until a
// directory holds one. Subdirectories that lead to no such file, such as
// empty or test-only directories, are passed over.
// Only ancestors inside the package's module are checked, because import
// paths above a module root do not follow directories; without a module,
// as in GOPATH mode, import paths follow directories throughout.
func checkAncestorSubpackages(
	pass *analysis.Pass,
	layout compiledLayout,
	first packageFile,
	reader *passReader,
) error {
	if len(layout.requiredSubpackages) == 0 || layout.pattern.Tree() {
		return nil
	}
	segments := strings.Split(pass.Pkg.Path(), "/")
	directories := make([]string, len(segments))
	directories[len(segments) - 1] = filepath.Dir(first.path)
	for depth := len(segments) - 2; depth >= 0; depth-- {
		directories[depth] = filepath.Dir(directories[depth + 1])
	}
	for depth := 1; depth < len(segments); depth++ {
		ancestor := strings.Join(segments[:depth], "/")
		if pass.Module != nil &&
			pass.Module.Path != "" &&
			!withinModule(ancestor, pass.Module.Path) {
			continue
		}
		captured, ok := layout.pattern.Match(ancestor)
		if !ok {
			continue
		}
		listing, anchored, err := firstDescent(
			directories[depth - 1:],
			segments[depth:],
			reader,
		)
		if err != nil {
			return err
		}
		if anchored {
			reportMissingSubpackages(
				pass,
				layout,
				captured,
				ancestor,
				listing.subdirectories,
				first,
			)
		}
	}
	return nil
}

// firstDescent reports whether the package at the end of segments is the
// one that reports for the directory directories[0]: that directory and
// every directory between it and the package hold no Go file, and each
// segment is the first subdirectory of its parent that leads to one. It
// returns the listing of directories[0].
func firstDescent(
	directories []string,
	segments []string,
	reader *passReader,
) (directoryListing, bool, error) {
	var top directoryListing
	for index, segment := range segments {
		listing, err := reader.list(directories[index])
		if err != nil {
			return directoryListing{}, false, err
		}
		if index == 0 {
			top = listing
		}
		if listing.goFiles || !slices.Contains(listing.subdirectories, segment) {
			return directoryListing{}, false, nil
		}
		for _, subdirectory := range listing.subdirectories {
			if subdirectory == segment {
				break
			}
			found, err := reader.leadsToPackage(
				filepath.Join(directories[index], subdirectory),
			)
			if err != nil {
				return directoryListing{}, false, err
			}
			if found {
				return directoryListing{}, false, nil
			}
		}
	}
	return top, true, nil
}

// directoryReader memoizes, for one analysis run, which directories lead to
// a Go file the go command would build, with the listings each answer rests
// on, so the subtrees passed over by every package's descent are walked once.
type directoryReader struct {
	mu sync.Mutex
	leads map[string]leadAnswer
}

// leadAnswer is one memoized answer and the listings it rests on.
type leadAnswer struct {
	found bool
	reads map[string]cache.Digest
}

// passReader lists directories for one package and records every listing
// its answers rest on, including those behind memoized answers. list lists
// each directory once per package, so every layout the package checks sees
// the same listing; the readers that compute a memoized answer list on
// their own, and record marks any directory they saw differently.
type passReader struct {
	shared *directoryReader
	reads map[string]cache.Digest
	listings map[string]directoryListing
}

// conflictingListing stands for a directory whose answers rest on two
// different listings, read at different times. No current listing equals
// it, so a result that recorded it is never cached.
var conflictingListing = cache.DigestOf([]byte("conflicting directory listings"))

// list lists directory, once per package, and records what was read.
func (r *passReader) list(directory string) (directoryListing, error) {
	if listing, listed := r.listings[directory]; listed {
		return listing, nil
	}
	listing, err := listDirectory(directory)
	if err != nil {
		return directoryListing{}, err
	}
	if r.listings == nil {
		r.listings = make(map[string]directoryListing)
	}
	r.listings[directory] = listing
	r.record(directory, listing.digest())
	return listing, nil
}

// record notes that an answer rests on a directory's listing. A second,
// different listing of the same directory marks it conflicting.
func (r *passReader) record(directory string, digest cache.Digest) {
	if recorded, found := r.reads[directory]; found && recorded != digest {
		digest = conflictingListing
	}
	r.reads[directory] = digest
}

// recordAll records every listing another answer rests on.
func (r *passReader) recordAll(reads map[string]cache.Digest) {
	for directory, digest := range reads {
		r.record(directory, digest)
	}
}

// readSet returns the directories this package's findings rest on.
func (r *passReader) readSet() *ReadSet {
	return &ReadSet{listings: maps.Clone(r.reads)}
}

// leadsToPackage reports whether directory, or any package subdirectory
// below it, holds a Go file the go command would build. It stops at the
// first subdirectory, in name order, that does.
func (r *passReader) leadsToPackage(directory string) (bool, error) {
	r.shared.mu.Lock()
	answer, cached := r.shared.leads[directory]
	r.shared.mu.Unlock()
	if cached {
		r.recordAll(answer.reads)
		return answer.found, nil
	}
	own := &passReader{shared: r.shared, reads: make(map[string]cache.Digest)}
	listing, err := own.list(directory)
	if err != nil {
		return false, err
	}
	found := listing.goFiles
	for _, subdirectory := range listing.subdirectories {
		if found {
			break
		}
		found, err = own.leadsToPackage(filepath.Join(directory, subdirectory))
		if err != nil {
			return false, err
		}
	}
	r.shared.mu.Lock()
	if r.shared.leads == nil {
		r.shared.leads = make(map[string]leadAnswer)
	}
	r.shared.leads[directory] = leadAnswer{found: found, reads: own.reads}
	r.shared.mu.Unlock()
	r.recordAll(own.reads)
	return found, nil
}

// withinModule reports whether path is the module path or below it.
func withinModule(path, module string) bool {
	return path == module || strings.HasPrefix(path, module + "/")
}

// packageSubdirectories returns the names of the directories that can hold a
// package path segment. The go command ignores directories whose names begin
// with a dot or an underscore, and directories named testdata.
func packageSubdirectories(entries []fs.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() ||
			strings.HasPrefix(name, ".") ||
			strings.HasPrefix(name, "_") ||
			name == "testdata" {
			continue
		}
		names = append(names, name)
	}
	return names
}

func checkContent(
	pass *analysis.Pass,
	content compiledContent,
	captured string,
	files []packageFile,
) error {
	glob := strings.ReplaceAll(content.files, policy.PackagePlaceholder, captured)
	for _, file := range files {
		if matched, _ := path.Match(glob, file.name); !matched {
			continue
		}
		text, err := pass.ReadFile(file.path)
		if err != nil {
			return err
		}
		for _, required := range expand(content.require, captured) {
			if !bytes.Contains(text, []byte(required)) {
				reportAt(
					pass,
					file.syntax.Name,
					"%s: %s must contain %q",
					ruleID,
					file.name,
					required,
				)
			}
		}
		tokenFile := pass.Fset.File(file.syntax.Pos())
		for _, denied := range expand(content.deny, captured) {
			offset := bytes.Index(text, []byte(denied))
			if offset < 0 {
				continue
			}
			pass.Report(
				analysis.Diagnostic{
					Pos: tokenFile.Pos(offset),
					End: tokenFile.Pos(offset + len(denied)),
					Message: fmt.Sprintf(
						"%s: %s must not contain %q",
						ruleID,
						file.name,
						denied,
					),
				},
			)
		}
	}
	return nil
}

// checkSubpackage reports the analyzed package when one of its ancestors
// matches a closed layout and the next path segment below that ancestor
// matches no subpackages pattern, so a closed layout's descendants are
// checked without listing directories, even through directories without Go
// files. The shallowest such ancestor is reported.
func checkSubpackage(pass *analysis.Pass, layout compiledLayout, first packageFile) {
	if !layout.closed {
		return
	}
	segments := strings.Split(pass.Pkg.Path(), "/")
	for depth := 1; depth < len(segments); depth++ {
		ancestor := strings.Join(segments[:depth], "/")
		captured, ok := layout.pattern.Match(ancestor)
		if !ok {
			continue
		}
		allowed := slices.Concat(layout.requiredSubpackages, layout.subpackages)
		if matchesAny(expand(allowed, captured), segments[depth]) {
			return
		}
		reportAt(
			pass,
			first.syntax.Name,
			"%s: package %s is under %s, which closed layout %s does not expect in %s",
			ruleID,
			pass.Pkg.Path(),
			segments[depth],
			layout.pattern,
			ancestor,
		)
		return
	}
}

func reportAt(pass *analysis.Pass, node ast.Node, format string, arguments ...any) {
	pass.Report(
		analysis.Diagnostic{
			Pos: node.Pos(),
			End: node.End(),
			Message: fmt.Sprintf(format, arguments...),
		},
	)
}
