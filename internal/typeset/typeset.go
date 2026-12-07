// Copyright 2022 The Go Authors. All rights reserved.
// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Ported from golang.org/x/tools v0.53.0, internal/typeparams/typeset.go and
// coretype.go; see THIRD_PARTY_LICENSES.txt. Changes: the package name, only
// the underlying-type view of a type set, CoreType without the moreiters
// helper, and comparable filtering in CoreType.

// Package typeset computes the normalized type set of a type and its core
// type, as the Go type checker defines them.
package typeset

import "go/types"

// typeSet is the type set of a type as a normalized list of specific terms.
// A nil list is unrestricted, constrained only by methods if at all; an empty
// list is the empty set.
type typeSet struct {
	terms termlist
}

// typeSetOf returns the type set of t: the set of its constraint for a type
// parameter, the set implied by embedded types and unions for an interface or
// union, ignoring methods, and {t} for any other type. An ill-formed or too
// complex type is unrestricted.
func typeSetOf(t types.Type) typeSet {
	typ := types.Unalias(t)
	if named, ok := typ.(*types.Named); ok {
		typ = named.Underlying()
	}
	switch typ := typ.(type) {
	case *types.TypeParam:
		constraint := typ.Constraint()
		if constraint == nil {
			return typeSet{}
		}
		iface, ok := constraint.Underlying().(*types.Interface)
		if !ok {
			return typeSet{}
		}
		return termSetOf(iface)
	case *types.Interface, *types.Union:
		return termSetOf(typ)
	default:
		return typeSet{terms: termlist{&term{false, t}}}
	}
}

func termSetOf(typ types.Type) typeSet {
	if iface, ok := typ.(*types.Interface); ok && iface.IsMethodSet() {
		return typeSet{}
	}
	tset, err := computeTermSetInternal(typ, make(map[types.Type]*termSet), 0)
	switch {
	case err != nil:
		return typeSet{}
	case tset.terms.isAll():
		return typeSet{}
	case tset.terms.isEmpty():
		return typeSet{terms: termlist{}}
	default:
		return typeSet{terms: tset.terms}
	}
}

// CoreType returns the core type of t, or nil when it has none: the
// underlying type of a non-interface type; for an interface or type
// parameter, the single underlying type of every type in its type set, or for
// channels with identical element types, the bidirectional channel when all
// are bidirectional and otherwise the one direction present. An unrestricted,
// empty or ill-formed type set has no core type.
func CoreType(t types.Type) types.Type {
	underlying := t.Underlying()
	iface, ok := underlying.(*types.Interface)
	if !ok {
		return underlying
	}
	set := typeSetOf(underlying)
	// The normalized term set ignores comparable. A constraint that also
	// requires comparability keeps only its strictly comparable terms, as
	// go/types does; this filtering is Glippy's, not part of the port.
	if len(set.terms) != 0 && embedsComparable(iface, make(map[*types.Interface]bool)) {
		comparable := termlist{}
		for _, term := range set.terms {
			if strictlyComparable(term.typ, make(map[types.Type]bool)) {
				comparable = append(comparable, term)
			}
		}
		set.terms = comparable
	}
	return coreTypeOf(set)
}

// strictlyComparable reports whether values of a type can be compared
// without a run-time panic: not interfaces, and not structs or arrays that
// hold one.
func strictlyComparable(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true
	switch underlying := t.Underlying().(type) {
	case *types.Interface:
		// A type parameter is strictly comparable when every type in its
		// type set is; any other interface is not.
		if _, ok := types.Unalias(t).(*types.TypeParam); ok {
			return types.Comparable(t)
		}
		return false
	case *types.Struct:
		for index := range underlying.NumFields() {
			if !strictlyComparable(underlying.Field(index).Type(), seen) {
				return false
			}
		}
		return true
	case *types.Array:
		return strictlyComparable(underlying.Elem(), seen)
	}
	return types.Comparable(t)
}

// embedsComparable reports whether an interface requires comparable,
// directly or through an embedded interface.
func embedsComparable(iface *types.Interface, seen map[*types.Interface]bool) bool {
	if seen[iface] {
		return false
	}
	seen[iface] = true
	comparable := types.Universe.Lookup("comparable").Type()
	for embedded := range iface.EmbeddedTypes() {
		if types.Identical(embedded, comparable) {
			return true
		}
		if nested, ok := embedded.Underlying().(*types.Interface);
			ok && embedsComparable(nested, seen) {
			return true
		}
	}
	return false
}

func coreTypeOf(set typeSet) types.Type {
	if len(set.terms) == 0 {
		return nil
	}
	first := set.terms[0].typ.Underlying()
	identical := true
	for _, term := range set.terms {
		if !types.Identical(first, term.typ.Underlying()) {
			identical = false
			break
		}
	}
	if identical {
		return first
	}
	var channel *types.Chan
	for _, term := range set.terms {
		current, ok := term.typ.Underlying().(*types.Chan)
		if !ok {
			return nil
		}
		if channel == nil {
			channel = current
			continue
		}
		if !types.Identical(channel.Elem(), current.Elem()) {
			return nil
		}
		if channel.Dir() == types.SendRecv {
			channel = current
		} else if current.Dir() != types.SendRecv && channel.Dir() != current.Dir() {
			return nil
		}
	}
	return channel
}

// Terms returns the types of the specific terms in the type set of t, and
// false when the type set is unrestricted, as for a type parameter whose
// constraint lists no types. The type of a non-interface type is its only
// term; an empty type set yields no terms and true.
func Terms(t types.Type) ([]types.Type, bool) {
	set := typeSetOf(t)
	if set.terms == nil {
		return nil, false
	}
	result := make([]types.Type, 0, len(set.terms))
	for _, term := range set.terms {
		result = append(result, term.typ)
	}
	return result, true
}

// NonInterface reports whether no type in the type set of t is an interface
// type, so that converting a value of t to an interface always yields a
// non-nil interface. It holds for every non-interface type, and for a type
// parameter whose constraint lists specific types: a normalized type set
// lists only non-interface types, because an embedded interface contributes
// its own terms. A type parameter constrained only by methods or by
// comparable may be instantiated with an interface type.
func NonInterface(t types.Type) bool {
	if _, parameter := types.Unalias(t).(*types.TypeParam); !parameter {
		return !types.IsInterface(t)
	}
	terms, restricted := Terms(t)
	return restricted && len(terms) != 0
}
