package fix

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	pathpkg "path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"github.com/faustbrian/glippy/internal/suppressions"
	"golang.org/x/mod/module"
	"golang.org/x/tools/go/ast/astutil"
)

type importIdentity struct {
	name string
	path string
}

type unusedImportEdit struct {
	start int
	end int
	identities []importIdentity
}

func validateRequiredImportBindings(
	file *source.File,
	requirements []rules.ImportRequirement,
	names importNames,
) error {
	if file == nil {
		return fmt.Errorf("required import validation requires source")
	}
	seen := make(map[rules.ImportRequirement]struct{}, len(requirements))
	requiredNames := make(map[string]string, len(requirements))
	paths := make(map[string]string, len(requirements))
	for _, requirement := range requirements {
		if err := validateImportRequirement(requirement); err != nil {
			return err
		}
		if _, duplicate := seen[requirement]; duplicate {
			return fmt.Errorf(
				"required import path %q with name %q is duplicated",
				requirement.Path,
				requirement.Name,
			)
		}
		if path, found := requiredNames[requirement.Name];
			found && path != requirement.Path {
			return fmt.Errorf(
				"required import name %q has incompatible paths",
				requirement.Name,
			)
		}
		if name, found := paths[requirement.Path]; found && name != requirement.Name {
			return fmt.Errorf(
				"required import path %q has incompatible names",
				requirement.Path,
			)
		}
		seen[requirement] = struct{}{}
		requiredNames[requirement.Name] = requirement.Path
		paths[requirement.Path] = requirement.Name
	}
	return file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			bindings, paths, guessed := importedBindings(syntax, names)
			original := readGuessedImports(fileSet, syntax, names)
			declared := declaredPackageNames(syntax)
			for _, requirement := range requirements {
				if guessed[requirement.Path] {
					return guessedImportError(requirement.Path)
				}
				if path, found := bindings[requirement.Name]; found {
					if path != requirement.Path {
						return fmt.Errorf(
							"required import name %q already binds %q",
							requirement.Name,
							path,
						)
					}
					continue
				}
				if name, found := paths[requirement.Path];
					found && name != requirement.Name {
					return fmt.Errorf(
						"required import path %q already uses name %q",
						requirement.Path,
						name,
					)
				}
				if declared[requirement.Name] {
					return fmt.Errorf(
						"required import name %q conflicts with a source binding",
						requirement.Name,
					)
				}
				if err := guessedNameCollision(
					requirement,
					guessed,
					original,
					names,
				);
					err != nil {
					return err
				}
			}
			return nil
		},
	)
}

func coordinateImports(
	original *source.File,
	edited *source.File,
	requirements []rules.ImportRequirement,
	names importNames,
	formatter Formatter,
) ([]byte, []ImportChange, error) {
	guesses, err := validateNewRequiredSelectorBindings(original, edited, requirements, names)
	if err != nil {
		return nil, nil, err
	}
	withImports, additions, err := addRequiredImports(
		edited,
		requirements,
		guesses,
		names,
		formatter,
	)
	if err != nil {
		return nil, nil, err
	}
	coordinated, err := source.Load(edited.Path(), withImports)
	if err != nil {
		return nil, nil, fmt.Errorf("parse required imports: %w", err)
	}
	required := make(map[importIdentity]bool, len(requirements))
	for _, requirement := range requirements {
		required[importIdentity{name: requirement.Name, path: requirement.Path}] = true
	}
	withoutUnused, removals, err := pruneNewlyUnusedImports(
		original,
		coordinated,
		required,
		names,
	)
	if err != nil {
		return nil, nil, err
	}
	changes := append(additions, removals...)
	sortImportChanges(changes)
	return withoutUnused, changes, nil
}

