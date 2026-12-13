// Package models holds glippy's library nilability models: versioned TOML
// tables that describe how code the engine does not analyze, mainly the
// standard library and third-party modules, behaves around nil.
//
// One file covers one module, "std" for the standard library. An entry uses
// the project contracts spelling, and a project contract for the same
// symbol takes precedence over it (see Lookup). Adding an entry needs no
// engine change, and the digest of every embedded file is part of the cache
// identity, so a binary with different models never reuses results.
package models

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"go/token"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/tomlkeys"
)

// Schema is the only model file format version this binary reads.
const Schema = 1

// StandardLibrary is the module name of the standard library's model file.
const StandardLibrary = "std"

//go:embed data/*.toml
var embedded embed.FS

// File is one parsed model file.
type File struct {
	Path string
	// Module is the module path, or StandardLibrary.
	Module string
	// Range selects the module versions, or for the standard library the Go
	// versions, the entries were checked against.
	Range Range
	Functions []contracts.Function
	Globals []Global
}

// Global states the nilability of one package-level variable.
type Global struct {
	Symbol string
	// State is ResultNonNil, ResultMayNil or ResultUnknown.
	State contracts.ResultState
	Source contracts.Source
}

// Library is an immutable set of model files.
type Library struct {
	files []File
	digest [sha256.Size]byte
}

// Files returns the parsed files in path order. Callers must not modify them.
func (l *Library) Files() []File {
	return l.files
}

// Digest identifies the exact bytes and paths of every file in the library.
func (l *Library) Digest() [sha256.Size]byte {
	return l.digest
}

type document struct {
	Schema *int `toml:"schema"`
	Module string `toml:"module"`
	Go string `toml:"go"`
	Versions string `toml:"versions"`
	// WritesNothing sets writes-nothing on every function of the file.
	WritesNothing bool `toml:"writes-nothing"`
	Functions []contracts.NilabilityDeclaration `toml:"functions"`
	Globals []globalDocument `toml:"globals"`
}

type globalDocument struct {
	Symbol string `toml:"symbol"`
	State string `toml:"state"`
}

var embeddedFiles = sync.OnceValues(
	func() ([]contracts.File, error) {
		entries, err := fs.ReadDir(embedded, "data")
		if err != nil {
			return nil, err
		}
		files := make([]contracts.File, 0, len(entries))
		for _, entry := range entries {
			name := path.Join("data", entry.Name())
			content, err := embedded.ReadFile(name)
			if err != nil {
				return nil, err
			}
			files = append(files, contracts.File{Path: name, Bytes: content})
		}
		return files, nil
	},
)

var loadEmbedded = sync.OnceValues(
	func() (*Library, error) {
		files, err := embeddedFiles()
		if err != nil {
			return nil, err
		}
		return Parse(files)
	},
)

// EmbeddedDigest identifies the model files compiled into this binary. It
// reads only their bytes, so cache identity never depends on parsing them.
func EmbeddedDigest() [sha256.Size]byte {
	files, err := embeddedFiles()
	if err != nil {
		panic(fmt.Sprintf("read embedded nilability models: %v", err))
	}
	return digestFiles(files)
}

// digestFiles hashes the paths and bytes of files in path order.
func digestFiles(files []contracts.File) [sha256.Size]byte {
	ordered := slices.Clone(files)
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].Path < ordered[right].Path
		},
	)
	digest := sha256.New()
	for _, file := range ordered {
		fmt.Fprintf(digest, "%d:%s%d:", len(file.Path), file.Path, len(file.Bytes))
		_, _ = digest.Write(file.Bytes)
	}
	var result [sha256.Size]byte
	copy(result[:], digest.Sum(nil))
	return result
}

// Embedded returns the library compiled into this binary.
func Embedded() (*Library, error) {
	return loadEmbedded()
}

// Parse parses and validates model files. Any malformed file, unknown
// schema, duplicate module or duplicate symbol fails the whole library.
func Parse(files []contracts.File) (*Library, error) {
	ordered := make([]contracts.File, len(files))
	copy(ordered, files)
	sort.Slice(
		ordered,
		func(left, right int) bool {
			return ordered[left].Path < ordered[right].Path
		},
	)
	library := &Library{files: make([]File, 0, len(ordered)), digest: digestFiles(files)}
	modules := make(map[string]string)
	symbols := make(map[string]string)
	for _, file := range ordered {
		parsed, err := parseFile(file)
		if err != nil {
			return nil, err
		}
		if previous, duplicate := modules[parsed.Module]; duplicate {
			return nil, fmt.Errorf(
				"%s: module %q is already modeled by %s",
				file.Path,
				parsed.Module,
				previous,
			)
		}
		modules[parsed.Module] = file.Path
		for _, symbol := range parsed.symbols() {
			if previous, duplicate := symbols[symbol]; duplicate {
				return nil, fmt.Errorf(
					"%s: symbol %q is already modeled by %s",
					file.Path,
					symbol,
					previous,
				)
			}
			symbols[symbol] = file.Path
		}
		library.files = append(library.files, parsed)
	}
	return library, nil
}

