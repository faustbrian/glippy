// Package baseline owns deterministic, source-bound lint adoption waivers.
package baseline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// SchemaVersion is the baseline document version Glippy generates. Its
// fingerprint covers a finding's enclosing declaration and its exact source
// span, or the source token at its position when it has no span.
const SchemaVersion = 2

// LegacySchemaVersion is the deprecated version that Glippy 1.5 and earlier
// generated. Its
// fingerprint covers only the exact source span, so findings with the same
// span text, or with no span, anywhere in one file share an entry. Glippy still
// applies such documents unchanged; regenerating one produces SchemaVersion.
const LegacySchemaVersion = 1

const (
	legacyFingerprintDomain = "glippy-baseline-source-v1\x00"
	fingerprintDomain = "glippy-baseline-source-v2\x00"
)

// Document is one portable, deterministic lint baseline.
type Document struct {
	SchemaVersion int `json:"schema_version"`
	Entries []Entry `json:"entries"`
}

// Entry suppresses an exact number of structurally identical diagnostics.
type Entry struct {
	RuleID string `json:"rule_id"`
	Path string `json:"path"`
	MessageKey string `json:"message_key"`
	SourceFingerprint string `json:"source_fingerprint"`
	Count int `json:"count"`
	Reason string `json:"reason,omitempty"`
	ExpiresOn string `json:"expires_on,omitempty"`
}

// ParseOptions supplies registry identity for strict baseline validation.
type ParseOptions struct {
	KnownRules []string
}

// InputFile binds diagnostics to the exact immutable source used to produce them.
type InputFile struct {
	File *source.File
	Diagnostics []rules.Diagnostic
}

// ProblemKind classifies an adoption waiver that no longer applies.
type ProblemKind string

const (
	// ProblemStale identifies an unused baseline count.
	ProblemStale ProblemKind = "stale"
	// ProblemExpired identifies an entry disabled by the configured cutoff.
	ProblemExpired ProblemKind = "expired"
)

// Problem is one deterministic baseline policy finding.
type Problem struct {
	Kind ProblemKind
	Entry Entry
	Remaining int
}

// ApplyOptions controls explicit stale and expiry policy.
type ApplyOptions struct {
	ReportStale bool
	ExpiryCutoff string
	Incomplete bool
}

// AppliedFile separates visible diagnostics from baseline-owned diagnostics.
type AppliedFile struct {
	Path string
	Diagnostics []rules.Diagnostic
	Baselined []rules.Diagnostic
}

// ApplyResult is one complete baseline application over exact input files.
type ApplyResult struct {
	Files []AppliedFile
	Problems []Problem
}

type entryKey struct {
	RuleID string
	Path string
	MessageKey string
	SourceFingerprint string
}

// Parse strictly decodes and validates one baseline document.
func Parse(name string, input []byte, options ParseOptions) (Document, error) {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return Document{}, fmt.Errorf("%s: decode baseline: %w", name, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return Document{}, fmt.Errorf(
				"%s: decode baseline: trailing JSON value",
				name,
			)
		}
		return Document{}, fmt.Errorf("%s: decode baseline: %w", name, err)
	}
	known := make(map[string]struct{}, len(options.KnownRules))
	for _, ruleID := range options.KnownRules {
		known[ruleID] = struct{}{}
	}
	if err := validateDocument(document, known); err != nil {
		return Document{}, fmt.Errorf("%s: %w", name, err)
	}
	document.Entries = canonicalEntries(document.Entries)
	return document, nil
}

// Encode returns the canonical indented representation with one final newline.
func Encode(document Document) ([]byte, error) {
	if err := validateDocument(document, nil); err != nil {
		return nil, err
	}
	document.Entries = canonicalEntries(document.Entries)
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode baseline: %w", err)
	}
	return append(encoded, '\n'), nil
}

// Generate creates one portable document from visible source diagnostics.
func Generate(root string, inputs []InputFile) (Document, error) {
	if err := validateRoot(root); err != nil {
		return Document{}, err
	}
	counts := make(map[entryKey]int)
	for _, input := range inputs {
		portable, err := portablePath(root, input.File)
		if err != nil {
			return Document{}, err
		}
		declarations := newDeclarationIndex(input.File)
		for _, diagnostic := range input.Diagnostics {
			key, _, err := diagnosticKeys(
				SchemaVersion,
				portable,
				input.File,
				declarations,
				diagnostic,
			)
			if err != nil {
				return Document{}, err
			}
			counts[key]++
		}
	}
	entries := make([]Entry, 0, len(counts))
	for key, count := range counts {
		entries = append(entries, entryFromKey(key, count))
	}
	return Document{SchemaVersion: SchemaVersion, Entries: canonicalEntries(entries)}, nil
}

