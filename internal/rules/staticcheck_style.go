package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/faustbrian/glippy/internal/source"
)

type errorNotLastResultRule struct{}

type durationUnitSuffixRule struct{}

type httpStatusLiteralRule struct{}

type invisibleCharacterLiteralRule struct{}

const (
	useHTTPStatusConstantFix = "use-http-status-constant"
	escapeInvisibleCharacterFix = "escape-invisible-character"
)

// NewErrorNotLastResultRule constructs the rule for functions that return an
// error before their last result.
func NewErrorNotLastResultRule() Rule {
	return errorNotLastResultRule{}
}

// NewDurationUnitSuffixRule constructs the rule for time.Duration names with
// a unit suffix.
func NewDurationUnitSuffixRule() Rule {
	return durationUnitSuffixRule{}
}

// defaultAllowedHTTPStatusCodes is Staticcheck's default
// http_status_code_whitelist.
var defaultAllowedHTTPStatusCodes = []string{"200", "400", "404", "500"}

// NewHTTPStatusLiteralRule constructs the rule for numeric HTTP status codes
// passed to net/http helpers.
func NewHTTPStatusLiteralRule() Rule {
	return httpStatusLiteralRule{}
}

// NewInvisibleCharacterLiteralRule constructs the rule for string literals
// that contain invisible format or control characters.
func NewInvisibleCharacterLiteralRule() Rule {
	return invisibleCharacterLiteralRule{}
}

func styleMetadata(
	id string,
	summary string,
	documentation string,
	requirement Requirement,
	interests []NodeKind,
	limitations []string,
	example Example,
) Metadata {
	return Metadata{
		ID: id,
		Summary: summary,
		Documentation: documentation,
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: requirement,
		NodeInterests: interests,
		Categories: []Category{CategoryStyle},
		KnownLimitations: limitations,
		Examples: []Example{example},
	}
}

func (errorNotLastResultRule) Metadata() Metadata {
	return styleMetadata(
		"error-not-last-result",
		"detects functions that return an error before their last result",
		"Go code returns an error as the last result, so callers read value, err := f() the same way everywhere. A function that returns its error earlier breaks that expectation and makes mistakes in call sites more likely. Staticcheck reports the same convention as ST1008.",
		RequireTypes,
		[]NodeKind{NodeFuncDecl, NodeFuncLit},
		[]string{
			"Functions that end with an error anywhere are not reported, nor functions whose last two results are an error and a bool, which may be a comma-ok form.",
			"Function declarations and literals are checked, including declarations implemented in assembly; interface methods and function types are not.",
		},
		Example{
			Title: "Return the error last",
			Incorrect: "func load() (error, *Config)",
			Correct: "func load() (*Config, error)",
		},
	)
}

func (errorNotLastResultRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("error-not-last-result requires type information")
	}
	var signature *ast.FuncType
	switch function := node.(type) {
	case *ast.FuncDecl:
		signature = function.Type
	case *ast.FuncLit:
		signature = function.Type
	default:
		return nil, fmt.Errorf("error-not-last-result requires a function")
	}
	results := resultNodes(signature)
	errorType := types.Universe.Lookup("error").Type()
	boolType := types.Universe.Lookup("bool").Type()
	isType := func(index int, want types.Type) bool {
		return types.Unalias(ctx.Info().TypeOf(results[index].typ)) == want
	}
	last := len(results) - 1
	if len(results) < 2 ||
		isType(last, errorType) ||
		isType(last, boolType) && isType(last - 1, errorType) {
		return nil, nil
	}
	for index := last - 1; index >= 0; index-- {
		if !isType(index, errorType) {
			continue
		}
		range_, err := ctx.Range(results[index].node)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "error-not-last-result",
				Message: "error should be returned as the last result",
				Range: range_,
				Help: "move the error to the end of the result list",
			},
		}, nil
	}
	return nil, nil
}

type resultNode struct {
	node ast.Node
	typ ast.Expr
}

// resultNodes flattens a result list into one entry per result, located at
// its name or, for an unnamed result, its type.
func resultNodes(signature *ast.FuncType) []resultNode {
	results := make([]resultNode, 0)
	if signature.Results == nil {
		return results
	}
	for _, field := range signature.Results.List {
		if len(field.Names) == 0 {
			results = append(results, resultNode{node: field.Type, typ: field.Type})
			continue
		}
		for _, name := range field.Names {
			results = append(results, resultNode{node: name, typ: field.Type})
		}
	}
	return results
}