func addRequiredImports(
	edited *source.File,
	requirements []rules.ImportRequirement,
	original guessedImports,
	names importNames,
	formatter Formatter,
) ([]byte, []ImportChange, error) {
	if edited == nil {
		return nil, nil, fmt.Errorf("required import coordination requires source")
	}
	if len(requirements) == 0 {
		return edited.Bytes(), []ImportChange{}, nil
	}
	for _, requirement := range requirements {
		if err := validateImportRequirement(requirement); err != nil {
			return nil, nil, err
		}
	}

	input := edited.Bytes()
	missing := make([]rules.ImportRequirement, 0, len(requirements))
	var insertion int
	var grouped *ast.GenDecl
	var placed bytes.Buffer
	err := edited.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			bindings, paths, guessed := importedBindings(syntax, names)
			declared := declaredPackageNames(syntax)
			for _, requirement := range requirements {
				if guessed[requirement.Path] {
					return guessedImportError(requirement.Path)
				}
				if path, found := bindings[requirement.Name]; found {
					if path != requirement.Path {
						return fmt.Errorf(
							"required import name %q already binds %q",
							requirement.Name,
							path,
						)
					}
					continue
				}
				if name, found := paths[requirement.Path]; found {
					return fmt.Errorf(
						"required import path %q already uses name %q",
						requirement.Path,
						name,
					)
				}
				if declared[requirement.Name] {
					return fmt.Errorf(
						"required import name %q conflicts with a source binding",
						requirement.Name,
					)
				}
				if err := guessedNameCollision(
					requirement,
					guessed,
					original,
					names,
				);
					err != nil {
					return err
				}
				missing = append(missing, requirement)
			}
			if len(missing) == 0 {
				return nil
			}
			if formatter == FormatterGofmt {
				return placeImportsLikeGoimports(
					&placed,
					fileSet,
					syntax,
					missing,
					names,
				)
			}
			imports := make([]*ast.GenDecl, 0)
			for _, declaration := range syntax.Decls {
				candidate, ok := declaration.(*ast.GenDecl)
				if ok && candidate.Tok == token.IMPORT {
					imports = append(imports, candidate)
				}
			}
			if len(imports) == 1 &&
				safeGroupedImportInsertion(fileSet, input, syntax, imports[0]) {
				grouped = imports[0]
				insertion = fileSet.PositionFor(grouped.Rparen, false).Offset
				return nil
			}
			if len(imports) != 0 {
				insertion = fullLineEnd(
					fileSet,
					input,
					imports[len(imports) - 1].End(),
				)
				return nil
			}
			insertion = fullLineEnd(fileSet, input, syntax.Name.End())
			return nil
		},
	)
	if err != nil {
		return nil, nil, fmt.Errorf("read required import bindings: %w", err)
	}
	if len(missing) == 0 {
		return input, []ImportChange{}, nil
	}
	changes := make([]ImportChange, len(missing))
	for index, requirement := range missing {
		changes[index] = ImportChange{
			Action: ImportAdd,
			Path: requirement.Path,
			Name: requirement.Name,
		}
	}
	sortImportChanges(changes)
	if formatter == FormatterGofmt {
		withImports := restoreByteOrderMark(input, placed.Bytes())
		placedFile, err := source.Load(edited.Path(), withImports)
		if err != nil {
			return nil, nil, fmt.Errorf("parse placed imports: %w", err)
		}
		if err := validatePlacedImports(edited, placedFile, missing); err != nil {
			return nil, nil, err
		}
		return withImports, changes, nil
	}

	var addition strings.Builder
	if grouped != nil {
		for _, requirement := range missing {
			addition.WriteString("\t")
			addition.WriteString(renderImportRequirement(requirement, names))
			addition.WriteByte('\n')
		}
	} else {
		for _, requirement := range missing {
			addition.WriteString("\nimport ")
			addition.WriteString(renderImportRequirement(requirement, names))
			addition.WriteByte('\n')
		}
	}
	result := make([]byte, 0, len(input) + addition.Len())
	result = append(result, input[:insertion]...)
	result = append(result, addition.String()...)
	result = append(result, input[insertion:]...)
	return result, changes, nil
}

// validatePlacedImports rejects a goimports-style import placement that
// changes a comment's text or order or the code a suppression owns, apart
// from the specifications it added and the parentheses of import
// declarations, which placement adds when it groups a lone import.
func validatePlacedImports(
	before *source.File,
	after *source.File,
	added []rules.ImportRequirement,
) error {
	if !slices.Equal(commentTexts(before), commentTexts(after)) {
		return errors.New("gofmt changed comment text or order")
	}
	paths := make(map[string]bool, len(added))
	for _, requirement := range added {
		paths[requirement.Path] = true
	}
	if err := suppressions.ValidateOwnedTextIgnoring(
		before,
		importPlacementTokens(before, nil),
		after,
		importPlacementTokens(after, paths),
	);
		err != nil {
		return fmt.Errorf("gofmt output failed suppression validation: %w", err)
	}
	return nil
}

// importPlacementTokens returns the ranges of the parentheses of every import
// declaration and of each import specification whose path is in added. A
// path a fix requires is never imported before placement, so the path alone
// identifies the added specification.
func importPlacementTokens(file *source.File, added map[string]bool) []source.Range {
	var ranges []source.Range
	_ = file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			physical := func(start, end token.Pos) source.Range {
				return source.Range{
					Start: fileSet.PositionFor(start, false).Offset,
					End: fileSet.PositionFor(end, false).Offset,
				}
			}
			for _, declaration := range syntax.Decls {
				imports, ok := declaration.(*ast.GenDecl)
				if !ok || imports.Tok != token.IMPORT {
					continue
				}
				if imports.Lparen.IsValid() {
					ranges = append(
						ranges,
						physical(imports.Lparen, imports.Lparen + 1),
						physical(imports.Rparen, imports.Rparen + 1),
					)
				}
				for _, specification := range imports.Specs {
					spec := specification.(*ast.ImportSpec)
					path, err := strconv.Unquote(spec.Path.Value)
					if err == nil && added[path] {
						ranges = append(
							ranges,
							physical(spec.Pos(), spec.End()),
						)
					}
				}
			}
			return nil
		},
	)
	return ranges
}

// placeImportsLikeGoimports adds each missing import where goimports adds a
// missing import: beside the existing import that shares the longest path
// prefix, grouping a lone import declaration first. It prints the file with
// gofmt, which the gofmt fix formatter applies afterwards anyway.
func placeImportsLikeGoimports(
	output *bytes.Buffer,
	fileSet *token.FileSet,
	syntax *ast.File,
	missing []rules.ImportRequirement,
	names importNames,
) error {
	for _, requirement := range missing {
		name := requirement.Name
		if bound, certain := names.name(requirement.Path); certain && bound == name {
			name = ""
		}
		astutil.AddNamedImport(fileSet, syntax, name, requirement.Path)
	}
	return format.Node(output, fileSet, syntax)
}

