// Package source owns immutable physical Go source units and their lexical
// reconstruction data.
package source

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// Range is a half-open physical byte range.
type Range struct {
	Start int
	End int
}

// SemicolonKind records whether a semicolon was present in source or inserted
// by the Go scanner.
type SemicolonKind uint8

const (
	SemicolonNone SemicolonKind = iota
	SemicolonExplicit
	SemicolonInserted
)

// Token is one physical lexical token.
type Token struct {
	Kind token.Token
	Range Range
	Raw string
	Semicolon SemicolonKind
}

// PieceKind identifies the role of a physical reconstruction segment.
type PieceKind uint8

const (
	PieceTrivia PieceKind = iota
	PieceToken
)

// Piece is one non-overlapping physical source segment.
type Piece struct {
	Kind PieceKind
	Range Range
	Raw []byte
}

// TriviaKind identifies physical bytes between lexical tokens.
type TriviaKind uint8

const (
	TriviaWhitespace TriviaKind = iota
	TriviaBOM
)

// Trivia is one exact physical token gap or accepted byte-order mark.
type Trivia struct {
	Kind TriviaKind
	Range Range
	Raw string
}

// CommentID is a stable per-file comment identity.
type CommentID uint32

// Comment is one exact physical source comment.
type Comment struct {
	ID CommentID
	Range Range
	Raw string
}

// DirectiveKind identifies comments whose placement has tool or language
// semantics.
type DirectiveKind uint8

const (
	DirectiveBuildConstraint DirectiveKind = iota + 1
	DirectiveGoGenerate
	DirectiveGoEmbed
	DirectiveCompiler
	DirectiveLine
	DirectiveGenerated
	DirectiveGlippySuppression
	DirectiveLegacyGoxSuppression
	DirectiveExternalSuppression
	DirectiveCgoPreamble
	// DirectiveGlippyWire marks a struct type for the wire contract.
	DirectiveGlippyWire
)

// Directive is a classified physical source comment.
type Directive struct {
	Kind DirectiveKind
	Range Range
	Raw string
}

// ErrDirectiveSourceAnchorChanged identifies a formatter validation failure
// caused by moving one or more directive comments across physical source
// anchors.
var ErrDirectiveSourceAnchorChanged = errors.New("directive source anchor changed")

// DirectiveAnchorError identifies the original directives whose physical
// source anchors changed.
type DirectiveAnchorError struct {
	Changed []Directive
}

func (e *DirectiveAnchorError) Error() string {
	return ErrDirectiveSourceAnchorChanged.Error()
}

func (e *DirectiveAnchorError) Unwrap() error {
	return ErrDirectiveSourceAnchorChanged
}

type directiveLineAnchor struct {
	Before uint8
	After uint8
	LineTokens string
}

// NewlineStyle is the physical line-ending policy observed in a source file.
type NewlineStyle uint8

const (
	NewlineNone NewlineStyle = iota
	NewlineLF
	NewlineCRLF
	NewlineMixed
)

// Metadata describes physical file properties relevant to formatting.
type Metadata struct {
	HasBOM bool
	Newlines NewlineStyle
	FinalNewline bool
	Generated bool
}

// Digest identifies the exact bytes used to construct a File.
type Digest [sha256.Size]byte

// Position is one 1-based physical byte location in immutable source.
type Position struct {
	Offset int
	Line int
	Column int
}

// File is an immutable physical source unit.
type File struct {
	path string
	bytes []byte
	digest Digest
	metadata Metadata
	lineStarts []int
	parseErr error
	indexed bool
	// lexical is the lossless index. LoadParsed leaves it nil and sets
	// deferred instead, which builds it on first use, so a file nothing
	// inspects never pays for it.
	lexical *fileIndex
	deferred func() *fileIndex
	// built records that a deferred index has been built.
	built atomic.Bool
}

// fileIndex is the lossless lexical model of one physical source unit.
type fileIndex struct {
	fileSet *token.FileSet
	tokenFile *token.File
	syntax *ast.File
	tokens []Token
	trivia []Trivia
	comments []Comment
	directives []Directive
}

// Load constructs a physical source unit. Invalid Go returns the lossless
// diagnostic-only File together with the parse or scan error.
func Load(path string, input []byte) (*File, error) {
	if err := ValidateSize(int64(len(input))); err != nil {
		return nil, err
	}
	physical := bytes.Clone(input)
	cleanPath := filepath.Clean(path)
	index, metadata, loadErr := buildIndex(cleanPath, physical)
	if index.tokenFile == nil {
		return nil, errors.New("Go parser did not register the physical source file")
	}
	return &File{
		path: cleanPath,
		bytes: physical,
		digest: sha256.Sum256(physical),
		lexical: &index,
		metadata: metadata,
		lineStarts: physicalLineStarts(physical),
		parseErr: loadErr,
		indexed: true,
	}, loadErr
}

