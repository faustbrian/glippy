package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ast/astutil"
)

// mapOrderOutputRule reports map ranges that write each entry, in iteration
// order, to a sink declared outside the loop. The hash form reports a hash
// fed across entries, and a buffer built in map order that the function
// then digests or signs; the output form reports builders, buffers and
// encoders, whose output may be meant for people.
type mapOrderOutputRule struct {
	hashes bool
}

// NewMapOrderOutputRule constructs the rule for map ranges that write each
// entry to a builder, buffer or encoder declared outside the loop.
func NewMapOrderOutputRule() Rule {
	return mapOrderOutputRule{}
}

// NewMapOrderHashRule constructs the rule for map ranges whose entries reach
// a hash or a signature in iteration order.
func NewMapOrderHashRule() Rule {
	return mapOrderOutputRule{hashes: true}
}

// mapOrderCommonLimitations are the limitations both forms share.
var mapOrderCommonLimitations = []string{
	"A map range is a range over a value whose type is a map, or over maps.All, maps.Keys or maps.Values of one. A range over a type parameter whose type set holds only maps is not recognized.",
	"Only writes inside the range body itself count, not those in function literals or in functions the body calls.",
	"A loop over a map that holds at most one entry, or whose writes are guarded so that only one entry is ever written, is deterministic but still reported.",
	"No fix is offered, because the keys' sort order is a design decision.",
}

func (rule mapOrderOutputRule) Metadata() Metadata {
	if rule.hashes {
		return mapOrderHashMetadata()
	}
	return Metadata{
		ID: "map-order-output",
		Summary: "detects map ranges that write entries in iteration order to a builder, buffer or encoder",
		Documentation: "Go randomizes map iteration order on every range. A loop that writes each entry to a strings.Builder, bytes.Buffer or encoder declared outside the loop therefore produces different bytes on every run for the same map: a cache key misses, a golden file or ETag changes, and a serialized payload differs between replicas. Collect and sort the keys first, for example with slices.Sorted(maps.Keys(m)), and range over them. The rule is opt-in because text built for people, such as a log line, may not care about order; map-order-hash reports a hash fed in map order, and a buffer built in map order that the function then digests or signs.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeRangeStmt},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: append(
			[]string{
				"The sinks are *strings.Builder and *bytes.Buffer writes, fmt.Fprint, Fprintf and Fprintln, io.WriteString and binary.Write to one of those, Encode, EncodeElement and EncodeToken on encoding/json, encoding/gob and encoding/xml encoders, and Write on encoding/csv writers. Other io.Writer values, such as files and HTTP responses, are not checked, and hashes are left to map-order-hash.",
				"The sink must be declared outside the range statement, and is not reported when the loop calls its Reset method, or Truncate(0) on a bytes.Buffer: a builder created or reset for each entry does not carry the order out of the loop.",
				"Output whose consumer ignores order, such as a set compared after parsing, is still reported.",
			},
			mapOrderCommonLimitations...,
		),
		Examples: []Example{
			{
				Title: "Range over sorted keys",
				Incorrect: "for name, value := range headers {\n\tfmt.Fprintf(&key, \"%s=%s;\", name, value)\n}",
				Correct: "for _, name := range slices.Sorted(maps.Keys(headers)) {\n\tfmt.Fprintf(&key, \"%s=%s;\", name, headers[name])\n}",
			},
		},
	}
}

func mapOrderHashMetadata() Metadata {
	return Metadata{
		ID: "map-order-hash",
		Summary: "detects map entries that reach a hash or signature in iteration order",
		Documentation: "Go randomizes map iteration order on every range, and a digest depends on the order of everything written to it. A loop that writes every entry of a map into one hash declared outside the loop, or that builds a buffer in map order which the function then passes to sha256.Sum256, a hash's Write or ed25519.Sign, produces a different digest or signature on every run for the same map: a checksum or signature never matches, a content address changes, and a cache keyed by it misses. Collect and sort the keys first, for example with slices.Sorted(maps.Keys(m)), and range over them. Hashing each entry on its own, with a Reset of the hash in the loop or a hash per entry, does not depend on the order and is not reported; reading Sum without Reset digests everything written so far, so it is. A buffer reset for each entry and digested after the loop holds only the last entry, which depends on the order, so it is reported too. map-order-output reports builders, buffers and encoders written in map order.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeRangeStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: append(
			[]string{
				"A hash is a value with Sum, Reset and BlockSize methods, such as a hash.Hash. A write is its Write or WriteString method, or fmt.Fprint, Fprintf, Fprintln, io.WriteString or binary.Write to it. The hash must be a variable declared outside the range statement, or a field of one; an element of a slice or map of hashes, such as hashes[key], is a hash per entry and is not reported.",
				"A loop that calls Reset on the same hash anywhere in its body hashes each entry on its own and is not reported, even when the per-entry digests are then combined in a way that depends on order. Sum, Sum32 and Sum64 without Reset read a digest of every entry written so far, so a loop that only reads them is reported.",
				"A buffer built in map order is a *strings.Builder or *bytes.Buffer written in the loop, or a []byte variable that the loop assigns from its own contents, as in x = append(x, ...), x = strconv.AppendInt(x, ...) or x, err = encode(x), declared outside the loop and not reset in it: a Reset of the buffer, a Truncate(0) of a bytes.Buffer, or an assignment of x[:0], of append(x[:0], ...) whose appended values do not mention x, or of a value that does not mention the []byte, such as nil, a fresh literal or make, builds each entry on its own. Such a buffer digested after the loop holds only the last entry, and is reported only when the last reset is a statement of the loop body itself rather than inside a condition, a write that mentions the range's key or value, or a variable the loop defines from them, follows that reset, and the body has no goto, no labeled break or continue, no break that ends the range itself and no continue to it before the reset: a reset under a condition or after a continue guard picks a chosen entry, such as the highest key, and breaking at a chosen entry would be deterministic too. Sinks are identified by their full path, such as s.log, not only their root variable, and the path includes the embedded fields that a promoted field implies, so h.log for a log promoted from an embedded Inner and h.Inner.log are the same sink for writes, resets, pointer methods, addresses and package-level changes. It is reported when a call that can run after the loop completes, in the same function and before any Reset or Truncate(0) of the buffer, assignment to it of a value not built from it, or expression that passes on a pointer to it or to a value that holds it, or a value that reaches it through a pointer field, such as canonicalize(&buf), a *bytes.Buffer variable passed as an argument, a pointer to the struct whose field it is or that struct by value when the field is a pointer, other than as the writer of fmt.Fprint, Fprintf, Fprintln, io.WriteString or binary.Write, passes an expression that mentions it to a Sum function of crypto/md5, crypto/sha1, crypto/sha256, crypto/sha512 or crypto/sha3, to Write on a hash, or to ed25519.Sign, rsa.SignPKCS1v15, rsa.SignPSS, ecdsa.Sign or ecdsa.SignASN1. Such a call is one in a statement that follows the loop, or a statement that encloses it, in its block or clause; a break or continue resumes after the statement it leaves, and a return, goto or fallthrough ends the search. The arguments of a defer or go statement, which are evaluated at once, count, but the deferred or started call itself and the function literals in it are not searched for digests, and neither are the else branch of an if whose then branch holds the loop, another clause of the switch or select that holds it, or earlier statements of an enclosing loop that run again on its next iteration. Resets are searched more widely than digests: in the function literals of defer and go statements, and anywhere in an enclosing loop that the search leaves, other than the map range itself, because that loop may run its body again before the digest. An assignment of append(y[:0], ...) counts as a reset of the []byte it assigns and as a write to it for any y, not only for that []byte itself. A write that copies another sink the loop writes without a reset for each entry, as in x = append(x[:0], acc...) after acc = append(acc, k...), counts as building x in iteration order. A function that has a goto back to a label before the loop, or that takes the address of the buffer or of a value that holds it anywhere other than as the writer of those write functions, as in w := &buf before the loop, is not reported, because the goto can rerun a reset the search does not follow and the pointer can reset it under another name. For a package-level buffer, or a field of one, every top-level declaration of the package that mentions it is searched too, in every file: an address of it or of a value that holds it, in a package-level initializer such as var w = &buf or in any function, or a Reset, a Truncate(0) or an assignment of a value not built from it to the buffer or to a value that holds it, in any function other than the outermost one that holds the loop, drops the candidate, whether or not the loop's function calls that function. A variable of another package, or a field of one, is not reported, because only the loop's own package is searched and that package may alias or reset it in its own code. A call after the loop, also in a defer or go statement, of a variable that the loop's function declares with a function literal and never assigns again or takes the address of, such as normalize := func() { buf.Reset() } before the loop, searches the literal's body for resets where the call is; a literal that is not called after the loop does not count, and a variable assigned again, a parameter or a result is not followed. A literal written after the loop counts where it is called, in place or in a defer or go statement, or passed to another function, which may call it; one that is only written there and never called or passed does not count. A literal called in place or held by a called variable is searched for digests as well as resets, as code written there would be. When a goto jumps back to a label after the loop and the span from the label to the goto holds the digest, the whole span is searched for resets, because the goto can run them before the digest runs again. A sort in place of the sink, or of a slice that shares its backing array, after the loop ends the search: slices.Sort, SortFunc or SortStableFunc, also with explicit type arguments, or sort.Slice, SliceStable, Sort, Stable, Strings, Ints or Float64s, applied to the sink, a slice of it, buf.Bytes(), a conversion of one, such as byteOrder(b), sort.Reverse of one, or a variable assigned one after the loop. A sort of only part of the buffer ends the search too, although the rest keeps the iteration order. A sort of a copy, such as slices.Clone(b), is not a reset. clear of the sink, or of a slice that shares its backing array, after the loop zeroes the contents in place and ends the search like a sort; a clear of a copy does not. A loop that builds the buffer across entries and whose body ends, in the last statement that names the buffer, a value that holds it or a variable the body assigns or declares from it, or from another such variable, with a sort of the whole buffer, of buf.Bytes(), or of a slice-to-slice conversion or sort.Reverse of one, holds its contents in sorted order after every entry and is not reported, provided the body has no goto, no labeled break or continue, no break that ends the range and no continue before that sort; a buffer reset for each entry, a sort of a slice of the buffer, a sort under a condition or a later write still reports. A conversion through a string, such as []byte(string(b)), copies, so neither a sort nor a clear of it is a reset. Sorts are assumed to order the bytes totally; a comparator that calls distinct bytes equal keeps some of the iteration order. A variable assigned a view before the loop counts only where the search passes its assignment before the sort, as it does when it searches the whole body of an enclosing loop or a deferred function literal; elsewhere a sort of it is not followed and the digest is still reported. Any other call that takes the buffer by value, a []byte or buf.Bytes() is not treated as a reset, although it can rewrite the contents in place through the shared backing array, so such a digest is still reported. A method with a pointer receiver on a value that holds the sink, such as h.rebuild() for the sink h.log, takes the address of that value, so a function that calls one anywhere is not reported, as for &h; a method with a value receiver, and a method of the sink itself other than Reset or Truncate(0), are not treated as a reset. Flows through other functions, fields, channels or later copies are not followed.",
			},
			mapOrderCommonLimitations...,
		),
		Examples: []Example{
			{
				Title: "Sign the entries in sorted key order",
				Incorrect: "var payload bytes.Buffer\nfor name, value := range claims {\n\tpayload.WriteString(name + \"=\" + value + \";\")\n}\nsignature := ed25519.Sign(key, payload.Bytes())",
				Correct: "var payload bytes.Buffer\nfor _, name := range slices.Sorted(maps.Keys(claims)) {\n\tpayload.WriteString(name + \"=\" + claims[name] + \";\")\n}\nsignature := ed25519.Sign(key, payload.Bytes())",
			},
		},
	}
}

