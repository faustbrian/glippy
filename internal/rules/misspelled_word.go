package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	misspelledWordID = "misspelled-word"
	correctSpellingFix = "correct-spelling"
	correctStringSpellingFix = "correct-string-spelling"
)

var (
	misspellWord = regexp.MustCompile(`[a-zA-Z0-9']+`)
	misspellURL = regexp.MustCompile(`(?i)(https?|ftp)://(-\.)?([^\s/?.#]+\.?)+(/\S*)?`)
	misspellEmail = regexp.MustCompile(
		`[[:alnum:]_.%+-]+@[[:alnum:]-.]+\.[[:alpha:]]{2,6}[^[:alpha:]]`,
	)
	misspellHost = regexp.MustCompile(`([[:alnum:]-]+\.)+[[:alpha:]]{2,63}`)
	// misspellEscape matches an escaped backslash before a backslash escape
	// such as \n, so the letters after \\ stay a word.
	misspellEscape = regexp.MustCompile(`\\\\|\\[[:lower:]]`)
	misspellCorrections = sync.OnceValue(
		func() map[string]string {
			corrections := make(map[string]string, len(misspellDictionary) / 2)
			for index := 0; index < len(misspellDictionary); index += 2 {
				corrections[misspellDictionary[index]] = misspellDictionary[index +
					1]
			}
			return corrections
		},
	)
)

type misspelledWordRule struct{}

// NewMisspelledWordRule constructs the rule for commonly misspelled English
// words in comments and string literals.
func NewMisspelledWordRule() Rule {
	return misspelledWordRule{}
}

func (misspelledWordRule) Metadata() Metadata {
	identifiersDefault := BooleanOption(false)
	return Metadata{
		ID: misspelledWordID,
		Summary: "detects commonly misspelled English words in comments and string literals",
		Documentation: "A misspelled word in a doc comment shows up in go doc and in every editor tooltip, and one in a message or a log line reaches users and makes searching for the text fail. The rule reports words in comments and string literals that appear in the main word list of misspell v0.8.0, the list golangci-lint's misspell linter uses by default, and suggests the correction in the word's case. Like misspell it looks at whole words, skips words in mixed case such as identifiers written in prose, and blanks out URLs, e-mail addresses, file paths, lower-case host names and backslash escapes before splitting the text into words.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: correctSpellingFix,
				Description: "replace the word in a comment with its correction",
				Safety: FixSafe,
			},
			{
				Name: correctStringSpellingFix,
				Description: "replace the word in a string literal with its correction",
				Safety: FixSuggestion,
			},
		},
		Options: []OptionMetadata{
			{
				Name: "identifiers",
				Summary: "also report misspelled words in identifiers, without a fix, as golangci-lint's default mode does",
				Kind: OptionBoolean,
				Default: &identifiersDefault,
			},
		},
		KnownLimitations: []string{
			"Only misspell's main list is used; its American and British locale lists, extra words and ignore rules are not ported.",
			"Identifiers are checked only with the identifiers option, which matches golangci-lint's default mode of scanning the whole file as text. Their findings carry no fix, because renaming an identifier is a refactoring its references in other files must follow; each occurrence is reported, and mixed-case names such as camelCase ones are skipped, as in misspell.",
			"The fix in a string literal, correct-string-spelling, is a suggestion, because the string may be data, such as a stored key or a protocol value, that other code matches exactly.",
		},
		Examples: []Example{
			{
				Title: "Correct the spelling",
				Incorrect: "// Recieve reads the next message.",
				Correct: "// Receive reads the next message.",
			},
		},
	}
}

func (misspelledWordRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires a file and source context", misspelledWordID)
	}
	identifiers, found := ctx.BooleanOption("identifiers")
	if !found {
		return nil, fmt.Errorf("%s requires the identifiers option", misspelledWordID)
	}
	findings := make([]Finding, 0)
	for _, group := range file.Comments {
		for _, comment := range group.List {
			range_, err := ctx.PositionRange(comment.Pos(), comment.End())
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				misspelledWords(
					comment.Text,
					range_.Start,
					correctSpellingFix,
					FixSafe,
				)...,
			)
		}
	}
	var err error
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok && identifiers && err == nil {
				var range_ source.Range
				range_, err = ctx.Range(identifier)
				if err != nil {
					return false
				}
				for _, finding := range
					misspelledWords(identifier.Name, range_.Start, "", "") {
					finding.Fixes = nil
					finding.Help = "rename it and its uses to " +
						strings.TrimPrefix(finding.Help, "write ")
					findings = append(findings, finding)
				}
				return false
			}
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || err != nil {
				return err == nil
			}
			var range_ source.Range
			range_, err = ctx.Range(literal)
			if err == nil {
				findings = append(
					findings,
					misspelledWords(
						literal.Value,
						range_.Start,
						correctStringSpellingFix,
						FixSuggestion,
					)...,
				)
			}
			return false
		},
	)
	if err != nil {
		return nil, err
	}
	return findings, nil
}

