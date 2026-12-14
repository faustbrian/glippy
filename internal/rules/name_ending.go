package rules

import "go/types"

// NameEnding returns the effect a call of method with that many arguments
// has on its receiver whatever the method's body does, and whether that
// effect ends a receiver of type receiver. Close without arguments closes
// the receiver, and Commit or Rollback completes a transaction when
// CompletesTransaction accepts them. Release with the signature func()
// and Hijack with func() *pgx.Conn release a pooled connection when
// pgxpool or an interface declares them; an application often holds an
// acquired *pgxpool.Conn behind a narrower local interface. A release does
// not end a receiver that is also Closable, which a later Close may still
// end. Both receiver summaries and obligation call sites decide through
// this function, so the two never disagree on a name.
func NameEnding(
	method *types.Func,
	arguments int,
	receiver types.Type,
) (ParameterEffectKind, bool) {
	var kind ParameterEffectKind
	switch method.Name() {
	case "Close":
		if arguments == 0 {
			kind = ParameterEffectClose
		}
	case "Release", "Hijack":
		if arguments == 0 && releasesPooledConnection(method) {
			kind = ParameterEffectRelease
		}
	case "Commit", "Rollback":
		if method.Pkg() != nil && CompletesTransaction(method.Pkg().Path(), arguments) {
			kind = ParameterEffectTransactionComplete
		}
	}
	return kind, kind != 0 && (kind != ParameterEffectRelease || !Closable(receiver))
}

// Closable reports whether a value of type_ has a Close method that can be
// called without arguments, the only Close that ends a value.
func Closable(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Close")
	method, _ := object.(*types.Func)
	if method == nil {
		return false
	}
	parameters := method.Signature().Params().Len()
	return parameters == 0 || parameters == 1 && method.Signature().Variadic()
}

// MethodBorrows reports whether calling method with that many arguments
// only borrows a receiver of type receiver: the method must not end it by
// name, and summary, which returns the method's receiver summary, must be
// known with no effect. On a Closable receiver a release in the summary
// does not count, as with a pooled Release itself, and the Release or
// Hijack that pgxpool declares borrows it outright, as a direct call does:
// pgxpool's own summary is often unknown, since its source may not be
// loaded. A Release declared on an interface still needs its summary.
// summary is not called when the name alone decides.
func MethodBorrows(
	method *types.Func,
	arguments int,
	receiver types.Type,
	summary func() ParameterEffectSummary,
) bool {
	kind, ends := NameEnding(method, arguments, receiver)
	if ends {
		return false
	}
	if kind == ParameterEffectRelease && method.Pkg().Path() == pgxpoolPackagePath {
		return true
	}
	effects := summary()
	if Closable(receiver) {
		effects.Kinds &^= ParameterEffectRelease
	}
	return effects.Known && effects.Kinds == 0
}

// releasesPooledConnection reports whether a Release or Hijack method has
// the shape of pgxpool's: Release with the signature func() and Hijack
// with func() *pgx.Conn, declared by pgxpool or on an interface.
func releasesPooledConnection(method *types.Func) bool {
	signature := method.Signature()
	shape := signature.Params().Len() == 0 &&
		(method.Name() == "Release" && signature.Results().Len() == 0 ||
			method.Name() == "Hijack" &&
				signature.Results().Len() == 1 &&
				types.TypeString(signature.Results().At(0).Type(), nil) ==
					"*" + pgxPackagePath + ".Conn")
	return shape &&
		(method.Pkg() != nil && method.Pkg().Path() == pgxpoolPackagePath ||
			types.IsInterface(signature.Recv().Type()))
}
