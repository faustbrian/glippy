package rules

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"

	"golang.org/x/tools/go/types/typeutil"
)

// taintKind records where an untrusted value came from.
type taintKind uint8

const (
	// taintRequest marks request input other than the URL path.
	taintRequest taintKind = 1 << iota
	// taintRequestPath marks the decoded request path: URL.Path,
	// URL.EscapedPath, and PathValue, which net/http's ServeFile checks
	// for .. elements itself.
	taintRequestPath
	// taintArchive marks archive/zip and archive/tar entry names.
	taintArchive
)

// taintPolicy is what a rule supplies to untrustedInput: which calls end a
// chain because their result cannot carry the input, and which calls check
// a value, returning the arguments they check. Sources are shared: the
// function's *http.Request parameters and archive entry names.
type taintPolicy struct {
	// ends reports whether a call's result carries no taint.
	ends func(t *untrustedInput, call *ast.CallExpr, function *types.Func) bool
	// checks returns the arguments of call that the call checks, or nil.
	checks func(t *untrustedInput, call *ast.CallExpr, function *types.Func) []ast.Expr
	// checked returns further variables the function checks in its own
	// way, typically in a condition found with inCondition; they and the
	// variables they are assigned from count as checked.
	checked func(t *untrustedInput) []types.Object
	// endsValue reports whether an expression's value carries no taint
	// under this policy, whatever its operands carry.
	endsValue func(t *untrustedInput, expression ast.Expr) bool
	// trusted reports whether a selector on a request carries no taint
	// under this policy, as the Host header does for a redirect.
	trusted func(t *untrustedInput, selector *ast.SelectorExpr) bool
	// endsAt reports whether a use of a variable with a single assignment,
	// whose value is given, carries no taint at that use.
	endsAt func(t *untrustedInput, use *ast.Ident, value ast.Expr) bool
	// source returns the taint an expression introduces by itself under
	// this policy, such as one header read, or 0.
	source func(t *untrustedInput, expression ast.Expr) taintKind
	// propagates reports whether a function outside fmt, strings, net/url,
	// path, and path/filepath passes its arguments' taint to its result.
	propagates func(function *types.Func) bool
	// singleAssignment follows only variables declared in the body and
	// assigned exactly once there, counting a function literal's parameters
	// and results as declarations, so no flow reasoning is needed; any other
	// variable, such as a reassigned parameter, carries no taint.
	singleAssignment bool
}

// untrustedAssignment is one write to a local variable, in source order.
type untrustedAssignment struct {
	// position is where the assignment takes effect: the end of its
	// statement, so a use inside its own right-hand side sees the previous
	// assignment.
	position token.Pos
	value ast.Expr
	add bool
	ranged bool
	// block is the innermost block holding the assignment.
	block *ast.BlockStmt
}

// untrustedInput tracks, within one function body, which values derive from
// an untrusted source. A variable's taint at a use is the taint of its last
// assignments that can reach the use: the last one before it, in source
// order, whose block encloses the use, and every later one in a nested block
// that does not end in a return or panic of the same function, or a break or
// continue whose target holds the use. A reassignment such as
// name = filepath.Base(name) therefore clears it, an assignment inside an if
// adds to it, and one in an early-return branch does not reach code after
// the branch; loops are not followed back to their start. Under a policy
// with singleAssignment, only variables assigned exactly once are followed. Values
// are followed through assignments, range statements, concatenation,
// selectors, conversions, methods called on an untrusted value, and the
// string-building functions of fmt, strings, path, path/filepath, and
// net/url, unless the policy ends the chain. A variable passed to a check
// that guards a condition counts as checked everywhere in the function.
type untrustedInput struct {
	info *types.Info
	body *ast.BlockStmt
	policy taintPolicy
	requests map[types.Object]bool
	assignments map[types.Object][]untrustedAssignment
	validated map[types.Object]bool
	// fieldChecks records, per archive entry field read through a variable,
	// whether it is checked directly, checked by IsAbs, or flows into a
	// checked variable.
	fieldChecks map[checkedField]fieldCheck
	conditions []ast.Expr
	evaluating map[ast.Expr]bool
	// parents maps each node in the body to its parent, built on first use.
	parents map[ast.Node]ast.Node
}

