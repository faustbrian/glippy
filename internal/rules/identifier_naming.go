package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// defaultInitialisms is Staticcheck's default initialisms list.
var defaultInitialisms = []string{
	"ACL",
	"API",
	"ASCII",
	"CPU",
	"CSS",
	"DNS",
	"EOF",
	"GUID",
	"HTML",
	"HTTP",
	"HTTPS",
	"ID",
	"IP",
	"JSON",
	"QPS",
	"RAM",
	"RPC",
	"SLA",
	"SMTP",
	"SQL",
	"SSH",
	"TCP",
	"TLS",
	"TTL",
	"UDP",
	"UI",
	"GID",
	"UID",
	"UUID",
	"URI",
	"URL",
	"UTF8",
	"VM",
	"XML",
	"XMPP",
	"XSRF",
	"XSS",
	"SIP",
	"RTP",
	"AMQP",
	"DB",
	"TS",
}

// identifierNamingExceptions are names that must match the standard library.
var identifierNamingExceptions = map[string]bool{
	"LastInsertId": true, // database/sql.Result
	"kWh": true,
}

type identifierNamingRule struct{}

// NewIdentifierNamingRule constructs the restriction rule for names with
// underscores, ALL_CAPS, or initialisms in the wrong case.
func NewIdentifierNamingRule() Rule {
	return identifierNamingRule{}
}

func (identifierNamingRule) Metadata() Metadata {
	initialismsDefault := StringsOption(slices.Clone(defaultInitialisms))
	return Metadata{
		ID: "identifier-naming",
		Summary: "detects names with underscores, ALL_CAPS, or miscased initialisms",
		Documentation: "Effective Go and Go Code Review Comments name things in MixedCaps: no underscores, no ALL_CAPS constants, lower-case package names, and initialisms such as ID, URL or HTTP in one case, as in userID or ServeHTTP. This restriction rule reports declared names that break those conventions and suggests the conventional spelling: package names, functions and methods, their parameters and results, variables declared with var or :=, range variables, constants, types, struct fields, and interface method parameters and results. The initialisms option lists the words kept in one case; its default matches Staticcheck's. Staticcheck reports the same convention as ST1003, which it leaves off by default.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{
			NodeFile,
			NodeAssignStmt,
			NodeFuncDecl,
			NodeGenDecl,
			NodeInterfaceType,
			NodeRangeStmt,
			NodeStructType,
		},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "initialisms",
				Summary: "upper-case words kept in one case, like Staticcheck's initialisms",
				Kind: OptionStrings,
				Default: &initialismsDefault,
			},
		},
		KnownLimitations: []string{
			"Functions marked //export with their own name, or //go:linkname, functions without a body, interface method names, and Test, Benchmark, Example and Fuzz functions in test files are not checked, because other code dictates them, as in Staticcheck.",
			"LastInsertId and kWh are always accepted because database/sql and unit names dictate them.",
			"A word counts as an initialism only when it is upper-cased exactly as listed in initialisms; mixed-case brands such as iOS need a suppression.",
			"Names used but not declared, such as fields of composite literals or labels, are not checked.",
			"Generated files are excluded.",
			"No fix is offered because renaming an exported name breaks its callers.",
		},
		Examples: []Example{
			{
				Title: "Use MixedCaps and keep initialisms in one case",
				Incorrect: "var user_id int\nfunc parseUrl(raw string) {}",
				Correct: "var userID int\nfunc parseURL(raw string) {}",
			},
		},
	}
}

func (identifierNamingRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("identifier-naming requires a source context")
	}
	list, found := ctx.StringsOption("initialisms")
	if !found {
		return nil, fmt.Errorf("identifier-naming requires the initialisms option")
	}
	checker := identifierNamingChecker{
		ctx: ctx,
		initialisms: make(map[string]bool, len(list)),
		findings: make([]Finding, 0),
	}
	for _, word := range list {
		checker.initialisms[word] = true
	}
	inTest := strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go")
	switch node := node.(type) {
	case *ast.File:
		checker.packageName(node.Name)
	case *ast.AssignStmt:
		if node.Tok == token.DEFINE {
			for _, expression := range node.Lhs {
				if identifier, ok := expression.(*ast.Ident); ok {
					checker.check(identifier, "var")
				}
			}
		}
	case *ast.FuncDecl:
		checker.function(node, inTest)
	case *ast.GenDecl:
		checker.declaration(node)
	case *ast.InterfaceType:
		for _, method := range node.Methods.List {
			if signature, ok := method.Type.(*ast.FuncType); ok {
				checker.fields(signature.Params, "interface method parameter")
				checker.fields(signature.Results, "interface method result")
			}
		}
	case *ast.RangeStmt:
		if node.Tok == token.DEFINE {
			if identifier, ok := node.Key.(*ast.Ident); ok {
				checker.check(identifier, "range var")
			}
			if identifier, ok := node.Value.(*ast.Ident); ok {
				checker.check(identifier, "range var")
			}
		}
	case *ast.StructType:
		checker.fields(node.Fields, "struct field")
	default:
		return nil, fmt.Errorf("identifier-naming does not handle %T", node)
	}
	if checker.err != nil {
		return nil, checker.err
	}
	return checker.findings, nil
}

type identifierNamingChecker struct {
	ctx *Context
	initialisms map[string]bool
	findings []Finding
	err error
}

func (c *identifierNamingChecker) report(identifier *ast.Ident, key, message, help string) {
	if c.err != nil {
		return
	}
	range_, err := c.ctx.Range(identifier)
	if err != nil {
		c.err = err
		return
	}
	c.findings = append(
		c.findings,
		Finding{MessageKey: key, Message: message, Range: range_, Help: help},
	)
}