// importedBindings returns the names a file's imports bind, the name each
// imported path binds, and the paths imported unnamed under a name that is
// only guessed from the path.
func importedBindings(
	syntax *ast.File,
	names importNames,
) (map[string]string, map[string]string, map[string]bool) {
	bindings := make(map[string]string)
	paths := make(map[string]string)
	guessed := make(map[string]bool)
	for _, specification := range syntax.Imports {
		path, name, certain, found := rawImportBinding(specification, names)
		if found {
			paths[path] = name
			guessed[path] = guessed[path] || !certain
		}
		identity, eligible := importSpecIdentity(specification, names)
		if !eligible {
			continue
		}
		bindings[identity.name] = identity.path
	}
	return bindings, paths, guessed
}

// guessedImports holds the paths a file imports unnamed under a guessed
// name, and the qualifiers in that file that resolve to no certain binding.
type guessedImports struct {
	paths map[string]bool
	unresolved map[string]bool
}

// readGuessedImports reads the guessed imports and unresolved qualifiers of
// the original file, before any fix edits it.
func readGuessedImports(
	fileSet *token.FileSet,
	syntax *ast.File,
	names importNames,
) guessedImports {
	_, _, guessed := importedBindings(syntax, names)
	return guessedImports{
		paths: guessed,
		unresolved: unresolvedQualifiers(fileSet, syntax, names),
	}
}

// guessedNameCollision rejects adding a required import in a syntax-only
// run when another path imported unnamed under a guessed name may already
// bind the required name, as github.com/x/go-errors may declare errors. A
// second binding of a name does not compile. An import already in the
// original file may bind it only when that file uses the required name as
// an unresolved qualifier, since a compiling file uses each import it
// declares. An import the fix writes itself may bind any name. Typed runs
// record every import's name, and final validation checks the fixed file.
func guessedNameCollision(
	requirement rules.ImportRequirement,
	guessed map[string]bool,
	original guessedImports,
	names importNames,
) error {
	if names.typed() {
		return nil
	}
	others := make([]string, 0, len(guessed))
	for path, uncertain := range guessed {
		if !uncertain || path == requirement.Path {
			continue
		}
		if original.paths[path] && !original.unresolved[requirement.Name] {
			continue
		}
		others = append(others, path)
	}
	if len(others) == 0 {
		return nil
	}
	sort.Strings(others)
	return fmt.Errorf(
		"required import name %q may already be bound by import %q, whose name glippy cannot tell",
		requirement.Name,
		others[0],
	)
}

// guessedImportError rejects a required import whose path the file already
// imports unnamed under a guessed name. The import may not bind the required
// name, and a second import naming it may redeclare the name it does bind.
func guessedImportError(path string) error {
	return fmt.Errorf(
		"required import path %q is already imported, and glippy cannot tell which name it binds",
		path,
	)
}

// rawImportBinding returns an import's path, the name it binds, and whether
// that name is certain: written in the import, or recorded by the typed
// package.
func rawImportBinding(
	specification *ast.ImportSpec,
	names importNames,
) (path string, name string, certain bool, found bool) {
	if specification == nil || specification.Path == nil {
		return "", "", false, false
	}
	path, err := strconv.Unquote(specification.Path.Value)
	if err != nil || path == "" {
		return "", "", false, false
	}
	if specification.Name != nil {
		return path, specification.Name.Name, true, true
	}
	name, certain = names.name(path)
	return path, name, certain, true
}

// importNames holds the names of the packages a file imports, recorded by
// the typed package. An unnamed import without a recorded name is taken to
// bind the last element of its path, which is certain only for a standard
// library package, whose name comes from the generated standard library
// table. exports holds, for each dot-imported path, the exported names of
// the imported package.
type importNames struct {
	recorded map[string]string
	exports map[string][]string
}

// newImportNames wraps the recorded package names and dot import exports,
// either of which may be nil.
func newImportNames(recorded map[string]string, exports map[string][]string) importNames {
	return importNames{recorded: recorded, exports: exports}
}

// typed reports whether the names come from typed analysis, which also
// validates the fixed file.
func (n importNames) typed() bool {
	return n.recorded != nil
}

// name returns the name an unnamed import of path binds, and whether it is
// certain: recorded by the typed package, or listed in the standard library
// table.
func (n importNames) name(path string) (string, bool) {
	if name, found := n.recorded[path]; found {
		return name, true
	}
	if name, found := standardLibraryNames[path]; found {
		return name, true
	}
	return pathpkg.Base(path), false
}

//go:generate bash standard_library_names.sh

// standardLibraryNameList is the generated standard library table: one
// import path and its package name per line.
//
//go:embed standard_library_names.txt
var standardLibraryNameList string

// standardLibraryNames maps each standard library import path to the name
// its package clause declares, so math/rand/v2 binds rand. The shape of a
// path proves nothing: a module such as app can have dotless import paths
// of its own. A path missing from the table, for example one added by a
// newer toolchain, is uncertain, which keeps its import.
var standardLibraryNames = mustParseStandardLibraryNames(standardLibraryNameList)

// mustParseStandardLibraryNames parses the embedded table and panics when
// it is malformed, since that is a build defect.
func mustParseStandardLibraryNames(list string) map[string]string {
	names, err := parseStandardLibraryNames(list)
	if err != nil {
		panic(err)
	}
	return names
}

// parseStandardLibraryNames reads lines of an import path and a package
// name separated by one space. The path must be a valid import path and the
// name an identifier, which also rejects a carriage return left by a
// checkout that converted line endings.
func parseStandardLibraryNames(list string) (map[string]string, error) {
	names := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(list), "\n") {
		path, name, found := strings.Cut(line, " ")
		if !found || module.CheckImportPath(path) != nil || !token.IsIdentifier(name) {
			return nil, fmt.Errorf("malformed standard library name line %q", line)
		}
		if _, duplicate := names[path]; duplicate {
			return nil, fmt.Errorf("standard library path %s is listed twice", path)
		}
		names[path] = name
	}
	return names, nil
}