// parent returns the node that syntactically contains node in the body.
func (t *untrustedInput) parent(node ast.Node) ast.Node {
	if t.parents == nil {
		t.parents = map[ast.Node]ast.Node{}
		var stack []ast.Node
		ast.Inspect(
			t.body,
			func(current ast.Node) bool {
				if current == nil {
					stack = stack[:len(stack) - 1]
					return false
				}
				if len(stack) > 0 {
					t.parents[current] = stack[len(stack) - 1]
				}
				stack = append(stack, current)
				return true
			},
		)
	}
	return t.parents[node]
}

type checkedField struct {
	entry types.Object
	name string
}

type fieldCheck struct {
	direct, absolute, derived bool
}

// hasUntrustedSources reports whether a function has a *http.Request
// parameter, directly or in a function literal, or reads an archive entry
// name, so that building the tracker is worthwhile.
func hasUntrustedSources(info *types.Info, parameters *ast.FieldList, body *ast.BlockStmt) bool {
	requests := map[types.Object]bool{}
	collectRequestParameters(info, parameters, requests)
	if len(requests) > 0 {
		return true
	}
	found := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				collectRequestParameters(info, current.Type.Params, requests)
				found = found || len(requests) > 0
			case *ast.SelectorExpr:
				found = found || isArchiveEntryName(info, current)
			}
			return !found
		},
	)
	return found
}

func collectRequestParameters(info *types.Info, fields *ast.FieldList, into map[types.Object]bool) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		for _, name := range field.Names {
			if object := info.Defs[name];
				object != nil && isHTTPRequestType(object.Type()) {
				into[object] = true
			}
		}
	}
}

// newUntrustedInput analyzes one function body under policy.
func newUntrustedInput(
	info *types.Info,
	parameters *ast.FieldList,
	body *ast.BlockStmt,
	policy taintPolicy,
) *untrustedInput {
	tracker := &untrustedInput{
		info: info,
		body: body,
		policy: policy,
		requests: map[types.Object]bool{},
		assignments: map[types.Object][]untrustedAssignment{},
		validated: map[types.Object]bool{},
		fieldChecks: map[checkedField]fieldCheck{},
		evaluating: map[ast.Expr]bool{},
	}
	collectRequestParameters(info, parameters, tracker.requests)
	if body == nil {
		return tracker
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.FuncLit:
				collectRequestParameters(
					info,
					current.Type.Params,
					tracker.requests,
				)
				for _, fields := range
					[]*ast.FieldList{
						current.Type.Params,
						current.Type.Results,
					} {
					if fields == nil {
						continue
					}
					for _, field := range fields.List {
						for _, name := range field.Names {
							if object := info.Defs[name];
								object != nil {
								tracker.assignments[object] = append(
									tracker.assignments[object],
									untrustedAssignment{
										position: name.End(),
									},
								)
							}
						}
					}
				}
			case *ast.IfStmt:
				tracker.conditions = append(tracker.conditions, current.Cond)
			case *ast.ForStmt:
				if current.Cond != nil {
					tracker.conditions = append(
						tracker.conditions,
						current.Cond,
					)
				}
			case *ast.SwitchStmt:
				if current.Tag != nil {
					tracker.conditions = append(tracker.conditions, current.Tag)
				}
			case *ast.CaseClause:
				tracker.conditions = append(tracker.conditions, current.List...)
			case *ast.AssignStmt:
				tracker.recordAssignment(current)
			case *ast.ValueSpec:
				for index, name := range current.Names {
					object := info.Defs[name]
					if object == nil {
						continue
					}
					var value ast.Expr
					if len(current.Values) == len(current.Names) {
						value = current.Values[index]
					} else if len(current.Values) == 1 {
						value = current.Values[0]
					}
					tracker.assignments[object] = append(
						tracker.assignments[object],
						untrustedAssignment{
							position: current.End(),
							value: value,
						},
					)
				}
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{current.Key, current.Value} {
					identifier, ok := target.(*ast.Ident)
					if !ok {
						continue
					}
					if object := info.ObjectOf(identifier); object != nil {
						tracker.assignments[object] = append(
							tracker.assignments[object],
							untrustedAssignment{
								position: current.X.End(),
								value: current.X,
								ranged: true,
							},
						)
					}
				}
			}
			return true
		},
	)
	for object := range tracker.assignments {
		list := tracker.assignments[object]
		for index := range list {
			list[index].block = innermostBlockAt(body, list[index].position - 1)
		}
		sort.Slice(
			list,
			func(left, right int) bool {
				return list[left].position < list[right].position
			},
		)
	}
	tracker.collectChecks()
	return tracker
}

