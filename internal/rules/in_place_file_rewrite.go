package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

type inPlaceFileRewriteRule struct{}

// NewInPlaceFileRewriteRule constructs the opt-in rule for truncating
// rewrites of a file the same package reads.
func NewInPlaceFileRewriteRule() Rule {
	return inPlaceFileRewriteRule{}
}

func (inPlaceFileRewriteRule) Metadata() Metadata {
	return Metadata{
		ID: "in-place-file-rewrite",
		Summary: "detects a truncating rewrite of a file that the same package also reads",
		Documentation: "os.WriteFile, os.Create and os.OpenFile with os.O_TRUNC truncate the file before writing it. A process that dies, or a disk that fills, between the truncation and the last write leaves a state or configuration file empty or half written, and the next read fails or loads the wrong data. Writing a temporary file in the same directory, syncing it and renaming it over the original replaces the file atomically. The rule reports such a truncating write when the package also reads the same path with os.ReadFile, os.Open, or os.OpenFile with a constant flag that is neither write-only nor truncating: the same constant text, or the same variable, constant or struct field.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"A path matches only when both calls pass the same constant text, the same variable or constant, or the same fields selected in the same order from the same variable or from receivers of the same named type; a path built by filepath.Join, selected through an index, a call or a package-qualified variable, or passed through another function is not matched.",
			"Reads and writes through os.Root, io/fs or helpers are not seen; a write through a temp-file-and-rename helper such as renameio is not reported, because it does not call these functions on the original path.",
			"A rewrite that first renames the original away as a backup is still reported.",
			"Test files are not checked, because tests rewrite scratch files on purpose.",
			"No fix is offered, because the temporary file, its permissions and the sync policy are program decisions.",
		},
		Examples: []Example{
			{
				Title: "Replace the file atomically",
				Incorrect: "return os.WriteFile(statePath, data, 0o600)",
				Correct: "temp, err := os.CreateTemp(filepath.Dir(statePath), \".state-*\")\nif err != nil {\n\treturn err\n}\nif _, err := temp.Write(data); err != nil {\n\ttemp.Close()\n\treturn err\n}\nif err := temp.Sync(); err != nil {\n\ttemp.Close()\n\treturn err\n}\nif err := temp.Close(); err != nil {\n\treturn err\n}\nreturn os.Rename(temp.Name(), statePath)",
			},
		},
	}
}

// filePathKey identifies a path argument: a constant text or the variable,
// constant or field it names.
type filePathKey struct {
	text string
	object types.Object
	root types.Object
	// fields names the fields selected between the root and the final
	// field, so p.in.Path and p.out.Path differ.
	fields string
}

func (inPlaceFileRewriteRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("in-place-file-rewrite requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("in-place-file-rewrite requires a file")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	read := packageReadPaths(ctx)
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			call, _ := node.(*ast.CallExpr)
			if call == nil || failure != nil {
				return failure == nil
			}
			name, truncating := truncatingFileWrite(info, call)
			if !truncating {
				return true
			}
			key, known := pathKey(info, call.Args[0])
			if !known || !read[key] {
				return true
			}
			range_, err := ctx.Range(call)
			if err != nil {
				failure = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "in-place-file-rewrite",
					Message: fmt.Sprintf(
						"%s truncates %s, which this package also reads, so a crash during the write leaves it empty or half written",
						name,
						types.ExprString(call.Args[0]),
					),
					Range: range_,
					Help: "write a temporary file in the same directory, sync it and rename it over the original",
				},
			)
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// packageReadPaths returns the paths the package reads with os.ReadFile,
// os.Open or os.OpenFile.
func packageReadPaths(ctx *TypesContext) map[filePathKey]bool {
	build := func() any {
		files := []*ast.File{ctx.Syntax()}
		if syntax := ctx.PackageSyntax(); syntax != nil && syntax.Len() > 0 {
			files = make([]*ast.File, 0, syntax.Len())
			for index := range syntax.Len() {
				files = append(files, syntax.At(index))
			}
		}
		info := ctx.Info()
		read := make(map[filePathKey]bool)
		for _, file := range files {
			ast.Inspect(
				file,
				func(node ast.Node) bool {
					call, _ := node.(*ast.CallExpr)
					if call == nil || len(call.Args) == 0 {
						return true
					}
					if !readsFile(info, call) {
						return true
					}
					if key, known := pathKey(info, call.Args[0]); known {
						read[key] = true
					}
					return true
				},
			)
		}
		return read
	}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		return syntax.memoized("in-place-file-rewrite-reads", build).(map[filePathKey]bool)
	}
	return ctx.memoized("in-place-file-rewrite-reads", build).(map[filePathKey]bool)
}