func validateImportRequirement(requirement rules.ImportRequirement) error {
	return requirement.Validate()
}

func declaredPackageNames(syntax *ast.File) map[string]bool {
	result := make(map[string]bool)
	for _, declaration := range syntax.Decls {
		switch value := declaration.(type) {
		case *ast.GenDecl:
			collectDeclaredGenNames(result, value)
		case *ast.FuncDecl:
			if value.Recv == nil {
				collectDeclaredIdent(result, value.Name)
			}
		}
	}
	return result
}

func collectDeclaredGenNames(result map[string]bool, declaration *ast.GenDecl) {
	if declaration == nil || declaration.Tok == token.IMPORT {
		return
	}
	for _, raw := range declaration.Specs {
		switch specification := raw.(type) {
		case *ast.TypeSpec:
			collectDeclaredIdent(result, specification.Name)
		case *ast.ValueSpec:
			for _, name := range specification.Names {
				collectDeclaredIdent(result, name)
			}
		}
	}
}

func collectDeclaredIdent(result map[string]bool, identifier *ast.Ident) {
	if identifier != nil && identifier.Name != "_" {
		result[identifier.Name] = true
	}
}

// validateNewRequiredSelectorBindings rejects a fix whose new selectors on a
// required name resolve to a local binding, and returns the original file's
// guessed imports.
func validateNewRequiredSelectorBindings(
	original *source.File,
	edited *source.File,
	requirements []rules.ImportRequirement,
	names importNames,
) (guessedImports, error) {
	if len(requirements) == 0 {
		return guessedImports{}, nil
	}
	if original == nil || edited == nil {
		return guessedImports{}, fmt.Errorf(
			"required selector validation requires source versions",
		)
	}
	originalCounts, fileSet, syntax, err := localSelectorCounts(
		original.Path(),
		original.Bytes(),
	)
	if err != nil {
		return guessedImports{}, err
	}
	guesses := readGuessedImports(fileSet, syntax, names)
	editedCounts, _, _, err := localSelectorCounts(edited.Path(), edited.Bytes())
	if err != nil {
		return guessedImports{}, err
	}
	for _, requirement := range requirements {
		for identity, count := range editedCounts {
			if identity.name == requirement.Name && count > originalCounts[identity] {
				return guessedImports{}, fmt.Errorf(
					"required import name %q resolves to a local source binding",
					requirement.Name,
				)
			}
		}
	}
	return guesses, nil
}

type localSelectorIdentity struct {
	name string
	selector string
}

func localSelectorCounts(
	path string,
	input []byte,
) (map[localSelectorIdentity]int, *token.FileSet, *ast.File, error) {
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, path, input, parser.ParseComments)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("resolve required import selectors: %w", err)
	}
	counts := make(map[localSelectorIdentity]int)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			identifier, _ := ast.Unparen(selector.X).(*ast.Ident)
			if identifier != nil && identifier.Obj != nil {
				counts[localSelectorIdentity{
					name: identifier.Name,
					selector: selector.Sel.Name,
				}]++
			}
			return true
		},
	)
	return counts, fileSet, syntax, nil
}

func safeGroupedImportInsertion(
	fileSet *token.FileSet,
	input []byte,
	syntax *ast.File,
	declaration *ast.GenDecl,
) bool {
	if fileSet == nil ||
		syntax == nil ||
		declaration == nil ||
		!declaration.Lparen.IsValid() ||
		!declaration.Rparen.IsValid() {
		return false
	}
	offset := fileSet.PositionFor(declaration.Rparen, false).Offset
	if offset < 0 || offset > len(input) {
		return false
	}
	lineStart := bytes.LastIndexByte(input[:offset], '\n') + 1
	if len(bytes.TrimSpace(input[lineStart:offset])) != 0 {
		return false
	}
	if len(declaration.Specs) == 0 {
		return false
	}
	lastLine := fileSet.
		PositionFor(declaration.Specs[len(declaration.Specs) - 1].End(), false).
		Line
	for _, group := range syntax.Comments {
		if group.Pos() <= declaration.Specs[len(declaration.Specs) - 1].End() ||
			group.End() >= declaration.Rparen {
			continue
		}
		if fileSet.PositionFor(group.Pos(), false).Line > lastLine {
			return false
		}
	}
	return true
}

func fullLineEnd(fileSet *token.FileSet, input []byte, position token.Pos) int {
	offset := fileSet.PositionFor(position, false).Offset
	if offset < 0 || offset > len(input) {
		return len(input)
	}
	for offset < len(input) && input[offset] != '\n' {
		offset++
	}
	if offset < len(input) {
		offset++
	}
	return offset
}

// renderImportRequirement writes a required import unnamed only when its name
// is certainly the one an unnamed import binds. A guessed name is written
// out, because the package may declare another one.
func renderImportRequirement(requirement rules.ImportRequirement, names importNames) string {
	quoted := strconv.Quote(requirement.Path)
	if name, certain := names.name(requirement.Path); certain && requirement.Name == name {
		return quoted
	}
	return requirement.Name + " " + quoted
}

