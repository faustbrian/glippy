package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/types/typeutil"

	"github.com/faustbrian/glippy/internal/source"
)

type errorStringFormatRule struct{}

type genericReceiverNameRule struct{}

type errorVariablePrefixRule struct{}

const omitBlankReceiverFix = "omit-blank-receiver"

// NewErrorStringFormatRule constructs the restriction rule for error strings
// that start with a capital letter or end with punctuation, Staticcheck's
// ST1005.
func NewErrorStringFormatRule() Rule {
	return errorStringFormatRule{}
}

// NewGenericReceiverNameRule constructs the restriction rule for receivers
// named self, this or _, Staticcheck's ST1006.
func NewGenericReceiverNameRule() Rule {
	return genericReceiverNameRule{}
}

// NewErrorVariablePrefixRule constructs the restriction rule for
// package-level error variables without an err or Err prefix, Staticcheck's
// ST1012.
func NewErrorVariablePrefixRule() Rule {
	return errorVariablePrefixRule{}
}

// namingRestrictionMetadata describes a Staticcheck naming convention that
// is correct but often noisy, so it runs only in the opt-in restriction
// preset.
func namingRestrictionMetadata(
	id string,
	summary string,
	documentation string,
	requirement Requirement,
	interests []NodeKind,
	limitations []string,
	example Example,
) Metadata {
	metadata := styleMetadata(
		id,
		summary,
		documentation,
		requirement,
		interests,
		limitations,
		example,
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (errorStringFormatRule) Metadata() Metadata {
	return namingRestrictionMetadata(
		"error-string-format",
		"detects error strings that are capitalized or end with punctuation",
		"Go Code Review Comments asks for error strings that are not capitalized, unless they begin with a proper noun or acronym, and that do not end with punctuation, because they are usually printed after other context, as in log.Printf(\"reading %s: %v\", name, err). This rule reports a constant message passed to errors.New or fmt.Errorf that ends with a period, colon, exclamation mark or newline, or whose first word starts with a capital letter. Staticcheck reports the same convention as ST1005, on by default; Glippy keeps it in the opt-in restriction preset because a capitalized proper noun is correct and needs a suppression.",
		RequireTypes,
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only direct calls to errors.New and fmt.Errorf whose message is a constant expression are checked; messages built at run time, calls through a function value, and a local variable holding a constant string, which Staticcheck follows, are not.",
			"As in Staticcheck, a capitalized first word is accepted when the message is a single word, when the word has another capital letter or a digit (an initialism such as URL or a name such as P384), when it contains a parenthesis (a call such as Foo() failed), or when, without trailing punctuation, it names a type or function of the package or a method of a type the package declares. Methods of imported types, reached through a variable, constant or alias, do not count. Any other capitalized word, including a proper noun, is reported.",
			"Test files are excluded, as in Staticcheck, because their errors are read by people rather than wrapped by callers.",
			"Generated files and packages with type errors are excluded; Staticcheck also checks generated files.",
		},
		Example{
			Title: "Start error strings in lower case without punctuation",
			Incorrect: "return errors.New(\"Connection refused.\")",
			Correct: "return errors.New(\"connection refused\")",
		},
	)
}

func (errorStringFormatRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.File() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf(
			"error-string-format requires a call expression, type information and a source file",
		)
	}
	if isTestFilePath(ctx.File().Path()) || len(call.Args) == 0 {
		return nil, nil
	}
	callee := typeutil.StaticCallee(ctx.Info(), call)
	if !exactPackageFunction(callee, "errors", "New") &&
		!exactPackageFunction(callee, "fmt", "Errorf") {
		return nil, nil
	}
	value := ctx.Info().Types[call.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	message := constant.StringVal(value)
	if message == "" {
		return nil, nil
	}
	messages := make([]string, 0, 2)
	switch message[len(message) - 1] {
	case '.', ':', '!', '\n':
		messages = append(
			messages,
			"error strings should not end with punctuation or newlines",
		)
	}
	if capitalizedErrorWord(
		func() map[string]bool {
			return errorStringExemptNames(ctx)
		},
		message,
	) {
		messages = append(messages, "error strings should not be capitalized")
	}
	if len(messages) == 0 {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0, len(messages))
	for _, text := range messages {
		findings = append(
			findings,
			Finding{
				MessageKey: "error-string-format",
				Message: text,
				Range: range_,
				Help: "start the message in lower case and drop the trailing punctuation, since callers add context around it",
			},
		)
	}
	return findings, nil
}

// capitalizedErrorWord reports whether an error message's first word starts
// with a capital letter that Staticcheck's ST1005 would report: the message
// has more than one word, and the word is not an initialism, a call, or one
// of the exempt names the package declares.
func capitalizedErrorWord(exempt func() map[string]bool, message string) bool {
	word, _, found := strings.Cut(message, " ")
	if !found {
		// A single word is more likely a debugging message or an identifier
		// than prose.
		return false
	}
	first, size := utf8.DecodeRuneInString(word)
	if !unicode.IsUpper(first) {
		return false
	}
	for _, character := range word[size:] {
		if unicode.IsUpper(character) || unicode.IsDigit(character) {
			return false
		}
	}
	if strings.ContainsRune(word, '(') {
		return false
	}
	return !exempt()[strings.TrimRightFunc(word, unicode.IsPunct)]
}

// errorStringExemptNames returns the names an error message may start with
// in capitals, as Staticcheck's ST1005 collects them once per package: the
// package's type names, its functions, and the methods of the named types it
// declares. Methods of types from other packages, reached through a
// variable, constant or alias, do not count.
func errorStringExemptNames(ctx *TypesContext) map[string]bool {
	build := func() any {
		names := make(map[string]bool)
		scope := ctx.Package().Scope()
		for _, member := range scope.Names() {
			switch object := scope.Lookup(member).(type) {
			case *types.Func:
				names[member] = true
			case *types.TypeName:
				names[member] = true
				// Only types declared here contribute their methods; an alias may
				// name another package's type and has no methods of its own.
				if object.IsAlias() {
					continue
				}
				named := object.Type().(*types.Named)
				for method := range named.Methods() {
					names[method.Name()] = true
				}
			}
		}
		return names
	}
	if syntax := ctx.PackageSyntax(); syntax != nil {
		return syntax.memoized("error-string-format", build).(map[string]bool)
	}
	return ctx.memoized("error-string-format", build).(map[string]bool)
}

func (genericReceiverNameRule) Metadata() Metadata {
	metadata := namingRestrictionMetadata(
		"generic-receiver-name",
		"detects method receivers named self, this or _",
		"Go Code Review Comments asks for a receiver name that reflects the type, often a one or two letter abbreviation such as c for Client, and not a generic name such as self or this from object-oriented languages. A receiver named _ says nothing a missing name would not; omit the name when the method does not use it. Staticcheck reports the same convention as ST1006, on by default; Glippy keeps it in the opt-in restriction preset.",
		RequireTypes,
		[]NodeKind{NodeFuncDecl},
		[]string{
			"Only the names self, this and _ are reported, as in Staticcheck; other generic names such as me are not.",
			"Methods of generic types are reported too; Staticcheck skips them.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Name the receiver after its type",
			Incorrect: "func (self *Client) Close() error { return self.conn.Close() }",
			Correct: "func (c *Client) Close() error { return c.conn.Close() }",
		},
	)
	metadata.Fixes = []FixMetadata{
		{
			Name: omitBlankReceiverFix,
			Description: "omit the blank receiver name",
			Safety: FixSafe,
		},
	}
	return metadata
}

func (genericReceiverNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"generic-receiver-name requires a function declaration and a source file",
		)
	}
	if declaration.Recv == nil ||
		len(declaration.Recv.List) != 1 ||
		len(declaration.Recv.List[0].Names) != 1 {
		return nil, nil
	}
	receiver := declaration.Recv.List[0]
	name := receiver.Names[0]
	switch name.Name {
	case "self", "this":
		range_, err := ctx.Range(name)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "generic-receiver-name",
				Message: `receiver name should be a reflection of its identity; don't use generic names such as "this" or "self"`,
				Range: range_,
				Help: "name the receiver after its type, such as c for Client",
			},
		}, nil
	case "_":
		// The fix deletes the name and the space after it; the finding
		// covers the name alone.
		omitted, err := ctx.PositionRange(name.Pos(), receiver.Type.Pos())
		if err != nil {
			return nil, err
		}
		range_ := source.Range{Start: omitted.Start, End: omitted.Start + len("_")}
		return []Finding{
			{
				MessageKey: "generic-receiver-name",
				Message: "receiver name should not be an underscore, omit the name if it is unused",
				Range: range_,
				Help: "omit the receiver name",
				Fixes: []Fix{
					{
						Name: omitBlankReceiverFix,
						Safety: FixSafe,
						Edits: []Edit{{Range: omitted}},
					},
				},
			},
		}, nil
	}
	return nil, nil
}

