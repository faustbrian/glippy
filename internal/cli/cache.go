package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	glippyversion "github.com/faustbrian/glippy/internal/version"
)

const (
	cacheDirectoryEnvironment = "GLIPPY_CACHE_DIR"
	formatterCacheMode = "glippy-v1"
	staleCacheTemporaryAge = 24 * time.Hour
	// cacheSettingHint follows errors about where the cache lives, which
	// runs now meet by default.
	cacheSettingHint = "; set " +
		cacheDirectoryEnvironment +
		" to a writable directory outside the project, or set [cache] enabled = false"
)

var (
	developmentCacheToolIdentityOnce sync.Once
	developmentCacheToolIdentity string
	developmentCacheToolIdentityErr error
)

type packageAnalysisError struct {
	exitCode int
	err error
}

func (e *packageAnalysisError) Error() string {
	return e.err.Error()
}

func (e *packageAnalysisError) Unwrap() error {
	return e.err
}

func newPackageAnalysisError(exitCode int, format string, arguments ...any) error {
	return &packageAnalysisError{exitCode: exitCode, err: fmt.Errorf(format, arguments...)}
}

func packageAnalysisErrorExitCode(err error) int {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ExitCanceled
	}
	return packageAnalysisTreeExitCode(err)
}

func packageAnalysisTreeExitCode(err error) int {
	if err == nil {
		return ExitSuccess
	}
	switch current := err.(type) {
	case *packageAnalysisError:
		return current.exitCode
	case *os.PathError:
		return ExitFilesystemError
	case interface {
		Unwrap() []error
	}:
		exitCode := ExitSuccess
		for _, child := range current.Unwrap() {
			exitCode = moreSevereExitCode(exitCode, packageAnalysisTreeExitCode(child))
		}
		return exitCode
	case interface {
		Unwrap() error
	}:
		return packageAnalysisTreeExitCode(current.Unwrap())
	default:
		if errors.Is(err, source.ErrTooLarge) {
			return ExitSourceError
		}
		return ExitInternalError
	}
}

func runPackageAnalysis(
	ctx context.Context,
	registry *rules.Registry,
	task lintPackageTask,
) (analysis.PackageResult, error) {
	return runPackageAnalysisWithOverlay(ctx, registry, task, nil)
}

func runPackageAnalysisWithOverlay(
	ctx context.Context,
	registry *rules.Registry,
	task lintPackageTask,
	overlay map[string][]byte,
) (analysis.PackageResult, error) {
	loadOptions := packageLoadOptions(task, overlay)
	if !task.options.cache.Enabled {
		result, err := analysis.RunPackages(
			ctx,
			registry,
			task.options.analysis,
			loadOptions,
		)
		return result, classifyPackageRunError(err)
	}

	cgoEnabled := task.options.buildSelection.CGOEnabled
	root, err := packageCacheRoot()
	if err != nil {
		return analysis.PackageResult{}, err
	}
	toolIdentity, err := currentCacheToolIdentity()
	if err != nil {
		return analysis.PackageResult{}, newPackageAnalysisError(
			ExitFilesystemError,
			"identify development binary for analysis cache: %w",
			err,
		)
	}
	store, err := cache.OpenValidated(
		root,
		func(resolved string) error {
			return requireExternalCacheRoot(resolved, task.root)
		},
	)
	if err != nil {
		var classified *packageAnalysisError
		if errors.As(err, &classified) {
			return analysis.PackageResult{}, err
		}
		return analysis.PackageResult{}, newPackageAnalysisError(
			ExitFilesystemError,
			"open analysis cache: %w%s",
			err,
			cacheSettingHint,
		)
	}
	runOptions := task.options.analysis
	runOptions.Cache = &analysis.PackageCacheOptions{
		Store: store,
		ToolVersion: toolIdentity,
		BuildGoVersion: runtime.Version(),
		SourceGoVersion: task.options.sourceGoVersion,
		Configuration: task.options.configurationDigest,
		CGOEnabled: cgoEnabled,
		FormatterMode: formatterCacheMode,
		// Editor runs reload incrementally with unsaved buffers, which a
		// whole-run key would only miss on.
		WholeRun: len(overlay) == 0 && runOptions.PackageSession == nil,
		// A run that misses the whole-run cache loads only the roots a
		// change reached when nothing they report depends on the others.
		PartialRoots: true,
	}
	result, runErr := analysis.RunPackages(ctx, registry, runOptions, loadOptions)
	var pruneErr error
	if ctx.Err() == nil {
		_, pruneErr = store.Prune(
			ctx,
			cache.PruneOptions{
				MaxEntries: task.options.cache.MaxEntries,
				MaxBytes: task.options.cache.MaxBytes,
				StaleTemporaryBefore: time.Now().Add(-staleCacheTemporaryAge),
			},
		)
		if pruneErr != nil {
			pruneErr = newPackageAnalysisError(
				ExitFilesystemError,
				"prune analysis cache: %w%s",
				pruneErr,
				cacheSettingHint,
			)
		}
	}
	closeErr := store.Close()
	if closeErr != nil {
		closeErr = newPackageAnalysisError(
			ExitFilesystemError,
			"close analysis cache: %w%s",
			closeErr,
			cacheSettingHint,
		)
	}
	return result, errors.Join(
		withCacheSettingHint(classifyPackageRunError(runErr)),
		pruneErr,
		closeErr,
	)
}