func sortImportChanges(changes []ImportChange) {
	sort.Slice(
		changes,
		func(left, right int) bool {
			if changes[left].Path != changes[right].Path {
				return changes[left].Path < changes[right].Path
			}
			if changes[left].Name != changes[right].Name {
				return changes[left].Name < changes[right].Name
			}
			return changes[left].Action < changes[right].Action
		},
	)
}

// pruneNewlyUnusedImports removes the imports the fix made unused. An import
// whose name is certain is removed once the fix removed its last use. An
// import whose name is assumed is removed only when every selector
// qualifier left in the fixed file resolves, neither to a predeclared name
// nor to another assumed import; otherwise it is kept, and without type
// information, which would validate the kept import, the fix is rejected
// when the import may have become unused.
func pruneNewlyUnusedImports(
	original *source.File,
	edited *source.File,
	required map[importIdentity]bool,
	names importNames,
) ([]byte, []ImportChange, error) {
	if original == nil || edited == nil {
		return nil, nil, fmt.Errorf("import coordination requires source versions")
	}
	originalUses, originalUnresolved, originalDots, err := importUses(original, names)
	if err != nil {
		return nil, nil, err
	}
	input := edited.Bytes()
	edits := make([]unusedImportEdit, 0)
	err = edited.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			unusedDots, err := newlyUnusedDotImports(
				syntax,
				names,
				originalDots,
				dotImportUses(fileSet, syntax, names),
			)
			if err != nil {
				return err
			}
			var candidates []importIdentity
			uncertain := false
			for _, specification := range syntax.Imports {
				identity, eligible := importSpecIdentity(specification, names)
				if eligible && !required[identity] && originalUses[identity] {
					candidates = append(candidates, identity)
					uncertain = uncertain ||
						!certainBinding(specification, names)
				}
			}
			editedUses, unresolved := editedImportUses(
				fileSet,
				syntax,
				candidates,
				names,
				uncertain,
			)
			bound := make(map[string]int, len(syntax.Imports))
			for _, specification := range syntax.Imports {
				if identity, eligible := importSpecIdentity(specification, names);
					eligible {
					bound[identity.name]++
				}
			}
			for _, declaration := range syntax.Decls {
				imports, ok := declaration.(*ast.GenDecl)
				if !ok || imports.Tok != token.IMPORT {
					continue
				}
				unused := make(map[int]importIdentity)
				for index, raw := range imports.Specs {
					specification, _ := raw.(*ast.ImportSpec)
					if identity, found := unusedDots[specification]; found {
						unused[index] = identity
						continue
					}
					identity, eligible := importSpecIdentity(
						specification,
						names,
					)
					// Two imports binding one name cannot be told apart
					// from their uses, so neither is pruned. An import whose
					// name is only assumed is pruned only when every
					// qualifier left in the file resolves, because a
					// qualifier that does not may be its real name.
					if !eligible ||
						required[identity] ||
						!originalUses[identity] ||
						editedUses[identity] ||
						bound[identity.name] > 1 {
						continue
					}
					if !certainBinding(specification, names) && unresolved {
						// The fix removed every use under the assumed
						// name. Typed validation decides whether the kept
						// import is still used; without types nothing
						// would, so the fix is rejected instead of writing
						// a file that may not compile.
						if !names.typed() {
							return fmt.Errorf(
								"cannot prove whether import %q is still used",
								identity.path,
							)
						}
						continue
					}
					unused[index] = identity
				}
				if len(unused) == len(imports.Specs) && len(unused) != 0 {
					edit, ok := removableImportDeclarationRange(
						fileSet,
						input,
						imports,
					)
					if ok {
						edit.identities = make(
							[]importIdentity,
							0,
							len(unused),
						)
						for index := range imports.Specs {
							edit.identities = append(
								edit.identities,
								unused[index],
							)
						}
						edits = append(edits, edit)
					}
					continue
				}
				for index, identity := range unused {
					specification, _ := imports.Specs[index].(*ast.ImportSpec)
					edit, ok := removableImportRange(
						fileSet,
						input,
						imports,
						index,
						specification,
					)
					if ok {
						edit.identities = []importIdentity{identity}
						edits = append(edits, edit)
					}
				}
			}
			pruned := make(map[importIdentity]bool)
			for _, edit := range edits {
				for _, identity := range edit.identities {
					pruned[identity] = true
				}
			}
			return provableWithoutTypes(
				syntax,
				required,
				pruned,
				names,
				originalUnresolved,
			)
		},
	)
	if err != nil {
		return nil, nil, fmt.Errorf("read edited imports: %w", err)
	}
	if len(edits) == 0 {
		return input, []ImportChange{}, nil
	}
	sort.Slice(
		edits,
		func(left, right int) bool {
			return edits[left].start > edits[right].start
		},
	)
	result := bytes.Clone(input)
	changes := make([]ImportChange, 0, len(edits))
	for _, edit := range edits {
		if edit.start < 0 || edit.end < edit.start || edit.end > len(result) {
			return nil, nil, fmt.Errorf("coordinated import range is invalid")
		}
		result = append(result[:edit.start], result[edit.end:]...)
		for _, identity := range edit.identities {
			changes = append(
				changes,
				ImportChange{
					Action: ImportRemove,
					Path: identity.path,
					Name: identity.name,
				},
			)
		}
	}
	sortImportChanges(changes)
	return result, changes, nil
}