func (t *untrustedInput) recordAssignment(statement *ast.AssignStmt) {
	for index, target := range statement.Lhs {
		identifier, ok := ast.Unparen(target).(*ast.Ident)
		if !ok {
			continue
		}
		object := t.info.ObjectOf(identifier)
		if object == nil {
			continue
		}
		var value ast.Expr
		if len(statement.Lhs) == len(statement.Rhs) {
			value = statement.Rhs[index]
		} else if len(statement.Rhs) == 1 {
			value = statement.Rhs[0]
		}
		t.assignments[object] = append(
			t.assignments[object],
			untrustedAssignment{
				position: statement.End(),
				value: value,
				add: statement.Tok == token.ADD_ASSIGN,
			},
		)
	}
}

// inCondition reports whether expression sits inside a condition, or its
// value is assigned to a variable that a condition reads.
func (t *untrustedInput) inCondition(expression ast.Expr) bool {
	for _, condition := range t.conditions {
		if condition.Pos() <= expression.Pos() && expression.End() <= condition.End() {
			return true
		}
	}
	guarded := false
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			assignment, ok := node.(*ast.AssignStmt)
			if !ok || guarded {
				return !guarded
			}
			holds := false
			for _, value := range assignment.Rhs {
				if value.Pos() <= expression.Pos() &&
					expression.End() <= value.End() {
					holds = true
				}
			}
			if !holds {
				return true
			}
			for _, target := range assignment.Lhs {
				identifier, ok := ast.Unparen(target).(*ast.Ident)
				if !ok || identifier.Name == "_" {
					continue
				}
				object := t.info.ObjectOf(identifier)
				for _, condition := range t.conditions {
					ast.Inspect(
						condition,
						func(inner ast.Node) bool {
							if name, ok := inner.(*ast.Ident);
								ok && t.info.Uses[name] == object {
								guarded = true
							}
							return !guarded
						},
					)
				}
			}
			return !guarded
		},
	)
	return guarded
}

