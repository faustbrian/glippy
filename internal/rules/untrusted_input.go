package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// taintKind records where an untrusted value came from.
type taintKind uint8

const (
	taintRequest taintKind = 1 << iota
	taintArchive
)

// untrustedInput tracks, within one function body, which local variables
// hold values derived from an untrusted source: the function's own
// *http.Request parameters, or the names of archive/zip and archive/tar
// entries. It follows assignments, range statements, string concatenation,
// selectors, conversions, methods called on an untrusted value, and the
// string-building functions of fmt, strings, path, path/filepath, and
// net/url. A variable passed to a validation call is treated as checked.
type untrustedInput struct {
	info *types.Info
	requests map[types.Object]bool
	tainted map[types.Object]taintKind
	validated map[types.Object]bool
	// checkedFields holds archive entry fields, by entry variable and
	// field name, that a validation call checks directly or through a
	// validated variable assigned from them.
	checkedFields map[checkedField]bool
	validator func(*types.Func) bool
}

// newUntrustedInput analyzes a function. requests are its *http.Request
// parameters; validator reports whether a call checks its arguments.
func newUntrustedInput(
	info *types.Info,
	parameters *ast.FieldList,
	body *ast.BlockStmt,
	validator func(*types.Func) bool,
) *untrustedInput {
	return newCheckedUntrustedInput(info, parameters, body, validator, nil)
}

// newCheckedUntrustedInput is newUntrustedInput with an extra check: checked
// returns further variables the function checks in its own way, and those
// variables and every variable they are assigned from count as checked.
func newCheckedUntrustedInput(
	info *types.Info,
	parameters *ast.FieldList,
	body *ast.BlockStmt,
	validator func(*types.Func) bool,
	checked func(*types.Info, *ast.BlockStmt) []types.Object,
) *untrustedInput {
	tracker := &untrustedInput{
		info: info,
		requests: map[types.Object]bool{},
		tainted: map[types.Object]taintKind{},
		validated: map[types.Object]bool{},
		checkedFields: map[checkedField]bool{},
		validator: validator,
	}
	if parameters != nil {
		for _, field := range parameters.List {
			for _, name := range field.Names {
				if object := info.Defs[name];
					object != nil && isHTTPRequestType(object.Type()) {
					tracker.requests[object] = true
				}
			}
		}
	}
	if body == nil {
		return tracker
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if literal, ok := node.(*ast.FuncLit); ok {
				for _, field := range literal.Type.Params.List {
					for _, name := range field.Names {
						if object := info.Defs[name];
							object != nil &&
								isHTTPRequestType(object.Type()) {
							tracker.requests[object] = true
						}
					}
				}
			}
			return true
		},
	)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			function, _ := typeutil.Callee(info, call).(*types.Func)
			if function == nil || !validator(function) {
				return true
			}
			for _, argument := range call.Args {
				ast.Inspect(
					argument,
					func(inner ast.Node) bool {
						if identifier, ok := inner.(*ast.Ident); ok {
							if object, ok := info.Uses[identifier].(*types.Var);
								ok {
								tracker.validated[object] = true
							}
						}
						tracker.checkFields(inner)
						return true
					},
				)
			}
			return true
		},
	)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, target := range assignment.Lhs {
				identifier, ok := ast.Unparen(target).(*ast.Ident)
				if !ok || !tracker.validated[info.ObjectOf(identifier)] {
					continue
				}
				for _, value := range assignment.Rhs {
					ast.Inspect(
						value,
						func(inner ast.Node) bool {
							tracker.checkFields(inner)
							return true
						},
					)
				}
			}
			return true
		},
	)
	if checked != nil {
		for _, object := range checked(info, body) {
			tracker.validated[object] = true
		}
		for changed := true; changed; {
			changed = false
			ast.Inspect(
				body,
				func(node ast.Node) bool {
					assignment, ok := node.(*ast.AssignStmt)
					if !ok {
						return true
					}
					for _, target := range assignment.Lhs {
						identifier, ok := ast.Unparen(target).(*ast.Ident)
						if !ok ||
							!tracker.validated[info.ObjectOf(
								identifier,
							)] {
							continue
						}
						for _, value := range assignment.Rhs {
							ast.Inspect(
								value,
								func(inner ast.Node) bool {
									if identifier, ok := inner.(*ast.Ident);
										ok {
										if object, ok := info.Uses[identifier].(*types.Var);
											ok &&
												!tracker.validated[object] &&
												!tracker.requests[object] {
											tracker.validated[object] = true
											changed = true
										}
									}
									return true
								},
							)
						}
					}
					return true
				},
			)
		}
	}
	for changed := true; changed; {
		changed = false
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				switch statement := node.(type) {
				case *ast.AssignStmt:
					if len(statement.Lhs) == len(statement.Rhs) {
						for index, target := range statement.Lhs {
							changed = tracker.mark(
								target,
								tracker.kind(statement.Rhs[index]),
							) ||
								changed
						}
					} else if len(statement.Rhs) == 1 {
						kind := tracker.kind(statement.Rhs[0])
						for _, target := range statement.Lhs {
							changed = tracker.mark(target, kind) ||
								changed
						}
					}
				case *ast.ValueSpec:
					for index, name := range statement.Names {
						if index < len(statement.Values) &&
							len(statement.Values) ==
								len(statement.Names) {
							changed = tracker.mark(
								name,
								tracker.kind(
									statement.Values[index],
								),
							) ||
								changed
						} else if len(statement.Values) == 1 {
							changed = tracker.mark(
								name,
								tracker.kind(statement.Values[0]),
							) ||
								changed
						}
					}
				case *ast.RangeStmt:
					kind := tracker.kind(statement.X)
					if statement.Key != nil {
						changed = tracker.mark(statement.Key, kind) ||
							changed
					}
					if statement.Value != nil {
						changed = tracker.mark(statement.Value, kind) ||
							changed
					}
				}
				return true
			},
		)
	}
	return tracker
}

