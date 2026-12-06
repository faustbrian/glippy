package analysis

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/rules"
)

// packageBuild collects the build facts of a loaded package: its module,
// what its //go:embed patterns leave out, and which imports come from a
// module replaced by a local directory.
func packageBuild(pkg *packages.Package) (rules.PackageBuild, error) {
	build := rules.PackageBuild{}
	if pkg.Module != nil {
		build.Module = pkg.Module.Path
	}
	exclusions, err := embedExclusions(pkg)
	if err != nil {
		return rules.PackageBuild{}, err
	}
	build.EmbedExclusions = exclusions
	for path, imported := range pkg.Imports {
		module := imported.Module
		if module == nil || module.Replace == nil || module.Replace.Version != "" {
			continue
		}
		build.LocalReplacements = append(
			build.LocalReplacements,
			rules.LocalReplacement{
				ImportPath: path,
				Module: module.Path,
				Directory: module.Replace.Path,
			},
		)
	}
	slices.SortFunc(
		build.LocalReplacements,
		func(left, right rules.LocalReplacement) int {
			return strings.Compare(left.ImportPath, right.ImportPath)
		},
	)
	return build, nil
}

// embedExclusions lists, for each //go:embed pattern of the package without
// the all: prefix, as written, the files and directories below a matched
// directory that the go command leaves out because their names begin with .
// or _. Like the go command, it does not descend into a directory that holds
// another module.
func embedExclusions(pkg *packages.Package) ([]rules.EmbedExclusion, error) {
	if len(pkg.EmbedPatterns) == 0 {
		return nil, nil
	}
	sources := slices.Concat(pkg.GoFiles, pkg.CompiledGoFiles)
	if len(sources) == 0 {
		return nil, fmt.Errorf("package %q has embed patterns but no source files", pkg.ID)
	}
	directory := filepath.Dir(sources[0])
	files := os.DirFS(directory)
	exclusions := make([]rules.EmbedExclusion, 0)
	for _, absolute := range slices.Compact(slices.Sorted(slices.Values(pkg.EmbedPatterns))) {
		// go/packages joins each pattern, as written, to the package
		// directory.
		written, err := filepath.Rel(directory, absolute)
		if err != nil {
			return nil, fmt.Errorf(
				"package %q embed pattern %q: %w",
				pkg.ID,
				absolute,
				err,
			)
		}
		pattern := filepath.ToSlash(written)
		if strings.HasPrefix(pattern, "all:") {
			continue
		}
		found, err := patternExclusions(files, pattern)
		if err != nil {
			return nil, fmt.Errorf(
				"package %q embed pattern %q: %w",
				pkg.ID,
				pattern,
				err,
			)
		}
		exclusions = append(exclusions, found...)
	}
	return exclusions, nil
}

// patternExclusions walks the directories one pattern matches in the
// package directory and returns the entries the go command leaves out.
func patternExclusions(files fs.FS, pattern string) ([]rules.EmbedExclusion, error) {
	matches, err := fs.Glob(files, pattern)
	if err != nil {
		return nil, err
	}
	exclusions := make([]rules.EmbedExclusion, 0)
	for _, match := range matches {
		info, err := fs.Stat(files, match)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		err = fs.WalkDir(
			files,
			match,
			func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				name := entry.Name()
				if path != match &&
					(strings.HasPrefix(name, ".") ||
						strings.HasPrefix(name, "_")) {
					exclusions = append(
						exclusions,
						rules.EmbedExclusion{Pattern: pattern, Path: path},
					)
					if entry.IsDir() {
						return fs.SkipDir
					}
					return nil
				}
				if !entry.IsDir() {
					return nil
				}
				_, err = fs.Stat(files, path + "/go.mod")
				switch {
				case err == nil:
					return fs.SkipDir
				case errors.Is(err, fs.ErrNotExist):
					return nil
				}
				return err
			},
		)
		if err != nil {
			return nil, err
		}
	}
	return exclusions, nil
}