// LoadParsed constructs the same physical source unit as Load for input that
// the caller has already parsed without error into parsed, with comments. It
// defers the lossless index to first use, so source that no rule or reporter
// inspects, such as dependency packages, keeps only its bytes, digest, line
// starts and metadata.
//
// For input without a carriage return that the parser accepted, Load can
// report an error only for an invalid build constraint: every scan and syntax
// error is a parse error too. LoadParsed therefore returns Load's result
// directly for an invalid build constraint and for any carriage return,
// which the parser strips from comment text that Load reads raw.
func LoadParsed(path string, input []byte, parsed *ast.File) (*File, error) {
	if parsed == nil {
		return nil, errors.New("deferred source loading requires parsed syntax")
	}
	if bytes.IndexByte(input, '\r') >= 0 || !parsedConstraintsValid(parsed) {
		return Load(path, input)
	}
	if err := ValidateSize(int64(len(input))); err != nil {
		return nil, err
	}
	physical := bytes.Clone(input)
	metadata := inspectNewlines(physical)
	metadata.Generated = parsedGeneratedHeader(parsed)
	file := &File{
		path: filepath.Clean(path),
		bytes: physical,
		digest: sha256.Sum256(physical),
		metadata: metadata,
		lineStarts: physicalLineStarts(physical),
		indexed: true,
	}
	// sync.OnceValue repeats a panic to every later caller, so a broken
	// invariant can never leave readers with an empty index.
	file.deferred = sync.OnceValue(file.buildDeferredIndex)
	return file, nil
}

// IndexDeferred reports whether no build of the file's lossless index has
// started yet: LoadParsed defers it until a reader first needs it.
func (f *File) IndexDeferred() bool {
	return f.deferred != nil && !f.built.Load()
}

// index returns the lossless index, building a deferred one exactly once.
func (f *File) index() *fileIndex {
	if f.deferred != nil {
		return f.deferred()
	}
	return f.lexical
}

// buildDeferredIndex builds the index LoadParsed skipped. LoadParsed admits
// only input that Load accepts with the same metadata, so a failure here is
// a broken invariant, not a property of the source.
func (f *File) buildDeferredIndex() *fileIndex {
	f.built.Store(true)
	index, metadata, err := buildIndex(f.path, f.bytes)
	if err != nil || index.tokenFile == nil {
		panic(
			fmt.Sprintf(
				"source: deferred index of %s failed after a clean parse: %v",
				f.path,
				err,
			),
		)
	}
	if metadata != f.metadata {
		panic(fmt.Sprintf("source: deferred index of %s changed its metadata", f.path))
	}
	return &index
}

func buildIndex(path string, physical []byte) (fileIndex, Metadata, error) {
	fileSet := token.NewFileSet()
	syntax, parseErr := parser.ParseFile(
		fileSet,
		path,
		physical,
		parser.ParseComments | parser.SkipObjectResolution,
	)
	tokenFile := parsedTokenFile(fileSet, syntax)
	if tokenFile == nil {
		return fileIndex{}, Metadata{}, parseErr
	}
	// Token, comment and trivia text all slice this one copy of the file.
	text := string(physical)
	tokens, scanErr := scanTokens(tokenFile, physical, text)
	ledgerErr := ledgerError(physical, tokens)
	directives := classifyDirectives(tokens, syntax, tokenFile)
	index := fileIndex{
		fileSet: fileSet,
		tokenFile: tokenFile,
		syntax: syntax,
		tokens: tokens,
		trivia: buildTrivia(physical, text, tokens),
		comments: buildComments(tokens),
		directives: directives,
	}
	metadata := inspectMetadata(physical, tokens, directives)
	return index, metadata, errors.Join(
		parseErr,
		scanErr,
		ledgerErr,
		validateDirectives(directives),
	)
}

// parsedConstraintsValid reports whether every build constraint comment in
// parsed is valid, as validateDirectives requires.
func parsedConstraintsValid(parsed *ast.File) bool {
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			kind, found := directiveKind(comment.Text)
			if !found || kind != DirectiveBuildConstraint {
				continue
			}
			if _, err := constraint.Parse(comment.Text); err != nil {
				return false
			}
		}
	}
	return true
}

// parsedGeneratedHeader reports what hasGeneratedHeader reports for the
// lossless index of parsed: a generated-file marker before the package clause.
func parsedGeneratedHeader(parsed *ast.File) bool {
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			if comment.Slash >= parsed.Package {
				return false
			}
			kind, found := directiveKind(comment.Text)
			if found && kind == DirectiveGenerated {
				return true
			}
		}
	}
	return false
}

// CaptureParsedBytes retains immutable bytes for source that the package
// loader has already parsed successfully without constructing the formatter's
// token, trivia, comment, directive, and reconstruction indexes.
func CaptureParsedBytes(path string, input []byte) (*File, error) {
	if err := ValidateSize(int64(len(input))); err != nil {
		return nil, err
	}
	physical := bytes.Clone(input)
	return &File{
		path: filepath.Clean(path),
		bytes: physical,
		digest: sha256.Sum256(physical),
		metadata: inspectMetadata(physical, nil, nil),
		lineStarts: physicalLineStarts(physical),
		lexical: &fileIndex{},
	}, nil
}

