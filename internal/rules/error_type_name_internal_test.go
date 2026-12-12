package rules

import (
	"go/token"
	"go/types"
	"testing"
)

// TestSuggestedErrorTypeNamesPassTheNameCheck checks every name built from
// up to three words of a set mixing error words, initialisms and plain
// words, for each kind of type, so no suggestion can fail the rule's own
// name check.
func TestSuggestedErrorTypeNamesPassTheNameCheck(t *testing.T) {
	t.Parallel()

	pkg := types.NewPackage("example.com/sample", "sample")
	errorType := types.Universe.Lookup("error").Type()
	kinds := map[string]types.Type{
		"struct": types.NewStruct(nil, nil),
		"slice": types.NewSlice(errorType),
		"array": types.NewArray(errorType, 2),
		"map": types.NewMap(types.Typ[types.String], errorType),
	}
	words := []string{"Err", "Error", "Errors", "API", "Code", "Foo", "err", "HTTP"}
	names := make([]string, 0)
	var build func(prefix string, depth int)
	build = func(prefix string, depth int) {
		if prefix != "" {
			names = append(names, prefix)
		}
		if depth == 3 {
			return
		}
		for _, word := range words {
			// A lower-case word only starts a name, as in errTimeout.
			if prefix != "" && word == "err" {
				continue
			}
			build(prefix + word, depth + 1)
		}
	}
	build("", 0)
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
		map[string]string{
			"Err": "XxxError",
			"Errors": "XxxError",
			"err": "xxxError",
			"APIErrorCode": "APICodeError",
			"ErrMissing": "MissingError",
			"errAPI": "apiError",
			"errTimeout": "timeoutError",
		} {
		if got := suggestedErrorTypeName(name); got != want {
			t.Errorf("suggestedErrorTypeName(%q) = %q, want %q", name, got, want)
		}
	}
}
