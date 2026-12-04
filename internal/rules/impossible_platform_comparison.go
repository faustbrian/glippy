package rules

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
)

type impossiblePlatformComparisonRule struct{}

// NewImpossiblePlatformComparisonRule constructs the rule for runtime.GOOS
// and runtime.GOARCH comparisons that a file's build constraints rule out.
func NewImpossiblePlatformComparisonRule() Rule {
	return impossiblePlatformComparisonRule{}
}

func (impossiblePlatformComparisonRule) Metadata() Metadata {
	return Metadata{
		ID: "impossible-platform-comparison",
		Summary: "detects runtime.GOOS or runtime.GOARCH comparisons that the file's build constraints rule out",
		Documentation: "A file built only for some platforms, through a //go:build line or a GOOS or GOARCH file-name suffix, can never see runtime.GOOS or runtime.GOARCH equal to a platform outside that set. A comparison with such a value is constant and its branch is dead, which usually means the constraint or the comparison is wrong. Staticcheck reports the same mistake as SA4032.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only runtime.GOOS or runtime.GOARCH on the left of == or != with a string literal on the right, parentheses allowed, is checked, as in Staticcheck.",
			"Values outside Staticcheck's GOOS and GOARCH lists are not reported, and GOOS and GOARCH are not checked together.",
			"File names are read as go/build reads them, which differs from Staticcheck for names with a dot or with four or more underscore-separated parts.",
			"Constraints with more than ten tags that are neither operating systems nor architectures are not evaluated.",
			"A file is analyzed only for the build configurations Glippy loads it in.",
		},
		Examples: []Example{
			{
				Title: "Compare only with platforms the file builds for",
				Incorrect: "//go:build linux\n\nif runtime.GOOS == \"windows\" {",
				Correct: "//go:build linux || windows\n\nif runtime.GOOS == \"windows\" {",
			},
		},
	}
}

func (impossiblePlatformComparisonRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Syntax() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"impossible-platform-comparison requires a binary expression, syntax, and type information",
		)
	}
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil, nil
	}
	variable := runtimePlatformVariable(ctx.Info(), ast.Unparen(comparison.X))
	literal, ok := ast.Unparen(comparison.Y).(*ast.BasicLit)
	if variable == "" || !ok || literal.Kind != token.STRING {
		return nil, nil
	}
	constantValue := ctx.Info().Types[literal].Value
	if constantValue == nil || constantValue.Kind() != constant.String {
		return nil, fmt.Errorf("impossible-platform-comparison requires a string constant")
	}
	value := constant.StringVal(constantValue)
	match := goosTag
	known := staticcheckGOOS
	if variable == "GOARCH" {
		match = goarchTag
		known = staticcheckGOARCH
	}
	expression := fileBuildConstraint(ctx.File().Path(), ctx.Syntax())
	if !known[value] || expression == nil {
		return nil, nil
	}
	satisfiable, checked := tagSatisfiable(
		expression,
		func(tag string) (bool, bool) {
			return match(tag, value)
		},
	)
	if !checked || satisfiable {
		return nil, nil
	}
	range_, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "impossible-platform-comparison",
			Message: fmt.Sprintf(
				"due to the file's build constraints, runtime.%s will never equal %q",
				variable,
				value,
			),
			Range: range_,
			Help: "fix the build constraint or the compared platform",
		},
	}, nil
}

func runtimePlatformVariable(info *types.Info, expression ast.Expr) string {
	var identifier *ast.Ident
	switch current := expression.(type) {
	case *ast.SelectorExpr:
		identifier = current.Sel
	case *ast.Ident:
		identifier = current
	default:
		return ""
	}
	object, ok := info.Uses[identifier].(*types.Const)
	if !ok ||
		object.Pkg() == nil ||
		object.Pkg().Path() != "runtime" ||
		object.Name() != "GOOS" && object.Name() != "GOARCH" {
		return ""
	}
	return object.Name()
}

// fileBuildConstraint returns the file's //go:build expression combined with
// its file-name GOOS and GOARCH constraints, as Staticcheck derives them.
func fileBuildConstraint(path string, file *ast.File) constraint.Expr {
	var expression constraint.Expr
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			if parsed, err := constraint.Parse(comment.Text);
				err == nil && strings.HasPrefix(comment.Text, "//go:build") {
				expression = parsed
			}
		}
	}
	named := constraintFromFileName(path)
	if named == nil {
		return expression
	}
	if expression == nil {
		return named
	}
	return &constraint.AndExpr{X: expression, Y: named}
}