// LoadModuleFile retains a go.mod file, which has no Go syntax, for
// diagnostics and suppressions. comments lists the physical ranges of its //
// comments in ascending order, as a go.mod parser found them; the Glippy
// suppression directives among them are kept. The file can be analyzed but
// never formatted.
func LoadModuleFile(path string, input []byte, comments []Range) (*File, error) {
	if err := ValidateSize(int64(len(input))); err != nil {
		return nil, err
	}
	physical := bytes.Clone(input)
	directives := make([]Directive, 0)
	previousEnd := 0
	for _, comment := range comments {
		if comment.Start < previousEnd ||
			comment.End < comment.Start ||
			comment.End > len(physical) ||
			!bytes.HasPrefix(physical[comment.Start:comment.End], []byte("//")) {
			return nil, fmt.Errorf(
				"go.mod comment range %d:%d is not an ordered // comment",
				comment.Start,
				comment.End,
			)
		}
		previousEnd = comment.End
		raw := string(physical[comment.Start:comment.End])
		kind, found := directiveKind(raw)
		if found &&
			(kind == DirectiveGlippySuppression ||
				kind == DirectiveLegacyGoxSuppression) {
			directives = append(
				directives,
				Directive{Kind: kind, Range: comment, Raw: raw},
			)
		}
	}
	return &File{
		path: filepath.Clean(path),
		bytes: physical,
		digest: sha256.Sum256(physical),
		lexical: &fileIndex{directives: directives},
		metadata: inspectMetadata(physical, nil, nil),
		lineStarts: physicalLineStarts(physical),
	}, nil
}

// Path returns the normalized physical source identity supplied to Load.
func (f *File) Path() string {
	return f.path
}

// Digest returns the exact source digest.
func (f *File) Digest() Digest {
	return f.digest
}

// ByteSize returns the exact number of immutable physical source bytes retained
// by the file without cloning them.
func (f *File) ByteSize() int64 {
	if f == nil {
		return 0
	}
	return int64(len(f.bytes))
}

// Bytes returns an independent copy of the physical source bytes.
func (f *File) Bytes() []byte {
	return bytes.Clone(f.bytes)
}

// Tokens returns the physical token ledger.
func (f *File) Tokens() []Token {
	return slices.Clone(f.index().tokens)
}

// TokensInRange returns the lexical tokens intersecting one valid physical
// byte range without copying the complete file ledger.
func (f *File) TokensInRange(range_ Range) ([]Token, bool) {
	if f == nil || range_.Start < 0 || range_.End < range_.Start || range_.End > len(f.bytes) {
		return nil, false
	}
	tokens := f.index().tokens
	first := sort.Search(
		len(tokens),
		func(index int) bool {
			return tokens[index].Range.End > range_.Start
		},
	)
	last := first +
		sort.Search(
			len(tokens) - first,
			func(index int) bool {
				return tokens[first + index].Range.Start >= range_.End
			},
		)
	return slices.Clone(tokens[first:last]), true
}

// TokenRangeAtOffset returns the exact lexical token beginning at a physical
// byte offset without exposing the immutable token ledger.
func (f *File) TokenRangeAtOffset(offset int) (Range, bool) {
	if f == nil {
		return Range{}, false
	}
	tokens := f.index().tokens
	index, found := slices.BinarySearchFunc(
		tokens,
		offset,
		func(item Token, target int) int {
			return item.Range.Start - target
		},
	)
	if !found {
		return Range{}, false
	}
	return tokens[index].Range, true
}

// NodeEnd returns the physical end of a syntax node whose parsed end maps to
// offset. go/scanner strips carriage returns from comment text, and
// ast.Comment.End counts that stripped text, so a comment spanning CRLF line
// endings parses as ending inside its own token. An offset strictly inside a
// lexical token therefore moves to that token's physical end; any other
// offset is returned unchanged.
func (f *File) NodeEnd(offset int) int {
	if f == nil {
		return offset
	}
	tokens := f.index().tokens
	index, _ := slices.BinarySearchFunc(
		tokens,
		offset,
		func(item Token, target int) int {
			return item.Range.Start - target
		},
	)
	if index == 0 {
		return offset
	}
	if containing := tokens[index - 1].Range; containing.End > offset {
		return containing.End
	}
	return offset
}

// Pieces returns the ordered physical reconstruction ledger. It is derived
// from the token ledger on each call rather than retained with it. A source
// without the lossless index, such as a go.mod file, has no ledger.
func (f *File) Pieces() []Piece {
	if !f.indexed {
		return []Piece{}
	}
	pieces, _ := buildPieces(f.bytes, f.index().tokens)
	return pieces
}

// Trivia returns exact physical token gaps in source order.
func (f *File) Trivia() []Trivia {
	return slices.Clone(f.index().trivia)
}

// Comments returns exact source comments with stable per-file identities.
func (f *File) Comments() []Comment {
	return slices.Clone(f.index().comments)
}

// Directives returns classified directive comments in physical order.
func (f *File) Directives() []Directive {
	return slices.Clone(f.index().directives)
}

// Metadata returns physical file metadata.
func (f *File) Metadata() Metadata {
	return f.metadata
}

// CanFormat reports whether parsing and physical reconstruction accepted the
// complete file.
func (f *File) CanFormat() bool {
	return f != nil && f.parseErr == nil && f.indexed
}

// CanAnalyze reports whether package analysis can use the retained immutable
// bytes. Compact dependency sources are analyzable but intentionally lack the
// formatter indexes required by CanFormat.
func (f *File) CanAnalyze() bool {
	return f != nil && f.parseErr == nil
}

