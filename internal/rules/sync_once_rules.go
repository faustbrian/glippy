package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type panickingSyncOnceRule struct{}

type onceCachedErrorRule struct{}

// NewPanickingSyncOnceRule constructs the rule for sync.Once functions that
// can panic.
func NewPanickingSyncOnceRule() Rule {
	return panickingSyncOnceRule{}
}

// NewOnceCachedErrorRule constructs the rule for sync.Once functions that
// keep the first error for every later caller.
func NewOnceCachedErrorRule() Rule {
	return onceCachedErrorRule{}
}

func (panickingSyncOnceRule) Metadata() Metadata {
	return Metadata{
		ID: "panicking-sync-once",
		Summary: "detects sync.Once functions that can panic",
		Documentation: "sync.Once.Do marks the Once done even when its function panics. After a panic during initialization every later caller skips the function and sees whatever half-built state it left, and the panic is never repeated, so the failure surfaces far from its cause. sync.OnceFunc, sync.OnceValue and sync.OnceValues repeat the panic on every call instead, and returning an error from initialization makes the failure explicit. This restriction rule reports explicit panic calls, and calls of Must-style functions with a non-constant argument, inside a function literal passed to sync.Once.Do.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Only function literals passed directly to sync.Once.Do are inspected; a named function or method value is not followed.",
			"Only explicit panic calls and calls of functions whose name starts with Must are recognized; other callees that can panic, index or nil dereference panics, and panics in nested function literals are not.",
			"A Must call whose arguments are all constants, such as regexp.MustCompile with a literal pattern, is not reported, because it either always or never panics and tests find it.",
		},
		Examples: []Example{
			{
				Title: "Make initialization failure explicit",
				Incorrect: "once.Do(func() {\n\tconfig = template.Must(template.ParseFiles(path))\n})",
				Correct: "loadConfig := sync.OnceValues(func() (*template.Template, error) {\n\treturn template.ParseFiles(path)\n})",
			},
		},
	}
}

func (onceCachedErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "once-cached-error",
		Summary: "detects sync.Once functions that keep the first error for every caller",
		Documentation: "A function passed to sync.Once.Do runs once, so an error it stores in a variable shared with later callers is kept forever. When the first call dials a server, loads credentials or fetches remote configuration and hits a transient failure, every later request returns that same error until the process restarts, although the code reads as if each caller tried. Use sync.OnceValues and decide explicitly whether a failure is cached, or retry the initialization while it has not succeeded.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only function literals passed directly to sync.Once.Do are inspected; a named function or method value is not followed.",
			"Only initialization is reported: one call whose results are stored in an error variable and in at least one other variable or field. A finalization such as a Close that keeps only its error, which callers are meant to see again, is not reported.",
			"The error variable must outlive the function that calls Do, as a package variable or one captured from an outer function, and be read outside the literal in the same file; an error stored through a field or a pointer is not followed.",
			"Test files are skipped, because a cached fixture error only affects the test run.",
			"A failure that cannot be transient, such as parsing embedded data, is still reported when its error is cached this way, and needs a reasoned suppression.",
		},
		Examples: []Example{
			{
				Title: "Don't cache a failed dial",
				Incorrect: "once.Do(func() {\n\tclient, dialErr = dial(address)\n})\nreturn client, dialErr",
				Correct: "connect := sync.OnceValues(func() (*Client, error) {\n\treturn dial(address)\n})",
			},
		},
	}
}

func (panickingSyncOnceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("panicking-sync-once requires a file and type information")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, once := range syncOnceCalls(info, file) {
		literal := once.literal
		var walkErr error
		ast.Inspect(
			literal.Body,
			func(node ast.Node) bool {
				if walkErr != nil {
					return false
				}
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, panics := syncOncePanicCall(info, call)
				if !panics {
					return true
				}
				range_, err := ctx.Range(call)
				if err != nil {
					walkErr = err
					return false
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "panicking-sync-once",
						Message: fmt.Sprintf(
							"%s can panic inside sync.Once.Do, which then marks the Once done and never runs it again",
							name,
						),
						Range: range_,
						Help: "return the error through sync.OnceValues or handle it inside the function",
					},
				)
				return true
			},
		)
		if walkErr != nil {
			return nil, walkErr
		}
	}
	return findings, nil
}

func (onceCachedErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("once-cached-error requires a file and type information")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	for _, once := range syncOnceCalls(info, file) {
		literal := once.literal
		cached := make(map[*types.Var]*ast.Ident)
		order := make([]*types.Var, 0)
		ast.Inspect(
			literal.Body,
			func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				assign, ok := node.(*ast.AssignStmt)
				if !ok || len(assign.Rhs) != 1 || len(assign.Lhs) < 2 {
					return true
				}
				if _, call := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr); !call {
					return true
				}
				// An initialization stores a value beside its error; a
				// finalization such as a Close keeps only the error.
				var errorTarget *ast.Ident
				var errorVariable *types.Var
				initializes := false
				for _, target := range assign.Lhs {
					if identifier, ok := ast.Unparen(target).(*ast.Ident); ok {
						if identifier.Name == "_" {
							continue
						}
						variable, _ := info.Uses[identifier].(*types.Var)
						if variable == nil ||
							syncOnceWithin(
								variable.Pos(),
								once.enclosing,
							) {
							continue
						}
						if syncOnceErrorType(variable.Type()) {
							errorTarget, errorVariable = identifier, variable
						} else {
							initializes = true
						}
						continue
					}
					if _, field := ast.Unparen(target).(*ast.SelectorExpr);
						field {
						initializes = true
					}
				}
				if errorVariable == nil || !initializes {
					return true
				}
				if _, seen := cached[errorVariable]; !seen {
					cached[errorVariable] = errorTarget
					order = append(order, errorVariable)
				}
				return true
			},
		)
		for _, variable := range order {
			if !syncOnceReadOutside(info, file, variable, literal) {
				continue
			}
			range_, err := ctx.Range(cached[variable])
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "once-cached-error",
					Message: fmt.Sprintf(
						"%s keeps the first error from sync.Once.Do, so every later caller gets it even after a transient failure",
						variable.Name(),
					),
					Range: range_,
					Help: "use sync.OnceValues and decide explicitly whether a failure is cached, or retry until initialization succeeds",
				},
			)
		}
	}
	return findings, nil
}

