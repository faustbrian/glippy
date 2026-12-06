// Package sqlscan splits PostgreSQL query text into tokens and recovers the
// statement, query-level, clause, and function-call structure that lint rules
// inspect. It is a scanner, not a parser: it accepts every input, never
// panics, and understands only enough grammar to locate clauses. A rule that
// needs certainty can skip a Script whose Incomplete field is set.
package sqlscan

import "strings"

// TokenKind classifies one lexical token.
type TokenKind uint8

const (
	// TokenWord is a keyword or an unquoted identifier.
	TokenWord TokenKind = iota + 1
	// TokenQuotedIdentifier is a "quoted identifier", including U&"...".
	TokenQuotedIdentifier
	// TokenString is a '...' constant with an optional E, B, X, N, or U&
	// prefix.
	TokenString
	// TokenDollarString is a $tag$...$tag$ constant.
	TokenDollarString
	// TokenNumber is a numeric constant.
	TokenNumber
	// TokenParameter is a positional parameter such as $1.
	TokenParameter
	// TokenNamedParameter is a pgx or sqlc named parameter such as @name.
	TokenNamedParameter
	// TokenOperator is an operator such as =, <>, ||, or *.
	TokenOperator
	// TokenLeftParen is (.
	TokenLeftParen
	// TokenRightParen is ).
	TokenRightParen
	// TokenLeftBracket is [.
	TokenLeftBracket
	// TokenRightBracket is ].
	TokenRightBracket
	// TokenComma is ,.
	TokenComma
	// TokenSemicolon is ;.
	TokenSemicolon
	// TokenDot is the . of a qualified name.
	TokenDot
	// TokenColon is the : of an array slice.
	TokenColon
	// TokenCast is the :: cast operator.
	TokenCast
	// TokenLineComment is a -- comment up to the end of the line.
	TokenLineComment
	// TokenBlockComment is a /* */ comment, which may nest.
	TokenBlockComment
	// TokenOther is a byte PostgreSQL does not accept outside a constant.
	TokenOther
)

// Token is one lexical token of the source.
type Token struct {
	Kind TokenKind
	// Start and End are the byte offsets of the token in the source.
	Start int
	End int
	// Text is the source text of the token.
	Text string
	// Depth counts the parentheses and brackets that enclose the token. An
	// opening or closing token has the depth of the text around it.
	Depth int
	// Unterminated reports a string, quoted identifier, or comment that
	// reaches the end of the source without its closing delimiter.
	Unterminated bool
}

// Is reports whether the token is the keyword or unquoted identifier word,
// ignoring case.
func (t Token) Is(word string) bool {
	return t.Kind == TokenWord && strings.EqualFold(t.Text, word)
}

// Comment reports whether the token is a line or block comment.
func (t Token) Comment() bool {
	return t.Kind == TokenLineComment || t.Kind == TokenBlockComment
}

// Tokenize splits source into tokens, comments included. Bytes outside every
// token are whitespace. Depth is left zero; Scan computes it.
func Tokenize(source string) []Token {
	lexer := lexer{source: source}
	tokens := make([]Token, 0, len(source) / 4)
	for {
		token, ok := lexer.next()
		if !ok {
			return tokens
		}
		tokens = append(tokens, token)
	}
}

type lexer struct {
	source string
	offset int
}

func (l *lexer) next() (Token, bool) {
	for l.offset < len(l.source) && whitespace(l.source[l.offset]) {
		l.offset++
	}
	if l.offset >= len(l.source) {
		return Token{}, false
	}
	start := l.offset
	kind, unterminated := l.scan()
	return Token{
		Kind: kind,
		Start: start,
		End: l.offset,
		Text: l.source[start:l.offset],
		Unterminated: unterminated,
	}, true
}