// Apply consumes exact baseline counts without hiding changed diagnostics.
func Apply(
	root string,
	document Document,
	inputs []InputFile,
	options ApplyOptions,
) (ApplyResult, error) {
	if err := validateRoot(root); err != nil {
		return ApplyResult{}, err
	}
	if err := validateDocument(document, nil); err != nil {
		return ApplyResult{}, err
	}
	if options.ExpiryCutoff != "" {
		if err := validateDate(options.ExpiryCutoff); err != nil {
			return ApplyResult{}, fmt.Errorf("baseline expiry cutoff: %w", err)
		}
	}
	entries := canonicalEntries(document.Entries)
	remaining := make(map[entryKey]int, len(entries))
	expired := make(map[entryKey]bool, len(entries))
	observed := make(map[entryKey]int, len(entries))
	for _, entry := range entries {
		key := keyFromEntry(entry)
		if options.ExpiryCutoff != "" &&
			entry.ExpiresOn != "" &&
			entry.ExpiresOn <= options.ExpiryCutoff {
			expired[key] = true
			continue
		}
		remaining[key] = entry.Count
	}
	result := ApplyResult{Files: make([]AppliedFile, 0, len(inputs)), Problems: []Problem{}}
	seenPaths := make(map[string]struct{}, len(inputs))
	for _, input := range inputs {
		portable, err := portablePath(root, input.File)
		if err != nil {
			return ApplyResult{}, err
		}
		if _, duplicate := seenPaths[portable]; duplicate {
			return ApplyResult{}, fmt.Errorf(
				"duplicate baseline input path %q",
				portable,
			)
		}
		seenPaths[portable] = struct{}{}
		applied := AppliedFile{
			Path: input.File.Path(),
			Diagnostics: make([]rules.Diagnostic, 0, len(input.Diagnostics)),
			Baselined: make([]rules.Diagnostic, 0),
		}
		declarations := newDeclarationIndex(input.File)
		for _, diagnostic := range input.Diagnostics {
			key, earlier, err := diagnosticKeys(
				document.SchemaVersion,
				portable,
				input.File,
				declarations,
				diagnostic,
			)
			if err != nil {
				return ApplyResult{}, err
			}
			// An entry generated when the finding had an earlier range,
			// such as its start alone, still owns it.
			keys := append([]entryKey{key}, earlier...)
			baselined := false
			for _, candidate := range keys {
				observed[candidate]++
				if !expired[candidate] && remaining[candidate] > 0 {
					remaining[candidate]--
					baselined = true
					break
				}
			}
			if baselined {
				applied.Baselined = append(applied.Baselined, diagnostic)
				continue
			}
			applied.Diagnostics = append(applied.Diagnostics, diagnostic)
		}
		result.Files = append(result.Files, applied)
	}
	for _, entry := range entries {
		if _, analyzed := seenPaths[entry.Path]; !analyzed {
			continue
		}
		key := keyFromEntry(entry)
		if expired[key] && (!options.Incomplete || observed[key] > 0) {
			result.Problems = append(
				result.Problems,
				Problem{Kind: ProblemExpired, Entry: entry, Remaining: entry.Count},
			)
			continue
		}
		if options.ReportStale && !options.Incomplete && remaining[key] > 0 {
			result.Problems = append(
				result.Problems,
				Problem{
					Kind: ProblemStale,
					Entry: entry,
					Remaining: remaining[key],
				},
			)
		}
	}
	return result, nil
}

// ValidPath reports whether a baseline entry or configured document path is portable.
func ValidPath(value string) bool {
	return value != "" &&
		!strings.Contains(value, "\\") &&
		!strings.ContainsAny(value, ":\x00") &&
		!strings.HasPrefix(value, "/") &&
		path.Clean(value) == value &&
		value != "." &&
		value != ".." &&
		!strings.HasPrefix(value, "../")
}

