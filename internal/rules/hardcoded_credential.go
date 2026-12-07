package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"regexp"
	"strconv"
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

// isHighEntropyCredential estimates whether value looks like a generated
// secret rather than text: it has no whitespace, mixes letters with digits
// that make up at least a fifth of it, and its first 16 bytes carry at least
// 40 bits of Shannon entropy at 3 or more bits per byte. gosec G101 uses
// the zxcvbn estimate with the same entropy thresholds instead; Shannon
// entropy alone rates SQL, header names, URNs, and dotted identifiers as
// random, which the shape checks exclude.
func isHighEntropyCredential(value string) bool {
	if len(value) < minimumCredentialLength {
		return false
	}
	letters, digits := 0, 0
	for _, character := range value {
		switch {
		case unicode.IsSpace(character):
			return false
		case unicode.IsLetter(character):
			letters++
		case unicode.IsDigit(character):
			digits++
		}
	}
	if letters == 0 || digits * 5 < len(value) {
		return false
	}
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
	return perByte >= 3 && perByte * float64(len(value)) >= 40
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
			"A value counts as random when it has no whitespace, at least one letter, digits making up at least a fifth of it, and at least 40 bits of Shannon entropy at 3 or more bits per byte in its first 16 bytes. gosec uses the zxcvbn estimate with the same entropy thresholds; Shannon entropy alone would report SQL, header names, URNs, and dotted identifiers, so the shape checks replace zxcvbn's dictionary. A generated secret of letters only, or with few digits, is therefore missed unless it matches a known format.",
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