var durationUnitSuffixes = []string{
	"Sec",
	"Secs",
	"Seconds",
	"Msec",
	"Msecs",
	"Milli",
	"Millis",
	"Milliseconds",
	"Usec",
	"Usecs",
	"Microseconds",
	"MS",
	"Ms",
}

func (durationUnitSuffixRule) Metadata() Metadata {
	return styleMetadata(
		"duration-unit-suffix",
		"detects time.Duration names with a unit suffix such as Secs or Ms",
		"A time.Duration already carries its unit. A name such as timeoutSecs or delayMs suggests a plain number of seconds or milliseconds and invites conversions like time.Duration(timeoutSecs) * time.Second, which multiply the unit twice. Staticcheck reports the same convention as ST1011.",
		RequireTypes,
		[]NodeKind{NodeValueSpec, NodeFieldList, NodeAssignStmt},
		[]string{
			"Variables, constants, struct fields, parameters, and results of type time.Duration or *time.Duration are checked when they are declared; the suffixes are Staticcheck's: Sec, Secs, Seconds, Msec, Msecs, Milli, Millis, Milliseconds, Usec, Usecs, Microseconds, MS, and Ms.",
		},
		Example{
			Title: "Name the duration without its unit",
			Incorrect: "var timeoutSecs = 30 * time.Second",
			Correct: "var timeout = 30 * time.Second",
		},
	)
}

func (durationUnitSuffixRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("duration-unit-suffix requires type information")
	}
	names := make([]*ast.Ident, 0)
	switch current := node.(type) {
	case *ast.ValueSpec:
		names = current.Names
	case *ast.FieldList:
		for _, field := range current.List {
			names = append(names, field.Names...)
		}
	case *ast.AssignStmt:
		if current.Tok != token.DEFINE {
			return nil, nil
		}
		for _, target := range current.Lhs {
			if name, ok := target.(*ast.Ident); ok {
				names = append(names, name)
			}
		}
	default:
		return nil, fmt.Errorf("duration-unit-suffix requires a declaration")
	}
	findings := make([]Finding, 0)
	for _, name := range names {
		object := ctx.Info().Defs[name]
		if object == nil || !durationType(object.Type()) {
			continue
		}
		for _, suffix := range durationUnitSuffixes {
			if !strings.HasSuffix(name.Name, suffix) {
				continue
			}
			range_, err := ctx.Range(name)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "duration-unit-suffix",
					Message: fmt.Sprintf(
						"%s is of type %s; don't use unit-specific suffix %q",
						name.Name,
						types.TypeString(object.Type(), nil),
						suffix,
					),
					Range: range_,
					Help: "drop the unit from the name; the time.Duration type carries it",
				},
			)
			break
		}
	}
	return findings, nil
}

