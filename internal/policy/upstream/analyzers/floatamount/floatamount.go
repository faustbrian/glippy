// Package floatamount reports floating-point representations of monetary
// values.
//
// Analyzer is configuration-free and reports two semantic violations:
//
//   - A call to a function or method of the go-money root package, at any
//     module major version, receives an argument whose value is derived from a
//     float32 or float64 value. The check runs in every package that refers to
//     a go-money function or method, including through a domain type that
//     merely holds go-money values. Derivation follows bounded SSA data flow
//     through conversions, arithmetic, phi nodes, interface boxing, tuple
//     extraction and values stored in local variables or variadic argument
//     slices. It follows a call's arguments and receiver (such as
//     strconv.FormatFloat or fmt.Sprintf operands) only when the call result
//     is a string, a numeric type or a go-math type, and never into the result
//     of a go-money call, whose own inputs are checked at that call. Results
//     such as a context.Context derived from a float timeout are therefore not
//     followed. Comparisons, memory reached through fields, maps or globals,
//     and values beyond the bound are not followed.
//   - A struct field, function parameter or named result has a float type, or
//     a pointer, slice or array of one, including through a named collection
//     type, and its name's last word names a
//     monetary quantity (amount, price, fee, cost, total, subtotal, balance,
//     charge, refund, payment, payout or cents, singular or plural). The float
//     type is the semantic trigger; the name is only a narrow secondary signal,
//     so qualifiers such as rate, ratio, percent or weight as the last word are
//     accepted.
//
// Local variables, unnamed results, floats that never reach go-money and code in
// _test.go files are not reported.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Do not
// mutate descriptors or shared metadata concurrently. Checks use supplied
// syntax/types; package loading and policy enforcement belong to the caller or
// driver, not this package.
package floatamount

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"unicode"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ssa"
)

const (
	ruleID = "money/no-float-amount"
	moneyModule = "github.com/faustbrian/go-money"
	mathModule = "github.com/faustbrian/go-math"
	// maximumTraceNodes bounds data-flow discovery for one go-money call.
	// Exhausting it leaves an undiscovered float origin unreported.
	maximumTraceNodes = 256
	// maximumElementDepth bounds pointer, slice and array unwrapping.
	maximumElementDepth = 8
)

// Rule is the stable metadata for monetary value representation policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryMoney,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Binary floating point cannot represent most decimal amounts exactly, so " +
		"float-based money silently rounds totals, taxes and conversions.",
	Remediation: "Represent amounts with go-money values and build them from decimal text, " +
		"go-math decimals or integer minor units, never from float32 or float64.",
	IntroducedVersion: "1.3.0",
}

// Analyzer reports float monetary values and float-derived go-money inputs.
var Analyzer = &analysis.Analyzer{Name: "floatamount", Doc: Rule.Rationale, Run: run}

// amountWords are the accepted last words of a monetary name.
var amountWords = map[string]struct{}{
	"amount": {},
	"amounts": {},
	"price": {},
	"prices": {},
	"fee": {},
	"fees": {},
	"cost": {},
	"costs": {},
	"total": {},
	"totals": {},
	"subtotal": {},
	"subtotals": {},
	"balance": {},
	"balances": {},
	"charge": {},
	"charges": {},
	"refund": {},
	"refunds": {},
	"payment": {},
	"payments": {},
	"payout": {},
	"payouts": {},
	"cents": {},
}

func run(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if testFile(pass, file.Pos()) {
			continue
		}
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.StructType:
					reportFields(pass, node.Fields, "field")
				case *ast.FuncType:
					reportFields(pass, node.Params, "parameter")
					reportFields(pass, node.Results, "result")
				}
				return true
			},
		)
	}
	if referencesMoney(pass) {
		reportMoneyInputs(pass)
	}
	return nil, nil
}

func testFile(pass *analysis.Pass, position token.Pos) bool {
	return strings.HasSuffix(pass.Fset.Position(position).Filename, "_test.go")
}