func removableImportDeclarationRange(
	fileSet *token.FileSet,
	input []byte,
	declaration *ast.GenDecl,
) (unusedImportEdit, bool) {
	if fileSet == nil || declaration == nil {
		return unusedImportEdit{}, false
	}
	start := declaration.Pos()
	if declaration.Doc != nil {
		start = declaration.Doc.Pos()
	}
	end := declaration.End()
	return fullPhysicalLines(fileSet, input, start, end)
}

// dotUses records, for one file, which dot-imported paths with known exports
// an unqualified identifier resolves to, and how often each unqualified
// identifier that resolves to nothing occurs.
type dotUses struct {
	used map[string]bool
	unresolved map[string]int
}

// dotImportUses type-checks syntax alone against stand-in packages, in
// which each dot-imported package with known exports holds them, and
// records which dot imports the file's unqualified identifiers use. A
// selector's name is never such a use, and an object of the checked
// package itself is not one even when its path names a dot import.
// Identifiers that define an object, or that resolve to nothing, are not
// uses; the latter are counted by name.
func dotImportUses(fileSet *token.FileSet, syntax *ast.File, names importNames) dotUses {
	result := dotUses{used: make(map[string]bool), unresolved: make(map[string]int)}
	exporters := make(map[string][]string)
	dotted := false
	for _, specification := range syntax.Imports {
		if specification.Name == nil || specification.Name.Name != "." {
			continue
		}
		dotted = true
		path, _ := strconv.Unquote(specification.Path.Value)
		for _, export := range names.exports[path] {
			exporters[export] = append(exporters[export], path)
		}
	}
	if !dotted {
		return result
	}
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
	}
	configuration := types.Config{
		Importer: standInImporter{names: names},
		Error: func(error) {},
		FakeImportC: true,
	}
	checked, _ := configuration.Check(syntax.Name.Name, fileSet, []*ast.File{syntax}, info)
	selected := make(map[*ast.Ident]bool)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok {
				selected[selector.Sel] = true
			}
			return true
		},
	)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if !ok || selected[identifier] {
				return true
			}
			// An embedded field's name is in both Uses, as its type, and
			// Defs, as the field, so Uses is read first.
			if object, used := info.Uses[identifier]; used {
				package_ := object.Pkg()
				if package_ != nil &&
					package_ != checked &&
					object.Parent() == package_.Scope() {
					result.used[package_.Path()] = true
				}
				return true
			}
			// Defs also holds the package clause name, the dot of a dot
			// import and blank identifiers.
			if _, defined := info.Defs[identifier]; defined {
				return true
			}
			// The checker records no object for some resolved names, such
			// as an array length that the untyped stand-in cannot make a
			// constant, so an unrecorded name that a dot import exports
			// counts as that import's use.
			result.unresolved[identifier.Name]++
			for _, path := range exporters[identifier.Name] {
				result.used[path] = true
			}
			return true
		},
	)
	return result
}

// newlyUnusedDotImports returns the dot imports of the edited file that the
// fix left unused: the original file used the import and no unqualified
// identifier in the edited file resolves to its exports. A path imported
// twice is kept. With types, a dot import whose exports are unknown is kept
// for typed validation. Without types no exports are known, so a fix that
// removed an unresolved identifier, which may have been the dot import's
// last use, is rejected.
func newlyUnusedDotImports(
	syntax *ast.File,
	names importNames,
	original dotUses,
	edited dotUses,
) (map[*ast.ImportSpec]importIdentity, error) {
	dotted := make(map[string]int)
	for _, specification := range syntax.Imports {
		if specification.Name != nil && specification.Name.Name == "." {
			path, _ := strconv.Unquote(specification.Path.Value)
			dotted[path]++
		}
	}
	result := make(map[*ast.ImportSpec]importIdentity)
	for _, specification := range syntax.Imports {
		if specification.Name == nil || specification.Name.Name != "." {
			continue
		}
		path, _ := strconv.Unquote(specification.Path.Value)
		if _, known := names.exports[path]; !known {
			if names.typed() {
				continue
			}
			if unresolvedRemoved(original, edited) {
				return nil, unprovableDotImportError(path)
			}
			continue
		}
		if dotted[path] > 1 || !original.used[path] || edited.used[path] {
			continue
		}
		result[specification] = importIdentity{name: ".", path: path}
	}
	return result, nil
}

// unresolvedRemoved reports whether the edited file has fewer occurrences
// of some unqualified name that resolves to nothing than the original.
func unresolvedRemoved(original, edited dotUses) bool {
	for name, count := range original.unresolved {
		if edited.unresolved[name] < count {
			return true
		}
	}
	return false
}

func unprovableDotImportError(path string) error {
	return fmt.Errorf("cannot prove whether dot import %q is still used", path)
}