// scan consumes one token starting at l.offset and returns its kind.
func (l *lexer) scan() (TokenKind, bool) {
	current := l.source[l.offset]
	switch {
	case strings.HasPrefix(l.source[l.offset:], "--"):
		end := strings.IndexByte(l.source[l.offset:], '\n')
		if end < 0 {
			l.offset = len(l.source)
		} else {
			l.offset += end
		}
		return TokenLineComment, false
	case strings.HasPrefix(l.source[l.offset:], "/*"):
		return TokenBlockComment, !l.blockComment()
	case current == '\'':
		return TokenString, !l.quoted('\'', false)
	case current == '"':
		return TokenQuotedIdentifier, !l.quoted('"', false)
	case current == '$':
		return l.dollar()
	case current == '@' &&
		l.offset + 1 < len(l.source) &&
		identifierStart(l.source[l.offset + 1]):
		l.offset++
		l.identifier()
		return TokenNamedParameter, false
	case digit(current) ||
		current == '.' && l.offset + 1 < len(l.source) && digit(l.source[l.offset + 1]):
		l.number()
		return TokenNumber, false
	case identifierStart(current):
		return l.word()
	case operatorByte(current):
		l.operator()
		return TokenOperator, false
	case current == ':':
		if strings.HasPrefix(l.source[l.offset:], "::") {
			l.offset += 2
			return TokenCast, false
		}
		l.offset++
		return TokenColon, false
	}
	l.offset++
	return punctuation(current), false
}

func punctuation(current byte) TokenKind {
	switch current {
	case '(':
		return TokenLeftParen
	case ')':
		return TokenRightParen
	case '[':
		return TokenLeftBracket
	case ']':
		return TokenRightBracket
	case ',':
		return TokenComma
	case ';':
		return TokenSemicolon
	case '.':
		return TokenDot
	default:
		return TokenOther
	}
}

// blockComment consumes a nested /* */ comment and reports whether it closed.
func (l *lexer) blockComment() bool {
	depth := 0
	for l.offset < len(l.source) {
		switch {
		case strings.HasPrefix(l.source[l.offset:], "/*"):
			depth++
			l.offset += 2
		case strings.HasPrefix(l.source[l.offset:], "*/"):
			depth--
			l.offset += 2
			if depth == 0 {
				return true
			}
		default:
			l.offset++
		}
	}
	return false
}

// quoted consumes a constant delimited by quote, where a doubled quote stands
// for itself and, when backslash is set, a backslash escapes the next byte.
// It reports whether the constant closed.
func (l *lexer) quoted(quote byte, backslash bool) bool {
	l.offset++
	for l.offset < len(l.source) {
		current := l.source[l.offset]
		switch {
		case backslash && current == '\\':
			l.offset += 2
		case current != quote:
			l.offset++
		case l.offset + 1 < len(l.source) && l.source[l.offset + 1] == quote:
			l.offset += 2
		default:
			l.offset++
			return true
		}
	}
	l.offset = len(l.source)
	return false
}

// dollar consumes a positional parameter or a dollar-quoted constant. A $ that
// starts neither is a TokenOther.
func (l *lexer) dollar() (TokenKind, bool) {
	start := l.offset
	l.offset++
	if l.offset < len(l.source) && digit(l.source[l.offset]) {
		for l.offset < len(l.source) && digit(l.source[l.offset]) {
			l.offset++
		}
		return TokenParameter, false
	}
	if l.offset < len(l.source) && identifierStart(l.source[l.offset]) {
		for l.offset < len(l.source) && tagByte(l.source[l.offset]) {
			l.offset++
		}
	}
	if l.offset >= len(l.source) || l.source[l.offset] != '$' {
		l.offset = start + 1
		return TokenOther, false
	}
	l.offset++
	tag := l.source[start:l.offset]
	end := strings.Index(l.source[l.offset:], tag)
	if end < 0 {
		l.offset = len(l.source)
		return TokenDollarString, true
	}
	l.offset += end + len(tag)
	return TokenDollarString, false
}

