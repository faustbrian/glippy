package rules

import (
	"fmt"
	"go/ast"
	"strings"
)

const (
	osFilesystemInTestID = "os-filesystem-in-test"
	aferoPackagePath = "github.com/spf13/afero"
)

type osFilesystemInTestRule struct{}

// NewOSFilesystemInTestRule constructs the restriction rule for afero's
// operating system file system in tests.
func NewOSFilesystemInTestRule() Rule {
	return osFilesystemInTestRule{}
}

func (osFilesystemInTestRule) Metadata() Metadata {
	return Metadata{
		ID: osFilesystemInTestID,
		Summary: "detects afero.NewOsFs in tests",
		Documentation: "Code that takes an afero.Fs can be tested against afero.NewMemMapFs, an in-memory file system that each test creates empty. A test that passes afero.NewOsFs instead reads and writes the real disk: it depends on the machine's files and permissions, leaves files behind, and cannot run in parallel with tests that touch the same paths. go-skills' afero reference asks unit tests to use the memory file system. This restriction rule reports calls of afero.NewOsFs in _test.go files.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Integration tests that exercise the real file system on purpose need a reasoned suppression.",
			"Only direct calls are reported; a reference to afero.NewOsFs as a function value, or a helper that returns one, is not.",
			"No fix is offered because a test that reads fixture files from disk needs them copied into the memory file system.",
		},
		Examples: []Example{
			{
				Title: "Test against memory",
				Incorrect: "fs := afero.NewOsFs()",
				Correct: "fs := afero.NewMemMapFs()",
			},
		},
	}
}

func (osFilesystemInTestRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, _ := node.(*ast.CallExpr)
	if call == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call and type information",
			osFilesystemInTestID,
		)
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") ||
		!exactPackageFunction(
			restrictionCallObject(ctx.Info(), call),
			aferoPackagePath,
			"NewOsFs",
		) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: osFilesystemInTestID,
			Message: "afero.NewOsFs in a test reads and writes the real file system; afero.NewMemMapFs keeps the test isolated",
			Range: range_,
			Help: "use afero.NewMemMapFs() and write the files the test needs into it",
		},
	}, nil
}