// withCacheSettingHint adds the cache setting hint to a run error caused by
// the cache's files, such as a write to a read-only cache.
func withCacheSettingHint(err error) error {
	if !errors.Is(err, cache.ErrStorage) {
		return err
	}
	return newPackageAnalysisError(ExitFilesystemError, "%w%s", err, cacheSettingHint)
}

func classifyPackageRunError(err error) error {
	if analysis.IsPackageConfigurationError(err) {
		return newPackageAnalysisError(ExitSourceError, "%w", err)
	}
	return err
}

func currentCacheToolIdentity() (string, error) {
	version := glippyversion.Current()
	if version != "devel" {
		return version, nil
	}
	developmentCacheToolIdentityOnce.Do(
		func() {
			path, err := os.Executable()
			if err != nil {
				developmentCacheToolIdentityErr = err
				return
			}
			file, err := os.Open(path)
			if err != nil {
				developmentCacheToolIdentityErr = err
				return
			}
			developmentCacheToolIdentity, developmentCacheToolIdentityErr = resolvedCacheToolIdentity(
				version,
				file,
			)
			if closeErr := file.Close(); closeErr != nil {
				developmentCacheToolIdentityErr = errors.Join(
					developmentCacheToolIdentityErr,
					closeErr,
				)
			}
		},
	)
	return developmentCacheToolIdentity, developmentCacheToolIdentityErr
}

func resolvedCacheToolIdentity(version string, executable io.Reader) (string, error) {
	if version != "devel" {
		return version, nil
	}
	if executable == nil {
		return "", fmt.Errorf("development binary is required")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, executable); err != nil {
		return "", err
	}
	return "devel-sha256:" + hex.EncodeToString(digest.Sum(nil)), nil
}

func packageCacheRoot() (string, error) {
	if root := os.Getenv(cacheDirectoryEnvironment); root != "" {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return "", newPackageAnalysisError(
				ExitInvalidInvocation,
				"%s must be a normalized absolute path",
				cacheDirectoryEnvironment,
			)
		}
		return root, nil
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return "", newPackageAnalysisError(
			ExitFilesystemError,
			"resolve user cache directory: %w%s",
			err,
			cacheSettingHint,
		)
	}
	root, err = filepath.Abs(filepath.Join(root, "glippy", "analysis"))
	if err != nil {
		return "", newPackageAnalysisError(
			ExitFilesystemError,
			"resolve analysis cache directory: %w",
			err,
		)
	}
	return filepath.Clean(root), nil
}

func packageAnalysisEnvironment(cgoEnabled bool) []string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		name, value, found := strings.Cut(entry, "=")
		if found && name != "" {
			values[name] = value
		}
	}
	values["GOENV"] = "off"
	if cgoEnabled {
		values["CGO_ENABLED"] = "1"
	} else {
		values["CGO_ENABLED"] = "0"
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]string, len(names))
	for index, name := range names {
		result[index] = name + "=" + values[name]
	}
	return result
}

func requireExternalCacheRoot(root, projectRoot string) error {
	resolvedProject, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return newPackageAnalysisError(
			ExitFilesystemError,
			"resolve project root for analysis cache: %w",
			err,
		)
	}
	inside, err := pathWithin(resolvedProject, root)
	if err != nil {
		return newPackageAnalysisError(ExitFilesystemError, "%w", err)
	}
	if inside {
		return newPackageAnalysisError(
			ExitInvalidInvocation,
			"analysis cache root must remain outside project root %q%s",
			projectRoot,
			cacheSettingHint,
		)
	}
	return nil
}

func pathWithin(root, candidate string) (bool, error) {
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return false, fmt.Errorf("compare analysis cache and project roots: %w", err)
	}
	return relative != ".." &&
		!strings.HasPrefix(relative, ".." + string(filepath.Separator)), nil
}