// constraintFromFileName returns the GOOS and GOARCH constraint of a file
// name as go/build reads it: after cutting at the first dot and dropping a
// _test suffix, only the last two underscore-separated parts after the first
// count.
func constraintFromFileName(path string) constraint.Expr {
	name, _, _ := strings.Cut(filepath.Base(path), ".")
	underscore := strings.Index(name, "_")
	if underscore < 0 {
		return nil
	}
	parts := strings.Split(name[underscore:], "_")
	if parts[len(parts) - 1] == "test" {
		parts = parts[:len(parts) - 1]
	}
	last := parts[len(parts) - 1]
	var goos, goarch string
	switch {
	case len(parts) >= 2 && staticcheckGOOS[parts[len(parts) - 2]] && staticcheckGOARCH[last]:
		goos, goarch = parts[len(parts) - 2], last
	case staticcheckGOOS[last]:
		goos = last
	case staticcheckGOARCH[last]:
		goarch = last
	}
	var expression constraint.Expr
	for _, tag := range []string{goos, goarch} {
		if tag == "" {
			continue
		}
		if expression == nil {
			expression = &constraint.TagExpr{Tag: tag}
			continue
		}
		expression = &constraint.AndExpr{X: expression, Y: &constraint.TagExpr{Tag: tag}}
	}
	return expression
}

var staticcheckGOOS = map[string]bool{
	"aix": true,
	"android": true,
	"darwin": true,
	"dragonfly": true,
	"freebsd": true,
	"hurd": true,
	"illumos": true,
	"ios": true,
	"js": true,
	"linux": true,
	"netbsd": true,
	"openbsd": true,
	"plan9": true,
	"solaris": true,
	"wasip1": true,
	"windows": true,
}

var unixGOOS = map[string]bool{
	"aix": true,
	"android": true,
	"darwin": true,
	"dragonfly": true,
	"freebsd": true,
	"hurd": true,
	"illumos": true,
	"ios": true,
	"linux": true,
	"netbsd": true,
	"openbsd": true,
	"solaris": true,
}

var staticcheckGOARCH = map[string]bool{
	"386": true,
	"amd64": true,
	"arm": true,
	"arm64": true,
	"loong64": true,
	"mips": true,
	"mipsle": true,
	"mips64": true,
	"mips64le": true,
	"ppc64": true,
	"ppc64le": true,
	"riscv64": true,
	"s390x": true,
	"sparc64": true,
	"wasm": true,
}

// goosTag reports whether a build tag holds for the operating system and
// whether the tag names operating systems at all, following go/build: darwin
// covers ios, linux covers android, solaris covers illumos, and unix covers
// every Unix-like system.
func goosTag(tag string, goos string) (bool, bool) {
	switch tag {
	case "darwin":
		return goos == "darwin" || goos == "ios", true
	case "linux":
		return goos == "linux" || goos == "android", true
	case "solaris":
		return goos == "solaris" || goos == "illumos", true
	case "unix":
		return goos != "js" &&
			goos != "plan9" &&
			goos != "wasip1" &&
			goos != "windows", true
	}
	return goos == tag, staticcheckGOOS[tag]
}

func goarchTag(tag string, goarch string) (bool, bool) {
	return goarch == tag, staticcheckGOARCH[tag]
}

// tagSatisfiable reports whether the expression can hold when platform tags
// take the values match gives them and every other tag may take any value.
// It gives up, reporting checked false, beyond ten other tags.
func tagSatisfiable(expression constraint.Expr, match func(string) (bool, bool)) (bool, bool) {
	others := map[string]int{}
	satisfied := expression.Eval(
		func(tag string) bool {
			matched, platform := match(tag)
			if _, seen := others[tag]; !platform && !seen {
				others[tag] = len(others)
			}
			return matched
		},
	)
	if satisfied || len(others) == 0 {
		return satisfied, true
	}
	if len(others) > 10 {
		return false, false
	}
	for bits := 1; bits < 1 << len(others); bits++ {
		if expression.Eval(
			func(tag string) bool {
				matched, platform := match(tag)
				if platform {
					return matched
				}
				return bits & (1 << others[tag]) != 0
			},
		) {
			return true, true
		}
	}
	return false, true
}
