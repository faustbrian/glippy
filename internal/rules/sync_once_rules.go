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

type onceCachedContextErrorRule struct{}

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

// NewOnceCachedContextErrorRule constructs the rule for sync.Once functions
// that keep the first caller's context error for every later caller.
func NewOnceCachedContextErrorRule() Rule {
	return onceCachedContextErrorRule{}
}

const syncOnceRetryExample = "var (\n\tclientMu sync.Mutex\n\tclient   *Client\n)\n\nfunc Connect() (*Client, error) {\n\tclientMu.Lock()\n\tdefer clientMu.Unlock()\n\tif client != nil {\n\t\treturn client, nil\n\t}\n\tconnected, err := dial(address)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\tclient = connected\n\treturn client, nil\n}"

func (panickingSyncOnceRule) Metadata() Metadata {
	return Metadata{
		ID: "panicking-sync-once",
		Summary: "detects sync.Once functions that can panic",
		Documentation: "sync.Once.Do marks the Once done even when its function panics. After a panic during initialization every later caller skips the function and sees whatever half-built state it left, and the panic is never repeated, so the failure surfaces far from its cause. sync.OnceFunc, sync.OnceValue and sync.OnceValues repeat the panic on every call instead, and returning an error from initialization makes the failure explicit. This restriction rule reports explicit panic calls and calls of Must functions inside a function literal passed to sync.Once.Do.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Only function literals passed directly to sync.Once.Do are inspected; a named function or method value is not followed.",
			"Only explicit panic calls and calls of Must functions are recognized, following undocumented-must-call: Must alone or Must followed by an uppercase letter, digit or underscore; other callees that can panic, index or nil dereference panics, and panics in nested function literals are not.",
			"A Must function, not a method, called only with constant arguments, such as regexp.MustCompile with a literal pattern, is not reported, because it either always or never panics and tests find it; neither is a testing helper that takes a testing value first.",
			"Calls after a top-level deferred recover in the literal are not reported, because the panic stays inside the function.",
		},
		Examples: []Example{
			{
				Title: "Return initialization failures instead of panicking",
				Incorrect: "once.Do(func() {\n\tconfig = template.Must(template.ParseFiles(path))\n})",
				Correct: "loadConfig := sync.OnceValues(func() (*template.Template, error) {\n\treturn template.ParseFiles(path)\n})",
			},
		},
	}
}

func onceCachedLimitations(narrow bool) []string {
	limitations := []string{
		"Only function literals passed directly to sync.Once.Do are inspected; a named function or method value is not followed, and sync.OnceValue and sync.OnceValues are out of scope because their cached error is explicit.",
		"Only initialization is reported: one call whose results are stored in an error variable and in at least one other variable or field. A finalization such as a Close that keeps only its error, which callers are meant to see again, is not reported.",
		"The error variable must outlive the function that calls Do and live at least as long as the Once value's root, as a package variable or one captured from an outer function, and be read outside the literal in the same file; an error stored through a field or a pointer is not followed.",
		"A file that resets the Once value, as in once = sync.Once{}, *o = sync.Once{}, s.once = new(sync.Once), or by replacing a value that holds it, such as l = lazy{} or *s = svc{}, retries after a failure, so its Do calls are not reported.",
		"Test files are skipped, because a cached fixture error only affects the test run.",
	}
	if narrow {
		return append(
			limitations,
			"Only a cached call that passes the context of the function calling Do is reported: one of its parameters, directly or through an inline context.WithValue of it, that neither the function nor the literal reassigns. A derived context held in a local, such as dialCtx from dialCtx, cancel := context.WithTimeout(ctx, d), a detached context, such as context.Background, context.TODO or context.WithoutCancel, and a context stored in a package variable or field are left to once-cached-error.",
		)
	}
	return append(
		limitations,
		"A cached call that passes the caller's context, a parameter of the function calling Do or an inline context.WithValue of it, is reported by once-cached-context-error instead.",
		"A failure that cannot be transient, such as parsing embedded data, is still reported when its error is cached this way, and needs a reasoned suppression.",
	)
}