// orderWrite is one write in a map range body to a sink declared outside
// the range statement.
type orderWrite struct {
	// node is the write: a call, or an assignment that extends a []byte.
	node ast.Node
	kind string
	sink sinkPath
	// name is the sink as written, such as s.log.
	name string
}

// sinkPath identifies a sink by its root variable and the fields selected
// from it, so s.log and s.payload are different sinks.
type sinkPath struct {
	root types.Object
	fields []types.Object
	// indexed reports whether the path crosses an index expression, as in
	// hashes[key], which names an element per entry rather than one sink.
	indexed bool
}

// holds reports whether the path names the sink or a value that contains
// it, such as s for the sink s.log.
func (p sinkPath) holds(sink sinkPath) bool {
	return p.root != nil &&
		p.root == sink.root &&
		!p.indexed &&
		!sink.indexed &&
		len(p.fields) <= len(sink.fields) &&
		slices.Equal(p.fields, sink.fields[:len(p.fields)])
}

func (p sinkPath) same(other sinkPath) bool {
	return p.root != nil &&
		p.root == other.root &&
		!p.indexed &&
		!other.indexed &&
		slices.Equal(p.fields, other.fields)
}

const (
	hashSink = "a hash"
	builderSink = "a strings.Builder"
	bufferSink = "a bytes.Buffer"
	byteSliceSink = "a []byte"
)

func (rule mapOrderOutputRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.RangeStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a range statement and type information",
			rule.Metadata().ID,
		)
	}
	info := ctx.Info()
	if !isMapRange(info, statement) {
		return nil, nil
	}
	writes := orderWrites(info, statement)
	message := ""
	if rule.hashes {
		message = hashOrderMessage(ctx, statement, writes)
	} else {
		for _, write := range writes {
			if write.kind != hashSink &&
				write.kind != byteSliceSink &&
				!resetPerEntry(info, statement.Body, write.sink) {
				message = fmt.Sprintf(
					"this map range writes entries to %s in iteration order, which differs between runs",
					write.kind,
				)
				break
			}
		}
	}
	if message == "" {
		return nil, nil
	}
	range_, err := ctx.Range(statement.X)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: rule.Metadata().ID,
			Message: message,
			Range: range_,
			Help: "range over the sorted keys, for example slices.Sorted(maps.Keys(m))",
		},
	}, nil
}

// hashOrderMessage describes a hash fed across entries, or a buffer built in
// map order that the function then digests or signs, or returns "".
func hashOrderMessage(ctx *TypesContext, statement *ast.RangeStmt, writes []orderWrite) string {
	info := ctx.Info()
	for _, write := range writes {
		if write.kind == hashSink &&
			!write.sink.indexed &&
			!resetPerEntry(info, statement.Body, write.sink) {
			return "this map range writes entries to a hash in iteration order, so the digest differs between runs"
		}
	}
	for _, write := range writes {
		if write.kind != builderSink &&
			write.kind != bufferSink &&
			write.kind != byteSliceSink ||
			write.sink.indexed {
			continue
		}
		reset := lastPerEntryReset(info, statement.Body, write.sink)
		if copiesBuiltSink(info, statement.Body, writes, write) {
			// A copy of a sink built across entries holds them in map
			// order whenever it is taken, so its resets do not matter.
			reset = nil
		}
		// A sort at the end of every entry leaves a buffer built across
		// entries in sorted order, but a buffer reset for each entry still
		// holds only the last entry, sorted.
		if reset == nil && sortedInLoop(info, statement, write.sink) {
			continue
		}
		// A buffer reset per entry holds only the entry written after its
		// last reset. That entry depends on the order only when every entry
		// reaches the reset, the write follows it and uses the entry, and
		// the loop cannot stop at a chosen entry.
		if reset != nil &&
			(!resetsEveryEntry(statement.Body, reset) ||
				write.node.Pos() < reset.Pos() ||
				!usesEntry(info, statement, write.node) ||
				leavesEarly(statement.Body, false, false, reset.Pos())) {
			continue
		}
		digest := laterDigest(ctx, statement, write.sink)
		if digest == "" {
			continue
		}
		if reset != nil {
			return fmt.Sprintf(
				"this map range resets %s for each entry, so after the loop it holds only the last entry in iteration order, and %s then digests it, so the result differs between runs",
				write.name,
				digest,
			)
		}
		return fmt.Sprintf(
			"this map range builds %s in iteration order, and %s then digests it, so the result differs between runs",
			write.name,
			digest,
		)
	}
	return ""
}