// ReadSyntax provides an isolated parsed syntax view to a run-owned consumer.
func (f *File) ReadSyntax(read func(*ast.File) error) error {
	if read == nil {
		return errors.New("read syntax callback is required")
	}
	return f.ReadSyntaxView(
		func(_ *token.FileSet, syntax *ast.File) error {
			return read(syntax)
		},
	)
}

// ReadSyntaxView provides one isolated syntax tree and its matching file set.
func (f *File) ReadSyntaxView(read func(*token.FileSet, *ast.File) error) error {
	if f.parseErr != nil {
		return f.parseErr
	}
	if read == nil {
		return errors.New("read syntax view callback is required")
	}
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(
		fileSet,
		f.path,
		f.bytes,
		parser.ParseComments | parser.SkipObjectResolution,
	)
	if err != nil {
		return fmt.Errorf("construct immutable syntax view: %w", err)
	}
	return read(fileSet, syntax)
}

// RawToken returns the exact physical spelling of the token at position.
func (f *File) RawToken(position token.Pos) (string, bool) {
	if f == nil || f.index().tokenFile == nil {
		return "", false
	}
	lexical := f.index()
	offset := lexical.tokenFile.Offset(position)
	index, found := slices.BinarySearchFunc(
		lexical.tokens,
		offset,
		func(item Token, target int) int {
			return item.Range.Start - target
		},
	)
	if !found {
		return "", false
	}
	return lexical.tokens[index].Raw, true
}

// PreviousSignificantToken returns the lexical token immediately before a
// parsed position, ignoring comments and inserted semicolons.
func (f *File) PreviousSignificantToken(position token.Pos) (Token, bool) {
	if f == nil || !position.IsValid() || f.index().tokenFile == nil {
		return Token{}, false
	}
	tokens := f.index().tokens
	offset := f.index().tokenFile.Offset(position)
	index := sort.Search(
		len(tokens),
		func(index int) bool {
			return tokens[index].Range.Start >= offset
		},
	)
	for index--; index >= 0; index-- {
		item := tokens[index]
		if item.Kind == token.COMMENT || item.Semicolon == SemicolonInserted {
			continue
		}
		return item, true
	}
	return Token{}, false
}

// PhysicalOffset maps a parsed position to the exact source byte offset.
func (f *File) PhysicalOffset(position token.Pos) (int, bool) {
	if !position.IsValid() || f.index().tokenFile == nil {
		return 0, false
	}
	offset := f.index().tokenFile.Offset(position)
	return offset, offset >= 0 && offset <= len(f.bytes)
}

// OffsetAt maps a physical line and byte column, both starting at 1, to a
// byte offset. The column may name the line's end but not go past it.
func (f *File) OffsetAt(line, column int) (int, bool) {
	if f == nil || line < 1 || line > len(f.lineStarts) || column < 1 {
		return 0, false
	}
	start := f.lineStarts[line - 1]
	end := len(f.bytes)
	if line < len(f.lineStarts) {
		end = f.lineStarts[line] - 1
	}
	offset := start + column - 1
	return offset, offset <= end
}

// Position maps a UTF-8 byte boundary to a physical line and byte column.
func (f *File) Position(offset int) (Position, bool) {
	if f == nil ||
		offset < 0 ||
		offset > len(f.bytes) ||
		(offset < len(f.bytes) && !utf8.RuneStart(f.bytes[offset])) {
		return Position{}, false
	}
	lineIndex := sort.Search(
		len(f.lineStarts),
		func(index int) bool {
			return f.lineStarts[index] > offset
		},
	) -
		1
	if lineIndex < 0 {
		return Position{}, false
	}
	return Position{
		Offset: offset,
		Line: lineIndex + 1,
		Column: offset - f.lineStarts[lineIndex] + 1,
	}, true
}

func physicalLineStarts(input []byte) []int {
	starts := []int{0}
	for index, value := range input {
		if value == '\n' {
			starts = append(starts, index + 1)
		}
	}
	return starts
}

// Slice returns exact physical source text for a valid byte range.
func (f *File) Slice(sourceRange Range) (string, bool) {
	if sourceRange.Start < 0 ||
		sourceRange.End < sourceRange.Start ||
		sourceRange.End > len(f.bytes) {
		return "", false
	}
	return string(f.bytes[sourceRange.Start:sourceRange.End]), true
}