// unprovableDotImportFixes returns, without type information, the index of
// each candidate whose fix alone removes an unqualified name the file does
// not resolve on its own, which may have been a dot import's last use, with
// the error that rejects it. With types, or without a dot import, it
// returns none.
func unprovableDotImportFixes(
	file *source.File,
	candidates []candidate,
	names importNames,
) (map[int]error, error) {
	if names.typed() {
		return nil, nil
	}
	var path string
	var original dotUses
	err := file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			for _, specification := range syntax.Imports {
				if specification.Name != nil && specification.Name.Name == "." {
					path, _ = strconv.Unquote(specification.Path.Value)
					break
				}
			}
			original = dotImportUses(fileSet, syntax, names)
			return nil
		},
	)
	if err != nil || path == "" {
		return nil, err
	}
	result := make(map[int]error)
	for index, prepared := range candidates {
		alone, err := source.Load(
			file.Path(),
			applyCandidates(file.Bytes(), []candidate{prepared}),
		)
		if err != nil {
			// The transaction's own parse check reports this fix.
			continue
		}
		err = alone.ReadSyntaxView(
			func(fileSet *token.FileSet, syntax *ast.File) error {
				if unresolvedRemoved(
					original,
					dotImportUses(fileSet, syntax, names),
				) {
					result[index] = unprovableDotImportError(path)
				}
				return nil
			},
		)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// importUses reports which imports the original file uses by name, its dot
// import uses and, without type information, the qualifiers that stay
// unresolved against the assumed import names.
func importUses(
	file *source.File,
	names importNames,
) (map[importIdentity]bool, map[string]bool, dotUses, error) {
	result := make(map[importIdentity]bool)
	var unresolved map[string]bool
	var dots dotUses
	err := file.ReadSyntaxView(
		func(fileSet *token.FileSet, syntax *ast.File) error {
			dots = dotImportUses(fileSet, syntax, names)
			uses := selectorNames(syntax)
			for _, specification := range syntax.Imports {
				identity, eligible := importSpecIdentity(specification, names)
				if eligible && len(uses[identity.name]) > 0 {
					result[identity] = true
				}
			}
			if names.typed() {
				return nil
			}
			for _, specification := range syntax.Imports {
				if _, eligible := importSpecIdentity(specification, names);
					eligible && !certainBinding(specification, names) {
					unresolved = unresolvedQualifiers(fileSet, syntax, names)
					break
				}
			}
			return nil
		},
	)
	if err != nil {
		return nil, nil, dotUses{}, fmt.Errorf("read original imports: %w", err)
	}
	return result, unresolved, dots, nil
}

// selectorNames maps each name that qualifies a selector to those qualifying
// identifiers.
func selectorNames(syntax *ast.File) map[string][]*ast.Ident {
	result := make(map[string][]*ast.Ident)
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			identifier, _ := ast.Unparen(selector.X).(*ast.Ident)
			if identifier != nil {
				result[identifier.Name] = append(
					result[identifier.Name],
					identifier,
				)
			}
			return true
		},
	)
	return result
}

// editedImportUses reports which of the candidate imports the edited file
// still uses, and whether any selector qualifier in the file stays
// unresolved. A selector qualified by an import's name is a use unless the
// file's scopes resolve its qualifier to another object, such as a local
// that shadows the import. The file is type-checked alone against empty
// stand-in packages when a candidate's name still qualifies a selector or a
// candidate's name is uncertain. A qualifier the type checker never
// resolves, for example a package-level name declared in another file, a
// qualifier inside the type arguments of an unknown generic type, or the
// real name of an import whose name was assumed wrongly, stays a use of a
// candidate with its name and makes the file's qualifiers unresolved. So
// does a qualifier that resolves to a predeclared name, which a real import
// name such as max shadows, or to an import whose name was assumed, which
// may be another import's real name.
func editedImportUses(
	fileSet *token.FileSet,
	syntax *ast.File,
	candidates []importIdentity,
	names importNames,
	uncertain bool,
) (map[importIdentity]bool, bool) {
	selectors := selectorNames(syntax)
	result := make(map[importIdentity]bool)
	needed := uncertain
	for _, candidate := range candidates {
		needed = needed || len(selectors[candidate.name]) > 0
	}
	if !needed {
		return result, false
	}
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
	}
	configuration := types.Config{
		Importer: standInImporter{names: names},
		Error: func(error) {},
		FakeImportC: true,
	}
	_, _ = configuration.Check(syntax.Name.Name, fileSet, []*ast.File{syntax}, info)
	imported := make(map[importIdentity]*types.PkgName)
	for _, specification := range syntax.Imports {
		identity, eligible := importSpecIdentity(specification, names)
		if !eligible {
			continue
		}
		object := info.Implicits[specification]
		if specification.Name != nil {
			object = info.Defs[specification.Name]
		}
		if name, ok := object.(*types.PkgName); ok {
			imported[identity] = name
		}
	}
	for _, candidate := range candidates {
		for _, qualifier := range selectors[candidate.name] {
			object, resolved := info.Uses[qualifier]
			if !resolved || object == nil || object == imported[candidate] {
				result[candidate] = true
				break
			}
		}
	}
	unresolved := false
	if uncertain {
		assumed := make(map[types.Object]bool)
		for _, specification := range syntax.Imports {
			if certainBinding(specification, names) {
				continue
			}
			object := info.Implicits[specification]
			if specification.Name != nil {
				object = info.Defs[specification.Name]
			}
			if object != nil {
				assumed[object] = true
			}
		}
		for _, qualifiers := range selectors {
			for _, qualifier := range qualifiers {
				object := info.Uses[qualifier]
				if object == nil ||
					object.Parent() == types.Universe ||
					assumed[object] {
					unresolved = true
				}
			}
		}
	}
	return result, unresolved
}