func (f File) symbols() []string {
	result := make([]string, 0, len(f.Functions) + len(f.Globals))
	for _, function := range f.Functions {
		result = append(result, function.Symbol)
	}
	for _, global := range f.Globals {
		result = append(result, global.Symbol)
	}
	return result
}

func parseFile(file contracts.File) (File, error) {
	if err := tomlkeys.Check(file.Bytes, reflect.TypeFor[document]()); err != nil {
		return File{}, fmt.Errorf("%s: %w", file.Path, err)
	}
	var decoded document
	if err := toml.NewDecoder(bytes.NewReader(file.Bytes)).DisallowUnknownFields().Decode(
		&decoded,
	);
		err != nil {
		return File{}, fmt.Errorf("%s: %w", file.Path, err)
	}
	if decoded.Schema == nil {
		return File{}, fmt.Errorf("%s: schema is required", file.Path)
	}
	if *decoded.Schema != Schema {
		return File{}, fmt.Errorf(
			"%s: unsupported model schema %d",
			file.Path,
			*decoded.Schema,
		)
	}
	parsed := File{Path: file.Path, Module: decoded.Module}
	var err error
	switch {
	case decoded.Module == "":
		return File{}, fmt.Errorf("%s: module is required", file.Path)
	case decoded.Module == StandardLibrary:
		if decoded.Versions != "" || decoded.Go == "" {
			return File{}, fmt.Errorf(
				"%s: the std file must set go and not versions",
				file.Path,
			)
		}
		parsed.Range, err = ParseRange(decoded.Go, true)
	default:
		if decoded.Go != "" || decoded.Versions == "" {
			return File{}, fmt.Errorf(
				"%s: a third-party file must set versions and not go",
				file.Path,
			)
		}
		parsed.Range, err = ParseRange(decoded.Versions, false)
	}
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", file.Path, err)
	}
	locations := contracts.FunctionLocations(file.Bytes)
	for index, raw := range decoded.Functions {
		source := contracts.Source{Path: file.Path, Function: index + 1}
		if index < len(locations) {
			source.Line, source.Column = locations[index].Line, locations[index].Column
		}
		raw.WritesNothing = raw.WritesNothing || decoded.WritesNothing
		// Models cannot resolve a sentinel yet; only project contracts
		// declare it (DEVELOP-7123).
		if len(raw.NonNilBeside) != 0 {
			return File{}, fmt.Errorf(
				"%s: function %d: non-nil-beside is not supported in library models",
				file.Path,
				index + 1,
			)
		}
		function, err := contracts.NormalizeNilability(raw, source)
		if err != nil {
			return File{}, err
		}
		if !parsed.owns(function.Symbol) {
			return File{}, fmt.Errorf(
				"%s: function %d: symbol %q is outside module %q",
				file.Path,
				index + 1,
				function.Symbol,
				parsed.Module,
			)
		}
		parsed.Functions = append(parsed.Functions, function)
	}
	for index, raw := range decoded.Globals {
		global := Global{
			Symbol: raw.Symbol,
			Source: contracts.Source{Path: file.Path, Function: index + 1},
		}
		switch raw.State {
		case "non-nil":
			global.State = contracts.ResultNonNil
		case "may-nil":
			global.State = contracts.ResultMayNil
		case "unknown":
			global.State = contracts.ResultUnknown
		default:
			return File{}, fmt.Errorf(
				"%s: global %d: state must be non-nil, may-nil or unknown",
				file.Path,
				index + 1,
			)
		}
		if !validGlobal(raw.Symbol) || !parsed.owns(raw.Symbol) {
			return File{}, fmt.Errorf(
				"%s: global %d: symbol %q is invalid or outside module %q",
				file.Path,
				index + 1,
				raw.Symbol,
				parsed.Module,
			)
		}
		parsed.Globals = append(parsed.Globals, global)
	}
	return parsed, nil
}

// owns reports whether a symbol belongs to the file's module. A
// standard-library package path has no dot in its first element.
func (f File) owns(symbol string) bool {
	if f.Module == StandardLibrary {
		first, _, nested := strings.Cut(symbol, "/")
		return !nested || !strings.Contains(first, ".")
	}
	return strings.HasPrefix(symbol, f.Module + ".") ||
		strings.HasPrefix(symbol, f.Module + "/")
}

// validGlobal reports whether a symbol is spelled package/path.Variable.
func validGlobal(symbol string) bool {
	separator := strings.LastIndexByte(symbol, '.')
	return separator > 0 &&
		separator > strings.LastIndexByte(symbol, '/') &&
		token.IsIdentifier(symbol[separator + 1:])
}