// copiesBuiltSink reports whether a write mentions another sink that the
// loop writes without resetting it for each entry, as in
// x = append(x[:0], acc...) after acc = append(acc, k...).
func copiesBuiltSink(
	info *types.Info,
	body *ast.BlockStmt,
	writes []orderWrite,
	write orderWrite,
) bool {
	return slices.ContainsFunc(
		writes,
		func(other orderWrite) bool {
			return !other.sink.same(write.sink) &&
				mentions(info, write.node, other.sink) &&
				!resetPerEntry(info, body, other.sink)
		},
	)
}

// usesEntry reports whether a write mentions the range's key or value, or a
// variable that the loop defines from them, so what it writes can differ
// between entries.
func usesEntry(info *types.Info, statement *ast.RangeStmt, write ast.Node) bool {
	entries := entryVariables(info, statement)
	found := false
	ast.Inspect(
		write,
		func(child ast.Node) bool {
			identifier, ok := child.(*ast.Ident)
			if found || !ok {
				return !found
			}
			found = slices.Contains(entries, info.ObjectOf(identifier))
			return !found
		},
	)
	return found
}

// entryVariables returns the range's key and value variables and, in source
// order, the variables the body defines from an expression that mentions
// one of them, through :=, var or a nested range.
func entryVariables(info *types.Info, statement *ast.RangeStmt) []types.Object {
	entries := make([]types.Object, 0)
	for _, variable := range []ast.Expr{statement.Key, statement.Value} {
		if object := info.ObjectOf(identOf(variable)); object != nil {
			entries = append(entries, object)
		}
	}
	mentionsEntry := func(expressions ...ast.Expr) bool {
		found := false
		for _, expression := range expressions {
			ast.Inspect(
				expression,
				func(child ast.Node) bool {
					identifier, ok := child.(*ast.Ident)
					found = found ||
						ok &&
							slices.Contains(
								entries,
								info.ObjectOf(identifier),
							)
					return !found
				},
			)
		}
		return found
	}
	define := func(names []ast.Expr, values ...ast.Expr) {
		if !mentionsEntry(values...) {
			return
		}
		for _, name := range names {
			if object := info.Defs[identOf(name)]; object != nil {
				entries = append(entries, object)
			}
		}
	}
	ast.Inspect(
		statement.Body,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.AssignStmt:
				if child.Tok == token.DEFINE {
					define(child.Lhs, child.Rhs...)
				}
			case *ast.ValueSpec:
				names := make([]ast.Expr, 0, len(child.Names))
				for _, name := range child.Names {
					names = append(names, name)
				}
				define(names, child.Values...)
			case *ast.RangeStmt:
				define([]ast.Expr{child.Key, child.Value}, child.X)
			}
			return true
		},
	)
	return entries
}

// resetsEveryEntry reports whether the reset is a statement of the loop
// body itself, not one nested in a condition or inner block, so every
// entry that reaches it starts the buffer over.
func resetsEveryEntry(body *ast.BlockStmt, reset ast.Node) bool {
	return slices.ContainsFunc(
		body.List,
		func(statement ast.Stmt) bool {
			expression, isExpression := statement.(*ast.ExprStmt)
			return statement == reset || isExpression && expression.X == reset
		},
	)
}

// leavesEarly reports whether a loop body can leave the loop, or skip the
// rest of an entry, so that a buffer reset per entry need not hold the last
// entry: a goto, a labeled break or continue, an unlabeled break outside any
// nested loop, switch or select, or an unlabeled continue outside any
// nested loop that comes before the reset. A break after a chosen entry
// leaves that entry, and a continue before the reset keeps the entry
// chosen so far, neither of which depends on the order.
func leavesEarly(body ast.Node, breakNested, loopNested bool, reset token.Pos) bool {
	found := false
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			if found || child == body {
				return !found
			}
			switch child := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt:
				switch child.Tok {
				case token.GOTO:
					found = true
				case token.BREAK:
					found = child.Label != nil || !breakNested
				case token.CONTINUE:
					found = child.Label != nil ||
						!loopNested && child.Pos() < reset
				}
			case *ast.ForStmt, *ast.RangeStmt:
				found = leavesEarly(child, true, true, reset)
				return false
			case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
				found = leavesEarly(child, true, loopNested, reset)
				return false
			}
			return !found
		},
	)
	return found
}

// isMapRange reports whether a range statement iterates a map, directly or
// through maps.All, maps.Keys or maps.Values.
func isMapRange(info *types.Info, statement *ast.RangeStmt) bool {
	if _, isMap := info.TypeOf(statement.X).Underlying().(*types.Map); isMap {
		return true
	}
	call, ok := ast.Unparen(statement.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	return isStandardFunction(info, call.Fun, "maps", "All") ||
		isStandardFunction(info, call.Fun, "maps", "Keys") ||
		isStandardFunction(info, call.Fun, "maps", "Values")
}

// orderWrites returns the writes in a range body, outside function literals,
// to sinks declared outside the range statement.
func orderWrites(info *types.Info, statement *ast.RangeStmt) []orderWrite {
	writes := make([]orderWrite, 0)
	ast.Inspect(
		statement.Body,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if write, ok := orderSink(info, statement, child); ok {
					writes = append(writes, write)
				}
			case *ast.AssignStmt:
				if write, ok := appendedByteSlice(info, statement, child); ok {
					writes = append(writes, write)
				}
			}
			return true
		},
	)
	return writes
}