// syncOnceCall is a function literal passed directly to sync.Once.Do and the
// innermost function that makes the call.
type syncOnceCall struct {
	literal *ast.FuncLit
	enclosing ast.Node
}

// syncOnceCalls returns the function literals passed directly to
// sync.Once.Do in a file.
func syncOnceCalls(info *types.Info, file *ast.File) []syncOnceCall {
	calls := make([]syncOnceCall, 0)
	functions := make([]ast.Node, 0)
	stack := make([]ast.Node, 0)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				popped := stack[len(stack) - 1]
				stack = stack[:len(stack) - 1]
				if len(functions) != 0 && functions[len(functions) - 1] == popped {
					functions = functions[:len(functions) - 1]
				}
				return true
			}
			stack = append(stack, node)
			switch node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				functions = append(functions, node)
			}
			call, ok := node.(*ast.CallExpr)
			if !ok ||
				len(call.Args) != 1 ||
				len(functions) == 0 ||
				!syncOnceDo(info, call) {
				return true
			}
			if literal, ok := ast.Unparen(call.Args[0]).(*ast.FuncLit); ok {
				calls = append(
					calls,
					syncOnceCall{
						literal: literal,
						enclosing: functions[len(functions) - 1],
					},
				)
			}
			return true
		},
	)
	return calls
}

// syncOnceDo reports whether a call is the Do method of sync.Once.
func syncOnceDo(info *types.Info, call *ast.CallExpr) bool {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Do" {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	method := selection.Obj()
	if method.Pkg() == nil || method.Pkg().Path() != "sync" {
		return false
	}
	signature, _ := method.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return false
	}
	receiver := signature.Recv().Type()
	if pointer, ok := receiver.(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	named, _ := receiver.(*types.Named)
	return named != nil && named.Obj().Name() == "Once"
}

// syncOncePanicCall reports whether a call is the builtin panic or a Must
// function called with a non-constant argument, and names it.
func syncOncePanicCall(info *types.Info, call *ast.CallExpr) (string, bool) {
	var identifier *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = fun
	case *ast.SelectorExpr:
		identifier = fun.Sel
	case *ast.IndexExpr:
		if inner, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
			identifier = inner
		} else if inner, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
			identifier = inner.Sel
		}
	}
	if identifier == nil {
		return "", false
	}
	switch object := info.Uses[identifier].(type) {
	case *types.Builtin:
		return "panic", object.Name() == "panic"
	case *types.Func:
		if !strings.HasPrefix(object.Name(), "Must") {
			return "", false
		}
		for _, argument := range call.Args {
			if tv, found := info.Types[argument]; !found || tv.Value == nil {
				name := object.Name()
				if object.Pkg() != nil {
					name = object.Pkg().Name() + "." + name
				}
				return name, true
			}
		}
	}
	return "", false
}

func syncOnceErrorType(type_ types.Type) bool {
	return types.Identical(type_, types.Universe.Lookup("error").Type())
}

// syncOnceWithin reports whether a declaration position lies inside a
// function, so the variable is fresh on every call of it.
func syncOnceWithin(position token.Pos, function ast.Node) bool {
	return position.IsValid() && position >= function.Pos() && position < function.End()
}

// syncOnceReadOutside reports whether a file reads the variable outside the
// literal.
func syncOnceReadOutside(
	info *types.Info,
	file *ast.File,
	variable *types.Var,
	literal *ast.FuncLit,
) bool {
	read := false
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if read || node == literal {
				return false
			}
			if assign, ok := node.(*ast.AssignStmt); ok {
				for _, right := range assign.Rhs {
					ast.Inspect(
						right,
						func(inner ast.Node) bool {
							if identifier, ok := inner.(*ast.Ident);
								ok &&
									info.Uses[identifier] ==
										variable {
								read = true
							}
							return !read && inner != literal
						},
					)
				}
				for _, target := range assign.Lhs {
					if _, plain := ast.Unparen(target).(*ast.Ident); !plain {
						ast.Inspect(
							target,
							func(inner ast.Node) bool {
								if identifier, ok := inner.(*ast.Ident);
									ok &&
										info.Uses[identifier] ==
											variable {
									read = true
								}
								return !read
							},
						)
					}
				}
				return false
			}
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == variable {
				read = true
			}
			return !read
		},
	)
	return read
}
