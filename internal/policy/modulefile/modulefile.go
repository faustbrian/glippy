// Package modulefile checks the go.mod files of main modules against
// [lint.policy] module lists.
package modulefile

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/mod/modfile"
	modulepath "golang.org/x/mod/module"

	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

// Finding is one go.mod finding at a byte range of the file. Key names what
// the finding is about, such as a module path, so that findings at the same
// range stay distinct in baselines. WholeFile marks a finding about the file
// as a whole, such as a missing line, which any change to the file can cause.
type Finding struct {
	Start int
	End int
	Key string
	Message string
	WholeFile bool
}

// Check reports the findings in one parsed go.mod file.
type Check func(*modfile.File) ([]Finding, error)

const requireRuleID = "architecture/module-require"

// maxEntries bounds the configured required modules.
const maxEntries = 1024

// RequireRule is the stable metadata for required module dependencies.
var RequireRule = shared.Rule{
	ID: requireRuleID,
	Category: shared.CategoryArchitecture,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "A module that does not require a module the project standardized on can drift away from the shared implementation.",
	Remediation: "Require the module in go.mod and use it, or suppress the finding with the reason the module does without it.",
	IntroducedVersion: "1.5.0",
}

type requiredModule struct {
	path string
	reason string
}

// NewRequire validates the required-modules policy and constructs a check that
// reports a go.mod that does not require a listed module.
func NewRequire(entries []policy.RequiredModulePolicy) (Check, error) {
	if len(entries) > maxEntries {
		return nil, fmt.Errorf("required-modules accepts at most %d entries", maxEntries)
	}
	required := make([]requiredModule, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for index, entry := range entries {
		if err := modulepath.CheckPath(entry.Module); err != nil {
			return nil, fmt.Errorf(
				"required-modules entry %d: module %q must be a module path: %w",
				index,
				entry.Module,
				err,
			)
		}
		reason := strings.TrimSpace(entry.Reason)
		if reason == "" {
			return nil, fmt.Errorf(
				"required-modules entry %d: reason is required",
				index,
			)
		}
		if seen[entry.Module] {
			return nil, fmt.Errorf(
				"required-modules entry %d: module %q is listed twice",
				index,
				entry.Module,
			)
		}
		seen[entry.Module] = true
		required = append(required, requiredModule{path: entry.Module, reason: reason})
	}
	return func(file *modfile.File) ([]Finding, error) {
		if file.Module == nil {
			return nil, errors.New("go.mod has no module directive")
		}
		requires := make(map[string]bool, len(file.Require))
		for _, requirement := range file.Require {
			requires[requirement.Mod.Path] = true
		}
		var findings []Finding
		for _, module := range required {
			if module.path == file.Module.Mod.Path || requires[module.path] {
				continue
			}
			findings = append(
				findings,
				Finding{
					Start: file.Module.Syntax.Start.Byte,
					End: file.Module.Syntax.End.Byte,
					Key: module.path,
					WholeFile: true,
					Message: fmt.Sprintf(
						"%s: %s does not require %s: %s",
						requireRuleID,
						file.Module.Mod.Path,
						module.path,
						module.reason,
					),
				},
			)
		}
		return findings, nil
	}, nil
}
