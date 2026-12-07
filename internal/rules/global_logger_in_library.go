package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const globalLoggerInLibraryID = "global-logger-in-library"

// defaultSlogFunctions are log/slog's top-level functions that log through,
// return or replace the default logger. Attribute and handler constructors
// do not touch it.
var defaultSlogFunctions = map[string]bool{
	"Debug": true,
	"DebugContext": true,
	"Default": true,
	"Error": true,
	"ErrorContext": true,
	"Info": true,
	"InfoContext": true,
	"Log": true,
	"LogAttrs": true,
	"SetDefault": true,
	"SetLogLoggerLevel": true,
	"Warn": true,
	"WarnContext": true,
	"With": true,
}

type globalLoggerInLibraryRule struct{}

// NewGlobalLoggerInLibraryRule constructs the restriction rule for the
// default logger used from library packages.
func NewGlobalLoggerInLibraryRule() Rule {
	return globalLoggerInLibraryRule{}
}

func (globalLoggerInLibraryRule) Metadata() Metadata {
	return Metadata{
		ID: globalLoggerInLibraryID,
		Summary: "detects library packages that log through the process-wide default logger",
		Documentation: "log's top-level functions and log/slog's Info, Error, Default and their siblings write through one logger that belongs to the whole program. A library that uses it decides where and how its messages appear for every program that imports it, cannot be given a logger with request attributes, and changes global state when it calls SetFlags, SetOutput or SetDefault. Peter Bourgon and go-skills' logging reference ask libraries to take a *slog.Logger, or another logger, from their caller. This restriction rule reports references to those functions in non-test files of packages other than main. log.New, slog.New, handler constructors and attribute constructors such as slog.String are allowed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSelectorExpr},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Package main and test files are allowed. A bootstrap package that configures the default logger for its program on purpose needs a reasoned suppression.",
			"Third-party loggers with package-level instances are not recognized; architecture/import-boundary or api/forbidden-call can forbid them.",
			"A dot import of log or log/slog is not reported.",
			"No fix is offered because taking a logger changes the library's API.",
		},
		Examples: []Example{
			{
				Title: "Take a logger from the caller",
				Incorrect: "func (s *Store) Save() { slog.Info(\"saving\") }",
				Correct: "func (s *Store) Save() { s.logger.Info(\"saving\") }",
			},
		},
	}
}

func (globalLoggerInLibraryRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	selector, _ := node.(*ast.SelectorExpr)
	if selector == nil || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a selector and type information",
			globalLoggerInLibraryID,
		)
	}
	function, _ := packageQualifiedObject(ctx.Info(), selector).(*types.Func)
	if !libraryFile(ctx) || !defaultLoggerFunction(function) {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: globalLoggerInLibraryID,
			Message: fmt.Sprintf(
				"%s.%s writes through the process-wide default logger from library package %s; take a logger from the caller",
				function.Pkg().Name(),
				function.Name(),
				ctx.Package().Name(),
			),
			Range: range_,
			Help: "accept a *slog.Logger or another logger in the constructor or options and log through it",
		},
	}, nil
}

// defaultLoggerFunction reports whether a function is a top-level log or
// log/slog function that uses the default logger.
func defaultLoggerFunction(function *types.Func) bool {
	if function == nil || function.Pkg() == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "log":
		return function.Name() != "New"
	case "log/slog":
		return defaultSlogFunctions[function.Name()]
	default:
		return false
	}
}