func validateDocument(document Document, known map[string]struct{}) error {
	if document.SchemaVersion != SchemaVersion &&
		document.SchemaVersion != LegacySchemaVersion {
		return fmt.Errorf("unsupported baseline schema version %d", document.SchemaVersion)
	}
	if document.Entries == nil {
		return fmt.Errorf("baseline entries must be an array")
	}
	seen := make(map[entryKey]struct{}, len(document.Entries))
	for index, entry := range document.Entries {
		if entry.RuleID == "" {
			return fmt.Errorf("baseline entry %d has no rule ID", index)
		}
		if known != nil {
			if _, found := known[entry.RuleID]; !found {
				return fmt.Errorf(
					"baseline entry %d has unknown rule %q",
					index,
					entry.RuleID,
				)
			}
		}
		if !ValidPath(entry.Path) {
			return fmt.Errorf(
				"baseline entry %d path %q is not a portable relative path",
				index,
				entry.Path,
			)
		}
		if entry.MessageKey == "" {
			return fmt.Errorf("baseline entry %d has no message key", index)
		}
		decoded, err := hex.DecodeString(entry.SourceFingerprint)
		if err != nil ||
			len(decoded) != sha256.Size ||
			entry.SourceFingerprint != strings.ToLower(entry.SourceFingerprint) {
			return fmt.Errorf(
				"baseline entry %d source fingerprint must be lowercase SHA-256",
				index,
			)
		}
		if entry.Count <= 0 {
			return fmt.Errorf("baseline entry %d count must be positive", index)
		}
		if entry.ExpiresOn != "" {
			if err := validateDate(entry.ExpiresOn); err != nil {
				return fmt.Errorf("baseline entry %d expires_on: %w", index, err)
			}
		}
		key := keyFromEntry(entry)
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("duplicate baseline entry for %s", describeKey(key))
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateDate(value string) error {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil || parsed.Format(time.DateOnly) != value {
		return fmt.Errorf("must be a valid YYYY-MM-DD date")
	}
	return nil
}

func validateRoot(root string) error {
	if root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return fmt.Errorf("baseline root %q is not normalized absolute", root)
	}
	return nil
}

func portablePath(root string, file *source.File) (string, error) {
	if file == nil {
		return "", fmt.Errorf("baseline input requires a source file")
	}
	filePath := file.Path()
	if !filepath.IsAbs(filePath) || filepath.Clean(filePath) != filePath {
		return "", fmt.Errorf(
			"baseline source path %q is not normalized absolute",
			filePath,
		)
	}
	relative, err := filepath.Rel(root, filePath)
	if err != nil {
		return "", fmt.Errorf("baseline source path %q: %w", filePath, err)
	}
	portable := filepath.ToSlash(relative)
	if !ValidPath(portable) {
		return "", fmt.Errorf("baseline source path %q is outside root %q", filePath, root)
	}
	return portable, nil
}

// diagnosticKeys returns the entry key that identifies a diagnostic, and the
// keys of the earlier ranges older releases reported for the same finding:
// its start alone, when the diagnostic was widened from a point, and the
// ranges that ended short at a block or line comment holding carriage
// returns. A finding
// that never had such an earlier range has no earlier keys, so it never
// matches an entry of a different finding.
func diagnosticKeys(
	version int,
	portable string,
	file *source.File,
	declarations *declarationIndex,
	diagnostic rules.Diagnostic,
) (entryKey, []entryKey, error) {
	if diagnostic.RuleID == "" || diagnostic.MessageKey == "" {
		return entryKey{}, nil, fmt.Errorf(
			"baseline diagnostic has no rule ID or message key",
		)
	}
	if diagnostic.Path != file.Path() || diagnostic.Digest != file.Digest() {
		return entryKey{}, nil, fmt.Errorf(
			"baseline diagnostic source identity does not match %q",
			file.Path(),
		)
	}
	span, valid := file.Slice(diagnostic.Range)
	if !valid {
		return entryKey{}, nil, fmt.Errorf(
			"baseline diagnostic %q has invalid source range",
			diagnostic.RuleID,
		)
	}
	key := entryKey{
		RuleID: diagnostic.RuleID,
		Path: portable,
		MessageKey: diagnostic.MessageKey,
		SourceFingerprint: sourceFingerprint(
			version,
			declarations,
			diagnostic.Range.Start,
			span,
		),
	}
	var earlier []entryKey
	if diagnostic.WidenedFromPoint && span != "" {
		point := key
		point.SourceFingerprint = sourceFingerprint(
			version,
			declarations,
			diagnostic.Range.Start,
			"",
		)
		earlier = append(earlier, point)
	}
	for _, short := range shortCommentSpans(file, diagnostic.Range, span) {
		shortened := key
		shortened.SourceFingerprint = sourceFingerprint(
			version,
			declarations,
			diagnostic.Range.Start,
			short,
		)
		earlier = append(earlier, shortened)
	}
	return key, earlier, nil
}

// strippedCarriageReturns counts the carriage returns go/scanner strips from
// a block comment's text. Like the scanner's stripCR it keeps a \r that
// follows a * and precedes a /, other than straight after the opening /*,
// because dropping it would close the comment early.
func strippedCarriageReturns(raw string) int {
	kept := make([]byte, 0, len(raw))
	for index := 0; index < len(raw); index++ {
		character := raw[index]
		if character == '\r' &&
			!(len(kept) > len("/*") &&
				kept[len(kept) - 1] == '*' &&
				index + 1 < len(raw) &&
				raw[index + 1] == '/') {
			continue
		}
		kept = append(kept, character)
	}
	return len(raw) - len(kept)
}

// shortCommentSpans returns the spans a range had in older releases when it
// ends at a comment holding carriage returns. go/ast measures
// ast.Comment.End from the comment text, from which the scanner strips every
// \r, so a range taken from it ended one byte short per \r: before
// DEVELOP-6805 for a block comment, and before DEVELOP-7371 for a line
// comment. Before DEVELOP-7371 a line comment also ended at its first
// carriage return, so a range taken from the comment token, which may start
// inside the comment, stopped there.
func shortCommentSpans(file *source.File, range_ source.Range, span string) []string {
	if range_.End == range_.Start {
		return nil
	}
	last, valid := file.TokensInRange(source.Range{Start: range_.End - 1, End: range_.End})
	if !valid || len(last) != 1 {
		return nil
	}
	comment := last[0]
	if comment.Kind != token.COMMENT || comment.Range.End != range_.End {
		return nil
	}
	if strings.HasPrefix(comment.Raw, "//") {
		index := strings.IndexByte(comment.Raw, '\r')
		if index < 0 {
			return nil
		}
		var spans []string
		if range_.Start <= comment.Range.Start + index {
			spans = append(spans, span[:len(span) - (len(comment.Raw) - index)])
		}
		if comment.Range.Start >= range_.Start {
			spans = append(spans, span[:len(span) - strings.Count(comment.Raw, "\r")])
		}
		return spans
	}
	if !strings.HasPrefix(comment.Raw, "/*") || comment.Range.Start < range_.Start {
		return nil
	}
	carriageReturns := strippedCarriageReturns(comment.Raw)
	if carriageReturns == 0 {
		return nil
	}
	return []string{span[:len(span) - carriageReturns]}
}

func sourceFingerprint(version int, declarations *declarationIndex, start int, span string) string {
	hash := sha256.New()
	if version == LegacySchemaVersion {
		_, _ = hash.Write([]byte(legacyFingerprintDomain))
		_, _ = hash.Write([]byte(span))
	} else {
		// The enclosing declaration separates findings whose span text
		// repeats in a file. A finding reported at a position, as policy
		// analyzers report them, has no span, so the source token that
		// starts there identifies it instead. Message wording is never part
		// of the identity.
		_, _ = hash.Write([]byte(fingerprintDomain))
		_, _ = hash.Write([]byte(declarations.name(start)))
		if span == "" {
			_, _ = hash.Write([]byte("\x00token\x00"))
			_, _ = hash.Write([]byte(declarations.tokenAt(start)))
		} else {
			_, _ = hash.Write([]byte("\x00span\x00"))
			_, _ = hash.Write([]byte(span))
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// tokenAt returns the spelling of the Go token that starts at offset, such as
// an identifier, keyword, operator, literal or comment, or "" at the end of
// the file. The file's bytes are copied once, on first use.
func (index *declarationIndex) tokenAt(offset int) string {
	if index.bytes == nil {
		index.bytes = index.file.Bytes()
	}
	rest := index.bytes[offset:]
	fileSet := token.NewFileSet()
	var tokens scanner.Scanner
	tokens.Init(fileSet.AddFile("", -1, len(rest)), rest, nil, scanner.ScanComments)
	_, kind, literal := tokens.Scan()
	if literal != "" && kind != token.SEMICOLON {
		return literal
	}
	if kind == token.EOF {
		return ""
	}
	return kind.String()
}

// declarationIndex names the top-level declaration, or the specification of a
// grouped declaration, that contains a byte offset. It reads the file's syntax
// once, on first use.
type declarationIndex struct {
	file *source.File
	read bool
	spans []declarationSpan
	bytes []byte
}

// declarationSpan covers a declaration or specification from the start of its
// doc comment to its end.
type declarationSpan struct {
	start, end int
	name string
}

func newDeclarationIndex(file *source.File) *declarationIndex {
	return &declarationIndex{file: file}
}

// name identifies the declaration that contains offset, such as
// "func (*Cache).Load", "type Cache" or, inside a grouped declaration,
// "const Limit". A position outside every declaration belongs to the file.
// Declarations that share a name, such as several func init or var _, share
// an identity.
func (index *declarationIndex) name(offset int) string {
	if !index.read {
		index.read = true
		index.spans = readDeclarations(index.file)
	}
	for _, span := range index.spans {
		if offset >= span.start && offset < span.end {
			return span.name
		}
	}
	return "file"
}

// readDeclarations lists a file's declarations, with each specification of a
// grouped declaration before the group itself so the narrowest span matches
// first. A file that does not parse has no declarations.
func readDeclarations(file *source.File) []declarationSpan {
	var spans []declarationSpan
	_ = file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			tokenFile := fileSet.File(syntax.Pos())
			span := func(
				doc *ast.CommentGroup,
				node ast.Node,
				name string,
			) declarationSpan {
				start := node.Pos()
				if doc != nil {
					start = doc.Pos()
				}
				return declarationSpan{
					start: tokenFile.Offset(start),
					end: tokenFile.Offset(node.End()),
					name: name,
				}
			}
			for _, declaration := range syntax.Decls {
				if function, isFunction := declaration.(*ast.FuncDecl); isFunction {
					spans = append(
						spans,
						span(
							function.Doc,
							function,
							functionName(function),
						),
					)
					continue
				}
				general := declaration.(*ast.GenDecl)
				group := general.Tok.String()
				for _, specification := range general.Specs {
					doc, name := specificationName(specification)
					spans = append(
						spans,
						span(doc, specification, group + " " + name),
					)
					if !general.Lparen.IsValid() {
						group += " " + name
					}
				}
				spans = append(spans, span(general.Doc, general, group))
			}
			return nil
		},
	)
	return spans
}

func functionName(function *ast.FuncDecl) string {
	if function.Recv == nil {
		return "func " + function.Name.Name
	}
	receiver := ""
	if len(function.Recv.List) != 0 {
		receiver = types.ExprString(function.Recv.List[0].Type)
	}
	return "func (" + receiver + ")." + function.Name.Name
}

// specificationName returns a specification's doc comment and the names it
// declares; an import is named by its path.
func specificationName(specification ast.Spec) (*ast.CommentGroup, string) {
	switch specification := specification.(type) {
	case *ast.ImportSpec:
		return specification.Doc, specification.Path.Value
	case *ast.TypeSpec:
		return specification.Doc, specification.Name.Name
	default:
		value := specification.(*ast.ValueSpec)
		names := make([]string, 0, len(value.Names))
		for _, identifier := range value.Names {
			names = append(names, identifier.Name)
		}
		return value.Doc, strings.Join(names, ",")
	}
}

func canonicalEntries(entries []Entry) []Entry {
	result := slices.Clone(entries)
	if result == nil {
		result = []Entry{}
	}
	sort.Slice(
		result,
		func(first, second int) bool {
			left := keyFromEntry(result[first])
			right := keyFromEntry(result[second])
			if left.Path != right.Path {
				return left.Path < right.Path
			}
			if left.RuleID != right.RuleID {
				return left.RuleID < right.RuleID
			}
			if left.MessageKey != right.MessageKey {
				return left.MessageKey < right.MessageKey
			}
			return left.SourceFingerprint < right.SourceFingerprint
		},
	)
	return result
}

func keyFromEntry(entry Entry) entryKey {
	return entryKey{
		RuleID: entry.RuleID,
		Path: entry.Path,
		MessageKey: entry.MessageKey,
		SourceFingerprint: entry.SourceFingerprint,
	}
}

func entryFromKey(key entryKey, count int) Entry {
	return Entry{
		RuleID: key.RuleID,
		Path: key.Path,
		MessageKey: key.MessageKey,
		SourceFingerprint: key.SourceFingerprint,
		Count: count,
	}
}

func describeKey(key entryKey) string {
	return fmt.Sprintf(
		"%s/%s/%s/%s",
		key.Path,
		key.RuleID,
		key.MessageKey,
		key.SourceFingerprint,
	)
}