func reportFields(pass *analysis.Pass, fields *ast.FieldList, kind string) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		fieldType := pass.TypesInfo.TypeOf(field.Type)
		if fieldType == nil || !floatElement(fieldType) {
			continue
		}
		for _, name := range field.Names {
			if !monetaryName(name.Name) {
				continue
			}
			pass.Reportf(
				name.Pos(),
				"%s: %s %s has floating-point type %s; use a go-money value",
				ruleID,
				kind,
				name.Name,
				types.TypeString(fieldType, types.RelativeTo(pass.Pkg)),
			)
		}
	}
}

// floatElement accepts a float type or a bounded pointer, slice or array of one.
func floatElement(value types.Type) bool {
	for range maximumElementDepth {
		switch element := value.Underlying().(type) {
		case *types.Pointer:
			value = element.Elem()
		case *types.Slice:
			value = element.Elem()
		case *types.Array:
			value = element.Elem()
		default:
			return isFloat(value)
		}
	}
	return false
}

// isFloat accepts float types and type parameters whose every type-set term
// is a float type.
func isFloat(value types.Type) bool {
	if parameter, ok := types.Unalias(value).(*types.TypeParam); ok {
		return floatConstraint(parameter.Constraint())
	}
	basic, ok := value.Underlying().(*types.Basic)
	return ok && basic.Info() & types.IsFloat != 0
}

// floatConstraint reports whether every type in a constraint's type set is a
// float type. Methods do not change the type set's element types.
func floatConstraint(constraint types.Type) bool {
	contract := constraint.Underlying().(*types.Interface)
	if contract.NumEmbeddeds() == 0 {
		return false
	}
	for index := range contract.NumEmbeddeds() {
		if !floatTerms(contract.EmbeddedType(index)) {
			return false
		}
	}
	return true
}

func floatTerms(embedded types.Type) bool {
	union, ok := embedded.(*types.Union)
	if !ok {
		if _, nested := embedded.Underlying().(*types.Interface); nested {
			return floatConstraint(embedded)
		}
		return isFloat(embedded)
	}
	for term := range union.Len() {
		if !isFloat(union.Term(term).Type()) {
			return false
		}
	}
	return true
}

// monetaryName reports whether the identifier's last camel-case or underscore
// word is a monetary quantity.
func monetaryName(name string) bool {
	words := identifierWords(name)
	if len(words) == 0 {
		return false
	}
	_, ok := amountWords[words[len(words) - 1]]
	return ok
}

func identifierWords(name string) []string {
	var words []string
	runes := []rune(name)
	start := 0
	flush := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(string(runes[start:end])))
		}
		start = end
	}
	for index, current := range runes {
		if current == '_' {
			flush(index)
			start = index + 1
			continue
		}
		if index == start || !unicode.IsUpper(current) {
			continue
		}
		previous := runes[index - 1]
		nextLower := index + 1 < len(runes) && unicode.IsLower(runes[index + 1])
		if !unicode.IsUpper(previous) || nextLower {
			flush(index)
		}
	}
	flush(len(runes))
	return words
}

// referencesMoney gates SSA construction on a resolved go-money function or
// method reference, which every governed call needs.
func referencesMoney(pass *analysis.Pass) bool {
	for _, object := range pass.TypesInfo.Uses {
		function, ok := object.(*types.Func)
		if ok && function.Pkg() != nil && moneyPackage(function.Pkg().Path()) {
			return true
		}
	}
	return false
}

// moneyPackage matches the go-money root package at any major version.
func moneyPackage(packagePath string) bool {
	rest, ok := strings.CutPrefix(packagePath, moneyModule)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	major, ok := strings.CutPrefix(rest, "/")
	return ok && majorVersion(major)
}

func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	// Go module paths carry no /v1 or /v0 suffix.
	return digits != "1"
}