// orderSink returns the write a call makes to a sink declared outside the
// range statement.
func orderSink(info *types.Info, statement *ast.RangeStmt, call *ast.CallExpr) (orderWrite, bool) {
	function, ok := referencedObject(info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil {
		return orderWrite{}, false
	}
	switch {
	case function.Pkg().Path() == "fmt" &&
		(function.Name() == "Fprint" ||
			function.Name() == "Fprintf" ||
			function.Name() == "Fprintln"),
		isStandardFunction(info, call.Fun, "io", "WriteString"),
		isStandardFunction(info, call.Fun, "encoding/binary", "Write"):
		// These functions take the writer first.
		return writerSink(info, statement, call, call.Args[0], true)
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return orderWrite{}, false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return orderWrite{}, false
	}
	receiver := qualifiedTypeName(signature.Recv().Type())
	switch function.Name() {
	case "Write", "WriteString", "WriteByte", "WriteRune":
		write, ok := writerSink(
			info,
			statement,
			call,
			selector.X,
			function.Name() == "Write" || function.Name() == "WriteString",
		)
		if ok {
			return write, true
		}
		if function.Name() == "Write" && receiver == "encoding/csv.Writer" {
			return outsideWrite(info, statement, call, selector.X, "a CSV writer")
		}
	case "Encode", "EncodeElement", "EncodeToken":
		switch receiver {
		case "encoding/json.Encoder", "encoding/gob.Encoder", "encoding/xml.Encoder":
			return outsideWrite(info, statement, call, selector.X, "an encoder")
		}
	}
	return orderWrite{}, false
}

// writerSink returns a write to a builder, buffer or hash reached through
// the expression.
func writerSink(
	info *types.Info,
	statement *ast.RangeStmt,
	call *ast.CallExpr,
	expression ast.Expr,
	hashes bool,
) (orderWrite, bool) {
	type_ := info.TypeOf(expression)
	switch qualifiedTypeName(type_) {
	case "strings.Builder":
		return outsideWrite(info, statement, call, expression, builderSink)
	case "bytes.Buffer":
		return outsideWrite(info, statement, call, expression, bufferSink)
	}
	if hashes && isHashLike(type_) {
		return outsideWrite(info, statement, call, expression, hashSink)
	}
	return orderWrite{}, false
}

// outsideWrite returns a write of the kind when the expression's root is
// declared outside the range statement.
func outsideWrite(
	info *types.Info,
	statement *ast.RangeStmt,
	node ast.Node,
	expression ast.Expr,
	kind string,
) (orderWrite, bool) {
	sink, ok := sinkPathOf(info, expression)
	if !ok || sink.root.Pos() >= statement.Pos() && sink.root.Pos() <= statement.End() {
		return orderWrite{}, false
	}
	return orderWrite{
		node: node,
		kind: kind,
		sink: sink,
		name: types.ExprString(stripSinkExpression(expression)),
	}, true
}

// appendedByteSlice returns the write of an assignment that extends a
// []byte variable declared outside the range statement from its own value,
// such as x = append(x, ...), x = strconv.AppendInt(x, ...) or
// x, err = encode(x).
func appendedByteSlice(
	info *types.Info,
	statement *ast.RangeStmt,
	assign *ast.AssignStmt,
) (orderWrite, bool) {
	for index, target := range assign.Lhs {
		if !types.Identical(info.TypeOf(target), types.NewSlice(types.Typ[types.Byte])) {
			continue
		}
		sink, ok := sinkPathOf(info, target)
		_, restarts := truncatedAppend(info, wireAssignedValue(assign, index))
		if !ok || !restarts && !rebuildsFrom(info, assign, index, sink) {
			continue
		}
		return outsideWrite(info, statement, assign, target, byteSliceSink)
	}
	return orderWrite{}, false
}

// wireAssignedValue returns the expression an assignment gives its target at
// the index: the matching value, or the one multi-value call.
func wireAssignedValue(assign *ast.AssignStmt, index int) ast.Expr {
	if len(assign.Rhs) == len(assign.Lhs) {
		return assign.Rhs[index]
	}
	return assign.Rhs[0]
}

// rebuildsFrom reports whether the assignment's value for the target at the
// index is built from the sink's own contents: it mentions the sink and is
// not a truncation such as x[:0], or append(x[:0], ...) of values that do
// not mention it.
func rebuildsFrom(info *types.Info, assign *ast.AssignStmt, index int, sink sinkPath) bool {
	value := ast.Unparen(wireAssignedValue(assign, index))
	if isTruncation(value) {
		return false
	}
	if appended, ok := truncatedAppend(info, value); ok {
		return slices.ContainsFunc(
			appended,
			func(argument ast.Expr) bool {
				return mentions(info, argument, sink)
			},
		)
	}
	return mentions(info, value, sink)
}

// isTruncation reports whether an expression is a slice to length zero,
// such as x[:0].
func isTruncation(expression ast.Expr) bool {
	slice, ok := ast.Unparen(expression).(*ast.SliceExpr)
	if !ok || slice.Low != nil {
		return false
	}
	high, isLiteral := slice.High.(*ast.BasicLit)
	return isLiteral && high.Value == "0"
}

// truncatedAppend returns the values that append(x[:0], ...) appends,
// which start x over as x[:0] does.
func truncatedAppend(info *types.Info, value ast.Expr) ([]ast.Expr, bool) {
	call, ok := ast.Unparen(value).(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	builtin, isBuiltin := info.Uses[identOf(call.Fun)].(*types.Builtin)
	if !isBuiltin || builtin.Name() != "append" || !isTruncation(call.Args[0]) {
		return nil, false
	}
	return call.Args[1:], true
}

// sinkPathOf returns the path of a sink expression: its root variable, or
// for another package's variable that variable, and the fields selected
// from it. An expression with no variable root, such as a call result or a
// method value, has no path.
func sinkPathOf(info *types.Info, expression ast.Expr) (sinkPath, bool) {
	var path sinkPath
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.UnaryExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		case *ast.SelectorExpr:
			if _, isPackage := info.Uses[identOf(current.X)].(*types.PkgName);
				isPackage {
				path.root = info.Uses[current.Sel]
				slices.Reverse(path.fields)
				return path, path.root != nil
			}
			selection := info.Selections[current]
			if selection == nil || selection.Kind() != types.FieldVal {
				return sinkPath{}, false
			}
			fields := selectedFields(selection)
			slices.Reverse(fields)
			path.fields = append(path.fields, fields...)
			expression = current.X
		case *ast.IndexExpr:
			path.indexed = true
			expression = current.X
		case *ast.Ident:
			path.root = info.ObjectOf(current)
			slices.Reverse(path.fields)
			return path, path.root != nil
		default:
			return sinkPath{}, false
		}
	}
}

// stripSinkExpression removes the address, dereference and parentheses
// around a sink, so &b and (*pointer) read as b and pointer.
func stripSinkExpression(expression ast.Expr) ast.Expr {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.UnaryExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		default:
			return current
		}
	}
}

func identOf(expression ast.Expr) *ast.Ident {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	return identifier
}

// resetPerEntry reports whether the loop body starts the sink over for each
// entry: it calls Reset on the sink, or, for a []byte, assigns it a value
// that is not built from its own contents, such as nil, x[:0] or a fresh
// literal. Sum without Reset digests everything
// written so far, so it does not count.
func resetPerEntry(info *types.Info, body *ast.BlockStmt, sink sinkPath) bool {
	return lastPerEntryReset(info, body, sink) != nil
}

// lastPerEntryReset returns the last call or assignment in the loop body
// that starts the sink over, as resetPerEntry describes, or nil.
func lastPerEntryReset(info *types.Info, body *ast.BlockStmt, sink sinkPath) ast.Node {
	var last ast.Node
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if resetsSink(info, child, sink) {
					last = child
				}
			case *ast.AssignStmt:
				for index, target := range child.Lhs {
					path, ok := sinkPathOf(info, target)
					if ok &&
						path.same(sink) &&
						!rebuildsFrom(info, child, index, sink) {
						last = child
					}
				}
			}
			return true
		},
	)
	return last
}

// resetsSink reports whether a call is Reset on the sink, or Truncate(0)
// on a bytes.Buffer sink.
func resetsSink(info *types.Info, call *ast.CallExpr, sink sinkPath) bool {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch selector.Sel.Name {
	case "Reset":
	case "Truncate":
		if qualifiedTypeName(info.TypeOf(selector.X)) != "bytes.Buffer" ||
			len(call.Args) != 1 ||
			!isConstantZero(info, call.Args[0]) {
			return false
		}
	default:
		return false
	}
	path, ok := sinkPathOf(info, selector.X)
	return ok && path.same(sink)
}

// isConstantZero reports whether an expression is a constant equal to 0.
func isConstantZero(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	return value != nil && constant.Sign(value) == 0
}