func (onceCachedErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "once-cached-error",
		Summary: "detects sync.Once functions that keep the first error for every caller",
		Documentation: "A function passed to sync.Once.Do runs once, so an error it stores in a variable shared with later callers is kept forever. When the first call dials a server, loads credentials or fetches remote configuration and hits a transient failure, every later request returns that same error until the process restarts, although the code reads as if each caller tried. Keep the value only after it succeeds, for example under a mutex, or retry while initialization has not succeeded.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: onceCachedLimitations(false),
		Examples: []Example{
			{
				Title: "Don't cache a failed dial",
				Incorrect: "once.Do(func() {\n\tclient, dialErr = dial(address)\n})\nreturn client, dialErr",
				Correct: syncOnceRetryExample,
			},
		},
	}
}

func (onceCachedContextErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "once-cached-context-error",
		Summary: "detects sync.Once functions that keep the first caller's context error for every caller",
		Documentation: "A function passed to sync.Once.Do runs with the first caller's context. When it initializes a value from a call that takes that context and stores the call's error in a variable later callers read, the first caller's cancellation or deadline becomes every later caller's error: one canceled request breaks the value for the life of the process. Initialize with a context that is not the caller's, such as context.WithoutCancel, or keep the value only after it succeeds.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: onceCachedLimitations(true),
		Examples: []Example{
			{
				Title: "Don't cache the first caller's cancellation",
				Incorrect: "once.Do(func() {\n\tclient, dialErr = dialContext(ctx, address)\n})\nreturn client, dialErr",
				Correct: syncOnceRetryExample,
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
		recovered := syncOnceRecoverAt(ctx, once.literal.Body)
		var walkErr error
		ast.Inspect(
			once.literal.Body,
			func(node ast.Node) bool {
				if walkErr != nil {
					return false
				}
				if _, nested := node.(*ast.FuncLit); nested {
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok || recovered.IsValid() && call.Pos() > recovered {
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

// syncOnceRecoverAt returns the position of the first top-level deferred
// recover in a literal's body, or token.NoPos.
func syncOnceRecoverAt(ctx *TypesContext, body *ast.BlockStmt) token.Pos {
	for _, statement := range body.List {
		if deferred, ok := statement.(*ast.DeferStmt);
			ok && deferRecovers(ctx, deferred.Call) {
			return deferred.End()
		}
	}
	return token.NoPos
}

func (onceCachedErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return onceCachedErrors(ctx, node, "once-cached-error", false)
}

func (onceCachedContextErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return onceCachedErrors(ctx, node, "once-cached-context-error", true)
}

// onceCachedErrors reports initialization errors cached by sync.Once.Do.
// The context form reports only calls that take a context.Context; the other
// form reports the rest.
func onceCachedErrors(
	ctx *TypesContext,
	node ast.Node,
	rule string,
	contextual bool,
) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires a file and type information", rule)
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	reset := syncOnceResets(info, file)
	findings := make([]Finding, 0)
	for _, once := range syncOnceCalls(info, file) {
		root := syncOnceRoot(info, once.operand)
		if key := syncOnceKey(info, once.operand);
			key != nil && reset[key] || once.promoted != nil && reset[once.promoted] {
			continue
		}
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
				call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
				if !ok ||
					syncOnceCallerContext(info, call, once.enclosing) !=
						contextual {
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
							if syncOnceOutlives(variable, root) {
								errorTarget, errorVariable = identifier, variable
							}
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
			message := "%s keeps the first error from sync.Once.Do, so every later caller gets it even after a transient failure"
			help := "keep the value only after it succeeds, for example under a mutex, or retry until initialization succeeds"
			if contextual {
				message = "%s keeps the first caller's error from sync.Once.Do, so that caller's cancellation or deadline becomes every later caller's error"
				help = "initialize with a context that is not the caller's, such as context.WithoutCancel, or keep the value only after it succeeds"
			}
			findings = append(
				findings,
				Finding{
					MessageKey: rule,
					Message: fmt.Sprintf(message, variable.Name()),
					Range: range_,
					Help: help,
				},
			)
		}
	}
	return findings, nil
}

// syncOnceCall is a function literal passed directly to sync.Once.Do, the
// Once operand, and the innermost function that makes the call.
type syncOnceCall struct {
	literal *ast.FuncLit
	operand ast.Expr
	// promoted is the embedded sync.Once field a promoted Do runs on.
	promoted types.Object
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
						operand: ast.Unparen(
							call.Fun,
						).(*ast.SelectorExpr).X,
						promoted: syncOncePromotedField(info, call),
						enclosing: functions[len(functions) - 1],
					},
				)
			}
			return true
		},
	)
	return calls
}

// syncOnceKey identifies a Once value by its variable or struct field,
// looking through dereferences and parentheses.
func syncOnceKey(info *types.Info, expression ast.Expr) types.Object {
	switch value := ast.Unparen(expression).(type) {
	case *ast.StarExpr:
		return syncOnceKey(info, value.X)
	case *ast.Ident:
		return info.Uses[value]
	case *ast.SelectorExpr:
		if selection := info.Selections[value];
			selection != nil && selection.Kind() == types.FieldVal {
			return fieldOrigin(selection.Obj())
		}
	}
	return nil
}

// syncOnceRoot returns the variable a Once operand is reached from, such as s
// in s.once.
func syncOnceRoot(info *types.Info, expression ast.Expr) *types.Var {
	switch value := ast.Unparen(expression).(type) {
	case *ast.StarExpr:
		return syncOnceRoot(info, value.X)
	case *ast.SelectorExpr:
		return syncOnceRoot(info, value.X)
	case *ast.Ident:
		variable, _ := info.Uses[value].(*types.Var)
		return variable
	}
	return nil
}

// syncOnceOutlives reports whether an error variable lives at least as long
// as the Once value's root: a package variable always does, and a local one
// must be declared in a scope that encloses the root's declaration.
func syncOnceOutlives(variable, root *types.Var) bool {
	if variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope() {
		return true
	}
	if root == nil || root.Pkg() == nil || root.Parent() == root.Pkg().Scope() {
		return false
	}
	return variable.Parent() != nil && variable.Parent().Contains(root.Pos())
}

// syncOnceResets returns the Once values a file assigns a new value to, such
// as once = sync.Once{} or *o = sync.Once{}, or whose holding struct it
// replaces, such as l = lazy{} or cur = &lazy{}.
func syncOnceResets(info *types.Info, file *ast.File) map[types.Object]bool {
	reset := make(map[types.Object]bool)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		// An assignment in func init sets the first value, not a new one.
		initializer := function != nil &&
			function.Recv == nil &&
			function.Name.Name == "init"
		ast.Inspect(
			declaration,
			func(node ast.Node) bool {
				assign, ok := node.(*ast.AssignStmt)
				if !ok || assign.Tok == token.DEFINE {
					return true
				}
				for index, target := range assign.Lhs {
					held := info.TypeOf(target)
					// A new pointer, &T{...} or new(T), to a Once or to a value
					// holding one resets the Once the pointer leads to.
					if pointer, ok := types.Unalias(held).(*types.Pointer); ok {
						if initializer ||
							len(assign.Lhs) != len(assign.Rhs) ||
							!syncOnceNewPointer(
								info,
								assign.Rhs[index],
							) {
							continue
						}
						held = pointer.Elem()
					}
					if !syncOnceHeld(held, make(map[types.Type]bool)) {
						continue
					}
					if key := syncOnceKey(info, target); key != nil {
						reset[key] = true
					}
					// Replacing a value that holds a Once resets every Once it
					// holds, so mark each field on the way to one.
					syncOnceFields(held, reset, make(map[types.Type]bool))
				}
				return true
			},
		)
	}
	return reset
}