func (errorVariablePrefixRule) Metadata() Metadata {
	return namingRestrictionMetadata(
		"error-variable-prefix",
		"detects package-level error variables not named errFoo or ErrFoo",
		"A package-level error variable is a sentinel that callers compare with errors.Is, and Go code names sentinels errFoo, or ErrFoo when exported, so they are recognizable at the call site. This rule reports a package-level var initialized with errors.New or fmt.Errorf whose name lacks that prefix. Staticcheck reports the same convention as ST1012, on by default; Glippy keeps it in the opt-in restriction preset.",
		RequireTypes,
		[]NodeKind{NodeFile},
		[]string{
			"Only package-level var declarations whose names and values pair up one to one are checked, and only values that are unparenthesized direct calls to errors.New or fmt.Errorf, as in Staticcheck; variables holding other errors, and local variables, are not.",
			"The prefix is matched exactly, as in Staticcheck: errorFoo passes because it starts with err, and the blank identifier is reported.",
			"Generated files and packages with type errors are excluded; Staticcheck also checks generated files.",
		},
		Example{
			Title: "Prefix sentinel errors with Err",
			Incorrect: "var NotFound = errors.New(\"not found\")",
			Correct: "var ErrNotFound = errors.New(\"not found\")",
		},
	)
}

func (errorVariablePrefixRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("error-variable-prefix requires a file and type information")
	}
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.VAR {
			continue
		}
		for _, spec := range general.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) != len(value.Values) {
				continue
			}
			for index, name := range value.Names {
				call, ok := value.Values[index].(*ast.CallExpr)
				if !ok {
					continue
				}
				callee := typeutil.StaticCallee(ctx.Info(), call)
				if !exactPackageFunction(callee, "errors", "New") &&
					!exactPackageFunction(callee, "fmt", "Errorf") {
					continue
				}
				prefix := "err"
				if name.IsExported() {
					prefix = "Err"
				}
				if strings.HasPrefix(name.Name, prefix) {
					continue
				}
				range_, err := ctx.Range(name)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "error-variable-prefix",
						Message: fmt.Sprintf(
							"error var %s should have name of the form %sFoo",
							name.Name,
							prefix,
						),
						Range: range_,
						Help: fmt.Sprintf(
							"rename the variable to start with %s",
							prefix,
						),
					},
				)
			}
		}
	}
	return findings, nil
}