type checkedField struct {
	entry types.Object
	name string
}

// checkFields records node when it reads an archive entry field from a
// variable.
func (t *untrustedInput) checkFields(node ast.Node) {
	selector, ok := node.(*ast.SelectorExpr)
	if !ok || !isArchiveEntryName(t.info, selector) {
		return
	}
	if base, ok := ast.Unparen(selector.X).(*ast.Ident); ok {
		t.checkedFields[checkedField{t.info.Uses[base], selector.Sel.Name}] = true
	}
}

func (t *untrustedInput) mark(target ast.Expr, kind taintKind) bool {
	if kind == 0 {
		return false
	}
	identifier, ok := ast.Unparen(target).(*ast.Ident)
	if !ok {
		return false
	}
	object := t.info.ObjectOf(identifier)
	if object == nil || t.validated[object] || t.tainted[object] & kind == kind {
		return false
	}
	t.tainted[object] |= kind
	return true
}

// kind returns the untrusted sources an expression's value derives from.
func (t *untrustedInput) kind(expression ast.Expr) taintKind {
	switch current := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object := t.info.Uses[current]
		if object == nil || t.validated[object] {
			return 0
		}
		return t.tainted[object]
	case *ast.SelectorExpr:
		if isArchiveEntryName(t.info, current) {
			if base, ok := ast.Unparen(current.X).(*ast.Ident);
				ok &&
					t.checkedFields[checkedField{
						t.info.Uses[base],
						current.Sel.Name,
					}] {
				return 0
			}
			return taintArchive
		}
		if base, ok := ast.Unparen(current.X).(*ast.Ident);
			ok && t.requests[t.info.Uses[base]] {
			if current.Sel.Name == "Body" || current.Sel.Name == "Method" {
				return 0
			}
			return taintRequest
		}
		if t.info.Selections[current] != nil {
			return t.kind(current.X)
		}
		return 0
	case *ast.BinaryExpr:
		if current.Op == token.ADD {
			return t.kind(current.X) | t.kind(current.Y)
		}
		return 0
	case *ast.IndexExpr:
		return t.kind(current.X)
	case *ast.SliceExpr:
		return t.kind(current.X)
	case *ast.StarExpr:
		return t.kind(current.X)
	case *ast.CallExpr:
		return t.callKind(current)
	}
	return 0
}

func (t *untrustedInput) callKind(call *ast.CallExpr) taintKind {
	if t.info.Types[call.Fun].IsType() {
		if len(call.Args) == 1 {
			return t.kind(call.Args[0])
		}
		return 0
	}
	function, _ := typeutil.Callee(t.info, call).(*types.Func)
	if function == nil {
		return 0
	}
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := t.info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodVal {
			if base, ok := ast.Unparen(selector.X).(*ast.Ident);
				ok && t.requests[t.info.Uses[base]] {
				switch function.Name() {
				case "Context",
					"WithContext",
					"Clone",
					"ParseForm",
					"ParseMultipartForm",
					"Write",
					"WriteProxy":
					return 0
				}
				return taintRequest
			}
			return t.kind(selector.X)
		}
	}
	if function.Pkg() == nil {
		return 0
	}
	switch function.Pkg().Path() {
	case "path", "path/filepath":
		if function.Name() == "Base" {
			return 0
		}
	case "fmt":
		if function.Name() != "Sprint" &&
			function.Name() != "Sprintf" &&
			function.Name() != "Sprintln" {
			return 0
		}
	case "strings", "net/url":
	default:
		return 0
	}
	var kind taintKind
	for _, argument := range call.Args {
		kind |= t.kind(argument)
	}
	return kind
}

func isHTTPRequestType(type_ types.Type) bool {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "net/http" &&
		named.Obj().Name() == "Request"
}

// isArchiveEntryName reports whether selector reads the Name or Linkname of
// an archive/zip or archive/tar entry header.
func isArchiveEntryName(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return false
	}
	field, _ := selection.Obj().(*types.Var)
	if field == nil || field.Pkg() == nil {
		return false
	}
	switch field.Pkg().Path() {
	case "archive/zip":
		return field.Name() == "Name"
	case "archive/tar":
		return field.Name() == "Name" || field.Name() == "Linkname"
	}
	return false
}
