package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type mapOrderOutputRule struct{}

// NewMapOrderOutputRule constructs the rule for map ranges that write each
// entry to a builder, buffer, hash or encoder declared outside the loop.
func NewMapOrderOutputRule() Rule {
	return mapOrderOutputRule{}
}

func (mapOrderOutputRule) Metadata() Metadata {
	return Metadata{
		ID: "map-order-output",
		Summary: "detects map ranges that write entries in iteration order to a builder, buffer, hash or encoder",
		Documentation: "Go randomizes map iteration order on every range. A loop that writes each entry to a strings.Builder, bytes.Buffer, hash or encoder declared outside the loop therefore produces different bytes on every run for the same map: a cache key misses, a signature or checksum does not match, a golden file or ETag changes, and a serialized payload differs between replicas. Collect and sort the keys first, for example with slices.Sorted(maps.Keys(m)), and range over them.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeRangeStmt},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only writes inside the range body itself count, not those in function literals or in functions the body calls.",
			"The sinks are *strings.Builder and *bytes.Buffer writes, Write and WriteString on a value with Sum, Reset and BlockSize methods such as a hash.Hash, fmt.Fprint, Fprintf and Fprintln to one of those, and Encode on encoding/json, encoding/gob and encoding/xml encoders and Write on encoding/csv writers. Other io.Writer values, such as files and HTTP responses, are not checked.",
			"The sink must be declared outside the range statement; a builder created for each entry does not carry the order out of the loop.",
			"A loop over a map that holds at most one entry, or whose writes are guarded so that only one entry is ever written, is deterministic but still reported.",
			"Output whose consumer ignores order, such as a set compared after parsing, is still reported.",
			"No fix is offered, because the keys' sort order is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Range over sorted keys",
				Incorrect: "for name, value := range headers {\n\tfmt.Fprintf(&key, \"%s=%s;\", name, value)\n}",
				Correct: "for _, name := range slices.Sorted(maps.Keys(headers)) {\n\tfmt.Fprintf(&key, \"%s=%s;\", name, headers[name])\n}",
			},
		},
	}
}

func (mapOrderOutputRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.RangeStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"map-order-output requires a range statement and type information",
		)
	}
	info := ctx.Info()
	type_ := info.TypeOf(statement.X)
	if type_ == nil {
		return nil, nil
	}
	if _, isMap := type_.Underlying().(*types.Map); !isMap {
		return nil, nil
	}
	var sink *ast.CallExpr
	var kind string
	ast.Inspect(
		statement.Body,
		func(child ast.Node) bool {
			if sink != nil {
				return false
			}
			switch child := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if described := orderSink(info, statement, child); described != "" {
					sink, kind = child, described
					return false
				}
			}
			return true
		},
	)
	if sink == nil {
		return nil, nil
	}
	range_, err := ctx.Range(statement.X)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "map-order-output",
			Message: fmt.Sprintf(
				"this map range writes entries to %s in iteration order, which differs between runs",
				kind,
			),
			Range: range_,
			Help: "range over the sorted keys, for example slices.Sorted(maps.Keys(m))",
		},
	}, nil
}

// orderSink describes a call that writes to a sink declared outside the
// range statement, or returns "".
func orderSink(info *types.Info, statement *ast.RangeStmt, call *ast.CallExpr) string {
	function, ok := referencedObject(info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil {
		return ""
	}
	if function.Pkg().Path() == "fmt" &&
		(function.Name() == "Fprint" ||
			function.Name() == "Fprintf" ||
			function.Name() == "Fprintln") {
		if len(call.Args) == 0 {
			return ""
		}
		return writerSink(info, statement, call.Args[0], true)
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return ""
	}
	switch function.Name() {
	case "Write", "WriteString", "WriteByte", "WriteRune":
		described := writerSink(
			info,
			statement,
			selector.X,
			function.Name() == "Write" || function.Name() == "WriteString",
		)
		if described != "" {
			return described
		}
	case "Encode", "EncodeElement", "EncodeToken":
		receiver := qualifiedTypeName(signature.Recv().Type())
		switch receiver {
		case "encoding/json.Encoder", "encoding/gob.Encoder", "encoding/xml.Encoder":
			if declaredOutside(info, statement, selector.X) {
				return "an encoder"
			}
		}
	}
	if function.Name() == "Write" &&
		qualifiedTypeName(signature.Recv().Type()) == "encoding/csv.Writer" &&
		declaredOutside(info, statement, selector.X) {
		return "a CSV writer"
	}
	return ""
}

// writerSink describes a builder, buffer or hash written through the
// expression, or returns "".
func writerSink(
	info *types.Info,
	statement *ast.RangeStmt,
	expression ast.Expr,
	hashes bool,
) string {
	type_ := info.TypeOf(expression)
	if type_ == nil || !declaredOutside(info, statement, expression) {
		return ""
	}
	switch qualifiedTypeName(type_) {
	case "strings.Builder":
		return "a strings.Builder"
	case "bytes.Buffer":
		return "a bytes.Buffer"
	}
	if hashes && isHashLike(type_) {
		return "a hash"
	}
	return ""
}

// qualifiedTypeName returns "path.Name" for a defined type or a pointer to one.
func qualifiedTypeName(type_ types.Type) string {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, ok := types.Unalias(type_).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return ""
	}
	return named.Obj().Pkg().Path() + "." + named.Obj().Name()
}

// isHashLike reports whether a type has the Sum, Reset and BlockSize methods
// of hash.Hash.
func isHashLike(type_ types.Type) bool {
	methods := types.NewMethodSet(type_)
	if _, isPointer := type_.Underlying().(*types.Pointer);
		!isPointer && !types.IsInterface(type_) {
		methods = types.NewMethodSet(types.NewPointer(type_))
	}
	for _, name := range []string{"Sum", "Reset", "BlockSize"} {
		if methods.Lookup(nil, name) == nil {
			return false
		}
	}
	return true
}

// declaredOutside reports whether the root variable an expression writes
// through is declared outside the range statement, so the written order
// outlives the loop.
func declaredOutside(info *types.Info, statement *ast.RangeStmt, expression ast.Expr) bool {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.UnaryExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		case *ast.SelectorExpr:
			if _, isPackage := info.Uses[identOf(current.X)].(*types.PkgName);
				isPackage {
				return true
			}
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.Ident:
			object := info.Uses[current]
			if object == nil {
				return false
			}
			return object.Pos() < statement.Pos() || object.Pos() > statement.End()
		default:
			return false
		}
	}
}

func identOf(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}