func durationType(value types.Type) bool {
	value = types.Unalias(value)
	if pointer, ok := value.(*types.Pointer); ok {
		value = types.Unalias(pointer.Elem())
	}
	named, ok := value.(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "time" &&
		named.Obj().Name() == "Duration"
}

// httpStatusNames maps the numeric codes Staticcheck knows to their net/http
// constant names.
var httpStatusNames = map[int64]string{
	100: "StatusContinue",
	101: "StatusSwitchingProtocols",
	102: "StatusProcessing",
	200: "StatusOK",
	201: "StatusCreated",
	202: "StatusAccepted",
	203: "StatusNonAuthoritativeInfo",
	204: "StatusNoContent",
	205: "StatusResetContent",
	206: "StatusPartialContent",
	207: "StatusMultiStatus",
	208: "StatusAlreadyReported",
	226: "StatusIMUsed",
	300: "StatusMultipleChoices",
	301: "StatusMovedPermanently",
	302: "StatusFound",
	303: "StatusSeeOther",
	304: "StatusNotModified",
	305: "StatusUseProxy",
	307: "StatusTemporaryRedirect",
	308: "StatusPermanentRedirect",
	400: "StatusBadRequest",
	401: "StatusUnauthorized",
	402: "StatusPaymentRequired",
	403: "StatusForbidden",
	404: "StatusNotFound",
	405: "StatusMethodNotAllowed",
	406: "StatusNotAcceptable",
	407: "StatusProxyAuthRequired",
	408: "StatusRequestTimeout",
	409: "StatusConflict",
	410: "StatusGone",
	411: "StatusLengthRequired",
	412: "StatusPreconditionFailed",
	413: "StatusRequestEntityTooLarge",
	414: "StatusRequestURITooLong",
	415: "StatusUnsupportedMediaType",
	416: "StatusRequestedRangeNotSatisfiable",
	417: "StatusExpectationFailed",
	418: "StatusTeapot",
	422: "StatusUnprocessableEntity",
	423: "StatusLocked",
	424: "StatusFailedDependency",
	426: "StatusUpgradeRequired",
	428: "StatusPreconditionRequired",
	429: "StatusTooManyRequests",
	431: "StatusRequestHeaderFieldsTooLarge",
	451: "StatusUnavailableForLegalReasons",
	500: "StatusInternalServerError",
	501: "StatusNotImplemented",
	502: "StatusBadGateway",
	503: "StatusServiceUnavailable",
	504: "StatusGatewayTimeout",
	505: "StatusHTTPVersionNotSupported",
	506: "StatusVariantAlsoNegotiates",
	507: "StatusInsufficientStorage",
	508: "StatusLoopDetected",
	510: "StatusNotExtended",
	511: "StatusNetworkAuthenticationRequired",
}

func (httpStatusLiteralRule) Metadata() Metadata {
	metadata := styleMetadata(
		"http-status-literal",
		"detects numeric HTTP status codes passed to net/http helpers",
		"http.Error, http.Redirect, http.StatusText, and http.RedirectHandler take a status code. Writing it as a number such as 422 makes readers look it up; the net/http constant such as http.StatusUnprocessableEntity names it. Staticcheck reports the same convention as ST1013.",
		RequireTypes,
		[]NodeKind{NodeCallExpr},
		[]string{
			"Codes in allowed-codes are not reported; the default, 200, 400, 404, and 500, matches Staticcheck's default http_status_code_whitelist.",
			"Only an integer literal, optionally behind a unary plus, written directly as the status argument is reported, and only for codes that have a net/http constant.",
		},
		Example{
			Title: "Name the status",
			Incorrect: "http.Error(w, \"invalid input\", 422)",
			Correct: "http.Error(w, \"invalid input\", http.StatusUnprocessableEntity)",
		},
	)
	allowedCodesDefault := StringsOption(slices.Clone(defaultAllowedHTTPStatusCodes))
	metadata.Options = []OptionMetadata{
		{
			Name: "allowed-codes",
			Summary: "decimal status codes that may be written as numbers, like Staticcheck's http_status_code_whitelist",
			Kind: OptionStrings,
			Default: &allowedCodesDefault,
		},
	}
	metadata.Fixes = []FixMetadata{
		{
			Name: useHTTPStatusConstantFix,
			Description: "replace the number with the net/http constant",
			Safety: FixSafe,
		},
	}
	return metadata
}

func (httpStatusLiteralRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"http-status-literal requires a call expression and type information",
		)
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "net/http")
	if function == nil {
		return nil, nil
	}
	index := map[string]int{"Error": 2, "Redirect": 3, "StatusText": 0, "RedirectHandler": 1}
	position, ok := index[function.Name()]
	if !ok || position >= len(call.Args) {
		return nil, nil
	}
	argument := ast.Unparen(call.Args[position])
	operand := argument
	if unary, ok := argument.(*ast.UnaryExpr); ok && unary.Op == token.ADD {
		operand = ast.Unparen(unary.X)
	}
	literal, ok := operand.(*ast.BasicLit)
	if !ok || literal.Kind != token.INT {
		return nil, nil
	}
	allowed, found := ctx.StringsOption("allowed-codes")
	if !found {
		return nil, fmt.Errorf("http-status-literal requires the allowed-codes option")
	}
	for _, entry := range allowed {
		if _, err := strconv.ParseInt(entry, 10, 64); err != nil {
			return nil, fmt.Errorf(
				"http-status-literal allowed-codes entry %q is not a decimal status code",
				entry,
			)
		}
	}
	code, exact := constant.Int64Val(ctx.Info().Types[argument].Value)
	name, known := httpStatusNames[code]
	if !exact || !known || slices.Contains(allowed, strconv.FormatInt(code, 10)) {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	qualifier := ""
	if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		identifier, ok := selector.X.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("http-status-literal requires a package qualifier")
		}
		qualifier = identifier.Name + "."
	}
	finding := Finding{
		MessageKey: "http-status-literal",
		Message: fmt.Sprintf(
			"should use constant %s%s instead of numeric literal %d",
			qualifier,
			name,
			code,
		),
		Range: range_,
		Help: "use " + qualifier + name,
	}
	if qualifier == "" {
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: useHTTPStatusConstantFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: range_, NewText: qualifier + name}},
		},
	}
	return []Finding{finding}, nil
}