func (c *identifierNamingChecker) packageName(name *ast.Ident) {
	if !strings.HasSuffix(name.Name, "_test") && strings.Contains(name.Name, "_") {
		c.report(
			name,
			"identifier-naming-package-underscore",
			"should not use underscores in package names",
			"name the package with one short lower-case word",
		)
	}
	if strings.IndexFunc(name.Name, unicode.IsUpper) != -1 {
		lower := strings.ToLower(name.Name)
		c.report(
			name,
			"identifier-naming-package-case",
			fmt.Sprintf(
				"should not use MixedCaps in package name; %s should be %s",
				name.Name,
				lower,
			),
			fmt.Sprintf("rename the package to %s", lower),
		)
	}
}

func (c *identifierNamingChecker) function(declaration *ast.FuncDecl, inTest bool) {
	// A function without a body is implemented in assembly or linked in, where
	// these conventions do not apply.
	if declaration.Body == nil {
		return
	}
	name := declaration.Name.Name
	if inTest &&
		(strings.HasPrefix(name, "Example") ||
			strings.HasPrefix(name, "Test") ||
			strings.HasPrefix(name, "Benchmark") ||
			strings.HasPrefix(name, "Fuzz")) {
		return
	}
	thing := "func"
	if declaration.Recv != nil {
		thing = "method"
	}
	if !technicallyExported(declaration) {
		c.check(declaration.Name, thing)
	}
	c.fields(declaration.Type.Params, thing + " parameter")
	c.fields(declaration.Type.Results, thing + " result")
}

func (c *identifierNamingChecker) declaration(declaration *ast.GenDecl) {
	var thing string
	switch declaration.Tok {
	case token.CONST:
		thing = "const"
	case token.TYPE:
		thing = "type"
	case token.VAR:
		thing = "var"
	default:
		return
	}
	for _, spec := range declaration.Specs {
		switch spec := spec.(type) {
		case *ast.TypeSpec:
			c.check(spec.Name, thing)
		case *ast.ValueSpec:
			for _, identifier := range spec.Names {
				c.check(identifier, thing)
			}
		}
	}
}

func (c *identifierNamingChecker) fields(list *ast.FieldList, thing string) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		for _, identifier := range field.Names {
			c.check(identifier, thing)
		}
	}
}

func (c *identifierNamingChecker) check(identifier *ast.Ident, thing string) {
	name := identifier.Name
	if name == "_" || identifierNamingExceptions[name] {
		return
	}
	if len(name) >= 5 && allCapsName(name) && strings.Contains(name, "_") {
		c.report(
			identifier,
			"identifier-naming-all-caps",
			"should not use ALL_CAPS in Go names; use CamelCase instead",
			"rename it in MixedCaps, such as MaxRetries for MAX_RETRIES",
		)
		return
	}
	should := conventionalName(name, c.initialisms)
	if name == should {
		return
	}
	help := fmt.Sprintf("rename %s to %s", name, should)
	if len(name) > 2 && strings.Contains(name[1:len(name) - 1], "_") {
		c.report(
			identifier,
			"identifier-naming-underscore",
			fmt.Sprintf(
				"should not use underscores in Go names; %s %s should be %s",
				thing,
				name,
				should,
			),
			help,
		)
		return
	}
	c.report(
		identifier,
		"identifier-naming-case",
		fmt.Sprintf("%s %s should be %s", thing, name, should),
		help,
	)
}

// allCapsName reports whether name has an upper-case letter and only
// upper-case letters, digits and underscores.
func allCapsName(name string) bool {
	upper := false
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			upper = true
		}
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return upper
}

// conventionalName returns name with underscores removed between words,
// each later word capitalised, and initialisms in one case. It follows
// Staticcheck's lintName, which it took from golint.
func conventionalName(name string, initialisms map[string]bool) string {
	if strings.IndexFunc(
		name,
		func(r rune) bool {
			return !unicode.IsLower(r)
		},
	) ==
		-1 {
		return name
	}
	runes := []rune(name)
	start, index := 0, 0
	for index + 1 <= len(runes) {
		endOfWord := false
		if index + 1 == len(runes) {
			endOfWord = true
		} else if runes[index + 1] == '_' && index + 1 != len(runes) - 1 {
			// Drop the run of underscores, keeping one between two digits.
			endOfWord = true
			count := 1
			for index + count + 1 < len(runes) && runes[index + count + 1] == '_' {
				count++
			}
			if index + count + 1 < len(runes) &&
				unicode.IsDigit(runes[index]) &&
				unicode.IsDigit(runes[index + count + 1]) {
				count--
			}
			copy(runes[index + 1:], runes[index + count + 1:])
			runes = runes[:len(runes) - count]
		} else if unicode.IsLower(runes[index]) && !unicode.IsLower(runes[index + 1]) {
			endOfWord = true
		}
		index++
		if !endOfWord {
			continue
		}
		word := string(runes[start:index])
		if upper := strings.ToUpper(word); initialisms[upper] {
			if start == 0 && unicode.IsLower(runes[start]) {
				upper = strings.ToLower(upper)
			}
			copy(runes[start:], []rune(upper))
		} else if start > 0 && strings.ToLower(word) == word {
			runes[start] = unicode.ToUpper(runes[start])
		}
		start = index
	}
	return string(runes)
}

// technicallyExported reports whether a function is exported to C with
// //export or linked with //go:linkname, which fixes its name.
func technicallyExported(declaration *ast.FuncDecl) bool {
	if declaration.Recv != nil || declaration.Doc == nil {
		return false
	}
	const export = "//export "
	const linkname = "//go:linkname "
	for _, comment := range declaration.Doc.List {
		if comment.Text == export + declaration.Name.Name ||
			strings.HasPrefix(comment.Text, linkname) {
			return true
		}
	}
	return false
}