// digestFunctions lists the package functions that digest or sign their
// arguments.
var digestFunctions = map[string]map[string]bool{
	"crypto/md5": {"Sum": true},
	"crypto/sha1": {"Sum": true},
	"crypto/sha256": {"Sum256": true, "Sum224": true},
	"crypto/sha512": {"Sum512": true, "Sum384": true, "Sum512_224": true, "Sum512_256": true},
	"crypto/sha3": {"Sum224": true, "Sum256": true, "Sum384": true, "Sum512": true},
	"crypto/ed25519": {"Sign": true},
	"crypto/rsa": {"SignPKCS1v15": true, "SignPSS": true},
	"crypto/ecdsa": {"Sign": true, "SignASN1": true},
}

// laterDigest names the first call that can run after the range statement
// completes, in the function that contains it, that digests or signs an
// expression mentioning the sink, or returns "". A Reset of the sink, or an
// assignment to it, that can run before that call starts the sink over and
// ends the search.
func laterDigest(ctx *TypesContext, statement *ast.RangeStmt, sink sinkPath) string {
	search := digestSearch{
		info: ctx.Info(),
		sink: sink,
		loop: statement,
		pkg: ctx.Package(),
		searched: make(map[searchedLiteral]bool),
	}
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), statement.Pos(), statement.End())
	// A range statement is always inside a function.
	function := path[slices.IndexFunc(
		path,
		func(node ast.Node) bool {
			switch node.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				return true
			}
			return false
		},
	)]
	// An address taken anywhere in the declaration can reach a function
	// literal that holds the loop, so the outermost function is searched.
	var outermost ast.Node
	for _, node := range path {
		switch node.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			outermost = node
		}
	}
	search.literals = assignedLiterals(ctx.Info(), outermost)
	cycles := backwardGotos(ctx.Info(), function)
	if search.takesAddress(outermost) ||
		search.changedInPackage(ctx.PackageSyntax(), outermost) ||
		slices.ContainsFunc(
			cycles,
			func(cycle [2]token.Pos) bool {
				return cycle[0] < statement.Pos()
			},
		) {
		return ""
	}
	search.walk(path)
	for _, cycle := range cycles {
		if search.digest != "" &&
			cycle[0] <= search.digestPos &&
			search.digestPos < cycle[1] {
			// The goto runs the whole cycle again before the digest.
			search.searchResets(function, cycle)
		}
	}
	if search.stopped {
		return ""
	}
	return search.digest
}

// backwardGotos returns the label and goto positions of each goto in the
// function, outside its function literals, that jumps back to a label
// before it. A goto back to a label before the loop can rerun a reset of
// the sink between the loop and a digest, and one back to a label after
// it can rerun one before a digest in between; the walk follows neither.
func backwardGotos(info *types.Info, function ast.Node) [][2]token.Pos {
	var cycles [][2]token.Pos
	ast.Inspect(
		function,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.FuncLit:
				// Labels belong to one function.
				return child == function
			case *ast.BranchStmt:
				if child.Tok != token.GOTO {
					return false
				}
				label := info.Uses[child.Label].Pos()
				if label < child.Pos() {
					cycles = append(cycles, [2]token.Pos{label, child.End()})
				}
			}
			return true
		},
	)
	return cycles
}

// takesAddress reports whether the function takes the address of the sink,
// or of a value that holds it, anywhere but as the writer argument of a
// write call. A pointer kept that way, as in w := &buf before the loop,
// can reset the sink later under another name. A method with a pointer
// receiver on a value that holds the sink, as in h.rebuild() for the sink
// h.log, takes the holder's address too, and so may reset the sink.
func (s *digestSearch) takesAddress(function ast.Node) bool {
	found := false
	var visit func(ast.Node) bool
	visit = func(child ast.Node) bool {
		switch child := child.(type) {
		case *ast.CallExpr:
			if s.writesTo(child) {
				for _, node := range
					append([]ast.Expr{child.Fun}, child.Args[1:]...) {
					ast.Inspect(node, visit)
				}
				return false
			}
		case *ast.UnaryExpr:
			// & is the only unary operator a sink's type allows.
			path, ok := sinkPathOf(s.info, child.X)
			found = found || ok && path.holds(s.sink)
		case *ast.SelectorExpr:
			// A pointer method takes the address of its receiver.
			found = found || s.pointerMethodOnHolder(child)
		}
		return !found
	}
	ast.Inspect(function, visit)
	return found
}

// changedInPackage reports whether the sink is a package-level variable,
// or a field of one, that a top-level declaration of the package aliases
// or resets. An alias is its address, or that of a value holding it, taken
// in a package-level initializer such as var w = &buf or in any function.
// A reset is a Reset or Truncate(0) of the sink, or an assignment to it or
// to a value holding it of a value not built from it, in any function
// other than the outermost one that holds the loop, whose own resets the
// search follows. Either can start the sink over between the loop and the
// digest, through a call the search does not follow.
func (s *digestSearch) changedInPackage(files *PackageSyntax, outermost ast.Node) bool {
	// Only the files of the loop's package are searched, so a variable of
	// another package, which that package may alias or reset in its own
	// code, is taken as changed (DEVELOP-7457).
	if root, isVariable := s.sink.root.(*types.Var);
		isVariable && root.Pkg() != s.pkg && root.Parent() == root.Pkg().Scope() {
		return true
	}
	for _, declaration := range packageVariableDeclarations(s.info, files)[s.sink.root] {
		if s.takesAddress(declaration) || s.resetsOutside(declaration, outermost) {
			return true
		}
	}
	return false
}

// packageVariableDeclarations indexes, once per package, the top-level
// declarations of every file that mention each package-level variable, so
// a sink is searched for only where it appears. A package without syntax
// has no index.
func packageVariableDeclarations(
	info *types.Info,
	files *PackageSyntax,
) map[types.Object][]ast.Decl {
	build := func() any {
		declarations := make(map[types.Object][]ast.Decl)
		for fileIndex := range files.Len() {
			for _, declaration := range files.At(fileIndex).Decls {
				for _, variable := range packageVariablesIn(info, declaration) {
					declarations[variable] = append(
						declarations[variable],
						declaration,
					)
				}
			}
		}
		return declarations
	}
	index, _ := files.memoized(
		"map-order-hash/package-variable-declarations",
		build,
	).(map[types.Object][]ast.Decl)
	return index
}

// packageVariablesIn returns each package-level variable that a
// declaration mentions, once.
func packageVariablesIn(info *types.Info, declaration ast.Decl) []types.Object {
	var variables []types.Object
	ast.Inspect(
		declaration,
		func(child ast.Node) bool {
			identifier, ok := child.(*ast.Ident)
			if !ok {
				return true
			}
			variable, isVariable := info.ObjectOf(identifier).(*types.Var)
			if isVariable &&
				variable.Parent() == variable.Pkg().Scope() &&
				!slices.Contains(variables, types.Object(variable)) {
				variables = append(variables, variable)
			}
			return true
		},
	)
	return variables
}

// resetsOutside reports whether a declaration, outside the outermost
// function that holds the loop, resets the sink or assigns it, or a value
// holding it, a value not built from it.
func (s *digestSearch) resetsOutside(declaration, outermost ast.Node) bool {
	found := false
	ast.Inspect(
		declaration,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.CallExpr:
				found = found || resetsSink(s.info, child, s.sink)
			case *ast.AssignStmt:
				for index, target := range child.Lhs {
					path, _ := sinkPathOf(s.info, target)
					found = found ||
						path.holds(s.sink) &&
							!rebuildsFrom(s.info, child, index, s.sink)
				}
			}
			return !found && child != outermost
		},
	)
	return found
}

