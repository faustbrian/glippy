package rulecatalog

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/token"
	"slices"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildtag"
	"golang.org/x/tools/go/analysis/passes/directive"
	"golang.org/x/tools/go/analysis/passes/sigchanyzer"
	"golang.org/x/tools/go/analysis/passes/stdversion"
	"golang.org/x/tools/go/analysis/passes/tests"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func invalidBuildConstraintRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		buildtag.Analyzer,
		rules.Metadata{
			ID: "invalid-build-constraint",
			Summary: "detects malformed, misplaced, or inconsistent build constraints",
			Documentation: "Build constraints select which source participates in a build. A malformed or misplaced //go:build or legacy // +build line can be ignored or select a different build than intended. Glippy adapts the standard buildtag analyzer for each discovered Go source file.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireSyntax,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"The syntax-tier adapter checks discovered Go files independently; build constraints in non-Go package files are not yet inspected.",
				"Cross-file package loading is not required, so build-excluded Go files must be included by Glippy discovery to be checked.",
			},
			Examples: []rules.Example{
				{
					Title: "Place the constraint in the file header",
					Incorrect: "package sample\n//go:build linux",
					Correct: "//go:build linux\n\npackage sample",
				},
			},
		},
		nil,
	)
}

func invalidDirectiveRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		directiveAnalyzer(),
		rules.Metadata{
			ID: "invalid-directive",
			Summary: "detects invalid placement or use of Go toolchain directives",
			Documentation: "Known Go toolchain directives have placement and package contracts that determine whether the toolchain honors them. Glippy adapts the standard directive analyzer so invalid //go:debug directives are reported through the shared syntax pipeline. A line comment in the first column that would be a directive except for whitespace after //, such as // go:linkname, is reported too, because the toolchain ignores it, as in Staticcheck SA9009, and so is a //go: line comment whose name the toolchain does not know, such as //go:embedd, as in gocheckcompilerdirectives.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireSyntax,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"The upstream analyzer validates only the //go:debug contracts; other known directives are checked for their name and spacing, not their placement or arguments.",
				"Known names are those the compiler, the go command, and go/build recognize in the Go 1.27 source, the gocheckcompilerdirectives list plus registerparams, linknamestd, and binary-only-package, less notinheap, which the compiler no longer recognizes; a directive added by a later toolchain is reported as unknown until the list is updated. The name runs to the first space or tab, and block comments are not checked, because the toolchain reads directives only from line comments.",
				"A spaced directive in the first column is recognized when a lowercase directive name ended by whitespace or the end of the comment follows, so block comments and prose such as // go: is fast or a wrapped line // go:generate. are not reported; Staticcheck reports the wrapped line. Prose that wraps to start a line with a directive name and a space, such as // go:embed patterns, is reported.",
				"An indented spaced directive, such as \t// go:embed static inside a var block, is reported only when the comment has its line to itself, lies outside function bodies, where no directive applies, and names a known directive; Staticcheck does not report indented ones, and gocheckcompilerdirectives also reports trailing comments, comments in function bodies, and unknown names.",
				"An indented //go:generate is reported by neither check, with or without the space, although go generate recognizes the directive only in the first column.",
				"TinyGo directives such as //go:export, //go:extern, //go:wasm-module, and //go:inline are reported as unknown, except in a file whose //go:build line holds only with the tinygo tag; a TinyGo file selected by other tags, by its name, or by a legacy // +build tinygo line is still reported.",
				"Spaced directives in generated files are not reported, because the rule skips generated files; Staticcheck SA9009 reports them.",
				"The syntax-tier adapter checks discovered Go files independently; directives in non-Go package files are not yet inspected.",
			},
			Examples: []rules.Example{
				{
					Title: "Use go:debug only where the toolchain accepts it",
					Incorrect: "//go:debug panicnil=1\npackage library",
					Correct: "//go:debug panicnil=1\npackage main",
				},
				{
					Title: "Write directives without a space after the slashes",
					Incorrect: "// go:noinline\nfunc slow() {}",
					Correct: "//go:noinline\nfunc slow() {}",
				},
				{
					Title: "Spell the directive name the toolchain knows",
					Incorrect: "//go:embedd static\nvar static embed.FS",
					Correct: "//go:embed static\nvar static embed.FS",
				},
			},
		},
		nil,
	)
}

func invalidTestSignatureRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		tests.Analyzer,
		rules.Metadata{
			ID: "invalid-test-signature",
			Summary: "detects malformed tests, benchmarks, fuzz targets, and examples",
			Documentation: "The go test driver discovers functions by exact naming and signature contracts. A near miss can leave intended coverage silently unexecuted or make a fuzz target invalid. Glippy adapts the standard tests analyzer through its typed package scheduler.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"The rule follows the standard analyzer's test, benchmark, fuzz, and example discovery contracts.",
				"Only files loaded as part of the selected package and test variants are analyzed.",
			},
			Examples: []rules.Example{
				{
					Title: "Keep test entry points non-generic",
					Incorrect: "func TestValue[T any](t *testing.T) {}",
					Correct: "func TestValue(t *testing.T) {}",
				},
			},
		},
		nil,
	)
}

func unbufferedSignalChannelRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		sigchanyzer.Analyzer,
		rules.Metadata{
			ID: "unbuffered-signal-channel",
			Summary: "detects unbuffered channels passed to signal.Notify",
			Documentation: "signal.Notify sends without blocking and may drop a signal when an unbuffered channel has no receiver ready. A buffer of at least one lets the notification survive normal scheduling delay. Glippy adapts the standard sigchanyzer analyzer.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{
				rules.CategoryCorrectness,
				rules.CategorySafety,
			},
			KnownLimitations: []string{
				"The analyzer recognizes direct signal.Notify calls and locally traceable channel declarations.",
				"The buffer change is suggestion-only because applications may have an intentional delivery protocol.",
			},
			Examples: []rules.Example{
				{
					Title: "Buffer the signal channel",
					Incorrect: "signals := make(chan os.Signal)\nsignal.Notify(signals, os.Interrupt)",
					Correct: "signals := make(chan os.Signal, 1)\nsignal.Notify(signals, os.Interrupt)",
				},
			},
		},
		[]analysis.AnalyzerFixMapping{
			{
				Message: "Change to buffer channel",
				Name: "buffer-signal-channel",
				Description: "give the signal channel a buffer of one",
				Safety: rules.FixSuggestion,
			},
		},
	)
}

func standardLibraryVersionRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		stdversion.Analyzer,
		rules.Metadata{
			ID: "standard-library-version",
			Summary: "detects standard-library APIs newer than the source Go version",
			Documentation: "Using a standard-library symbol introduced after the module or file language version makes the declared compatibility contract inaccurate and may fail on the supported toolchain. Glippy adapts the standard stdversion analyzer using package and per-file Go versions.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness, rules.PresetMigration},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			RunDespiteTypeErrors: true,
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"The rule follows the standard analyzer's version database and deliberate exceptions for symbols guarded by experiments or version constraints.",
				"Modules declaring a language version before Go 1.21 are outside the upstream analyzer's reporting contract.",
			},
			Examples: []rules.Example{
				{
					Title: "Use APIs available at the declared Go version",
					Incorrect: "// module declares Go 1.25\nbuffer.Peek(1)",
					Correct: "// module declares Go 1.26\nbuffer.Peek(1)",
				},
			},
		},
		nil,
	)
}

// directiveAnalyzer runs the standard directive analyzer and also reports
// line comments that the toolchain ignores as directives, because of the
// whitespace after // or because the name is not one it knows.
func directiveAnalyzer() *goanalysis.Analyzer {
	return &goanalysis.Analyzer{
		Name: directive.Analyzer.Name,
		Doc: directive.Analyzer.Doc,
		URL: directive.Analyzer.URL,
		Requires: directive.Analyzer.Requires,
		Run: func(pass *goanalysis.Pass) (any, error) {
			result, err := directive.Analyzer.Run(pass)
			if err != nil {
				return nil, err
			}
			if err := reportIgnoredDirectives(pass); err != nil {
				return nil, err
			}
			return result, nil
		},
	}
}

// knownDirectives holds the //go: names that the compiler, the go command,
// and go/build recognize: gocheckcompilerdirectives' list plus the
// compiler's registerparams and linknamestd and go/build's
// binary-only-package, less notinheap, which the compiler no longer
// recognizes.
var knownDirectives = map[string]bool{
	"binary-only-package": true,
	"build": true,
	"cgo_dynamic_linker": true,
	"cgo_export_dynamic": true,
	"cgo_export_static": true,
	"cgo_import_dynamic": true,
	"cgo_import_static": true,
	"cgo_ldflag": true,
	"cgo_unsafe_args": true,
	"debug": true,
	"embed": true,
	"fix": true,
	"generate": true,
	"linkname": true,
	"linknamestd": true,
	"nocheckptr": true,
	"noescape": true,
	"noinline": true,
	"nointerface": true,
	"norace": true,
	"nosplit": true,
	"nowritebarrier": true,
	"nowritebarrierrec": true,
	"registerparams": true,
	"systemstack": true,
	"uintptrescapes": true,
	"uintptrkeepalive": true,
	"wasmexport": true,
	"wasmimport": true,
	"yeswritebarrierrec": true,
}

const compilerDirectivesURL = "https://pkg.go.dev/cmd/compile#hdr-Compiler_Directives"