// ValidateEquivalent verifies the normalized syntax and source-accounting
// invariants required before formatted output can be accepted.
func ValidateEquivalent(before, after *File) error {
	if before == nil || after == nil || !before.CanFormat() || !after.CanFormat() {
		return errors.New("equivalence requires two valid source units")
	}
	beforeIndex, afterIndex := before.index(), after.index()
	if before.metadata.HasBOM != after.metadata.HasBOM {
		return errors.New("byte-order mark identity changed")
	}
	if !equivalentTokens(beforeIndex.tokens, afterIndex.tokens) {
		return errors.New("normalized lexical tokens changed")
	}
	if !slices.EqualFunc(
		beforeIndex.comments,
		afterIndex.comments,
		func(left, right Comment) bool {
			return left.Raw == right.Raw
		},
	) {
		return errors.New("comment identity or ordering changed")
	}
	if !slices.Equal(
		commentOwnershipFingerprint(beforeIndex.tokens),
		commentOwnershipFingerprint(afterIndex.tokens),
	) {
		return errors.New("comment source ownership changed")
	}
	if !slices.EqualFunc(
		beforeIndex.directives,
		afterIndex.directives,
		func(left, right Directive) bool {
			return left.Kind == right.Kind && left.Raw == right.Raw
		},
	) {
		return errors.New("directive identity or ordering changed")
	}
	beforeAnchors, err := directiveLineAnchors(
		before.bytes,
		beforeIndex.tokens,
		beforeIndex.directives,
	)
	if err != nil {
		return err
	}
	afterAnchors, err := directiveLineAnchors(
		after.bytes,
		afterIndex.tokens,
		afterIndex.directives,
	)
	if err != nil {
		return err
	}
	if err := validateDirectiveAnchors(beforeIndex.directives, beforeAnchors, afterAnchors);
		err != nil {
		return err
	}
	beforeSyntax, err := syntaxFingerprint(beforeIndex.syntax)
	if err != nil {
		return err
	}
	afterSyntax, err := syntaxFingerprint(afterIndex.syntax)
	if err != nil {
		return err
	}
	if beforeSyntax != afterSyntax {
		return errors.New("normalized syntax tree changed")
	}
	return nil
}