// searchResets searches every statement between a label and the goto back
// to it for a reset of the sink.
func (s *digestSearch) searchResets(function ast.Node, cycle [2]token.Pos) {
	// The visitor stops once a digest is found, so it is set aside.
	digest := s.digest
	s.digest = ""
	defer func() {
		s.digest = digest
	}()
	ast.Inspect(
		function,
		func(child ast.Node) bool {
			if child != nil && child.Pos() >= cycle[0] && child.End() <= cycle[1] {
				ast.Inspect(child, s.visitor(false, false))
				return false
			}
			return true
		},
	)
}

// digestSearch looks for a digest of a sink after a map range, and for a
// reset of the sink that can run before it.
type digestSearch struct {
	info *types.Info
	sink sinkPath
	// loop is the map range, whose own resets are not searched.
	loop ast.Node
	digest string
	// digestPos is the position of the digest call.
	digestPos token.Pos
	stopped bool
	// views are the variables assigned after the loop a slice that shares
	// the sink's backing array, such as b := buf.Bytes().
	views []types.Object
	// pkg is the package that holds the loop.
	pkg *types.Package
	// literals holds the function literals of the loop's function that a
	// variable is assigned exactly once, whose bodies run where the search
	// meets a call of the variable.
	literals map[types.Object]*ast.FuncLit
	// searched holds the literals already searched, by whether the search
	// looked for digests too.
	searched map[searchedLiteral]bool
	// callPos is the position of the outermost call whose literal the
	// search is inside, or NoPos.
	callPos token.Pos
}

func (s *digestSearch) done() bool {
	return s.digest != "" || s.stopped
}

// walk searches the statements that can run after the innermost node of the
// path completes, within the function that contains it: the statements
// that follow it in each enclosing block or clause, innermost first. An
// else branch of an if whose then branch holds the node, and the other
// clauses of a switch or select, cannot follow it and are not searched for
// digests. An enclosing loop can run its whole body again, so all of it
// other than the map range is searched for resets. A break or continue
// resumes after the statement it leaves; a return, goto or fallthrough
// ends the search.
func (s *digestSearch) walk(path []ast.Node) {
	// A range statement is always inside a function, so the walk ends there.
	for index := 1; !s.done(); index++ {
		var list []ast.Stmt
		switch parent := path[index].(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return
		case *ast.ForStmt, *ast.RangeStmt:
			ast.Inspect(parent, s.visitor(false, false))
		case *ast.BlockStmt:
			switch path[index - 1].(type) {
			case *ast.CaseClause, *ast.CommClause:
			// A switch or select runs one clause.
			default:
				list = parent.List
			}
		case *ast.CaseClause:
			list = parent.Body
		case *ast.CommClause:
			list = parent.Body
		}
		position := slices.IndexFunc(
			list,
			func(statement ast.Stmt) bool {
				return statement == path[index - 1]
			},
		)
		for _, next := range list[position + 1:] {
			ast.Inspect(next, s.visitor(true, false))
			if _, returns := next.(*ast.ReturnStmt); returns {
				return
			}
			if branch, ok := next.(*ast.BranchStmt); ok {
				resume, ok := branchResume(path, index, branch)
				if !ok {
					return
				}
				index = resume
				break
			}
		}
	}
}

// branchResume returns the path index from which the walk continues after
// a break or continue in the list of the node at index: the next step
// searches the statements after the statement a break leaves, and for a
// continue first searches the loop it continues for resets. A goto or
// fallthrough is not followed.
func branchResume(path []ast.Node, index int, branch *ast.BranchStmt) (int, bool) {
	if branch.Tok != token.BREAK && branch.Tok != token.CONTINUE {
		return 0, false
	}
	for target := index; ; target++ {
		if branch.Label != nil {
			labeled, ok := path[target].(*ast.LabeledStmt)
			if !ok || labeled.Label.Name != branch.Label.Name {
				continue
			}
			if branch.Tok == token.CONTINUE {
				// The labeled loop is the step before its label.
				return target - 2, true
			}
			return target, true
		}
		switch path[target].(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			if branch.Tok == token.CONTINUE {
				return target - 1, true
			}
			return target, true
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if branch.Tok == token.BREAK {
				return target, true
			}
		}
	}
}

// visitor returns an ast.Inspect function that stops the search at a
// reset of the sink and, when digests is set, records a digest of it. A
// defer or go statement evaluates its call's function and arguments at
// once, so they are searched as usual, but the call itself and a function
// literal in it run later: they are searched only for resets, which may
// run before a digest.
func (s *digestSearch) visitor(digests, deferred bool) func(ast.Node) bool {
	return func(child ast.Node) bool {
		if s.done() || child == s.loop {
			return false
		}
		switch child := child.(type) {
		case *ast.FuncLit:
			// A literal's body runs only where it is called; a deferred or
			// started one is searched for resets as it is written
			// (DEVELOP-7459).
			if deferred {
				ast.Inspect(child.Body, s.visitor(false, false))
			}
			return false
		case *ast.DeferStmt:
			s.inspectLater(child.Call, digests)
			return false
		case *ast.GoStmt:
			s.inspectLater(child.Call, digests)
			return false
		case *ast.AssignStmt:
			// x = append(x, trailer) keeps the order already written;
			// any other assignment starts the sink over.
			for index, target := range child.Lhs {
				path, ok := sinkPathOf(s.info, target)
				s.stopped = s.stopped ||
					ok &&
						path.same(s.sink) &&
						!rebuildsFrom(s.info, child, index, s.sink)
			}
			if len(child.Lhs) == len(child.Rhs) {
				s.recordViews(child.Lhs, child.Rhs)
			}
		case *ast.ValueSpec:
			names := make([]ast.Expr, 0, len(child.Names))
			for _, name := range child.Names {
				names = append(names, name)
			}
			if len(names) == len(child.Values) {
				s.recordViews(names, child.Values)
			}
		case *ast.CallExpr:
			if resetsSink(s.info, child, s.sink) || s.reorders(child) {
				s.stopped = true
				return false
			}
			// A call of a function literal, written in place or held by a
			// variable, runs its body here, which may reset the sink
			// (DEVELOP-7459). The variable is declared by the assignment of
			// its literal, which therefore cannot call it, so the search
			// cannot recurse.
			s.searchCalled(s.calledLiteral(child.Fun), digests, deferred, child.Pos())
			// A literal passed to another function may be called by it, so
			// its body is searched as if it were called here.
			for _, argument := range child.Args {
				if literal, isLiteral := ast.Unparen(argument).(*ast.FuncLit);
					isLiteral {
					s.searchCalled(literal, digests, deferred, child.Pos())
				}
			}
			if s.writesTo(child) {
				// The writer argument only appends to the sink.
				for _, node := range
					append([]ast.Expr{child.Fun}, child.Args[1:]...) {
					ast.Inspect(node, s.visitor(digests, deferred))
				}
				return false
			}
			name := digestCallName(s.info, child)
			if digests &&
				name != "" &&
				slices.ContainsFunc(
					child.Args,
					func(argument ast.Expr) bool {
						return mentions(s.info, argument, s.sink)
					},
				) {
				// The arguments run first, and one that passes the sink's
				// address on, as in sha256.Sum256(canonical(&buf)), may
				// reset it.
				for _, argument := range child.Args {
					ast.Inspect(argument, s.visitor(false, deferred))
				}
				if !s.stopped {
					s.digest = name
					s.digestPos = child.Pos()
					// A digest inside a called literal runs at the call.
					if s.callPos.IsValid() {
						s.digestPos = s.callPos
					}
				}
				return false
			}
		case *ast.SelectorExpr, *ast.StarExpr, *ast.UnaryExpr, *ast.Ident:
			return s.inspectSinkUse(child.(ast.Expr))
		}
		return !s.stopped
	}
}