// readsFile reports whether call opens the file at its first argument for
// reading: os.ReadFile, os.Open, or os.OpenFile with a constant flag that
// neither opens it write-only nor truncates it.
func readsFile(info *types.Info, call *ast.CallExpr) bool {
	object := restrictionCallObject(info, call)
	if exactPackageFunction(object, "os", "ReadFile") ||
		exactPackageFunction(object, "os", "Open") {
		return true
	}
	if !exactPackageFunction(object, "os", "OpenFile") || len(call.Args) != 3 {
		return false
	}
	value := info.Types[call.Args[1]].Value
	return value != nil &&
		value.Kind() == constant.Int &&
		!openFlagHas(info, object, call.Args[1], "O_WRONLY", "O_TRUNC")
}

// truncatingFileWrite returns the name of call when it truncates the file
// at its first argument: os.WriteFile, os.Create, or os.OpenFile with a
// constant flag that includes os.O_TRUNC.
func truncatingFileWrite(info *types.Info, call *ast.CallExpr) (string, bool) {
	object := restrictionCallObject(info, call)
	switch {
	case exactPackageFunction(object, "os", "WriteFile"):
		return "os.WriteFile", true
	case exactPackageFunction(object, "os", "Create"):
		return "os.Create", true
	case exactPackageFunction(object, "os", "OpenFile") && len(call.Args) == 3:
		return "os.OpenFile", openFlagHas(info, object, call.Args[1], "O_TRUNC")
	}
	return "", false
}

// pathKey identifies path when it is a constant text, names a variable or
// constant directly, or selects a field through a chain of field
// selections. A field path also keeps its root: the same variable, or a
// receiver of the same named type, so from.Path and to.Path differ while
// s.path in two methods of one type matches. A path through an index or a
// call is not identified.
func pathKey(info *types.Info, path ast.Expr) (filePathKey, bool) {
	path = ast.Unparen(path)
	if value := info.Types[path].Value; value != nil && value.Kind() == constant.String {
		return filePathKey{text: constant.StringVal(value)}, true
	}
	switch path := path.(type) {
	case *ast.Ident:
		variable, _ := info.Uses[path].(*types.Var)
		return filePathKey{object: variable}, variable != nil
	case *ast.SelectorExpr:
		variable, _ := info.Uses[path.Sel].(*types.Var)
		root, fields, known := selectionRoot(info, path.X)
		return filePathKey{
			object: variable,
			root: root,
			fields: fields,
		}, variable != nil && known
	}
	return filePathKey{}, false
}

// selectionRoot returns what identifies the root of a chain of field
// selections, the receiver's named type for a method receiver or the root
// variable, and the fields selected on the way, innermost last. A chain
// rooted elsewhere, such as at a call, an index or a package-qualified
// variable, is not identified.
func selectionRoot(info *types.Info, chain ast.Expr) (types.Object, string, bool) {
	var fields []string
	for {
		switch current := ast.Unparen(chain).(type) {
		case *ast.SelectorExpr:
			fields = append(fields, fmt.Sprintf("%p", info.Uses[current.Sel]))
			chain = current.X
		case *ast.StarExpr:
			chain = current.X
		case *ast.Ident:
			path := strings.Join(fields, ".")
			variable, _ := info.Uses[current].(*types.Var)
			if variable == nil || variable.Kind() != types.RecvVar {
				return variable, path, variable != nil
			}
			receiver := variable.Type()
			if pointer, ok := receiver.(*types.Pointer); ok {
				receiver = pointer.Elem()
			}
			// A method receiver's base type is always a named type.
			return types.Unalias(receiver).(*types.Named).Obj(), path, true
		default:
			return nil, "", false
		}
	}
}