// syncOnceNewPointer reports whether an expression allocates a new value,
// as &T{...} or new(T) do.
func syncOnceNewPointer(info *types.Info, expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.UnaryExpr:
		_, literal := ast.Unparen(value.X).(*ast.CompositeLit)
		return value.Op == token.AND && literal
	case *ast.CallExpr:
		identifier, ok := ast.Unparen(value.Fun).(*ast.Ident)
		if !ok {
			return false
		}
		builtin, _ := info.Uses[identifier].(*types.Builtin)
		return builtin != nil && builtin.Name() == "new"
	}
	return false
}

func syncOnceValue(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "sync" &&
		named.Obj().Name() == "Once"
}

// syncOnceFields marks every struct field on a path from the type to a
// sync.Once it holds by value.
func syncOnceFields(type_ types.Type, marked map[types.Object]bool, seen map[types.Type]bool) {
	if type_ == nil || seen[type_] {
		return
	}
	seen[type_] = true
	structure, ok := type_.Underlying().(*types.Struct)
	if !ok {
		return
	}
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if syncOnceHeld(field.Type(), make(map[types.Type]bool)) {
			marked[fieldOrigin(field)] = true
			syncOnceFields(field.Type(), marked, seen)
		}
	}
}

// syncOnceHeld reports whether a value of the type is a sync.Once or holds
// one by value through struct fields.
func syncOnceHeld(type_ types.Type, seen map[types.Type]bool) bool {
	if type_ == nil || seen[type_] {
		return false
	}
	seen[type_] = true
	if syncOnceValue(type_) {
		return true
	}
	if structure, ok := type_.Underlying().(*types.Struct); ok {
		for index := range structure.NumFields() {
			if syncOnceHeld(structure.Field(index).Type(), seen) {
				return true
			}
		}
	}
	return false
}