// provableWithoutTypes returns an error when the edited file, checked
// without type information, keeps an import whose name is assumed while a
// qualifier that may have been its real name lost its last use: the import
// may now be unused, and nothing would catch that before the file is
// written. A lost qualifier that names a pruned import is that import's
// use, since two imports cannot bind one name. originalUnresolved holds the
// original file's qualifiers that stayed unresolved against the assumed
// names, and is nil with types.
func provableWithoutTypes(
	syntax *ast.File,
	required map[importIdentity]bool,
	pruned map[importIdentity]bool,
	names importNames,
	originalUnresolved map[string]bool,
) error {
	if names.typed() {
		return nil
	}
	uncertain := ""
	prunedNames := make(map[string]bool, len(pruned))
	for identity := range pruned {
		prunedNames[identity.name] = true
	}
	for _, specification := range syntax.Imports {
		identity, eligible := importSpecIdentity(specification, names)
		if eligible &&
			uncertain == "" &&
			!required[identity] &&
			!pruned[identity] &&
			!certainBinding(specification, names) {
			uncertain = identity.path
		}
	}
	if uncertain == "" {
		return nil
	}
	selectors := selectorNames(syntax)
	for qualifier := range originalUnresolved {
		if len(selectors[qualifier]) == 0 && !prunedNames[qualifier] {
			return fmt.Errorf("cannot prove whether import %q is still used", uncertain)
		}
	}
	return nil
}

// unresolvedQualifiers type-checks syntax alone against stand-in packages
// and returns the selector qualifiers that stay unresolved, resolve to a
// predeclared name, or resolve to an import whose name is assumed: any of
// them may be the real name of an import whose name is assumed.
func unresolvedQualifiers(
	fileSet *token.FileSet,
	syntax *ast.File,
	names importNames,
) map[string]bool {
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
	}
	configuration := types.Config{
		Importer: standInImporter{names: names},
		Error: func(error) {},
		FakeImportC: true,
	}
	_, _ = configuration.Check(syntax.Name.Name, fileSet, []*ast.File{syntax}, info)
	// A named import is always certain, so an assumed one is implicit.
	assumed := make(map[types.Object]bool)
	for _, specification := range syntax.Imports {
		if object := info.Implicits[specification];
			object != nil && !certainBinding(specification, names) {
			assumed[object] = true
		}
	}
	result := make(map[string]bool)
	for name, qualifiers := range selectorNames(syntax) {
		for _, qualifier := range qualifiers {
			object := info.Uses[qualifier]
			if object == nil || object.Parent() == types.Universe || assumed[object] {
				result[name] = true
			}
		}
	}
	return result
}

// certainBinding reports whether the name an import binds is certain:
// written in the import, or recorded by the typed package.
func certainBinding(specification *ast.ImportSpec, names importNames) bool {
	_, _, certain, _ := rawImportBinding(specification, names)
	return certain
}

// standInImporter imports every path as a package with the name the typed
// package recorded for it, or the path's last element when it recorded none.
// The package is empty unless the path is dot-imported and its exports are
// known; then each exported name is an untyped stand-in object, so a use
// of the dot import resolves to it.
type standInImporter struct {
	names importNames
}

func (importer standInImporter) Import(path string) (*types.Package, error) {
	name, _ := importer.names.name(path)
	package_ := types.NewPackage(path, name)
	for _, export := range importer.names.exports[path] {
		package_.Scope().Insert(
			types.NewVar(token.NoPos, package_, export, types.Typ[types.Invalid]),
		)
	}
	package_.MarkComplete()
	return package_, nil
}

func importSpecIdentity(specification *ast.ImportSpec, names importNames) (importIdentity, bool) {
	path, name, _, found := rawImportBinding(specification, names)
	if !found || path == "C" {
		return importIdentity{}, false
	}
	if name == "" || name == "_" || name == "." {
		return importIdentity{}, false
	}
	return importIdentity{name: name, path: path}, true
}

func removableImportRange(
	fileSet *token.FileSet,
	input []byte,
	declaration *ast.GenDecl,
	index int,
	specification *ast.ImportSpec,
) (unusedImportEdit, bool) {
	if fileSet == nil || declaration == nil || specification == nil {
		return unusedImportEdit{}, false
	}
	if len(declaration.Specs) == 1 {
		start := declaration.Pos()
		if declaration.Doc != nil {
			start = declaration.Doc.Pos()
		}
		end := declaration.End()
		if specification.Comment != nil {
			end = specification.Comment.End()
		}
		return fullPhysicalLines(fileSet, input, start, end)
	}
	position := fileSet.PositionFor(specification.Pos(), false)
	if position.Offset < 0 || position.Offset >= len(input) {
		return unusedImportEdit{}, false
	}
	line := position.Line
	if index > 0 &&
		fileSet.PositionFor(declaration.Specs[index - 1].End(), false).Line == line {
		return unusedImportEdit{}, false
	}
	if index + 1 < len(declaration.Specs) &&
		fileSet.PositionFor(declaration.Specs[index + 1].Pos(), false).Line == line {
		return unusedImportEdit{}, false
	}
	start := specification.Pos()
	if specification.Doc != nil {
		start = specification.Doc.Pos()
	}
	end := specification.End()
	if specification.Comment != nil {
		end = specification.Comment.End()
	}
	return fullPhysicalLines(fileSet, input, start, end)
}

func fullPhysicalLines(
	fileSet *token.FileSet,
	input []byte,
	startPosition token.Pos,
	endPosition token.Pos,
) (unusedImportEdit, bool) {
	start := fileSet.PositionFor(startPosition, false).Offset
	end := fileSet.PositionFor(endPosition, false).Offset
	if start < 0 || end < start || end > len(input) {
		return unusedImportEdit{}, false
	}
	for start > 0 && input[start - 1] != '\n' {
		start--
	}
	for end < len(input) && input[end] != '\n' {
		end++
	}
	if end < len(input) {
		end++
	}
	return unusedImportEdit{start: start, end: end}, true
}
