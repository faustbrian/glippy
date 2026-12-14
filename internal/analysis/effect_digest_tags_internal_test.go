package analysis

import (
	"encoding/binary"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestNilabilityAndHTTPBodyDigestsDiffer builds a nilability fact and an
// HTTP body effect whose digest sections were byte-identical while both
// sets wrote tag 21 (DEVELOP-7527): the body's state byte and identity
// length line up with the fact's identity length, and the body's identity
// and result index with the fact's identity, length and encoding.
func TestNilabilityAndHTTPBodyDigestsDiffer(t *testing.T) {
	t.Parallel()

	var encoded []byte
	for params := 1; len(encoded) < 256; params++ {
		fact, err := nilability.NewFact(
			nilability.Summary{Params: make([]nilability.Param, params)},
		)
		if err != nil {
			t.Fatal(err)
		}
		if encoded, err = fact.MarshalBinary(); err != nil {
			t.Fatal(err)
		}
	}
	if len(encoded) > 511 {
		t.Fatalf("encoding of %d bytes cannot align", len(encoded))
	}
	fact := nilability.FunctionNilability{}
	if err := fact.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	nilable := newNativeEffectFacts()
	nilable.nilability[string([]byte{byte(len(encoded) - 256)})] = fact

	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(encoded)))
	identity := string(length[:]) + string(encoded[:len(encoded) - 8])
	index := int(binary.BigEndian.Uint64(encoded[len(encoded) - 8:]))
	bodies := newNativeEffectFacts()
	bodies.httpBodies[identity] = map[int]rules.HTTPBodyEffect{index: 0}

	if nilable.digest() == bodies.digest() {
		t.Fatal("a nilability fact and an HTTP body effect share a digest")
	}
}

// TestEffectDigestTagsAreDistinct requires every native effect digest tag
// to be a constant of one effectDigestTag block with its own value, every
// tag write to name such a constant, and no function that writes a tag to
// write a byte literal beside it, so no set can reuse another's tag.
func TestEffectDigestTagsAreDistinct(t *testing.T) {
	t.Parallel()

	files := parseAnalysisSources(t)
	problems, tags := effectDigestTagProblems(files)
	for _, problem := range problems {
		t.Error(problem)
	}
	if len(tags) == 0 {
		t.Fatal("no effectDigestTag constants found")
	}
	if tags["effectDigestTagNilability"] == tags["effectDigestTagHTTPBody"] {
		t.Error("nilability facts and HTTP bodies share a tag")
	}
}

// TestEffectDigestTagProblemsRejectsCollisions shows the checks fail on
// each way a set could reuse or bypass a tag.
func TestEffectDigestTagProblemsRejectsCollisions(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"duplicate value": `package analysis
const (
	effectDigestTagA effectDigestTag = 1
	effectDigestTagB effectDigestTag = 1
)`,
		"second block": `package analysis
const effectDigestTagA effectDigestTag = 1
const effectDigestTagB effectDigestTag = 2`,
		"untyped member": `package analysis
const (
	effectDigestTagA effectDigestTag = 1
	effectDigestTagB = 2
)`,
		"computed value": `package analysis
const (
	effectDigestTagA effectDigestTag = 1
	effectDigestTagB effectDigestTag = effectDigestTagA + 1
)`,
		"implicit value": `package analysis
const (
	effectDigestTagA effectDigestTag = 1
	effectDigestTagB
)`,
		"untyped parameter": `package analysis
const effectDigestTagA effectDigestTag = 1
func f(tag byte) { writeEffectDigestTag(nil, tag) }`,
		"literal tag": `package analysis
const effectDigestTagA effectDigestTag = 1
func f() { writeEffectDigestTag(nil, 2) }`,
		"literal indexes tag": `package analysis
const effectDigestTagA effectDigestTag = 1
func f() { writeResultIndexes(nil, nil, 2, nil) }`,
		"raw byte beside an identity": `package analysis
const effectDigestTagA effectDigestTag = 1
func f(digest interface{ Write([]byte) (int, error) }) {
	_, _ = digest.Write([]byte{31})
	writeEffectIdentity(digest, nil, "identity")
}`,
		"tag conversion": `package analysis
const effectDigestTagA effectDigestTag = 1
var extra = effectDigestTagA + effectDigestTag(30)`,
		"literal to another tag parameter": `package analysis
const effectDigestTagA effectDigestTag = 1
func writeOther(digest any, first, second effectDigestTag) {}
func f() { writeOther(nil, effectDigestTagA, 31) }`,
		"raw byte beside a tag": `package analysis
const effectDigestTagA effectDigestTag = 1
func f(digest interface{ Write([]byte) (int, error) }) {
	writeEffectDigestTag(digest, effectDigestTagA)
	_, _ = digest.Write([]byte{31})
}`,
	}
	// The prelude declares the helpers as the package does.
	prelude := parseTagCase(
		t,
		`package analysis
type effectDigestTag byte
func writeEffectDigestTag(digest any, tag effectDigestTag) {}
func writeResultIndexes(digest any, buffer []byte, tag effectDigestTag, facts any) {}
func writeEffectIdentity(digest any, scratch []byte, identity string) {}`,
	)
	valid := parseTagCase(
		t,
		`package analysis
const effectDigestTagA effectDigestTag = 1
func f(digest interface{ Write([]byte) (int, error) }) {
	writeEffectDigestTag(digest, effectDigestTagA)
	writeResultIndexes(digest, nil, effectDigestTagA, nil)
	writeEffectIdentity(digest, nil, "identity")
}`,
	)
	if problems, _ := effectDigestTagProblems([]*ast.File{prelude, valid}); len(problems) > 0 {
		t.Errorf("valid tag writes reported %q", problems)
	}
	for name, source := range cases {
		file := parseTagCase(t, source)
		if problems, _ := effectDigestTagProblems([]*ast.File{prelude, file});
			len(problems) == 0 {
			t.Errorf("%s: no problem reported", name)
		}
	}
}