// syncOncePromotedField returns the embedded sync.Once field a promoted Do
// call runs on, such as l.Once for l.Do.
func syncOncePromotedField(info *types.Info, call *ast.CallExpr) types.Object {
	selection := info.Selections[ast.Unparen(call.Fun).(*ast.SelectorExpr)]
	if selection == nil || len(selection.Index()) < 2 {
		return nil
	}
	current := selection.Recv()
	var field *types.Var
	for _, index := range selection.Index()[:len(selection.Index()) - 1] {
		if pointer, ok := current.Underlying().(*types.Pointer); ok {
			current = pointer.Elem()
		}
		structure, ok := current.Underlying().(*types.Struct)
		if !ok || index >= structure.NumFields() {
			return nil
		}
		field = structure.Field(index)
		current = field.Type()
	}
	return fieldOrigin(field)
}

// syncOnceCallerContext reports whether a call passes the context of the
// function that calls Do: one of its parameters that neither that function
// nor the literal reassigns, directly or through an inline
// context.WithValue. A detached context, such as context.Background or
// context.WithoutCancel, a context held in a local, or a context stored
// elsewhere is not the caller's.
func syncOnceCallerContext(info *types.Info, call *ast.CallExpr, enclosing ast.Node) bool {
	var signature *ast.FuncType
	switch function := enclosing.(type) {
	case *ast.FuncDecl:
		signature = function.Type
	case *ast.FuncLit:
		signature = function.Type
	}
	if signature == nil || signature.Params == nil {
		return false
	}
	parameters := make(map[types.Object]bool)
	for _, field := range signature.Params.List {
		for _, name := range field.Names {
			parameters[info.Defs[name]] = true
		}
	}
	// A parameter reassigned anywhere in the function, as in
	// ctx = context.WithoutCancel(ctx), may no longer be the caller's.
	ast.Inspect(
		enclosing,
		func(node ast.Node) bool {
			if assign, ok := node.(*ast.AssignStmt); ok {
				for _, target := range assign.Lhs {
					if identifier, ok := ast.Unparen(target).(*ast.Ident); ok {
						delete(parameters, info.Uses[identifier])
					}
				}
			}
			return true
		},
	)
	var callers func(ast.Expr) bool
	callers = func(expression ast.Expr) bool {
		switch value := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return parameters[info.Uses[value]] && isContextType(info.TypeOf(value))
		case *ast.CallExpr:
			selector, _ := ast.Unparen(value.Fun).(*ast.SelectorExpr)
			return selector != nil &&
				len(value.Args) != 0 &&
				exactPackageFunction(
					info.Uses[selector.Sel],
					"context",
					"WithValue",
				) &&
				callers(value.Args[0])
		}
		return false
	}
	for _, argument := range call.Args {
		if callers(argument) {
			return true
		}
	}
	return false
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
// function or method that may panic, and names it.
func syncOncePanicCall(info *types.Info, call *ast.CallExpr) (string, bool) {
	if identifier, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if builtin, ok := info.Uses[identifier].(*types.Builtin); ok {
			return "panic", builtin.Name() == "panic"
		}
	}
	function := mustCallee(info, call)
	if function == nil {
		return "", false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature != nil && signature.Recv() == nil && constantArguments(info, call) ||
		testingHelperSignature(signature) {
		return "", false
	}
	return mustCalleeName(function), true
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
