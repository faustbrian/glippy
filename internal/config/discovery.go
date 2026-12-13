package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// Selection identifies the project boundary and configuration for one input.
type Selection struct {
	Root string
	Path string
	Explicit bool
	// BaselineRoot anchors the configured baseline path, its entry keys, and
	// relative contract-files paths. It is Root, or the go.work directory of
	// a workspace member module that has no configuration of its own.
	BaselineRoot string
}

// PolicyRoot returns the directory that baseline and contract-files paths
// are relative to.
func (s Selection) PolicyRoot() string {
	if s.BaselineRoot != "" {
		return s.BaselineRoot
	}
	return s.Root
}

// ErrWorkspace marks a go.work file that cannot be parsed.
var ErrWorkspace = errors.New("malformed workspace")

// Discover selects one project configuration for an input path.
func Discover(inputPath, explicitPath string) (Selection, error) {
	return discover(inputPath, explicitPath, true)
}

// DiscoverFileContext selects configuration for an editor file path that may not exist yet.
func DiscoverFileContext(inputPath, explicitPath string) (Selection, error) {
	return discover(inputPath, explicitPath, false)
}

func discover(inputPath, explicitPath string, requireInput bool) (Selection, error) {
	absoluteInput, err := filepath.Abs(inputPath)
	if err != nil {
		return Selection{}, fmt.Errorf("resolve input path %q: %w", inputPath, err)
	}
	info, err := os.Stat(absoluteInput)
	if err != nil && (requireInput || !os.IsNotExist(err)) {
		return Selection{}, fmt.Errorf("inspect input path %q: %w", absoluteInput, err)
	}
	if !requireInput && err == nil && info.IsDir() {
		return Selection{}, fmt.Errorf("editor file path %q is a directory", absoluteInput)
	}
	start := absoluteInput
	if err != nil || !info.IsDir() {
		start = filepath.Dir(start)
	}
	root, err := findProjectRoot(start)
	if err != nil {
		return Selection{}, err
	}
	if explicitPath != "" {
		absoluteConfiguration, err := filepath.Abs(explicitPath)
		if err != nil {
			return Selection{}, fmt.Errorf(
				"resolve configuration path %q: %w",
				explicitPath,
				err,
			)
		}
		info, err := os.Stat(absoluteConfiguration)
		if err != nil {
			return Selection{}, fmt.Errorf(
				"inspect configuration path %q: %w",
				absoluteConfiguration,
				err,
			)
		}
		if !info.Mode().IsRegular() {
			return Selection{}, fmt.Errorf(
				"configuration path %q is not a regular file",
				absoluteConfiguration,
			)
		}
		return Selection{
			Root: root,
			Path: absoluteConfiguration,
			Explicit: true,
			BaselineRoot: root,
		}, nil
	}
	if root == "" {
		return Selection{}, nil
	}
	configurationPath, err := findConfiguration(root)
	if err != nil {
		return Selection{}, err
	}
	baselineRoot, err := workspaceBaselineRoot(root)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Root: root, Path: configurationPath, BaselineRoot: baselineRoot}, nil
}

// inspectWorkspacePath inspects the markers that keep a module its own
// baseline root; tests replace it to inject inspection failures.
var inspectWorkspacePath = os.Lstat

// workspaceBaselineRoot returns the go.work directory for a module root that
// the selected go.work uses, and root otherwise. The go.work directory is used
// only when GOWORK is not off, and when no Glippy configuration or .git lies
// in the module or a directory between it and the go.work directory.
func workspaceBaselineRoot(root string) (string, error) {
	for _, marker := range []string{"go.work", "go.mod"} {
		_, err := os.Lstat(filepath.Join(root, marker))
		if (err == nil) != (marker == "go.mod") {
			return root, nil
		}
	}
	selected := os.Getenv("GOWORK")
	if selected == "off" {
		return root, nil
	}
	if selected != "" && !filepath.IsAbs(selected) {
		return "", fmt.Errorf("GOWORK %q is not an absolute path", selected)
	}
	for directory := root; ; {
		for _, marker := range []string{Filename, LegacyFilename, ".git"} {
			_, err := inspectWorkspacePath(filepath.Join(directory, marker))
			switch {
			case err == nil:
				return root, nil
			case !os.IsNotExist(err):
				return "", fmt.Errorf(
					"inspect %q: %w",
					filepath.Join(directory, marker),
					err,
				)
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return root, nil
		}
		directory = parent
		workspacePath := filepath.Join(directory, "go.work")
		if selected != "" {
			if directory != filepath.Dir(selected) {
				continue
			}
			workspacePath = selected
		}
		contents, err := os.ReadFile(workspacePath)
		switch {
		case err == nil:
			return usedWorkspaceRoot(root, directory, workspacePath, contents)
		case selected != "" || !os.IsNotExist(err):
			return "", fmt.Errorf("read workspace %q: %w", workspacePath, err)
		}
	}
}

// usedWorkspaceRoot returns workspace when its go.work uses module, and
// module otherwise.
func usedWorkspaceRoot(module, workspace, workspacePath string, contents []byte) (string, error) {
	parsed, err := modfile.ParseWork(workspacePath, contents, nil)
	if err != nil {
		return "", fmt.Errorf(
			"%w: parse workspace %q: %w",
			ErrWorkspace,
			workspacePath,
			err,
		)
	}
	for _, use := range parsed.Use {
		path := filepath.FromSlash(use.Path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(workspace, path)
		}
		if filepath.Clean(path) == module {
			return workspace, nil
		}
	}
	return module, nil
}

func findProjectRoot(start string) (string, error) {
	for directory := start; ; directory = filepath.Dir(directory) {
		for _, marker := range []string{"go.work", "go.mod", ".git"} {
			_, err := os.Lstat(filepath.Join(directory, marker))
			switch {
			case err == nil:
				return directory, nil
			case !os.IsNotExist(err):
				return "", fmt.Errorf(
					"inspect project marker in %q: %w",
					directory,
					err,
				)
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", nil
		}
	}
}

func findConfiguration(root string) (string, error) {
	var canonical string
	var legacy string
	for directory := root; ; directory = filepath.Dir(directory) {
		for _, name := range []string{Filename, LegacyFilename} {
			candidate := filepath.Join(directory, name)
			info, err := os.Stat(candidate)
			switch {
			case err == nil && !info.Mode().IsRegular():
				return "", fmt.Errorf(
					"configuration path %q is not a regular file",
					candidate,
				)
			case err == nil && name == Filename && canonical == "":
				canonical = candidate
			case err == nil && name == LegacyFilename && legacy == "":
				legacy = candidate
			case err != nil && !os.IsNotExist(err):
				return "", fmt.Errorf(
					"inspect configuration path %q: %w",
					candidate,
					err,
				)
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
	}
	if canonical != "" && legacy != "" {
		return "", fmt.Errorf(
			"both %s and %s were found; remove the legacy configuration or select one explicitly with --config",
			Filename,
			LegacyFilename,
		)
	}
	if canonical != "" {
		return canonical, nil
	}
	return legacy, nil
}
