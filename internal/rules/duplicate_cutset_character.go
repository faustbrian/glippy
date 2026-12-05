package rules

import (
	"fmt"
	"go/ast"
	"unicode/utf8"
)

type duplicateCutsetCharacterRule struct{}

// NewDuplicateCutsetCharacterRule constructs the rule for constant Trim
// cutsets that list a character more than once.
func NewDuplicateCutsetCharacterRule() Rule {
	return duplicateCutsetCharacterRule{}
}

func (duplicateCutsetCharacterRule) Metadata() Metadata {
	return Metadata{
		ID: "duplicate-cutset-character",
		Summary: "detects constant Trim cutsets that list a character more than once",
		Documentation: "strings.Trim, TrimLeft, and TrimRight, and their bytes package equivalents, treat their second argument as a set of characters to remove, not as a prefix or suffix. Listing a character twice changes nothing, so a repeated character usually means the cutset was written as a string to remove, as in strings.TrimLeft(url, \"http://\"), which also strips any leading h, t, p, colon, or slash from what follows. Use TrimPrefix or TrimSuffix to remove an exact string. This is Staticcheck's SA1024. For the strings functions, invalid-utf8-cutset reports invalid UTF-8 bytes in the same argument, so those bytes are not counted as repeated characters here; for the bytes functions, which invalid-utf8-cutset does not check, each invalid byte counts as U+FFFD, as in Staticcheck. exact-suffix-as-cutset reports the narrower case where a HasSuffix guard proves the argument is a suffix and offers its TrimSuffix rewrite, which also clears this finding.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a constant passed directly, including a named constant, is checked; a cutset held in a local variable is not, while Staticcheck follows local variables.",
			"The bytes package's Trim, TrimLeft, and TrimRight are also checked, while Staticcheck checks only the strings package.",
			"Invalid UTF-8 bytes in a strings cutset are left to invalid-utf8-cutset and are not counted as repeats, while Staticcheck counts each one as a repeated U+FFFD.",
			"A call through a function value, such as trim := strings.Trim followed by trim(s, \"aa\"), is not checked, while Staticcheck follows a local variable that holds the function.",
			"No fix is offered: removing the repeated characters keeps behavior but hides the likely mistake, and switching to TrimPrefix or TrimSuffix changes behavior.",
		},
		Examples: []Example{
			{
				Title: "Remove an exact prefix",
				Incorrect: "host := strings.TrimLeft(url, \"http://\")",
				Correct: "host := strings.TrimPrefix(url, \"http://\")",
			},
		},
	}
}

func (duplicateCutsetCharacterRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"duplicate-cutset-character requires a call expression and type information",
		)
	}
	if len(call.Args) != 2 {
		return nil, nil
	}
	packageName := ""
	function := directStandardFunction(ctx.Info(), call.Fun, "strings")
	if function != nil {
		packageName = "strings"
	} else {
		function = directStandardFunction(ctx.Info(), call.Fun, "bytes")
		packageName = "bytes"
	}
	if function == nil {
		return nil, nil
	}
	switch function.Name() {
	case "Trim", "TrimLeft", "TrimRight":
	default:
		return nil, nil
	}
	cutset, ok := constantString(ctx.Info(), call.Args[1])
	if !ok || !repeatsCharacter(cutset, packageName == "strings") {
		return nil, nil
	}
	range_, err := ctx.Range(call.Args[1])
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "duplicate-cutset-character",
			Message: "cutset contains duplicate characters",
			Range: range_,
			Help: "the cutset of " +
				packageName +
				"." +
				function.Name() +
				" is a set of characters; use TrimPrefix or TrimSuffix to remove an exact string, or list each character once",
		},
	}, nil
}

// repeatsCharacter reports whether a character occurs more than once in
// text. An invalid byte decodes to U+FFFD, as the Trim functions read it,
// unless skipInvalid is set because invalid-utf8-cutset reports it.
func repeatsCharacter(text string, skipInvalid bool) bool {
	seen := make(map[rune]struct{}, len(text))
	for len(text) > 0 {
		character, size := utf8.DecodeRuneInString(text)
		text = text[size:]
		if skipInvalid && character == utf8.RuneError && size == 1 {
			continue
		}
		if _, repeated := seen[character]; repeated {
			return true
		}
		seen[character] = struct{}{}
	}
	return false
}