// collectChecks records the variables and archive fields that the policy's
// checks cover when they guard a condition.
func (t *untrustedInput) collectChecks() {
	ast.Inspect(
		t.body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			function, _ := typeutil.Callee(t.info, call).(*types.Func)
			if function == nil || !t.inCondition(call) {
				return true
			}
			if function.Pkg() != nil &&
				function.Pkg().Path() == "path/filepath" &&
				function.Name() == "IsAbs" &&
				len(call.Args) == 1 {
				t.markField(
					call.Args[0],
					func(check *fieldCheck) {
						check.absolute = true
					},
				)
			}
			if t.policy.checks == nil {
				return true
			}
			for _, argument := range t.policy.checks(t, call, function) {
				t.markField(
					argument,
					func(check *fieldCheck) {
						check.direct = true
					},
				)
				ast.Inspect(
					argument,
					func(inner ast.Node) bool {
						if identifier, ok := inner.(*ast.Ident); ok {
							if object, ok := t.
								info.
								Uses[identifier].(*types.Var);
								ok && !t.requests[object] {
								t.validated[object] = true
							}
						}
						return true
					},
				)
			}
			return true
		},
	)
	if t.policy.checked != nil {
		for _, object := range t.policy.checked(t) {
			t.validated[object] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for object, list := range t.assignments {
			if !t.validated[object] {
				continue
			}
			for _, assignment := range list {
				if assignment.value == nil {
					continue
				}
				ast.Inspect(
					assignment.value,
					func(inner ast.Node) bool {
						switch current := inner.(type) {
						case *ast.SelectorExpr:
							t.markField(
								current,
								func(check *fieldCheck) {
									check.derived = true
								},
							)
						case *ast.Ident:
							if variable, ok := t.
								info.
								Uses[current].(*types.Var);
								ok &&
									!t.validated[variable] &&
									!t.requests[variable] {
								t.validated[variable] = true
								changed = true
							}
						}
						return true
					},
				)
			}
		}
	}
}

// markField updates the check of an archive entry field read directly by
// expression through a variable.
func (t *untrustedInput) markField(expression ast.Expr, update func(*fieldCheck)) {
	selector, ok := ast.Unparen(expression).(*ast.SelectorExpr)
	if !ok || !isArchiveEntryName(t.info, selector) {
		return
	}
	base, ok := ast.Unparen(selector.X).(*ast.Ident)
	if !ok {
		return
	}
	key := checkedField{t.info.Uses[base], selector.Sel.Name}
	check := t.fieldChecks[key]
	update(&check)
	t.fieldChecks[key] = check
}

// fieldChecked reports whether an archive entry field counts as checked: a
// Name checked directly or through a checked variable, or a Linkname checked
// directly, or through a checked variable together with IsAbs on it.
func (t *untrustedInput) fieldChecked(selector *ast.SelectorExpr) bool {
	base, ok := ast.Unparen(selector.X).(*ast.Ident)
	if !ok {
		return false
	}
	check := t.fieldChecks[checkedField{t.info.Uses[base], selector.Sel.Name}]
	if selector.Sel.Name == "Linkname" {
		return check.direct || check.derived && check.absolute
	}
	return check.direct || check.derived
}