// word consumes an identifier or keyword, or a prefixed string constant or
// quoted identifier such as E'...', B'...', or U&"...".
func (l *lexer) word() (TokenKind, bool) {
	start := l.offset
	l.identifier()
	word := l.source[start:l.offset]
	rest := l.source[l.offset:]
	switch {
	case len(word) == 1 && strings.ContainsAny(word, "eE") && strings.HasPrefix(rest, "'"):
		return TokenString, !l.quoted('\'', true)
	case len(word) == 1 && strings.ContainsAny(word, "bBxXnN") && strings.HasPrefix(rest, "'"):
		return TokenString, !l.quoted('\'', false)
	case len(word) == 1 && strings.ContainsAny(word, "uU") && strings.HasPrefix(rest, "&'"):
		l.offset++
		return TokenString, !l.quoted('\'', false)
	case len(word) == 1 && strings.ContainsAny(word, "uU") && strings.HasPrefix(rest, "&\""):
		l.offset++
		return TokenQuotedIdentifier, !l.quoted('"', false)
	}
	return TokenWord, false
}

func (l *lexer) identifier() {
	for l.offset < len(l.source) && identifierByte(l.source[l.offset]) {
		l.offset++
	}
}

// number consumes a decimal, hexadecimal, octal, or binary constant with
// optional underscores, fraction, and exponent.
func (l *lexer) number() {
	rest := strings.ToLower(l.source[l.offset:min(len(l.source), l.offset + 2)])
	if rest == "0x" || rest == "0o" || rest == "0b" {
		l.offset += 2
		for l.offset < len(l.source) &&
			(hexDigit(l.source[l.offset]) || l.source[l.offset] == '_') {
			l.offset++
		}
		return
	}
	l.digits()
	if l.offset < len(l.source) && l.source[l.offset] == '.' {
		l.offset++
		l.digits()
	}
	if l.offset < len(l.source) && (l.source[l.offset] == 'e' || l.source[l.offset] == 'E') {
		exponent := l.offset + 1
		if exponent < len(l.source) &&
			(l.source[exponent] == '+' || l.source[exponent] == '-') {
			exponent++
		}
		if exponent < len(l.source) && digit(l.source[exponent]) {
			l.offset = exponent
			l.digits()
		}
	}
}

func (l *lexer) digits() {
	for l.offset < len(l.source) && (digit(l.source[l.offset]) || l.source[l.offset] == '_') {
		l.offset++
	}
}

// operator consumes the longest operator, stopping before a comment, and
// applies PostgreSQL's rule that a multi-character operator ends in + or -
// only when it also contains one of ~ ! @ # % ^ & | ` ?.
func (l *lexer) operator() {
	start := l.offset
	for l.offset < len(l.source) && operatorByte(l.source[l.offset]) {
		rest := l.source[l.offset:]
		if strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "/*") {
			break
		}
		l.offset++
	}
	text := l.source[start:l.offset]
	if strings.ContainsAny(text, "~!@#%^&|`?") {
		return
	}
	for l.offset - start > 1 &&
		(l.source[l.offset - 1] == '+' || l.source[l.offset - 1] == '-') {
		l.offset--
	}
}

func whitespace(current byte) bool {
	switch current {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	default:
		return false
	}
}

func digit(current byte) bool {
	return current >= '0' && current <= '9'
}

func hexDigit(current byte) bool {
	return digit(current) ||
		current >= 'a' && current <= 'f' ||
		current >= 'A' && current <= 'F'
}

// identifierStart reports a byte that starts an identifier. PostgreSQL treats
// every byte of a multi-byte character as a letter.
func identifierStart(current byte) bool {
	return current >= 'a' && current <= 'z' ||
		current >= 'A' && current <= 'Z' ||
		current == '_' ||
		current >= 0x80
}

func identifierByte(current byte) bool {
	return identifierStart(current) || digit(current) || current == '$'
}

func tagByte(current byte) bool {
	return identifierStart(current) || digit(current)
}

func operatorByte(current byte) bool {
	return strings.IndexByte("+-*/<>=~!@#%^&|`?", current) >= 0
}