// reportMoneyInputs reports at the call's opening parenthesis, the position
// SSA records for every call instruction built from syntax.
func reportMoneyInputs(pass *analysis.Pass) {
	for _, function := range packageFunctions(pass) {
		for _, block := range function.Blocks {
			for _, instruction := range block.Instrs {
				call, ok := instruction.(ssa.CallInstruction)
				// The call position, not the function's, places package-level
				// initializers from _test.go files, which share the synthetic init.
				if !ok || testFile(pass, call.Pos()) {
					continue
				}
				callee, ok := moneyCallee(call.Common())
				if !ok {
					continue
				}
				origin := floatOrigin(call.Common().Args)
				if origin == nil {
					continue
				}
				pass.Reportf(
					call.Pos(),
					"%s: %s value reaches go-money %s.%s; build money from decimal text " +
						"or integer minor units",
					ruleID,
					types.TypeString(origin, types.RelativeTo(pass.Pkg)),
					callee.Pkg().Name(),
					calleeName(callee),
				)
			}
		}
	}
}

// moneyCallee returns the go-money function or method a call statically
// invokes.
func moneyCallee(call *ssa.CallCommon) (*types.Func, bool) {
	callee := call.StaticCallee()
	if callee == nil {
		return nil, false
	}
	object, ok := callee.Object().(*types.Func)
	if !ok || object.Pkg() == nil || !moneyPackage(object.Pkg().Path()) {
		return nil, false
	}
	return object, true
}

func calleeName(object *types.Func) string {
	receiver := object.Type().(*types.Signature).Recv()
	if receiver == nil {
		return object.Name()
	}
	receiverType := types.Unalias(receiver.Type())
	if pointer, ok := receiverType.(*types.Pointer); ok {
		receiverType = types.Unalias(pointer.Elem())
	}
	named, ok := receiverType.(*types.Named)
	if !ok {
		return object.Name()
	}
	return named.Obj().Name() + "." + object.Name()
}

// packageFunctions builds SSA for the current package and returns the package
// initializer and every declared function or method with a body, including
// generic bodies and closures.
func packageFunctions(pass *analysis.Pass) []*ssa.Function {
	program := ssa.NewProgram(pass.Fset, 0)
	created := make(map[*types.Package]struct{})
	var create func([]*types.Package)
	create = func(packages []*types.Package) {
		ordered := append([]*types.Package(nil), packages...)
		slices.SortFunc(
			ordered,
			func(left, right *types.Package) int {
				return strings.Compare(left.Path(), right.Path())
			},
		)
		for _, imported := range ordered {
			if _, done := created[imported]; !done {
				created[imported] = struct{}{}
				program.CreatePackage(imported, nil, nil, true)
				create(imported.Imports())
			}
		}
	}
	create(pass.Pkg.Imports())
	ssaPackage := program.CreatePackage(pass.Pkg, pass.Files, pass.TypesInfo, false)
	ssaPackage.Build()

	var functions []*ssa.Function
	var add func(*ssa.Function)
	add = func(function *ssa.Function) {
		if function == nil || function.Blocks == nil {
			return
		}
		functions = append(functions, function)
		for _, anonymous := range function.AnonFuncs {
			add(anonymous)
		}
	}
	// The package initializer holds package-level variable initialization.
	add(ssaPackage.Func("init"))
	declared := make([]*types.Func, 0)
	for _, object := range pass.TypesInfo.Defs {
		if function, ok := object.(*types.Func); ok && function.Pkg() == pass.Pkg {
			declared = append(declared, function)
		}
	}
	slices.SortFunc(
		declared,
		func(left, right *types.Func) int {
			return cmp.Compare(left.Pos(), right.Pos())
		},
	)
	for _, object := range declared {
		add(program.FuncValue(object))
	}
	return functions
}

type tracer struct {
	visited map[ssa.Value]struct{}
}