// kind returns the untrusted sources an expression's value derives from.
func (t *untrustedInput) kind(expression ast.Expr) taintKind {
	expression = ast.Unparen(expression)
	if t.evaluating[expression] {
		return 0
	}
	t.evaluating[expression] = true
	defer delete(t.evaluating, expression)
	if basic, ok := typeUnderlyingBasic(t.info.TypeOf(expression));
		ok && basic.Info() & (types.IsNumeric | types.IsBoolean) != 0 {
		return 0
	}
	if t.policy.endsValue != nil && t.policy.endsValue(t, expression) {
		return 0
	}
	if t.policy.source != nil {
		if kind := t.policy.source(t, expression); kind != 0 {
			return kind
		}
	}
	switch current := expression.(type) {
	case *ast.Ident:
		return t.identifierKind(current)
	case *ast.SelectorExpr:
		return t.selectorKind(current)
	case *ast.BinaryExpr:
		if current.Op == token.ADD {
			return t.kind(current.X) | t.kind(current.Y)
		}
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

// identifierKind returns the taint a variable can carry at a use: the
// union of its assignments before the use, in source order, from the last
// one whose block encloses the use onwards, skipping assignments in a block
// that does not enclose the use and leaves before reaching it. A use of a
// variable the policy's endsAt accepts carries no taint, and under
// singleAssignment a variable assigned more than once carries none.
func (t *untrustedInput) identifierKind(identifier *ast.Ident) taintKind {
	object := t.info.Uses[identifier]
	if object == nil || t.validated[object] || t.requests[object] {
		return 0
	}
	list := t.assignments[object]
	if len(list) == 1 &&
		list[0].value != nil &&
		list[0].position <= identifier.Pos() &&
		t.policy.endsAt != nil &&
		t.policy.endsAt(t, identifier, list[0].value) {
		return 0
	}
	if t.policy.singleAssignment {
		declared := object.Pos()
		if declared < t.body.Pos() ||
			declared >= t.body.End() ||
			len(list) != 1 ||
			list[0].value == nil ||
			list[0].position > identifier.Pos() {
			return 0
		}
		return t.kind(list[0].value)
	}
	var kind taintKind
	for index := len(list) - 1; index >= 0; index-- {
		assignment := list[index]
		if assignment.position > identifier.Pos() {
			continue
		}
		encloses := assignment.block == nil ||
			assignment.block.Pos() <= identifier.Pos() &&
				identifier.Pos() < assignment.block.End()
		if !encloses && t.leavesBefore(assignment.block, identifier) {
			continue
		}
		if assignment.value != nil {
			kind |= t.kind(assignment.value)
		}
		if encloses && !assignment.add {
			break
		}
	}
	return kind
}

// leavesBefore reports whether a block that does not enclose use ends in a
// statement that keeps control from reaching use: a return or panic in the
// same function, or a break or continue whose target statement contains
// use. A goto, a fallthrough, and a return inside a function literal that
// use is not in can still reach it.
func (t *untrustedInput) leavesBefore(block *ast.BlockStmt, use ast.Node) bool {
	switch last := block.List[len(block.List) - 1].(type) {
	case *ast.ReturnStmt:
		return t.enclosingLiteral(block) == t.enclosingLiteral(use)
	case *ast.ExprStmt:
		call, _ := last.X.(*ast.CallExpr)
		if call == nil {
			return false
		}
		identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
		_, builtin := t.info.Uses[identifier].(*types.Builtin)
		return identifier != nil &&
			builtin &&
			identifier.Name == "panic" &&
			t.enclosingLiteral(block) == t.enclosingLiteral(use)
	case *ast.BranchStmt:
		if last.Tok != token.BREAK && last.Tok != token.CONTINUE {
			return false
		}
		target := t.branchTarget(last)
		return target != nil && target.Pos() <= use.Pos() && use.Pos() < target.End()
	}
	return false
}

// enclosingLiteral returns the innermost function literal holding node, or
// nil when node belongs to the function declaration itself.
func (t *untrustedInput) enclosingLiteral(node ast.Node) ast.Node {
	for current := t.parent(node); current != nil; current = t.parent(current) {
		if literal, ok := current.(*ast.FuncLit); ok {
			return literal
		}
	}
	return nil
}

// branchTarget returns the statement a break or continue leaves: the
// labeled statement, or the innermost enclosing for or range statement, or
// for a break also switch, type switch, or select.
func (t *untrustedInput) branchTarget(branch *ast.BranchStmt) ast.Node {
	var target ast.Node
	for current := t.parent(branch);
		target == nil && current != nil;
		current = t.parent(current) {
		switch statement := current.(type) {
		case *ast.LabeledStmt:
			if branch.Label != nil && statement.Label.Name == branch.Label.Name {
				target = statement.Stmt
			}
		case *ast.ForStmt, *ast.RangeStmt:
			if branch.Label == nil {
				target = statement
			}
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if branch.Label == nil && branch.Tok == token.BREAK {
				target = statement
			}
		}
	}
	return target
}

// innermostBlockAt returns the innermost block in body that contains
// position.
func innermostBlockAt(body *ast.BlockStmt, position token.Pos) *ast.BlockStmt {
	block := body
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil || position < node.Pos() || position >= node.End() {
				return false
			}
			if current, ok := node.(*ast.BlockStmt); ok {
				block = current
			}
			return true
		},
	)
	return block
}