// misspelledWords reports the misspelled words of text, which starts at
// offset in the source.
func misspelledWords(text string, offset int, fixName string, safety FixSafety) []Finding {
	var findings []Finding
	redacted := withoutMisspellNonWords(text)
	for _, bounds := range misspellWord.FindAllStringIndex(redacted, -1) {
		word := text[bounds[0]:bounds[1]]
		correction, found := misspellCorrections()[strings.ToLower(word)]
		if !found {
			continue
		}
		correction, cased := matchWordCase(word, correction)
		if !cased {
			continue
		}
		range_ := source.Range{Start: offset + bounds[0], End: offset + bounds[1]}
		findings = append(
			findings,
			Finding{
				MessageKey: misspelledWordID,
				Message: fmt.Sprintf(
					"`%s` is a misspelling of `%s`",
					word,
					correction,
				),
				Range: range_,
				Help: "write `" + correction + "`",
				Fixes: []Fix{
					{
						Name: fixName,
						Safety: safety,
						Edits: []Edit{{Range: range_, NewText: correction}},
					},
				},
			},
		)
	}
	return findings
}

// matchWordCase writes a lower-case correction in the case of word: lower
// case, upper case, or upper case followed by lower case. It reports false
// for any other mix, which is likely an identifier.
func matchWordCase(word, correction string) (string, bool) {
	upper, lower := 0, 0
	for _, character := range word {
		switch {
		case 'a' <= character && character <= 'z':
			lower++
		case 'A' <= character && character <= 'Z':
			upper++
		}
	}
	switch {
	case upper == 0:
		return correction, true
	case lower == 0:
		return strings.ToUpper(correction), true
	case upper == 1 && unicode.IsUpper(rune(word[0])):
		return strings.ToUpper(correction[:1]) + correction[1:], true
	default:
		return "", false
	}
}

// withoutMisspellNonWords blanks out URLs, file paths, e-mail addresses,
// lower-case host names and backslash escapes, keeping every offset, as
// misspell's RemoveNotWords does. Unlike misspell it reads an escaped
// backslash as one escape, so the source text \\other keeps the word other.
func withoutMisspellNonWords(text string) string {
	blank := func(match string) string {
		return strings.Repeat(" ", len(match))
	}
	text = misspellURL.ReplaceAllStringFunc(text, blank)
	text = withoutPaths(text)
	text = misspellEmail.ReplaceAllStringFunc(text, blank)
	text = misspellHost.ReplaceAllStringFunc(
		text,
		func(match string) string {
			if strings.IndexFunc(match, unicode.IsUpper) >= 0 {
				return match
			}
			return blank(match)
		},
	)
	return misspellEscape.ReplaceAllStringFunc(text, blank)
}

// withoutPaths blanks out file system paths such as /var/lib/name, as
// misspell's RemovePath does: a slash after a space, a slash, a parenthesis
// or a bracket starts a path that runs to the next separator or the end of
// the text.
func withoutPaths(text string) string {
	var out strings.Builder
	for text != "" {
		index := strings.IndexByte(text, '/')
		if index == -1 {
			out.WriteString(text)
			break
		}
		if index > 0 {
			index--
		}
		var separators string
		switch text[index] {
		case '/', ' ', '\n', '\t', '\r':
			separators = " \n\r\t"
		case '[':
			separators = "]\n"
		case '(':
			separators = ")\n"
		default:
			out.WriteString(text[:index + 2])
			text = text[index + 2:]
			continue
		}
		end := strings.IndexAny(text[index + 1:], separators)
		if end == -1 {
			// misspell keeps a path that runs to the end of the text; a
			// comment has no final newline, so the rule blanks it.
			end = len(text) - index - 1
		}
		out.WriteString(text[:index + 1])
		out.WriteString(strings.Repeat(" ", end))
		text = text[index + end + 1:]
	}
	return out.String()
}