func (invisibleCharacterLiteralRule) Metadata() Metadata {
	metadata := styleMetadata(
		"invisible-character-literal",
		"detects string literals that contain invisible format or control characters",
		"A zero-width space, a bidirectional override, or a raw control character inside a string literal is invisible or misleading in an editor and in review, so the string is not what it looks like. An escape sequence such as \\u200b shows it. Emoji sequences that use the zero-width joiner, variation selectors, or tag characters are allowed. Staticcheck reports the same convention as ST1018.",
		RequireSyntax,
		[]NodeKind{NodeBasicLit},
		[]string{
			"Tab, newline, and carriage return are allowed; other control characters and Unicode format characters are reported.",
			"A raw string literal is reported without a fix, because an escape sequence has no meaning inside backquotes.",
			"Comments and rune literals are not checked; bidirectional-control-character reports bidirectional controls there.",
		},
		Example{
			Title: "Escape the invisible character",
			Incorrect: "separator := \"\u200b\" // holds an invisible U+200B",
			Correct: "separator := \"\\u200b\"",
		},
	)
	metadata.Fixes = []FixMetadata{
		{
			Name: escapeInvisibleCharacterFix,
			Description: "replace each invisible character with its escape sequence",
			Safety: FixSafe,
		},
	}
	return metadata
}

type invisibleCharacter struct {
	character rune
	offset int
	format bool
}

func (invisibleCharacterLiteralRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	literal, ok := node.(*ast.BasicLit)
	if !ok || ctx == nil {
		return nil, fmt.Errorf(
			"invisible-character-literal requires a literal and a syntax context",
		)
	}
	if literal.Kind != token.STRING {
		return nil, nil
	}
	found := invisibleCharacters(literal.Value)
	if len(found) == 0 {
		return nil, nil
	}
	range_, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	format, control := false, false
	for _, character := range found {
		format = format || character.format
		control = control || !character.format
	}
	kind := map[[2]bool]string{
		{true, false}: "format",
		{false, true}: "control",
		{true, true}: "format and control",
	}[[2]bool{format, control}]
	message := fmt.Sprintf(
		"string literal contains Unicode %s characters, consider using escape sequences instead",
		kind,
	)
	if len(found) == 1 {
		message = fmt.Sprintf(
			"string literal contains the Unicode %s character %U, consider using the %q escape sequence instead",
			kind,
			found[0].character,
			found[0].character,
		)
	}
	finding := Finding{
		MessageKey: "invisible-character-literal",
		Message: message,
		Range: range_,
		Help: "write the character as an escape sequence, or remove it",
	}
	if literal.Value[0] == '`' {
		return []Finding{finding}, nil
	}
	edits := make([]Edit, 0, len(found))
	for _, character := range found {
		escaped := strconv.QuoteRune(character.character)
		start := range_.Start + character.offset
		edits = append(
			edits,
			Edit{
				Range: source.Range{
					Start: start,
					End: start + utf8.RuneLen(character.character),
				},
				NewText: escaped[1:len(escaped) - 1],
			},
		)
	}
	finding.Fixes = []Fix{{Name: escapeInvisibleCharacterFix, Safety: FixSafe, Edits: edits}}
	return []Finding{finding}, nil
}

// invisibleCharacters returns the format and control characters in a
// literal's source text that Staticcheck's ST1018 reports.
func invisibleCharacters(text string) []invisibleCharacter {
	const zeroWidthJoiner = '\u200d'
	found := make([]invisibleCharacter, 0)
	previous := rune(-1)
	for offset, character := range text {
		switch {
		case unicode.Is(unicode.Cf, character):
			allowed := character >= '\U000e0020' && character <= '\U000e007f' ||
				unicode.Is(unicode.Variation_Selector, character) ||
				character == zeroWidthJoiner &&
					(unicode.Is(unicode.S, previous) ||
						unicode.Is(unicode.Variation_Selector, previous)) ||
				strings.ContainsRune(
					"\u0600\u0601\u0602\u0603\u0604\u0605\u0890\u0891\u08e2",
					character,
				)
			if !allowed {
				found = append(
					found,
					invisibleCharacter{
						character: character,
						offset: offset,
						format: true,
					},
				)
			}
		case unicode.Is(unicode.Cc, character) &&
			character != '\n' &&
			character != '\t' &&
			character != '\r':
			found = append(
				found,
				invisibleCharacter{character: character, offset: offset},
			)
		}
		previous = character
	}
	return found
}