// inPlaceReorderers lists the package functions that sort the slice or
// sort.Interface they are given in place.
var inPlaceReorderers = map[string]map[string]bool{
	"slices": {"Sort": true, "SortFunc": true, "SortStableFunc": true},
	"sort": {
		"Slice": true,
		"SliceStable": true,
		"Sort": true,
		"Stable": true,
		"Strings": true,
		"Ints": true,
		"Float64s": true,
	},
}

// reorders reports whether a call sorts the sink in place, or a slice that
// shares its backing array, which leaves the contents in sorted rather
// than iteration order.
func (s *digestSearch) reorders(call *ast.CallExpr) bool {
	return (inPlaceReorderer(s.info, call) || clearsInPlace(s.info, call)) &&
		s.sharesBacking(call.Args[0])
}

// inPlaceReorderer reports whether a call is one of inPlaceReorderers with
// an argument to sort.
func inPlaceReorderer(info *types.Info, call *ast.CallExpr) bool {
	// An explicit instantiation, as in slices.Sort[[]byte](b), names the
	// function inside the index expression.
	callee := ast.Unparen(call.Fun)
	switch instantiation := callee.(type) {
	case *ast.IndexExpr:
		callee = instantiation.X
	case *ast.IndexListExpr:
		callee = instantiation.X
	}
	function, ok := referencedObject(info, callee).(*types.Func)
	// Only the method error.Error has no package, and it takes no
	// arguments.
	return ok && len(call.Args) > 0 && inPlaceReorderers[function.Pkg().Path()][function.Name()]
}

// clearsInPlace reports whether a call is the clear builtin, which zeroes
// a slice's elements in place, so they no longer hold the iteration
// order.
func clearsInPlace(info *types.Info, call *ast.CallExpr) bool {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && info.Uses[identifier] == types.Universe.Lookup("clear")
}

// sortedInLoop reports whether the last statement of a map range's body
// that mentions the sink sorts all of it in place, and every entry reaches
// that statement: the sink then holds its contents in sorted order after
// every iteration, whatever the order (DEVELOP-7456).
func sortedInLoop(info *types.Info, statement *ast.RangeStmt, sink sinkPath) bool {
	body := statement.Body.List
	views := bodyViews(info, statement.Body, sink)
	for index := len(body) - 1; index >= 0; index-- {
		if !touches(info, body[index], sink, views) {
			continue
		}
		expression, isExpression := body[index].(*ast.ExprStmt)
		if !isExpression {
			return false
		}
		call, isCall := ast.Unparen(expression.X).(*ast.CallExpr)
		return isCall &&
			inPlaceReorderer(info, call) &&
			sortsWholeSink(info, call.Args[0], sink) &&
			!leavesEarly(statement.Body, false, false, call.Pos())
	}
	return false
}

// bodyViews returns the variables a loop body assigns or declares with a
// value that mentions the sink, or another such variable, which may share
// its backing array.
func bodyViews(info *types.Info, body *ast.BlockStmt, sink sinkPath) []types.Object {
	type binding struct {
		name *ast.Ident
		value ast.Expr
	}
	var bindings []binding
	add := func(names []ast.Expr, values []ast.Expr) {
		if len(names) != len(values) {
			return
		}
		for index, name := range names {
			if identifier := identOf(name); identifier != nil {
				bindings = append(bindings, binding{identifier, values[index]})
			}
		}
	}
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.AssignStmt:
				add(child.Lhs, child.Rhs)
			case *ast.ValueSpec:
				names := make([]ast.Expr, 0, len(child.Names))
				for _, name := range child.Names {
					names = append(names, name)
				}
				add(names, child.Values)
			}
			return true
		},
	)
	var views []types.Object
	// An alias of an alias shares the backing array too, so the views
	// grow until no binding adds one.
	for grown := true; grown; {
		grown = false
		for _, binding := range bindings {
			object := info.ObjectOf(binding.name)
			if slices.Contains(views, object) ||
				!mentions(info, binding.value, sink) &&
					!mentionsAny(info, binding.value, views) {
				continue
			}
			views = append(views, object)
			grown = true
		}
	}
	return views
}

// mentionsAny reports whether an expression names one of the objects.
func mentionsAny(info *types.Info, expression ast.Expr, objects []types.Object) bool {
	found := false
	ast.Inspect(
		expression,
		func(child ast.Node) bool {
			if identifier, isIdentifier := child.(*ast.Ident);
				isIdentifier &&
					slices.Contains(objects, info.ObjectOf(identifier)) {
				found = true
			}
			return !found
		},
	)
	return found
}

// touches reports whether a statement can read or change the sink: it
// names the sink, a value that holds it, such as s for the sink s.log, or
// a view of it.
func touches(info *types.Info, statement ast.Stmt, sink sinkPath, views []types.Object) bool {
	found := false
	ast.Inspect(
		statement,
		func(child ast.Node) bool {
			expression, ok := child.(ast.Expr)
			if found || !ok {
				return !found
			}
			if identifier, isIdentifier := expression.(*ast.Ident);
				isIdentifier && slices.Contains(views, info.ObjectOf(identifier)) {
				found = true
				return false
			}
			path, ok := sinkPathOf(info, expression)
			found = ok && (path.holds(sink) || path.same(sink))
			return !found
		},
	)
	return found
}

// sliceConversion reports whether a call converts one slice to another
// slice type, which keeps the backing array, unlike a conversion through a
// string.
func sliceConversion(info *types.Info, call *ast.CallExpr) bool {
	if !info.Types[call.Fun].IsType() {
		return false
	}
	// A conversion takes exactly one argument.
	_, from := info.TypeOf(call.Args[0]).Underlying().(*types.Slice)
	_, to := info.TypeOf(call).Underlying().(*types.Slice)
	return from && to
}

// sortsWholeSink reports whether a sort argument is the whole sink: the
// sink itself, buf.Bytes() for a bytes.Buffer sink, a conversion of one or
// sort.Reverse of one, but not a slice of it.
func sortsWholeSink(info *types.Info, argument ast.Expr, sink sinkPath) bool {
	for {
		call, isCall := ast.Unparen(argument).(*ast.CallExpr)
		switch {
		case !isCall:
			path, ok := sinkPathOf(info, argument)
			return ok && path.same(sink)
		case sliceConversion(info, call),
			isStandardFunction(info, call.Fun, "sort", "Reverse"):
			argument = call.Args[0]
		default:
			selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Bytes" {
				return false
			}
			argument = selector.X
		}
	}
}

// sharesBacking reports whether an expression is the sink, or a slice that
// shares its backing array: a slice of it, buf.Bytes() for a bytes.Buffer
// sink, a conversion of one, such as byteOrder(b), sort.Reverse of one,
// or a variable assigned
// one after the loop.
func (s *digestSearch) sharesBacking(expression ast.Expr) bool {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.SliceExpr:
			expression = current.X
		case *ast.CallExpr:
			if s.info.Types[current.Fun].IsType() {
				// A conversion takes exactly one argument; one through a
				// string copies.
				if !sliceConversion(s.info, current) {
					return false
				}
				expression = current.Args[0]
				continue
			}
			if isStandardFunction(s.info, current.Fun, "sort", "Reverse") {
				// sort.Reverse wraps its argument, which a sort then
				// reorders in place.
				expression = current.Args[0]
				continue
			}
			selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
			// Of the sinks, only a bytes.Buffer has a Bytes method.
			if !ok || selector.Sel.Name != "Bytes" {
				return false
			}
			expression = selector.X
		default:
			if identifier := identOf(current);
				identifier != nil &&
					slices.Contains(s.views, s.info.ObjectOf(identifier)) {
				return true
			}
			path, ok := sinkPathOf(s.info, current)
			return ok && path.same(s.sink)
		}
	}
}

