package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// credentialName matches the identifiers and keys gosec G101 treats as
// naming a credential.
var credentialName = regexp.MustCompile(
	`(?i)passwd|pass|password|pwd|secret|token|pw|apikey|bearer|cred`,
)

// secretFormat is a credential format recognized by its text alone.
type secretFormat struct {
	name string
	pattern *regexp.Regexp
}

// secretFormats are the credential formats gosec G101 recognizes in any
// string literal.
var secretFormats = []secretFormat{
	{"RSA private key", regexp.MustCompile(`-----BEGIN RSA PRIVATE KEY-----`)},
	{"DSA private key", regexp.MustCompile(`-----BEGIN DSA PRIVATE KEY-----`)},
	{"EC private key", regexp.MustCompile(`-----BEGIN EC PRIVATE KEY-----`)},
	{"PGP private key block", regexp.MustCompile(`-----BEGIN PGP PRIVATE KEY BLOCK-----`)},
	{
		"Slack token",
		regexp.MustCompile(`xox[pborsa]-[0-9]{12}-[0-9]{12}-[0-9]{12}-[a-z0-9]{32}`),
	},
	{"AWS access key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"AWS temporary access key", regexp.MustCompile(`ASIA[0-9A-Z]{16}`)},
	{
		"Amazon MWS auth token",
		regexp.MustCompile(
			`amzn\.mws\.[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`,
		),
	},
	{"AWS AppSync GraphQL key", regexp.MustCompile(`da2-[a-z0-9]{26}`)},
	{"GitHub personal access token", regexp.MustCompile(`ghp_[a-zA-Z0-9]{36}`)},
	{
		"GitHub fine-grained access token",
		regexp.MustCompile(`github_pat_[a-zA-Z0-9]{22}_[a-zA-Z0-9]{59}`),
	},
	{"GitHub Actions token", regexp.MustCompile(`ghs_[a-zA-Z0-9]{36}`)},
	{"Google API key", regexp.MustCompile(`AIza[0-9A-Za-z\-_]{35}`)},
	{
		"Google OAuth client",
		regexp.MustCompile(`[0-9]+-[0-9A-Za-z_]{32}\.apps\.googleusercontent\.com`),
	},
	{"Google service account", regexp.MustCompile(`"type": "service_account"`)},
	{"Google OAuth access token", regexp.MustCompile(`ya29\.[0-9A-Za-z\-_]+`)},
	{
		"generic API key",
		regexp.MustCompile(`[aA][pP][iI]_?[kK][eE][yY].*['|"][0-9a-zA-Z]{32,45}['|"]`),
	},
	{
		"generic secret",
		regexp.MustCompile(`[sS][eE][cC][rR][eE][tT].*['|"][0-9a-zA-Z]{32,45}['|"]`),
	},
	{
		"Heroku API key",
		regexp.MustCompile(
			`[hH][eE][rR][oO][kK][uU].*[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}`,
		),
	},
	{"Mailchimp API key", regexp.MustCompile(`[0-9a-f]{32}-us[0-9]{1,2}`)},
	{"Mailgun API key", regexp.MustCompile(`key-[0-9a-zA-Z]{32}`)},
	{
		"password in URL",
		regexp.MustCompile(
			`[a-zA-Z]{3,10}://[a-zA-Z0-9.\-_+]{1,64}:[a-zA-Z0-9.\-_!$%&*+=^()]{1,128}@[a-zA-Z0-9.\-_]+(:[0-9]+)?(/[^"'\s]*)?(["'\s]|$)`,
		),
	},
	{
		"Slack webhook",
		regexp.MustCompile(
			`https://hooks\.slack\.com/services/T[a-zA-Z0-9_]{8}/B[a-zA-Z0-9_]{8}/[a-zA-Z0-9_]{24}`,
		),
	},
	{"Stripe API key", regexp.MustCompile(`sk_live_[0-9a-zA-Z]{24}`)},
	{"Stripe restricted API key", regexp.MustCompile(`rk_live_[0-9a-zA-Z]{24}`)},
	{"Square access token", regexp.MustCompile(`sq0atp-[0-9A-Za-z\-_]{22}`)},
	{"Square OAuth secret", regexp.MustCompile(`sq0csp-[0-9A-Za-z\-_]{43}`)},
	{"Telegram bot token", regexp.MustCompile(`[0-9]+:AA[0-9A-Za-z\-_]{33}`)},
	{"Twilio API key", regexp.MustCompile(`SK[0-9a-fA-F]{32}`)},
	{
		"Twitter access token",
		regexp.MustCompile(`[tT][wW][iI][tT][tT][eE][rR].*[1-9][0-9]+-[0-9a-zA-Z]{40}`),
	},
	{
		"Twitter OAuth secret",
		regexp.MustCompile(`[tT][wW][iI][tT][tT][eE][rR].*['|"][0-9a-zA-Z]{35,44}['|"]`),
	},
}

const (
	// minimumCredentialLength is the shortest value gosec G101 checks.
	minimumCredentialLength = 8
	// credentialEntropyPrefix is how many leading bytes the entropy
	// estimate reads, as gosec G101 does.
	credentialEntropyPrefix = 16
)

// credentialSeparators split text such as header names, URNs, and dotted
// identifiers into words.
const credentialSeparators = "-._:/"

// versionPart matches a short version or number segment such as v1 or 2.
var versionPart = regexp.MustCompile(`^[vV]?[0-9]{1,3}$`)

// isSeparatedWords reports whether value is two or more letter-only words
// separated by -._:/ that, with short version segments such as v1 or 2.0,
// make up at least three quarters of its bytes, as header names, URNs, and
// versioned dotted identifiers are. A vendor-prefixed key such as
// sk-proj-... has short prefix words and a long random part, so it is not
// text.
func isSeparatedWords(value string) bool {
	words, covered := 0, 0
	for _, part := range
		strings.FieldsFunc(
			value,
			func(character rune) bool {
				return strings.ContainsRune(credentialSeparators, character)
			},
		) {
		switch {
		case strings.IndexFunc(
			part,
			func(character rune) bool {
				return !unicode.IsLetter(character)
			},
		) <
			0:
			words++
			covered += len(part)
		case versionPart.MatchString(part):
			covered += len(part)
		}
	}
	return words >= 2 && covered * 4 >= len(value) * 3
}

// isIdentifierWords reports whether a letters-only value is a CamelCase
// identifier: split before each capital that follows a lowercase letter, and
// before the last capital of an acronym followed by a lowercase letter, it
// has two or more segments, each an acronym of 2 to 5 capitals or a word of
// 2 or more letters with a lowercase letter and a vowel. TokenURL and SCIMManagedUsers are
// identifiers; a random mixed-case string has segments without vowels.
func isIdentifierWords(value string) bool {
	letters := []rune(value)
	for _, letter := range letters {
		if !unicode.IsLetter(letter) {
			return false
		}
	}
	var segments []string
	start := 0
	for index := 1; index < len(letters); index++ {
		previous, current := letters[index - 1], letters[index]
		acronymEnd := unicode.IsUpper(previous) &&
			unicode.IsUpper(current) &&
			index + 1 < len(letters) &&
			unicode.IsLower(letters[index + 1])
		if unicode.IsLower(previous) && unicode.IsUpper(current) || acronymEnd {
			segments = append(segments, string(letters[start:index]))
			start = index
		}
	}
	segments = append(segments, string(letters[start:]))
	if len(segments) < 2 {
		return false
	}
	for _, segment := range segments {
		acronym := strings.ToUpper(segment) == segment &&
			len(segment) >= 2 &&
			len(segment) <= 5
		word := len(segment) >= 2 &&
			strings.IndexFunc(segment, unicode.IsLower) >= 0 &&
			strings.ContainsAny(strings.ToLower(segment), "aeiouy")
		if !acronym && !word {
			return false
		}
	}
	return true
}

// isHighEntropyCredential estimates whether value looks like a generated
// secret rather than text. gosec G101 uses the zxcvbn estimate, whose
// dictionaries rate words as weak; without them, the rule rejects text
// shapes directly, after trimming trailing control bytes: a space or
// no-break space, as in SQL, while other whitespace bytes may belong to an
// escaped binary key; "://", as in URLs, whose
// passwords the format check still catches; letter-only words separated by
// -._:/ that make up most of the value, as in header names, URNs, and dotted
// identifiers; and CamelCase identifiers. A remaining value counts when it mixes at least two of
// lowercase, uppercase, and digits and its first 16 bytes carry at least 3
// bits of Shannon entropy per byte. gosec's 40-bit total bar at 16 bytes is
// 2.5 bits per byte, so the per-byte bar is the stricter one and applies to
// values from 8 bytes up.
func isHighEntropyCredential(value string) bool {
	// A trailing NUL or other control byte, as in a binary header constant,
	// is framing rather than part of the value's shape.
	value = strings.TrimRightFunc(value, unicode.IsControl)
	if len(value) < minimumCredentialLength ||
		strings.Contains(value, "://") ||
		strings.ContainsAny(value, " \u00a0") {
		return false
	}
	if isSeparatedWords(value) || isIdentifierWords(value) {
		return false
	}
	lower := strings.IndexFunc(value, unicode.IsLower) >= 0
	upper := strings.IndexFunc(value, unicode.IsUpper) >= 0
	digit := strings.IndexFunc(value, unicode.IsDigit) >= 0
	if lower && upper || lower && digit || upper && digit {
		if len(value) > credentialEntropyPrefix {
			value = value[:credentialEntropyPrefix]
		}
		counts := make(map[byte]int)
		for index := range len(value) {
			counts[value[index]]++
		}
		perByte := 0.0
		for _, count := range counts {
			probability := float64(count) / float64(len(value))
			perByte -= probability * math.Log2(probability)
		}
		return perByte >= 3
	}
	return false
}

// secretFormatOf returns the name of the credential format value matches.
func secretFormatOf(value string) (string, bool) {
	if len(value) < minimumCredentialLength {
		return "", false
	}
	for _, format := range secretFormats {
		if format.pattern.MatchString(value) {
			return format.name, true
		}
	}
	return "", false
}

type hardcodedCredentialRule struct{}

// NewHardcodedCredentialRule constructs the restriction rule for credentials
// written in source.
func NewHardcodedCredentialRule() Rule {
	return hardcodedCredentialRule{}
}

func (hardcodedCredentialRule) Metadata() Metadata {
	metadata := securityMetadata(
		"hardcoded-credential",
		"detects credentials written as string literals",
		"A password, token, or key written in source is readable by everyone who can read the repository, its history, or the built binary, and cannot be rotated without a release. Read credentials from the environment or a secret store at run time. This restriction rule follows gosec G101: it reports a string literal that matches a known credential format, such as an AWS access key, a GitHub token, a private key header, or a password in a URL, and a random-looking string literal of at least 8 bytes assigned, declared, compared, or set as a composite literal value under a name or key that mentions a password, pass, pwd, pw, secret, token, API key, bearer, or credential.",
		[]NodeKind{NodeAssignStmt, NodeValueSpec, NodeBinaryExpr, NodeCompositeLit},
		[]string{
			"A value counts as random when, after trailing control bytes such as a NUL terminator are trimmed, it has no space or no-break space and no \"://\", is neither two or more letter-only words separated by -._:/ that, with short version segments such as v1, make up at least three quarters of it nor a CamelCase identifier whose segments are acronyms or words with a lowercase letter and a vowel, mixes at least two of lowercase, uppercase, and digits, and carries at least 3 bits of Shannon entropy per byte over its first 16 bytes. gosec uses the zxcvbn estimate with a 40-bit bar instead; the shape checks stand in for zxcvbn's dictionaries, so the two disagree on some borderline values. A passphrase of words, such as CorrectHorseBattery, is missed, as zxcvbn also rates it down.",
			"A known credential format is reported without the randomness check, as a superset of gosec, which applies it to formats too; a well-known default such as a guest password in a URL is therefore reported and needs a suppression with that reason.",
			"Like gosec, names are matched as substrings, so pw also matches names such as upward; the format patterns are gosec's list.",
			"Only string literals are checked; a credential built by concatenation or held in a named constant used elsewhere is reported only at its declaration.",
			"Test files are not reported, because fixtures need fake credentials.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Read the credential at run time",
			Incorrect: "const apiToken = \"tk_9f8a7b6c5d4e3f2a1b0c\"",
			Correct: "apiToken := os.Getenv(\"API_TOKEN\")",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

// credentialCandidate is a string literal and the name or key it is bound
// to, or "" when it has none.
type credentialCandidate struct {
	name string
	value *ast.BasicLit
}

func (hardcodedCredentialRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || node == nil {
		return nil, fmt.Errorf(
			"hardcoded-credential requires a syntax node and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, candidate := range credentialCandidates(node) {
		// The parser accepted the literal, so it unquotes.
		value, _ := strconv.Unquote(candidate.value.Value)
		message := ""
		if format, found := secretFormatOf(value); found {
			message = "the string literal looks like a hardcoded " + format
		} else if candidate.name != "" &&
			credentialName.MatchString(candidate.name) &&
			isHighEntropyCredential(value) {
			message = fmt.Sprintf(
				"%s looks like a hardcoded credential",
				strconv.Quote(candidate.name),
			)
		}
		if message == "" {
			continue
		}
		range_, err := ctx.Range(candidate.value)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "hardcoded-credential",
				Message: message,
				Range: range_,
				Help: "read the credential from the environment or a secret store at run time, and rotate the exposed one",
			},
		)
	}
	return findings, nil
}

// credentialCandidates returns the string literals node binds to a name or
// key: assigned to an identifier, declared, compared with an identifier, or
// set as a keyed composite literal value.
func credentialCandidates(node ast.Node) []credentialCandidate {
	var candidates []credentialCandidate
	add := func(name string, value ast.Expr) {
		if literal, ok := ast.Unparen(value).(*ast.BasicLit);
			ok && literal.Kind == token.STRING {
			candidates = append(candidates, credentialCandidate{name, literal})
		}
	}
	switch node := node.(type) {
	case *ast.AssignStmt:
		for index, value := range node.Rhs {
			name := ""
			if len(node.Lhs) == len(node.Rhs) {
				name = expressionName(node.Lhs[index])
			}
			add(name, value)
		}
	case *ast.ValueSpec:
		for index, value := range node.Values {
			name := ""
			if index < len(node.Names) {
				name = node.Names[index].Name
			}
			add(name, value)
		}
	case *ast.BinaryExpr:
		if node.Op == token.EQL || node.Op == token.NEQ {
			add(expressionName(node.Y), node.X)
			add(expressionName(node.X), node.Y)
		}
	case *ast.CompositeLit:
		for _, element := range node.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			name := expressionName(pair.Key)
			if key, ok := ast.Unparen(pair.Key).(*ast.BasicLit);
				ok && key.Kind == token.STRING {
				name, _ = strconv.Unquote(key.Value)
			}
			add(name, pair.Value)
		}
	}
	return candidates
}

// expressionName returns the identifier or selected field name of
// expression, or "".
func expressionName(expression ast.Expr) string {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return expression.Name
	case *ast.SelectorExpr:
		return expression.Sel.Name
	}
	return ""
}