func typeUnderlyingBasic(type_ types.Type) (*types.Basic, bool) {
	if type_ == nil {
		return nil, false
	}
	basic, ok := type_.Underlying().(*types.Basic)
	return basic, ok
}

func (t *untrustedInput) selectorKind(selector *ast.SelectorExpr) taintKind {
	info := t.info
	if t.policy.trusted != nil && t.policy.trusted(t, selector) {
		return 0
	}
	if isArchiveEntryName(info, selector) {
		if t.fieldChecked(selector) {
			return 0
		}
		return taintArchive
	}
	if isMultipartFilename(info, selector) {
		return 0
	}
	if base, ok := ast.Unparen(selector.X).(*ast.Ident); ok && t.requests[info.Uses[base]] {
		switch selector.Sel.Name {
		case "Body", "Method":
			return 0
		}
		return taintRequest
	}
	if inner, ok := ast.Unparen(selector.X).(*ast.SelectorExpr); ok && inner.Sel.Name == "URL" {
		if base, ok := ast.Unparen(inner.X).(*ast.Ident);
			ok && t.requests[info.Uses[base]] {
			if selector.Sel.Name == "Path" || selector.Sel.Name == "RawPath" {
				return taintRequestPath
			}
			return taintRequest
		}
	}
	if info.Selections[selector] != nil {
		return t.kind(selector.X)
	}
	return 0
}

func (t *untrustedInput) callKind(call *ast.CallExpr) taintKind {
	info := t.info
	if info.Types[call.Fun].IsType() {
		if len(call.Args) == 1 {
			return t.kind(call.Args[0])
		}
		return 0
	}
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil {
		return 0
	}
	if t.policy.ends != nil && t.policy.ends(t, call, function) {
		return 0
	}
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if selection := info.Selections[selector];
			selection != nil && selection.Kind() == types.MethodVal {
			if isMultipartFileNameMethod(function) {
				return 0
			}
			if base, ok := ast.Unparen(selector.X).(*ast.Ident);
				ok && t.requests[info.Uses[base]] {
				switch function.Name() {
				case "Context",
					"WithContext",
					"Clone",
					"ParseForm",
					"ParseMultipartForm",
					"Write",
					"WriteProxy":
					return 0
				case "PathValue":
					return taintRequestPath
				}
				return taintRequest
			}
			if function.Name() == "EscapedPath" {
				if inner, ok := ast.Unparen(selector.X).(*ast.SelectorExpr);
					ok && inner.Sel.Name == "URL" {
					if base, ok := ast.Unparen(inner.X).(*ast.Ident);
						ok && t.requests[info.Uses[base]] {
						return taintRequestPath
					}
				}
			}
			return t.kind(selector.X)
		}
	}
	if function.Pkg() == nil {
		return 0
	}
	switch function.Pkg().Path() {
	case "fmt":
		if function.Name() != "Sprint" &&
			function.Name() != "Sprintf" &&
			function.Name() != "Sprintln" {
			return 0
		}
	case "strings", "net/url", "path", "path/filepath":
	default:
		if t.policy.propagates == nil || !t.policy.propagates(function) {
			return 0
		}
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

// isMultipartFilename reports whether selector reads
// multipart.FileHeader.Filename, which mime/multipart already reduces to
// its base name.
func isMultipartFilename(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	if selection == nil ||
		selection.Kind() != types.FieldVal ||
		selector.Sel.Name != "Filename" {
		return false
	}
	field, _ := selection.Obj().(*types.Var)
	return field != nil && field.Pkg() != nil && field.Pkg().Path() == "mime/multipart"
}

// isMultipartFileNameMethod reports whether function is (*multipart.Part)
// .FileName, which returns the base name only.
func isMultipartFileNameMethod(function *types.Func) bool {
	return function.Pkg() != nil &&
		function.Pkg().Path() == "mime/multipart" &&
		function.Name() == "FileName"
}