// recordViews records the variables that an assignment or declaration
// after the loop gives a slice sharing the sink's backing array.
func (s *digestSearch) recordViews(names, values []ast.Expr) {
	for index, name := range names {
		if s.sharesBacking(values[index]) {
			s.views = append(s.views, s.info.ObjectOf(identOf(name)))
		}
	}
}

// pointerMethodOnHolder reports whether a selector is a method with a
// pointer receiver on a value that holds the sink but is not the sink
// itself, as in h.rebuild for the sink h.log. The method receives a
// pointer to the holder, so it may reset or rewrite the sink.
func (s *digestSearch) pointerMethodOnHolder(selector *ast.SelectorExpr) bool {
	selection := s.info.Selections[selector]
	if selection == nil || selection.Kind() == types.FieldVal {
		return false
	}
	// A method selection always has a signature with a receiver.
	receiver := selection.Obj().Type().(*types.Signature).Recv()
	path, _ := sinkPathOf(s.info, selector.X)
	return isPointer(receiver.Type()) &&
		path.holds(s.sink) &&
		len(path.fields) < len(s.sink.fields)
}

// writesTo reports whether a call is fmt.Fprint, Fprintf, Fprintln,
// io.WriteString or binary.Write with the sink as its writer, which only
// appends to it.
func (s *digestSearch) writesTo(call *ast.CallExpr) bool {
	function, ok := referencedObject(s.info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil || len(call.Args) == 0 {
		return false
	}
	switch {
	case function.Pkg().Path() == "fmt" &&
		(function.Name() == "Fprint" ||
			function.Name() == "Fprintf" ||
			function.Name() == "Fprintln"),
		isStandardFunction(s.info, call.Fun, "io", "WriteString"),
		isStandardFunction(s.info, call.Fun, "encoding/binary", "Write"):
		path, ok := sinkPathOf(s.info, call.Args[0])
		return ok && path.same(s.sink)
	}
	return false
}

// inspectSinkUse stops the search at a pointer to the sink, or to a value
// that holds it, such as &buf, a *bytes.Buffer sink itself or a pointer to
// the struct whose field it is, and at a value that reaches the sink
// through a pointer, such as s for the sink s.log of type *bytes.Buffer:
// whatever receives it may reset or rewrite the sink. A method call or field selection on such a value, and
// a dereference of it, are not pointers that leave, so the expression
// inside them is not searched further. It returns whether to search the
// expression's children.
func (s *digestSearch) inspectSinkUse(expression ast.Expr) bool {
	path, ok := sinkPathOf(s.info, expression)
	if ok && path.holds(s.sink) {
		s.stopped = isPointer(s.info.TypeOf(expression)) ||
			slices.ContainsFunc(
				s.sink.fields[len(path.fields):],
				func(field types.Object) bool {
					return isPointer(field.Type())
				},
			)
	}
	var inner ast.Expr
	switch expression := expression.(type) {
	case *ast.SelectorExpr:
		inner = expression.X
	case *ast.StarExpr:
		inner = expression.X
	default:
		return !s.stopped
	}
	path, ok = sinkPathOf(s.info, inner)
	return !s.stopped && !(ok && path.holds(s.sink))
}

// inspectLater searches the call of a defer or go statement: the call
// runs later, so it is searched only for a reset of the sink, while its
// function and arguments are evaluated at once and are searched as usual.
func (s *digestSearch) inspectLater(call *ast.CallExpr, digests bool) {
	s.stopped = s.stopped || resetsSink(s.info, call, s.sink)
	for _, node := range append([]ast.Expr{call.Fun}, call.Args...) {
		ast.Inspect(node, s.visitor(digests, true))
	}
	// A deferred or started call of a literal that a variable holds runs
	// its body, as a literal written in place does.
	s.searchCalled(s.literals[referencedObject(s.info, call.Fun)], false, true, call.Pos())
}

// digestCallName names a call that digests or signs its arguments, or
// returns "".
func digestCallName(info *types.Info, call *ast.CallExpr) string {
	function, ok := referencedObject(info, call.Fun).(*types.Func)
	if !ok || function.Pkg() == nil {
		return ""
	}
	signature := function.Type().(*types.Signature)
	if signature.Recv() == nil {
		if digestFunctions[function.Pkg().Path()][function.Name()] {
			return function.Pkg().Name() + "." + function.Name()
		}
		return ""
	}
	// A method is always named through a selector.
	selector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if function.Name() == "Write" && isHashLike(info.TypeOf(selector.X)) {
		return "a hash's Write"
	}
	return ""
}

// mentions reports whether a node refers to the sink by its full path.
func mentions(info *types.Info, expression ast.Node, sink sinkPath) bool {
	found := false
	ast.Inspect(
		expression,
		func(child ast.Node) bool {
			if found {
				return false
			}
			switch child.(type) {
			case *ast.Ident, *ast.SelectorExpr:
				path, ok := sinkPathOf(info, child.(ast.Expr))
				found = ok && path.same(sink)
			}
			return !found
		},
	)
	return found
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

// assignedLiterals returns the variables of a function that a short
// variable declaration or var declaration defines with a function literal
// and that nothing assigns or takes the address of afterwards, with that
// literal. A parameter, result or range variable is never one, since its
// first value does not come from a literal the function names.
func assignedLiterals(info *types.Info, function ast.Node) map[types.Object]*ast.FuncLit {
	literals := make(map[types.Object]*ast.FuncLit)
	changes := make(map[types.Object]int)
	record := func(name ast.Expr, value ast.Expr) {
		identifier, isIdentifier := name.(*ast.Ident)
		if !isIdentifier || info.ObjectOf(identifier) == nil {
			return
		}
		object := info.ObjectOf(identifier)
		changes[object]++
		literal, isLiteral := ast.Unparen(value).(*ast.FuncLit)
		if isLiteral && info.Defs[identifier] == object {
			literals[object] = literal
		}
	}
	ast.Inspect(
		function,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.AssignStmt:
				for index, name := range child.Lhs {
					var value ast.Expr
					if len(child.Lhs) == len(child.Rhs) {
						value = child.Rhs[index]
					}
					record(name, value)
				}
			case *ast.ValueSpec:
				for index, name := range child.Names {
					var value ast.Expr
					if len(child.Names) == len(child.Values) {
						value = child.Values[index]
					}
					record(name, value)
				}
			case *ast.UnaryExpr:
				// A pointer to the variable can assign it another value.
				if child.Op == token.AND {
					record(ast.Unparen(child.X), nil)
				}
			}
			return true
		},
	)
	for object := range literals {
		if changes[object] != 1 {
			delete(literals, object)
		}
	}
	return literals
}

// calledLiteral returns the function literal a call runs: one written in
// place, or one that a variable assignedLiterals lists holds.
func (s *digestSearch) calledLiteral(function ast.Expr) *ast.FuncLit {
	if literal, isLiteral := ast.Unparen(function).(*ast.FuncLit); isLiteral {
		return literal
	}
	return s.literals[referencedObject(s.info, function)]
}

// searchedLiteral identifies one search of a literal's body: for resets
// only, or for digests too.
type searchedLiteral struct {
	literal *ast.FuncLit
	digests bool
}

// searchCalled searches the body of a literal that is called, or passed
// on, where the search is, once for each mode.
func (s *digestSearch) searchCalled(literal *ast.FuncLit, digests, deferred bool, call token.Pos) {
	key := searchedLiteral{literal: literal, digests: digests}
	if literal == nil || s.searched[key] {
		return
	}
	s.searched[key] = true
	outer := s.callPos
	if !outer.IsValid() {
		s.callPos = call
	}
	ast.Inspect(literal.Body, s.visitor(digests, deferred))
	s.callPos = outer
}