func validateDirectiveAnchors(
	directives []Directive,
	before []directiveLineAnchor,
	after []directiveLineAnchor,
) error {
	if len(before) != len(after) || len(before) != len(directives) {
		return ErrDirectiveSourceAnchorChanged
	}
	changed := make([]Directive, 0)
	for index := range before {
		if before[index] != after[index] {
			changed = append(changed, directives[index])
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return &DirectiveAnchorError{Changed: changed}
}

func directiveLineAnchors(
	physical []byte,
	tokens []Token,
	directives []Directive,
) ([]directiveLineAnchor, error) {
	tokenByRange := make(map[Range]int, len(tokens))
	for index, item := range tokens {
		if item.Kind == token.COMMENT {
			tokenByRange[item.Range] = index
		}
	}
	anchors := make([]directiveLineAnchor, 0, len(directives))
	for _, directive := range directives {
		index, found := tokenByRange[directive.Range]
		if !found || tokens[index].Raw != directive.Raw {
			return nil, fmt.Errorf(
				"directive at byte %d has no physical comment token",
				directive.Range.Start,
			)
		}
		previousEnd := -1
		for previous := index - 1; previous >= 0; previous-- {
			if tokens[previous].Range.Start != tokens[previous].Range.End {
				previousEnd = tokens[previous].Range.End
				break
			}
		}
		nextStart := -1
		for next := index + 1; next < len(tokens); next++ {
			if tokens[next].Range.Start != tokens[next].Range.End {
				nextStart = tokens[next].Range.Start
				break
			}
		}
		beforeBreaks, err := boundedLineBreaks(physical, previousEnd, directive.Range.Start)
		if err != nil {
			return nil, err
		}
		if directive.Kind != DirectiveGlippySuppression &&
			directive.Kind != DirectiveGlippyWire &&
			directive.Kind != DirectiveLegacyGoxSuppression &&
			beforeBreaks == 2 {
			beforeBreaks = 1
		}
		afterBreaks, err := boundedLineBreaks(physical, directive.Range.End, nextStart)
		if err != nil {
			return nil, err
		}
		lineTokens := ""
		if directive.Kind == DirectiveExternalSuppression {
			lineStart := bytes.LastIndexByte(physical[:directive.Range.Start], '\n') + 1
			var fingerprint strings.Builder
			first := index
			for first > 0 && tokens[first - 1].Range.Start >= lineStart {
				first--
			}
			for _, item := range tokens[first:index] {
				if item.Kind == token.COMMENT ||
					item.Range.End > directive.Range.Start {
					continue
				}
				fingerprint.WriteString(item.Kind.String())
				fingerprint.WriteByte(0)
				fingerprint.WriteString(item.Raw)
				fingerprint.WriteByte(0)
			}
			lineTokens = fingerprint.String()
		}
		anchors = append(
			anchors,
			directiveLineAnchor{
				Before: beforeBreaks,
				After: afterBreaks,
				LineTokens: lineTokens,
			},
		)
	}
	return anchors, nil
}

func boundedLineBreaks(physical []byte, start, end int) (uint8, error) {
	const missingBoundary = uint8(3)
	if start < 0 || end < 0 {
		return missingBoundary, nil
	}
	if end < start || end > len(physical) {
		return 0, errors.New("directive anchor has an invalid physical range")
	}
	count := bytes.Count(physical[start:end], []byte{'\n'})
	if count > 2 {
		count = 2
	}
	return uint8(count), nil
}

func commentOwnershipFingerprint(tokens []Token) []int {
	result := make([]int, 0)
	significantTokens := 0
	for _, item := range tokens {
		switch item.Kind {
		case token.COMMENT:
			result = append(result, significantTokens)
		case token.SEMICOLON, token.COMMA:
		default:
			significantTokens++
		}
	}
	return result
}

func equivalentTokens(before, after []Token) bool {
	filtered := func(tokens []Token) []Token {
		result := make([]Token, 0, len(tokens))
		for _, item := range tokens {
			switch item.Kind {
			case token.COMMENT, token.SEMICOLON, token.COMMA:
				continue
			default:
				result = append(result, item)
			}
		}
		return result
	}
	return slices.EqualFunc(
		filtered(before),
		filtered(after),
		func(left, right Token) bool {
			return left.Kind == right.Kind && left.Raw == right.Raw
		},
	)
}

func syntaxFingerprint(file *ast.File) (string, error) {
	return syntaxNodeFingerprint(file)
}

func syntaxNodeFingerprint(node ast.Node) (string, error) {
	var output bytes.Buffer
	positionType := reflect.TypeFor[token.Pos]()
	err := ast.Fprint(
		&output,
		nil,
		node,
		func(name string, value reflect.Value) bool {
			if value.IsValid() && value.Type() == positionType {
				return false
			}
			switch name {
			case "Doc", "Comment", "Comments", "Obj", "Scope", "Unresolved":
				return false
			default:
				return true
			}
		},
	)
	if err != nil {
		return "", fmt.Errorf("fingerprint normalized syntax: %w", err)
	}
	return output.String(), nil
}

func parsedTokenFile(fileSet *token.FileSet, syntax *ast.File) *token.File {
	if syntax != nil {
		if file := fileSet.File(syntax.Pos()); file != nil {
			return file
		}
	}
	var result *token.File
	fileSet.Iterate(
		func(file *token.File) bool {
			result = file
			return false
		},
	)
	return result
}

// scanTokens scans input, whose string form is text; every Raw slices text.
func scanTokens(file *token.File, input []byte, text string) ([]Token, error) {
	var scanErrors scanner.ErrorList
	var lexer scanner.Scanner
	lexer.Init(
		file,
		input,
		func(position token.Position, message string) {
			scanErrors.Add(position, message)
		},
		scanner.ScanComments,
	)

	result := make([]Token, 0, len(input) / 4)
	for {
		position, kind, literal := lexer.Scan()
		if kind == token.EOF {
			break
		}
		start := file.Offset(position)
		end, err := physicalTokenEnd(input, start, kind, literal)
		if err != nil {
			return result, errors.Join(scanErrors.Err(), err)
		}
		semicolon := SemicolonNone
		if kind == token.SEMICOLON {
			if literal == ";" {
				semicolon = SemicolonExplicit
			} else {
				semicolon = SemicolonInserted
			}
		}
		result = append(
			result,
			Token{
				Kind: kind,
				Range: Range{Start: start, End: end},
				Raw: text[start:end],
				Semicolon: semicolon,
			},
		)
	}
	return result, scanErrors.Err()
}

func physicalTokenEnd(input []byte, start int, kind token.Token, literal string) (int, error) {
	if start < 0 || start > len(input) {
		return 0, fmt.Errorf("token starts outside physical source: %d", start)
	}
	if kind == token.SEMICOLON && literal != ";" {
		return start, nil
	}
	if start == len(input) {
		return start, nil
	}

	switch kind {
	case token.COMMENT:
		return commentEnd(input, start)
	case token.ILLEGAL:
		_, width := utf8.DecodeRune(input[start:])
		if width == 0 {
			return 0, errors.New("illegal token has no physical width")
		}
		return start + width, nil
	case token.STRING:
		if input[start] == '`' {
			return rawStringEnd(input, start)
		}
		return quotedEnd(input, start, '"')
	case token.CHAR:
		return quotedEnd(input, start, '\'')
	}

	length := len(literal)
	if length == 0 {
		length = len(kind.String())
	}
	end := start + length
	if end > len(input) {
		return 0, fmt.Errorf("token %s extends outside physical source", kind)
	}
	return end, nil
}

func commentEnd(input []byte, start int) (int, error) {
	// As in the Go scanner, a line comment runs to the newline, and the
	// carriage returns that end it, before the newline or the end of the
	// input, stay out of it; any other carriage return is part of it.
	if bytes.HasPrefix(input[start:], []byte("//")) {
		end := start + 2
		for end < len(input) && input[end] != '\n' {
			end++
		}
		for end > start + 2 && input[end - 1] == '\r' {
			end--
		}
		return end, nil
	}
	if bytes.HasPrefix(input[start:], []byte("/*")) {
		closing := bytes.Index(input[start + 2:], []byte("*/"))
		if closing < 0 {
			return len(input), errors.New("unterminated block comment")
		}
		return start + 2 + closing + 2, nil
	}
	return 0, fmt.Errorf("comment token at byte %d has no comment prefix", start)
}

func rawStringEnd(input []byte, start int) (int, error) {
	closing := bytes.IndexByte(input[start + 1:], '`')
	if closing < 0 {
		return len(input), errors.New("unterminated raw string")
	}
	return start + 1 + closing + 1, nil
}

// quotedEnd returns the end of an interpreted string or rune literal. As
// in the Go scanner, only a newline ends one early: a raw carriage return is
// part of the literal.
func quotedEnd(input []byte, start int, quote byte) (int, error) {
	for offset := start + 1; offset < len(input); offset++ {
		switch input[offset] {
		case '\\':
			// An escape never takes the newline that ends the literal.
			if offset + 1 < len(input) && input[offset + 1] != '\n' {
				offset++
			}
		case quote:
			return offset + 1, nil
		case '\n':
			return offset, errors.New("unterminated quoted literal")
		}
	}
	return len(input), errors.New("unterminated quoted literal")
}

// ledgerError reports the error buildPieces reports for tokens, without
// building the pieces.
func ledgerError(input []byte, tokens []Token) error {
	cursor := 0
	for _, item := range tokens {
		if item.Range.End < item.Range.Start ||
			item.Range.End > len(input) ||
			(item.Range.Start != item.Range.End && item.Range.Start < cursor) {
			return fmt.Errorf(
				"invalid or overlapping token range [%d,%d)",
				item.Range.Start,
				item.Range.End,
			)
		}
		if item.Range.End > item.Range.Start {
			cursor = item.Range.End
		}
	}
	return nil
}

func buildPieces(input []byte, tokens []Token) ([]Piece, error) {
	result := make([]Piece, 0, len(tokens) * 2 + 1)
	cursor := 0
	for _, item := range tokens {
		if item.Range.End < item.Range.Start || item.Range.End > len(input) {
			result = appendRemainingTrivia(result, input, cursor)
			return result, fmt.Errorf(
				"invalid or overlapping token range [%d,%d)",
				item.Range.Start,
				item.Range.End,
			)
		}
		if item.Range.Start == item.Range.End {
			continue
		}
		if item.Range.Start < cursor {
			result = appendRemainingTrivia(result, input, cursor)
			return result, fmt.Errorf(
				"invalid or overlapping token range [%d,%d)",
				item.Range.Start,
				item.Range.End,
			)
		}
		if item.Range.Start > cursor {
			result = append(
				result,
				physicalPiece(PieceTrivia, input, cursor, item.Range.Start),
			)
		}
		if item.Range.End > item.Range.Start {
			result = append(
				result,
				physicalPiece(PieceToken, input, item.Range.Start, item.Range.End),
			)
			cursor = item.Range.End
		}
	}
	result = appendRemainingTrivia(result, input, cursor)
	return result, nil
}

func appendRemainingTrivia(result []Piece, input []byte, cursor int) []Piece {
	if cursor < len(input) {
		result = append(result, physicalPiece(PieceTrivia, input, cursor, len(input)))
	}
	return result
}

func physicalPiece(kind PieceKind, input []byte, start, end int) Piece {
	return Piece{
		Kind: kind,
		Range: Range{Start: start, End: end},
		Raw: bytes.Clone(input[start:end]),
	}
}

func buildTrivia(input []byte, text string, tokens []Token) []Trivia {
	result := make([]Trivia, 0, len(tokens) + 1)
	appendGap := func(start, end int) {
		if start == end {
			return
		}
		if start == 0 && end >= 3 && bytes.Equal(input[:3], []byte{0xef, 0xbb, 0xbf}) {
			result = append(
				result,
				Trivia{
					Kind: TriviaBOM,
					Range: Range{Start: 0, End: 3},
					Raw: text[:3],
				},
			)
			start = 3
		}
		if start < end {
			result = append(
				result,
				Trivia{
					Kind: TriviaWhitespace,
					Range: Range{Start: start, End: end},
					Raw: text[start:end],
				},
			)
		}
	}

	cursor := 0
	for _, item := range tokens {
		if item.Range.Start == item.Range.End {
			continue
		}
		appendGap(cursor, item.Range.Start)
		cursor = item.Range.End
	}
	appendGap(cursor, len(input))
	return result
}

func buildComments(tokens []Token) []Comment {
	result := make([]Comment, 0)
	for _, item := range tokens {
		if item.Kind == token.COMMENT {
			result = append(
				result,
				Comment{
					ID: CommentID(len(result)),
					Range: item.Range,
					Raw: item.Raw,
				},
			)
		}
	}
	return result
}

func classifyDirectives(tokens []Token, syntax *ast.File, tokenFile *token.File) []Directive {
	result := make([]Directive, 0)
	for _, item := range tokens {
		if item.Kind != token.COMMENT {
			continue
		}
		kind, found := directiveKind(item.Raw)
		if found {
			result = append(
				result,
				Directive{Kind: kind, Range: item.Range, Raw: item.Raw},
			)
		}
	}
	result = append(
		result,
		cgoDirectives(
			tokens,
			syntax,
			func(position token.Pos) (int, bool) {
				if !position.IsValid() || tokenFile == nil {
					return 0, false
				}
				offset := tokenFile.Offset(position)
				return offset, offset >= 0
			},
		)...,
	)
	sort.SliceStable(
		result,
		func(left, right int) bool {
			if result[left].Range.Start != result[right].Range.Start {
				return result[left].Range.Start < result[right].Range.Start
			}
			return result[left].Kind < result[right].Kind
		},
	)
	return result
}

func cgoDirectives(
	tokens []Token,
	syntax *ast.File,
	physicalOffset func(token.Pos) (int, bool),
) []Directive {
	if syntax == nil {
		return nil
	}
	commentsByStart := make(map[int]Token)
	for _, item := range tokens {
		if item.Kind == token.COMMENT {
			commentsByStart[item.Range.Start] = item
		}
	}
	var result []Directive
	for _, declaration := range syntax.Decls {
		imports, ok := declaration.(*ast.GenDecl)
		if !ok || imports.Tok != token.IMPORT {
			continue
		}
		for _, rawSpec := range imports.Specs {
			spec, ok := rawSpec.(*ast.ImportSpec)
			if !ok {
				continue
			}
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path != "C" {
				continue
			}
			group := spec.Doc
			if group == nil && len(imports.Specs) == 1 {
				group = imports.Doc
			}
			if group == nil {
				continue
			}
			for _, item := range group.List {
				physicalStart, mapped := physicalOffset(item.Slash)
				if !mapped {
					continue
				}
				comment, found := commentsByStart[physicalStart]
				if found {
					result = append(
						result,
						Directive{
							Kind: DirectiveCgoPreamble,
							Range: comment.Range,
							Raw: comment.Raw,
						},
					)
				}
			}
		}
	}
	return result
}

func directiveKind(raw string) (DirectiveKind, bool) {
	// The Go scanner strips carriage returns from a line comment's text, so
	// a directive reads the same with them as go/ast reads it.
	if strings.HasPrefix(raw, "//") {
		raw = strings.ReplaceAll(raw, "\r", "")
	}
	switch {
	case constraint.IsGoBuild(raw), constraint.IsPlusBuild(raw):
		return DirectiveBuildConstraint, true
	case hasDirectivePrefix(raw, "//go:generate"):
		return DirectiveGoGenerate, true
	case hasDirectivePrefix(raw, "//go:embed"):
		return DirectiveGoEmbed, true
	case strings.HasPrefix(raw, "//line "), strings.HasPrefix(raw, "/*line "):
		return DirectiveLine, true
	case hasDirectivePrefix(raw, "//glippy:wire"):
		return DirectiveGlippyWire, true
	case strings.HasPrefix(raw, "//glippy:"):
		return DirectiveGlippySuppression, true
	case strings.HasPrefix(raw, "//gox:"):
		return DirectiveLegacyGoxSuppression, true
	case isNolintDirective(raw):
		return DirectiveExternalSuppression, true
	case strings.HasPrefix(raw, "//go:"):
		return DirectiveCompiler, true
	case isGeneratedMarker(raw):
		return DirectiveGenerated, true
	default:
		return 0, false
	}
}

// isGeneratedMarker reports whether raw has the generated-file marker form.
// The prefix and suffix must not share their separating space, as in
// go/ast.IsGenerated.
func isGeneratedMarker(raw string) bool {
	rest, found := strings.CutPrefix(raw, "// Code generated ")
	return found && strings.HasSuffix(rest, " DO NOT EDIT.")
}

func isNolintDirective(raw string) bool {
	return raw == "//nolint" ||
		strings.HasPrefix(raw, "//nolint:") ||
		strings.HasPrefix(raw, "//nolint ") ||
		strings.HasPrefix(raw, "//nolint\t")
}

func hasDirectivePrefix(raw, prefix string) bool {
	return raw == prefix ||
		strings.HasPrefix(raw, prefix + " ") ||
		strings.HasPrefix(raw, prefix + "\t")
}

func validateDirectives(directives []Directive) error {
	var result error
	for _, directive := range directives {
		if directive.Kind != DirectiveBuildConstraint {
			continue
		}
		if _, err := constraint.Parse(directive.Raw); err != nil {
			result = errors.Join(
				result,
				fmt.Errorf(
					"invalid build constraint at byte %d: %w",
					directive.Range.Start,
					err,
				),
			)
		}
	}
	return result
}

func inspectMetadata(input []byte, tokens []Token, directives []Directive) Metadata {
	metadata := inspectNewlines(input)
	metadata.Generated = hasGeneratedHeader(tokens, directives)
	return metadata
}

// inspectNewlines returns the metadata that depends only on physical bytes.
func inspectNewlines(input []byte) Metadata {
	lf := 0
	crlf := 0
	for index, value := range input {
		if value != '\n' {
			continue
		}
		if index > 0 && input[index - 1] == '\r' {
			crlf++
		} else {
			lf++
		}
	}
	newlines := NewlineNone
	switch {
	case lf > 0 && crlf > 0:
		newlines = NewlineMixed
	case lf > 0:
		newlines = NewlineLF
	case crlf > 0:
		newlines = NewlineCRLF
	}
	return Metadata{
		HasBOM: bytes.HasPrefix(input, []byte{0xef, 0xbb, 0xbf}),
		Newlines: newlines,
		FinalNewline: len(input) > 0 && input[len(input) - 1] == '\n',
	}
}

// hasGeneratedHeader reports whether a generated-file marker precedes the
// package clause, which go/ast.IsGenerated requires. A marker anywhere else,
// such as a trailing comment or one inside a declaration, does not make the
// file generated.
func hasGeneratedHeader(tokens []Token, directives []Directive) bool {
	packageStart := -1
	for _, item := range tokens {
		if item.Kind == token.COMMENT {
			continue
		}
		if item.Kind == token.PACKAGE {
			packageStart = item.Range.Start
		}
		break
	}
	for _, directive := range directives {
		if directive.Kind == DirectiveGenerated && directive.Range.Start < packageStart {
			return true
		}
	}
	return false
}
