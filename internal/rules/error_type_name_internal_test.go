package rules

import (
	"go/token"
	"go/types"
	"testing"
)

func TestSuggestedErrorTypeNamesPassTheNameCheck(t *testing.T) {
	t.Parallel()

	pkg := types.NewPackage("example.com/sample", "sample")
	kinds := map[string]types.Type{
		"struct": types.NewStruct(nil, nil),
		"slice": types.NewSlice(types.Universe.Lookup("error").Type()),
		"array": types.NewArray(types.Universe.Lookup("error").Type(), 2),
		"map": types.NewMap(types.Typ[types.String], types.Universe.Lookup("error").Type()),
	}
	names := []string{
		"BadInput",
		"Err",
		"Errors",
		"ErrMissing",
		"ParseErr",
		"Problems",
		"Errno",
		"ErrorResponse",
		"errTimeout",
		"FieldErrors",
		"ErrorKindError",
		"Errs",
		"errors",
		"ErrorsHandler",
		"HTTPErr",
	}
	for kind, underlying := range kinds {
		for _, name := range names {
			suggestion := suggestedErrorTypeName(name)
			object := types.NewTypeName(token.NoPos, pkg, suggestion, nil)
			types.NewNamed(object, underlying, nil)
			if !errorTypeNamed(object) {
				t.Errorf(
					"%s %s: suggestion %s fails the name check",
					kind,
					name,
					suggestion,
				)
			}
		}
	}
	for name, want := range
		map[string]string{"Err": "XxxError", "Errors": "XxxError", "err": "xxxError"} {
		if got := suggestedErrorTypeName(name); got != want {
			t.Errorf("suggestedErrorTypeName(%q) = %q, want %q", name, got, want)
		}
	}
}