func reportIgnoredDirectives(pass *goanalysis.Pass) error {
	for _, file := range pass.Files {
		content, err := pass.ReadFile(pass.Fset.File(file.FileStart).Name())
		if err != nil {
			return err
		}
		bodies := functionBodies(file)
		tinygo := requiresTinyGo(file)
		for _, group := range file.Comments {
			for _, comment := range group.List {
				if name, ok := unknownDirective(comment.Text); ok && !tinygo {
					pass.Report(
						goanalysis.Diagnostic{
							Pos: comment.Pos(),
							End: comment.End(),
							Category: "unknown-directive",
							URL: compilerDirectivesURL,
							Message: fmt.Sprintf(
								"unknown compiler directive %q is ignored by the toolchain",
								"//go:" + name,
							),
						},
					)
					continue
				}
				if !spacedDirective(pass, content, bodies, comment) {
					continue
				}
				pass.Report(
					goanalysis.Diagnostic{
						Pos: comment.Pos(),
						End: comment.End(),
						Category: "ineffectual-directive",
						URL: compilerDirectivesURL,
						Message: fmt.Sprintf(
							"ineffectual compiler directive due to whitespace after //: %q",
							comment.Text,
						),
					},
				)
			}
		}
	}
	return nil
}

// unknownDirective returns the name of a //go: line comment that the
// toolchain does not recognize. The name runs to the first space or tab.
func unknownDirective(text string) (string, bool) {
	rest, ok := strings.CutPrefix(text, "//go:")
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(strings.ReplaceAll(rest, "\t", " "), " ")
	return name, name != "" && !knownDirectives[name]
}

// requiresTinyGo reports whether the file's //go:build line holds only when
// the tinygo tag is set, so the file builds only with TinyGo, which has
// directives of its own.
func requiresTinyGo(file *ast.File) bool {
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			return false
		}
		for _, comment := range group.List {
			expression, err := constraint.Parse(comment.Text)
			if err != nil || !constraint.IsGoBuild(comment.Text) {
				continue
			}
			return onlyWithTinyGo(expression)
		}
	}
	return false
}

// onlyWithTinyGo reports whether expression is false for every setting of
// its other tags while tinygo is unset. An expression with more than 16
// other tags is not decided and counts as false.
func onlyWithTinyGo(expression constraint.Expr) bool {
	tags := make([]string, 0)
	mentionsTinyGo := false
	expression.Eval(
		func(tag string) bool {
			if tag == "tinygo" {
				mentionsTinyGo = true
			} else if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
			return false
		},
	)
	if !mentionsTinyGo || len(tags) > 16 {
		return false
	}
	for setting := range 1 << len(tags) {
		holds := expression.Eval(
			func(tag string) bool {
				index := slices.Index(tags, tag)
				return index >= 0 && setting & (1 << index) != 0
			},
		)
		if holds {
			return false
		}
	}
	return true
}

// functionBodies returns the source spans of the file's function bodies,
// where no directive applies.
func functionBodies(file *ast.File) [][2]token.Pos {
	bodies := make([][2]token.Pos, 0)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch function := node.(type) {
			case *ast.FuncDecl:
				if function.Body != nil {
					bodies = append(
						bodies,
						[2]token.Pos{
							function.Body.Lbrace,
							function.Body.Rbrace,
						},
					)
				}
				return false
			case *ast.FuncLit:
				bodies = append(
					bodies,
					[2]token.Pos{function.Body.Lbrace, function.Body.Rbrace},
				)
				return false
			}
			return true
		},
	)
	return bodies
}

// spacedDirective reports a line comment that would be a directive except
// for whitespace after //. In the first column any lowercase name counts, as
// in Staticcheck SA9009. An indented comment counts when it has its line to
// itself, lies outside function bodies, and names a known directive, as in
// gocheckcompilerdirectives.
func spacedDirective(
	pass *goanalysis.Pass,
	content []byte,
	bodies [][2]token.Pos,
	comment *ast.Comment,
) bool {
	body, ok := strings.CutPrefix(comment.Text, "//")
	if !ok {
		return false
	}
	trimmed := strings.TrimLeft(body, " \t")
	if len(trimmed) == len(body) {
		return false
	}
	rest, ok := strings.CutPrefix(trimmed, "go:")
	if !ok || rest == "" || rest[0] < 'a' || rest[0] > 'z' {
		return false
	}
	// A directive name ends at whitespace or the end of the comment, so
	// wrapped prose such as "// go:generate." is not reported.
	end := strings.IndexFunc(
		rest,
		func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_'
		},
	)
	if end >= 0 && rest[end] != ' ' && rest[end] != '\t' {
		return false
	}
	position := pass.Fset.PositionFor(comment.Pos(), false)
	if position.Column == 1 {
		return true
	}
	name := rest
	if end >= 0 {
		name = rest[:end]
	}
	lineStart := position.Offset - (position.Column - 1)
	// go generate reads a directive only in the first column, so an indented
	// go:generate stays inert even without the space.
	if !knownDirectives[name] ||
		name == "generate" ||
		position.Offset > len(content) ||
		strings.TrimLeft(string(content[lineStart:position.Offset]), " \t") != "" {
		return false
	}
	for _, span := range bodies {
		if comment.Pos() > span[0] && comment.Pos() < span[1] {
			return false
		}
	}
	return true
}
