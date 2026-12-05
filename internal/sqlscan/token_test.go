package sqlscan_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/sqlscan"
)

var kindNames = map[sqlscan.TokenKind]string{
	sqlscan.TokenWord: "word",
	sqlscan.TokenQuotedIdentifier: "quoted",
	sqlscan.TokenString: "string",
	sqlscan.TokenDollarString: "dollar",
	sqlscan.TokenNumber: "number",
	sqlscan.TokenParameter: "param",
	sqlscan.TokenNamedParameter: "named",
	sqlscan.TokenOperator: "op",
	sqlscan.TokenLeftParen: "(",
	sqlscan.TokenRightParen: ")",
	sqlscan.TokenLeftBracket: "[",
	sqlscan.TokenRightBracket: "]",
	sqlscan.TokenComma: ",",
	sqlscan.TokenSemicolon: ";",
	sqlscan.TokenDot: ".",
	sqlscan.TokenColon: ":",
	sqlscan.TokenCast: "::",
	sqlscan.TokenLineComment: "line",
	sqlscan.TokenBlockComment: "block",
	sqlscan.TokenOther: "other",
}

func renderTokens(source string) string {
	tokens := sqlscan.Tokenize(source)
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		part := kindNames[token.Kind] + " " + token.Text
		if token.Unterminated {
			part += " (unterminated)"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "\n")
}

func TestTokenize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		source string
		want string
	}{
		{"empty", " \t\n\r\f\v", ""},
		{"line comment", "a -- note\nb", "word a\nline -- note\nword b"},
		{"line comment at end", "a --", "word a\nline --"},
		{
			"nested block comment",
			"a /* x /* y */ z */ b",
			"word a\nblock /* x /* y */ z */\nword b",
		},
		{"unterminated block comment", "/* x /* y */", "block /* x /* y */ (unterminated)"},
		{"string", "'it''s'", "string 'it''s'"},
		{"unterminated string", "'abc", "string 'abc (unterminated)"},
		{"standard string keeps backslash", `'a\' b`, `string 'a\'` + "\nword b"},
		{"escape string", `E'a\'b' e'\\'`, `string E'a\'b'` + "\n" + `string e'\\'`},
		{"escape string ends in backslash", `E'\`, `string E'\ (unterminated)`},
		{
			"bit and national strings",
			"B'101' x'1F' N'n'",
			"string B'101'\nstring x'1F'\nstring N'n'",
		},
		{
			"unicode string and identifier",
			`U&'d\0061' u&"x"`,
			`string U&'d\0061'` + "\n" + `quoted u&"x"`,
		},
		{"prefix letters as words", "e b u x n", "word e\nword b\nword u\nword x\nword n"},
		{
			"quoted identifier",
			`"a""b" "c`,
			`quoted "a""b"` + "\n" + `quoted "c (unterminated)`,
		},
		{
			"dollar strings",
			"$$a;b$$ $tag$x$y$tag$ $t1$z$t1$",
			"dollar $$a;b$$\ndollar $tag$x$y$tag$\ndollar $t1$z$t1$",
		},
		{"unterminated dollar string", "$tag$abc", "dollar $tag$abc (unterminated)"},
		{"parameters", "$1 $23", "param $1\nparam $23"},
		{"lone dollar", "$ $a b", "other $\nother $\nword a\nword b"},
		{"dollar inside identifier", "a$b", "word a$b"},
		{"named parameters", "@name @_x1", "named @name\nnamed @_x1"},
		{
			"at operators",
			"@ @> a<@b @@ x",
			"op @\nop @>\nword a\nop <@\nword b\nop @@\nword x",
		},
		{
			"numbers",
			"1 1.5 .5 1. 1e10 1E-3 1e+2 1e 0x1F 0O17 0b101 1_000",
			"number 1\nnumber 1.5\nnumber .5\nnumber 1.\nnumber 1e10\nnumber 1E-3\nnumber 1e+2\nnumber 1\nword e\nnumber 0x1F\nnumber 0O17\nnumber 0b101\nnumber 1_000",
		},
		{"operators", "<> != || ~* ->> #-", "op <>\nop !=\nop ||\nop ~*\nop ->>\nop #-"},
		{"trailing minus splits", "*-1 =- @-", "op *\nop -\nnumber 1\nop =\nop -\nop @-"},
		{
			"operator stops before comment",
			"a+--c\n=/*d*/b",
			"word a\nop +\nline --c\nop =\nblock /*d*/\nword b",
		},
		{
			"punctuation",
			"( ) [ ] , ; . : :: { \\",
			"( (\n) )\n[ [\n] ]\n, ,\n; ;\n. .\n: :\n:: ::\nother {\nother \\",
		},
		{"multibyte identifier", "ärger_1", "word ärger_1"},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if got := renderTokens(test.source); got != test.want {
					t.Fatalf(
						"Tokenize(%q) =\n%s\nwant\n%s",
						test.source,
						got,
						test.want,
					)
				}
			},
		)
	}
}

func TestTokenHelpers(t *testing.T) {
	t.Parallel()

	tokens := sqlscan.Tokenize(`select "SELECT" -- c`)
	if !tokens[0].Is("SELECT") || tokens[1].Is("SELECT") || tokens[0].Is("FROM") {
		t.Fatalf("Is mismatch for %#v", tokens[:2])
	}
	if tokens[0].Comment() || !tokens[2].Comment() {
		t.Fatalf("Comment mismatch for %#v", tokens)
	}
	if tokens[1].Start != 7 || tokens[1].End != 15 {
		t.Fatalf("offsets = %d..%d", tokens[1].Start, tokens[1].End)
	}
}

func TestNormalize(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"MyTable": "mytable",
		`"MyTable"`: "MyTable",
		`"a""b"`: `a"b`,
		`U&"x"`: "x",
		`"open`: "open",
		`""`: "",
		`U&"d\0061t\+000061"`: "data",
		`U&"a\\b"`: `a\b`,
		`U&"\zz12"`: `\zz12`,
		`U&"\00"`: `\00`,
		`U&"\+110000"`: `\+110000`,
		`U&"a\"`: `a\`,
	}
	for source, want := range tests {
		token := sqlscan.Tokenize(source)[0]
		if got := sqlscan.Normalize(token); got != want {
			t.Errorf("Normalize(%s) = %q, want %q", source, got, want)
		}
	}
}