func parseTagCase(t *testing.T, source string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "case.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func parseAnalysisSources(t *testing.T) []*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files := make([]*ast.File, 0, len(names))
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	return files
}

// effectDigestTagProblems returns every violation of the tag rules in
// files and the value of each tag constant.
func effectDigestTagProblems(files []*ast.File) ([]string, map[string]uint64) {
	var problems []string
	tags := make(map[string]uint64)
	owners := make(map[uint64]string)
	blocks := 0
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST || !declaresEffectDigestTag(general) {
				continue
			}
			blocks++
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				name := value.Names[0].Name
				typed, _ := value.Type.(*ast.Ident)
				var literal *ast.BasicLit
				if len(value.Values) == 1 {
					literal, _ = ast.Unparen(value.Values[0]).(*ast.BasicLit)
				}
				if len(value.Names) != 1 ||
					nameOf(typed) != "effectDigestTag" ||
					literal == nil ||
					literal.Kind != token.INT {
					problems = append(
						problems,
						name + " is not a typed integer literal tag",
					)
					continue
				}
				number, _ := constant.Uint64Val(
					constant.MakeFromLiteral(literal.Value, token.INT, 0),
				)
				if owner, taken := owners[number]; taken {
					problems = append(
						problems,
						name + " reuses the tag of " + owner,
					)
				}
				owners[number] = name
				tags[name] = number
			}
		}
	}
	if blocks > 1 {
		problems = append(problems, "effectDigestTag constants span several blocks")
	}
	taking := make(map[string][]int)
	for _, file := range files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if ok && nameOf(identifierOf(call.Fun)) == "effectDigestTag" {
					problems = append(
						problems,
						"a value is converted to effectDigestTag",
					)
				}
				return true
			},
		)
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok {
				if indexes := tagParameters(function); len(indexes) > 0 {
					taking[function.Name.Name] = indexes
				}
			}
		}
	}
	for _, file := range files {
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			problems = append(problems, functionTagProblems(function, tags, taking)...)
		}
	}
	return problems, tags
}

// tagParameters returns the positions of function's effectDigestTag
// parameters.
func tagParameters(function *ast.FuncDecl) []int {
	var indexes []int
	position := 0
	for _, field := range function.Type.Params.List {
		count := max(len(field.Names), 1)
		if nameOf(identifierOf(field.Type)) == "effectDigestTag" {
			for offset := range count {
				indexes = append(indexes, position + offset)
			}
		}
		position += count
	}
	return indexes
}

func declaresEffectDigestTag(declaration *ast.GenDecl) bool {
	for _, spec := range declaration.Specs {
		for _, name := range spec.(*ast.ValueSpec).Names {
			if strings.HasPrefix(name.Name, "effectDigestTag") {
				return true
			}
		}
	}
	return false
}

// functionTagProblems reports a tag argument that names no tag constant
// and, in a function writing a tag or an identity, any byte slice literal
// holding a literal.
func functionTagProblems(
	function *ast.FuncDecl,
	tags map[string]uint64,
	taking map[string][]int,
) []string {
	var problems []string
	// A tag parameter only forwards a constant its callers pass.
	parameters := make(map[string]bool)
	for _, field := range function.Type.Params.List {
		if nameOf(identifierOf(field.Type)) == "effectDigestTag" {
			for _, name := range field.Names {
				parameters[name.Name] = true
			}
		}
	}
	writesTag := false
	ast.Inspect(
		function.Body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			callee := nameOf(identifierOf(call.Fun))
			if callee == "writeEffectIdentity" {
				writesTag = true
			}
			for _, index := range taking[callee] {
				writesTag = true
				name := nameOf(identifierOf(call.Args[index]))
				if _, constant := tags[name]; !constant && !parameters[name] {
					problems = append(
						problems,
						function.Name.Name +
							" passes a tag that is no tag constant",
					)
				}
			}
			return true
		},
	)
	if !writesTag {
		return problems
	}
	ast.Inspect(
		function.Body,
		func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			for _, element := range literal.Elts {
				if _, raw := element.(*ast.BasicLit); raw {
					problems = append(
						problems,
						function.Name.Name +
							" writes a literal byte beside a tag",
					)
				}
			}
			return true
		},
	)
	return problems
}