// floatOrigin returns the type of the first float value discovered behind the
// arguments, or nil. Discovery is bounded evidence, not a proof that no float
// exists.
func floatOrigin(arguments []ssa.Value) types.Type {
	trace := tracer{visited: make(map[ssa.Value]struct{})}
	for _, argument := range arguments {
		if origin := trace.value(argument); origin != nil {
			return origin
		}
	}
	return nil
}

func (trace *tracer) value(value ssa.Value) types.Type {
	if len(trace.visited) >= maximumTraceNodes {
		return nil
	}
	if _, visited := trace.visited[value]; visited {
		return nil
	}
	trace.visited[value] = struct{}{}
	if isFloat(value.Type()) {
		return value.Type()
	}

	switch value := value.(type) {
	case *ssa.Convert:
		return trace.value(value.X)
	case *ssa.ChangeType:
		return trace.value(value.X)
	case *ssa.MakeInterface:
		return trace.value(value.X)
	case *ssa.ChangeInterface:
		return trace.value(value.X)
	case *ssa.TypeAssert:
		return trace.value(value.X)
	case *ssa.Slice:
		return trace.value(value.X)
	case *ssa.BinOp:
		if comparison(value.Op) {
			return nil
		}
		return trace.first(value.X, value.Y)
	case *ssa.UnOp:
		if value.Op == token.MUL {
			return trace.stored(value.X)
		}
		return trace.value(value.X)
	case *ssa.Phi:
		return trace.first(value.Edges...)
	case *ssa.Call:
		return trace.call(value, value.Type())
	case *ssa.Extract:
		if call, ok := value.Tuple.(*ssa.Call); ok {
			return trace.call(call, value.Type())
		}
		return trace.value(value.Tuple)
	case *ssa.Alloc:
		return trace.stored(value)
	case *ssa.IndexAddr:
		return trace.stored(value)
	}
	return nil
}

// call follows a call's inputs only when the used result can carry a decimal
// value: a string, a number or a go-math value. go-money results stop the
// trace because that call's own inputs are checked where it is made.
func (trace *tracer) call(call *ssa.Call, result types.Type) types.Type {
	if !decimalCarrier(result) {
		return nil
	}
	if _, money := moneyCallee(call.Common()); money {
		return nil
	}
	return trace.first(callInputs(call.Common())...)
}

func decimalCarrier(value types.Type) bool {
	if basic, ok := value.Underlying().(*types.Basic); ok {
		return basic.Info() & (types.IsString | types.IsNumeric) != 0
	}
	named, ok := types.Unalias(value).(*types.Named)
	return ok && named.Obj().Pkg() != nil && inModule(named.Obj().Pkg().Path(), mathModule)
}

func inModule(packagePath, module string) bool {
	return packagePath == module || strings.HasPrefix(packagePath, module + "/")
}

func (trace *tracer) first(values ...ssa.Value) types.Type {
	for _, value := range values {
		if origin := trace.value(value); origin != nil {
			return origin
		}
	}
	return nil
}

// stored follows values written to a local allocation or one of its elements.
// Field, map and global memory are not followed.
func (trace *tracer) stored(address ssa.Value) types.Type {
	switch address.(type) {
	case *ssa.Alloc, *ssa.IndexAddr:
	default:
		return nil
	}
	// Alloc and IndexAddr are instructions, so their referrer list exists.
	for _, reference := range *address.Referrers() {
		switch reference := reference.(type) {
		case *ssa.IndexAddr:
			if origin := trace.value(reference); origin != nil {
				return origin
			}
		case *ssa.Store:
			// A store of the address itself elsewhere does not write it.
			if reference.Addr == address {
				if origin := trace.value(reference.Val); origin != nil {
					return origin
				}
			}
		}
	}
	return nil
}

// callInputs returns the receiver and arguments that determine a call result.
func callInputs(call *ssa.CallCommon) []ssa.Value {
	if call.IsInvoke() {
		return append([]ssa.Value{call.Value}, call.Args...)
	}
	return call.Args
}

func comparison(operator token.Token) bool {
	switch operator {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	default:
		return false
	}
}