func nameOf(identifier *ast.Ident) string {
	if identifier == nil {
		return ""
	}
	return identifier.Name
}

// TestEveryEffectFactSetHasItsOwnDigest gives each fact set one record with
// the same identity and requires every digest to differ from the empty one
// and from each other set's.
func TestEveryEffectFactSetHasItsOwnDigest(t *testing.T) {
	t.Parallel()

	fact, err := nilability.NewFact(nilability.Summary{})
	if err != nil {
		t.Fatal(err)
	}
	const id = "example.com/dep\x00F"
	sets := map[string]func(
		*nativeEffectFacts,
	){
		"noReturns": func(f *nativeEffectFacts) {
			f.noReturns[id] = struct{}{}
		},
		"testingSkips": func(f *nativeEffectFacts) {
			f.testingSkips[id] = struct{}{}
		},
		"testingFailures": func(f *nativeEffectFacts) {
			f.testingFailures[id] = struct{}{}
		},
		"processExits": func(f *nativeEffectFacts) {
			f.processExits[id] = struct{}{}
		},
		"parameters": func(f *nativeEffectFacts) {
			f.parameters[id] = map[int]rules.ParameterEffectSummary{0: {Known: true}}
		},
		"receivers": func(f *nativeEffectFacts) {
			f.receivers[id] = rules.ParameterEffectSummary{Known: true, Rebound: true}
		},
		"writerBorrows": func(f *nativeEffectFacts) {
			f.writerBorrows[id] = map[int]struct{}{0: {}}
		},
		"noOpCloses": func(f *nativeEffectFacts) {
			f.noOpCloses[id] = struct{}{}
		},
		"returns": func(f *nativeEffectFacts) {
			f.returns[id] = map[returnStateKey]rules.ReturnStateSummary{{}: {}}
		},
		"results": func(f *nativeEffectFacts) {
			f.results[id] = map[int]rules.NilState{0: 0}
		},
		"mustUse": func(f *nativeEffectFacts) {
			f.mustUse[id] = map[int]struct{}{0: {}}
		},
		"blocking": func(f *nativeEffectFacts) {
			f.blocking[id] = struct{}{}
		},
		"aliases": func(f *nativeEffectFacts) {
			f.aliases[id] = map[returnAliasKey]struct{}{{}: {}}
		},
		"cleanupManaged": func(f *nativeEffectFacts) {
			f.cleanupManaged[id] = map[int]struct{}{0: {}}
		},
		"receiverCopies": func(f *nativeEffectFacts) {
			f.receiverCopies[id] = map[int]struct{}{0: {}}
		},
		"httpResponses": func(f *nativeEffectFacts) {
			f.httpResponses[id] = map[int]struct{}{0: {}}
		},
		"httpBodies": func(f *nativeEffectFacts) {
			f.httpBodies[id] = map[int]rules.HTTPBodyEffect{0: 0}
		},
		"execCommands": func(f *nativeEffectFacts) {
			f.execCommands[id] = struct{}{}
		},
		"recoverers": func(f *nativeEffectFacts) {
			f.recoverers[id] = struct{}{}
		},
		"recovererFactories": func(f *nativeEffectFacts) {
			f.recovererFactories[id] = struct{}{}
		},
		"pure": func(f *nativeEffectFacts) {
			f.pure[id] = struct{}{}
		},
		"typedness": func(f *nativeEffectFacts) {
			f.typedness[id] = rules.TypednessSummary{Trivial: true}
		},
		"nilability": func(f *nativeEffectFacts) {
			f.nilability[id] = fact
		},
		"globalStates": func(f *nativeEffectFacts) {
			f.globalStates = map[string]nilability.State{id: nilability.NonNil}
		},
		"foreignWrittenGlobals": func(f *nativeEffectFacts) {
			f.foreignWrittenGlobals = map[string]bool{id: true}
		},
	}
	owners := map[cache.Digest]string{newNativeEffectFacts().digest(): "no facts"}
	for name, add := range sets {
		facts := newNativeEffectFacts()
		add(facts)
		digest := facts.digest()
		if owner, taken := owners[digest]; taken {
			t.Errorf("%s has the digest of %s", name, owner)
		}
		owners[digest] = name
	}
}
