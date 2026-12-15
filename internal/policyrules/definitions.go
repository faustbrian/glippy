package policyrules

import (
	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/analyzers/classifiedadaptererror"
	"github.com/faustbrian/glippy/internal/policy/analyzers/constructoronly"
	"github.com/faustbrian/glippy/internal/policy/analyzers/deniedmodule"
	"github.com/faustbrian/glippy/internal/policy/analyzers/forbiddentype"
	"github.com/faustbrian/glippy/internal/policy/analyzers/idempotentconsumer"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/backenderror"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/blockingcontext"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/cleanupownership"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/constructorgoroutine"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/floatamount"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/forbiddenapi"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/globalgoroutine"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/goroutinefanout"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/httpclienttimeout"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/idempotentmutation"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/importboundary"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/interfacenaming"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/interfaceplacement"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/lockacrosscall"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/metriccardinality"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/mutableglobal"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/nobackground"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/nodefaulthttp"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/noinit"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/noprocesscontrol"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/nostoredcontext"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/nounsafe"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/outboxonly"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/typedidentifier"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/sensitivesink"
	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/transactionrollback"
	"github.com/faustbrian/glippy/internal/rules"
)

// definitions lists the ported and native policy rules in rule ID order.
var definitions = []definition{
	{
		rule: backenderror.Rule,
		compiledSyntax: true,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var sources []backenderror.Flow
			for _, source := range configured.BackendErrorSources {
				sources = append(sources, backenderror.Flow(source))
			}
			var passthroughs []backenderror.Passthrough
			for _, passthrough := range configured.BackendErrorPassthroughs {
				passthroughs = append(
					passthroughs,
					backenderror.Passthrough(passthrough),
				)
			}
			return backenderror.New(
				backenderror.Options{
					Boundaries: configured.BackendErrorBoundaries,
					Sources: sources,
					Passthroughs: passthroughs,
				},
			)
		},
		policyKeys: []string{
			"backend-error-boundaries",
			"backend-error-sources",
			"backend-error-passthroughs",
		},
		owner: "platform-architecture",
		overlaps: "sentinel-error-comparison and error-type-assertion own errors.Is and errors.As " +
			"use, and unwrapped-error-format and unwrapped-external-error own wrapping syntax; this " +
			"rule owns configured backend provenance at exported boundaries.",
		documentation: "An error from a result listed in backend-error-sources must not be returned " +
			"unclassified from an exported function, or an exported method of an exported type, in " +
			"the packages or /... trees of backend-error-boundaries. SSA follows the result through " +
			"local assignments, branches, interface conversions, generic calls, and the wrappers " +
			"listed in backend-error-passthroughs.",
		example: rules.Example{
			Title: "Map backend failures to a package-owned error",
			Incorrect: "func Load() error { return backend.Load() }",
			Correct: "func Load() error {\n\tif err := backend.Load(); err != nil { return ErrUnavailable }\n\treturn nil\n}",
		},
		limitations: []string{
			"Dynamic interface calls, heap-stored errors, and unlisted helpers are not followed; an " +
				"unlisted helper is a classification boundary.",
			"Tracing visits at most 256 values per returned error and stops silently beyond that.",
			"Exported functions containing a defer statement, and errors read back through " +
				"pointers, closures, or address-taken locals, are not traced.",
			"With cgo enabled, findings in files that import C are reported where the line " +
				"directives cgo writes place them; findings in cgo's own generated code are not.",
		},
	},
	{
		rule: forbiddenapi.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var policies []forbiddenapi.Policy
			for _, forbidden := range configured.ForbiddenAPIs {
				policies = append(policies, forbiddenapi.Policy(forbidden))
			}
			return forbiddenapi.New(forbiddenapi.Options{Policies: policies})
		},
		policyKeys: []string{"forbidden-apis"},
		owner: "platform-architecture",
		overlaps: "deprecated-identifier-use, the port of Staticcheck SA1019, owns documented Go " +
			"deprecations; this " +
			"rule owns organization-specific migrations.",
		documentation: "Calls to the exact package functions or Type.Method symbols listed in " +
			"forbidden-apis are reported with their replacement, outside the reviewed caller " +
			"packages. Aliases, dot imports, methods, and generic calls are resolved through type " +
			"information.",
		example: rules.Example{
			Title: "Call the configured replacement",
			Incorrect: "legacy.NewClient()",
			Correct: "adapter.NewClient()",
		},
		limitations: []string{
			"Only direct calls are reported; references through function values are not.",
			"package and allowed-packages are exact import paths; a trailing /... is accepted but " +
				"matches nothing, and unknown symbols are ignored.",
		},
	},
	{
		rule: interfacenaming.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var policies []interfacenaming.Policy
			for _, naming := range configured.InterfaceNames {
				policies = append(policies, interfacenaming.Policy(naming))
			}
			return interfacenaming.New(interfacenaming.Options{Policies: policies})
		},
		policyKeys: []string{"interface-names"},
		owner: "platform-architecture",
		overlaps: "identifier-naming (Staticcheck ST1003) owns Go initialism spelling; this rule " +
			"owns configured architectural-role prefixes and suffixes.",
		documentation: "Exported package-scope interfaces usable as runtime values in the exact " +
			"packages or trailing /... trees of interface-names must carry the configured exported " +
			"required-prefix, required-suffix, or both; allowed-names lists exact compatibility names. " +
			"Overlapping entries are rejected.",
		example: rules.Example{
			Title: "Name the interface for its role",
			Incorrect: "type Client interface { Call() } // when suffix Port is required",
			Correct: "type ClientPort interface { Call() }",
		},
		limitations: []string{
			"Unexported interfaces, concrete types, and constraint-only interfaces are accepted.",
			"Exported aliases of interfaces declared elsewhere are reported, and more than 1024 " +
				"entries or allowed names per entry are rejected.",
		},
	},
	{
		rule: interfaceplacement.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return interfaceplacement.New(
				interfaceplacement.Options{
					Packages: configured.InterfaceProviderPackages,
				},
			)
		},
		policyKeys: []string{"interface-provider-packages"},
		owner: "platform-architecture",
		overlaps: "returns-interface owns return-site interface policy and " +
			"interface-method-count owns method-count thresholds; this rule owns configured " +
			"declaration placement.",
		documentation: "Exported package-scope interfaces usable as runtime values are reported in " +
			"the exact packages or trailing /... trees listed in interface-provider-packages. " +
			"Overlapping entries are rejected. Move the smallest required interface to its consumer.",
		example: rules.Example{
			Title: "Declare the interface where it is consumed",
			Incorrect: "type Client interface { Call() } // in a provider package",
			Correct: "type client interface { Call() } // in the consumer",
		},
		limitations: []string{
			"Constraint-only interfaces, unexported interfaces, and local declarations are accepted.",
		},
	},
	{
		rule: forbiddentype.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return forbiddentype.New(configured.ForbiddenTypes)
		},
		policyKeys: []string{"forbidden-types"},
		owner: "platform-architecture",
		overlaps: "architecture/import-boundary owns which packages a package may import; this " +
			"rule owns which types a package may use, including types from packages it is " +
			"allowed to import.",
		documentation: "Each forbidden-types entry lists package patterns, the types forbidden in " +
			"matching packages, and the reason the report quotes. A pattern is an import path " +
			"whose segments are literal, * (any one segment), or {package} (any one segment), " +
			"optionally ending in /... for the package and every package below it. Types are " +
			"written as import/path.Name. Every reference to a forbidden type is reported, " +
			"directly or through an alias, including an alias of a composite or instantiated " +
			"type, as is a variable declared without a type whose inferred type uses one " +
			"through pointers, slices, arrays, maps, channels, function signatures, type " +
			"arguments, or anonymous struct fields. unsafe.Pointer is not a named type and " +
			"cannot be listed; security/no-unsafe covers it.",
		example: rules.Example{
			Title: "Keep synchronization out of model packages",
			Incorrect: "type User struct {\n\tmu sync.Mutex // in example.com/app/users/model\n}",
			Correct: "type User struct {\n\tName string\n}",
		},
		limitations: []string{
			"Types reached only through the fields of another named type, such as a struct that " +
				"embeds a forbidden type, are not reported.",
			"Variables bound by a type switch guard are not checked for inferred types, and " +
				"inferred interface types are not searched.",
			"A pattern names whole path segments, so * matches exactly one segment; " +
				"example.com/*/model does not match example.com/app/users/model.",
		},
		native: true,
	},
	{
		rule: importboundary.Rule,
		construct: newImportBoundary,
		policyKeys: []string{"packages", "backend-clients", "layers", "contexts"},
		owner: "platform-architecture",
		overlaps: "Authoritative over depguard package policy; gomodguard_v2 keeps go.mod policy.",
		documentation: "Imports are checked, in order, against packages deny-imports and allow-imports, " +
			"backend-clients adapter trees, and acyclic layers and contexts; each import reports at " +
			"most one violation, and overlaps are invalid.",
		example: rules.Example{
			Title: "Depend inward through ports",
			Incorrect: "import \"example.com/service/infrastructure/sql\" // in domain",
			Correct: "import \"example.com/service/domain/ports\"",
		},
		limitations: []string{
			"A direction is enforced only when both packages are classified for that dimension.",
		},
	},
	{
		rule: deniedmodule.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return deniedmodule.New(configured.DeniedModules)
		},
		policyKeys: []string{"denied-modules"},
		owner: "platform-architecture",
		overlaps: "architecture/import-boundary denies imports per package tree; this rule denies " +
			"whole modules for every package, with one entry per module.",
		documentation: "Each denied-modules entry names a module path and the reason the report " +
			"quotes. Every import of a package that belongs to a denied module is reported: a " +
			"package belongs to a module when its import path equals the module path or " +
			"continues it after a slash with an element other than a major-version suffix, so " +
			"example.com/m/v2 is a module of its own. With transitive = true, an import whose " +
			"dependencies reach a package of the module is also reported, with the shortest " +
			"import chain. The chain comes from a metadata load of the complete import graph, " +
			"so imports that only function bodies use count. Overlapping module paths are " +
			"rejected.",
		example: rules.Example{
			Title: "Use the standard errors package",
			Incorrect: "import \"github.com/pkg/errors\" // denied: use the standard errors package",
			Correct: "import \"errors\"",
		},
		limitations: []string{
			"Without transitive = true, only direct imports are reported.",
			"A transitive finding is reported at every import that reaches the module, so one " +
				"dependency imported from many files is reported in each.",
			"A transitive entry adds one metadata load of the package graph to each run.",
			"A go.mod requirement that no package imports is not reported; " +
				"architecture/module-require-deny reports it at its go.mod line.",
			"A nested module under a denied module path, other than a major version, counts as " +
				"part of the denied module.",
			"Imports keep their original path under a go.mod replace directive, so denying the " +
				"replacement module matches nothing.",
		},
		native: true,
	},
	{
		rule: modulefile.RequireRule,
		moduleFile: func(configured policy.Policy) (modulefile.Check, error) {
			return modulefile.NewRequire(configured.RequiredModules)
		},
		policyKeys: []string{"required-modules"},
		owner: "platform-architecture",
		overlaps: "architecture/module-require-deny denies go.mod requirements; this rule " +
			"requires them.",
		documentation: "Each required-modules entry names a module path and the reason the " +
			"report quotes. The go.mod file of every main module that owns an analyzed " +
			"package must require each listed module, directly or indirectly, unless it is " +
			"that module. A missing requirement is reported at the go.mod module line, and a " +
			"//glippy:ignore directive on the line above suppresses it. With --new-from, it " +
			"is reported whenever go.mod changed, since the change that drops a requirement " +
			"never touches the module line. Duplicate modules are rejected.",
		example: rules.Example{
			Title: "Require the shared telemetry module",
			Incorrect: "module example.com/service // required-modules: example.com/telemetry\n\n" +
				"require example.com/money v1.2.0",
			Correct: "module example.com/service\n\nrequire (\n\texample.com/money v1.2.0\n" +
				"\texample.com/telemetry v1.4.0\n)",
		},
		limitations: []string{
			"A requirement satisfies the rule whatever its version, and whether or not code imports the module.",
			"A replace or exclude directive does not change whether a module is required.",
		},
		native: true,
	},
	{
		rule: deniedmodule.RequireDenyRule,
		moduleFile: func(configured policy.Policy) (modulefile.Check, error) {
			return deniedmodule.NewRequireCheck(configured.DeniedModules)
		},
		policyKeys: []string{"denied-modules"},
		owner: "platform-architecture",
		overlaps: "architecture/module-dependency-deny reports the imports of a denied module; " +
			"this rule reports its go.mod requirements, including one no package imports.",
		documentation: "The rule reads the denied-modules entries of " +
			"architecture/module-dependency-deny but is enabled separately. Each direct " +
			"requirement, in the go.mod file of a main module that owns an analyzed package, " +
			"of a module that belongs to a denied module is reported at its require line, " +
			"whether or not code imports it. A //glippy:ignore directive on the line above " +
			"suppresses it.",
		example: rules.Example{
			Title: "Drop the requirement of a denied module",
			Incorrect: "module example.com/service // denied-modules: github.com/pkg/errors\n\n" +
				"require github.com/pkg/errors v0.9.1",
			Correct: "module example.com/service\n\ngo 1.25",
		},
		limitations: []string{
			"Requirements marked // indirect are not reported; with transitive = true, " +
				"architecture/module-dependency-deny reports the imports that bring the module in.",
			"A replace directive does not change which module a requirement names.",
		},
		native: true,
	},
	{
		rule: packagelayout.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return packagelayout.New(configured.PackageLayouts)
		},
		policyKeys: []string{"package-layouts"},
		owner: "platform-architecture",
		overlaps: "architecture/import-boundary owns what a package may import; this rule owns " +
			"which files and subpackages a package has and what its files contain.",
		documentation: "Each package-layouts entry names a package pattern, as in forbidden-types, " +
			"and the layout of matching packages. required-files lists Go file-name patterns, in " +
			"path.Match syntax, that must each match a Go file of the package. " +
			"required-subpackages lists directory-name patterns that must each match a " +
			"subdirectory of the package, with or without Go files of its own. For a matching " +
			"directory that holds no Go file the go command would build, one package reports " +
			"instead: the one reached by descending into the first subdirectory, in name order, " +
			"that leads to such a file, until a directory holds one; empty and test-only " +
			"subdirectories are passed over. A closed layout " +
			"also reports every Go file that matches neither required-files nor optional-files, " +
			"and every package below a matching package whose next path segment matches no " +
			"required-subpackages or subpackages pattern, even through directories without Go " +
			"files; that package reports itself. Each contents entry selects Go files by pattern and lists text each " +
			"must contain (require) or must not contain (deny). In every file, subpackage, and " +
			"text value, {package} stands for the segment the pattern captured. A /... pattern " +
			"takes only contents entries.",
		example: rules.Example{
			Title: "Keep domain packages to their agreed files",
			Incorrect: "// example.com/app/users holds users.go and helpers.go\n" +
				"// under pattern example.com/app/{package},\n" +
				"// required-files [\"{package}.go\"], closed = true",
			Correct: "// example.com/app/users holds users.go only",
		},
		limitations: []string{
			"A matching directory without Go files is checked through the first subdirectory that " +
				"holds, at any depth, a Go file the go command would build. Build constraints and nested " +
				"module roots are not considered, so the descent can still end in a directory " +
				"whose only Go files the build excludes or that is another module's root, and " +
				"then nothing is checked. A vendor directory counts like any other, though " +
				"module-mode ./... excludes it, so the descent can end in a vendored package that " +
				"is not analyzed.",
			"For a matching directory without Go files, only ancestors inside the analyzed " +
				"package's module are checked, and the finding moves to another file when an " +
				"earlier subdirectory gains or loses a Go file the go command would build, at any " +
				"depth, so a baseline entry for it goes stale.",
			"In an editor, an unsaved new Go file in a matching directory without Go files on disk " +
				"reports the directory twice, from itself and from the descent, until it is saved.",
			"Directories whose names begin with a dot or an underscore, and testdata directories, " +
				"never satisfy required-subpackages, because the go command ignores them; an empty " +
				"directory does.",
			"In an editor, creating or removing a directory that holds no Go file, or a Go file " +
				"below an earlier sibling of the reporting package, is noticed at the next analysis, " +
				"such as the next edit.",
			"Only Go files the analysis compiles are checked: test files, files excluded by build " +
				"constraints, non-Go files, and, with cgo enabled, files that import C are neither " +
				"required nor reported.",
			"A pattern names whole path segments, so * and {package} match exactly one segment.",
		},
		native: true,
	},
	{
		rule: blockingcontext.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var policies []blockingcontext.Policy
			for _, packagePolicy := range configured.Packages {
				if len(packagePolicy.BlockingFunctions) == 0 {
					continue
				}
				policies = append(
					policies,
					blockingcontext.Policy{
						Package: packagePolicy.Pattern,
						Functions: packagePolicy.BlockingFunctions,
					},
				)
			}
			return blockingcontext.New(blockingcontext.Options{Policies: policies})
		},
		policyKeys: []string{"packages"},
		owner: "platform-runtime",
		documentation: "The exported functions or Type.Method symbols listed in blocking-functions on " +
			"an exact [[lint.policy.packages]] entry must accept a context.",
		example: rules.Example{
			Title: "Accept the caller's context",
			Incorrect: "func Load(id string) error",
			Correct: "func Load(ctx context.Context, id string) error",
		},
		limitations: []string{
			"Only the listed symbols are checked; other blocking functions are not inferred.",
			"A trailing /... in a packages pattern is accepted but matches nothing for " +
				"blocking-functions, and unknown symbols are ignored.",
			"A package that does not import context directly is reported even when a parameter " +
				"uses another package's alias of context.Context.",
		},
	},
	{
		rule: nobackground.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return nobackground.New(
				nobackground.Options{AllowedPackages: configured.Entrypoints},
			), nil
		},
		policyKeys: []string{"entrypoints"},
		owner: "platform-runtime",
		overlaps: "The restriction rules context-background and context-todo report the same " +
			"calls without package exemptions; enable either set, not both. go vet lostcancel " +
			"remains authoritative for dropped cancellation functions.",
		documentation: "context.Background, context.TODO, and context.WithoutCancel are resolved through " +
			"type information, including aliases and dot imports. The exact composition-root packages " +
			"listed in entrypoints may create root or detached contexts.",
		example: rules.Example{
			Title: "Propagate the caller's context",
			Incorrect: "result, err := load(context.Background())",
			Correct: "result, err := load(ctx)",
		},
		limitations: []string{
			"Only the exact packages in entrypoints are exempt; package trees are not.",
		},
	},
	{
		rule: nostoredcontext.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return nostoredcontext.New(
				nostoredcontext.Options{AllowedPackages: configured.ContextOwners},
			), nil
		},
		policyKeys: []string{"context-owners"},
		owner: "platform-runtime",
		documentation: "Embedded, aliased, and context-compatible struct field types are checked. The " +
			"exact reviewed packages listed in context-owners may retain a context.",
		example: rules.Example{
			Title: "Pass context per operation",
			Incorrect: "type Service struct { ctx context.Context }",
			Correct: "func (Service) Load(ctx context.Context) error",
		},
		limitations: []string{
			"Only the exact packages in context-owners are exempt; package trees are not.",
			"A package that does not import context directly is not checked, even when a field uses " +
				"another package's alias of context.Context.",
		},
	},
	{
		rule: typedidentifier.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return typedidentifier.New(
				typedidentifier.Options{
					Packages: configured.TypedIdentifierPackages,
					AllowedPackages: configured.TypedIdentifierAllowedPackages,
				},
			)
		},
		policyKeys: []string{
			"typed-identifier-packages",
			"typed-identifier-allowed-packages",
		},
		owner: "platform-architecture",
		documentation: "Inactive until typed-identifier-packages lists governed packages or /... " +
			"trees; typed-identifier-allowed-packages exempts packages or trees inside them, such as " +
			"wire DTOs. Overlapping entries in either list, an allowed entry outside every governed " +
			"entry, and an allowed /... tree under an exact governed package are invalid. The rule " +
			"inspects parameters and named results of exported functions and methods of exported " +
			"types and interfaces, and exported fields of exported structs. A name whose last word " +
			"is id, uuid, or key in any case, typed string, int, int64, uint64, []byte, a uuid " +
			"package's UUID, one pointer to one of those, or an alias of one, is reported. An " +
			"upper-case run is one word, so HTTPKey ends in Key, and an upper-case final word ending " +
			"in ID or KEY after at least three letters, such as CustomerVATID, also matches, while " +
			"PAID and VOID do not. Keys after a credential word such as api, secret, or signing are " +
			"not reported. Mark a reviewed wire declaration with //analysis:untyped-identifier and a " +
			"reason on its own line directly above it; a marker without a reason is reported.",
		example: rules.Example{
			Title: "Declare a named identifier type",
			Incorrect: "func Cancel(ctx context.Context, shipmentID string) error",
			Correct: "func Cancel(ctx context.Context, shipmentID ShipmentID) error",
		},
		limitations: []string{
			"Named types other than a uuid package's UUID, type parameters, other integer kinds, " +
				"arrays such as [16]byte, slices other than []byte such as IDs []string, maps, " +
				"embedded fields, function literals, and declared function types are not reported.",
			"Struct tags do not exempt a field; move a DTO to an allowed package or mark it.",
		},
	},
	{
		rule: constructoronly.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return constructoronly.New(
				constructoronly.Options{
					Types: configured.ConstructorOnlyTypes,
					Packages: configured.ConstructorOnlyPackages,
					AllowedPackages: configured.ConstructorOnlyAllowedPackages,
				},
			)
		},
		policyKeys: []string{
			"constructor-only-types",
			"constructor-only-packages",
			"constructor-only-allowed-packages",
		},
		owner: "platform-architecture",
		overlaps: "domain/typed-identifier asks for named identifier types; this rule keeps " +
			"values of governed named types from being built without their constructor.",
		documentation: "Inactive until constructor-only-types lists governed types as " +
			"import/path.Name or constructor-only-packages lists packages or /... trees, each " +
			"meaning every exported non-interface named type the package declares. Prefer an " +
			"explicit type list: a package entry also governs the package's configuration, " +
			"command and result structs, which callers build as literals on purpose. " +
			"constructor-only-allowed-packages exempts packages or trees that may build the " +
			"values directly, such as generated code and wire mappers. A listed type must be " +
			"exported and appear once and outside every listed package, and overlapping " +
			"package entries in either list are invalid. A listed type that its package does " +
			"not declare, or that is an alias, an interface or not a type, governs nothing, " +
			"so it is reported once per importing package at the import. Outside the type's " +
			"own package the rule reports a composite literal of a governed type, including " +
			"&T{}, a literal whose type is elided inside another literal, also where the " +
			"element type is *T, and an instantiation of a generic type; a conversion T(x) " +
			"from any other type, including another governed type; a var declaration of a " +
			"governed type without an initializer, other than the blank identifier and a " +
			"local variable whose first mention after the declaration in its block assigns " +
			"it without reading it, or is an if with an else, also through else if, or a " +
			"switch or type switch with a default, whose every branch assigns it first while " +
			"the condition, tag and case expressions do not mention it and no goto or break " +
			"out of the switch can skip the assignment, so its zero value is never read; an " +
			"assignment only inside a loop, an if without an else or a switch without a " +
			"default keeps the declaration reported; new(T); " +
			"and an untyped constant or the untyped nil that becomes a governed value in a " +
			"declaration, an assignment, a composite literal, a call argument, a return or a " +
			"send. The exact zero value returned on a failure path is not reported, because " +
			"callers discard it: an empty literal T{}, or a local variable declared without an " +
			"initializer and read only in such returns. A return is a failure path when " +
			"another of its results is the constant false, in any position, as in " +
			"(T, bool, error), and none is the constant true, or when the zero value is not its last result and that last " +
			"result is a call returning an error, a package-level error variable such as a " +
			"sentinel, a literal of an error type or its address, or an error variable that " +
			"an enclosing if <variable> != nil holds the return in its body. A " +
			"zero constant such as \"\" or nil is still reported. Calls, including " +
			"constructors, method calls, type assertions, struct fields of a governed type, " +
			"comparisons and switch cases with constants, and arithmetic are not reported. An " +
			"alias names the type it aliases. Mark a reviewed site with " +
			"//analysis:constructor-bypass and a reason on its own line directly above it; a " +
			"marker without a reason is reported wherever it stands, including after code.",
		example: rules.Example{
			Title: "Build the value with its constructor",
			Incorrect: "total := money.Amount{}",
			Correct: "total, err := money.ParseAmount(\"0.00\")",
		},
		limitations: []string{
			"Zero values that arrive without a literal or declaration are not reported: " +
				"make([]T, n), a missed map lookup, a named result, an array or struct that " +
				"contains a governed value, and a type parameter instantiated with a governed " +
				"type, as in var t T inside a generic function.",
			"A value of an unnamed type assigned where a governed type with the same " +
				"underlying type is expected, such as a []byte passed to a governed byte-slice " +
				"parameter, is not reported; only untyped constants are followed.",
			"Values built through reflection, unsafe, encoding/json or database scanning are " +
				"not reported.",
			"An empty literal, or a zero variable read only in failure returns, is treated as " +
				"discarded, so a caller that reads it anyway is not caught. A failure path is " +
				"recognized only by a constant false in any position beside no constant true, " +
				"a final call returning an error, a final " +
				"package-level error variable, a final literal of an error type or its address, " +
				"or a final error variable checked by an enclosing " +
				"if <variable> != nil: a field, an index expression, or a variable checked any " +
				"other way, including inside a longer && condition or by an early return, does " +
				"not count, so its empty literal is reported. A call that returns a nil error, a " +
				"package-level error variable that is nil, and an error variable reassigned to " +
				"nil inside the checked branch are still treated as failures; sentinels are " +
				"trusted never to be nil.",
			"A constant group that repeats a governed type, as in const ( A Kind = iota; B ), " +
				"is reported once, at its first value.",
			"A zero declaration counts as assigned before any read only through the first " +
				"statement that mentions it: an assignment, a block, an if with an else or a " +
				"switch with a default. A select, a branch that falls through before assigning, " +
				"any goto or break out of the switch in such an if or switch, and an assignment " +
				"through a pointer or inside a called function keep it reported, even when its " +
				"zero value is never read.",
		},
		native: true,
	},
	{
		rule: httpclienttimeout.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return httpclienttimeout.New(
				httpclienttimeout.Options{
					AllowedPackages: configured.HTTPTimeoutExceptions,
				},
			)
		},
		policyKeys: []string{"http-timeout-exceptions"},
		owner: "platform-runtime",
		overlaps: "call-without-context owns outbound request context, and gosec G114 owns " +
			"HTTP server timeouts; this rule owns explicit http.Client timeout construction.",
		documentation: "Keyed http.Client literals with a missing or non-positive constant Timeout, " +
			"new(http.Client), and zero-value client declarations are reported, including element " +
			"literals whose http.Client or *http.Client type comes from an enclosing slice, array " +
			"or map, which go-analysis fails on. A literal whose type is a type parameter is " +
			"checked when every type in the parameter's type set is http.Client, or every one " +
			"is *http.Client. Construct the client with its timeout; list reviewed streaming " +
			"packages in http-timeout-exceptions.",
		example: rules.Example{
			Title: "Bound the client",
			Incorrect: "client := &http.Client{}",
			Correct: "client := &http.Client{Timeout: 10 * time.Second}",
		},
		limitations: []string{
			"Unkeyed literals are left to go vet; later assignments to Timeout are not modeled.",
			"Only the exact packages in http-timeout-exceptions are exempt; package trees are not.",
			"new and zero-value declarations of a type parameter are not checked.",
		},
	},
	{
		rule: nodefaulthttp.Rule,
		construct: fresh(nodefaulthttp.Analyzer),
		owner: "platform-runtime",
		overlaps: "call-without-context owns contextless HTTP convenience calls; this rule owns " +
			"direct use of the shared globals.",
		documentation: "http.DefaultClient and http.DefaultTransport are resolved as typed package " +
			"variables. The ownership transfer http.DefaultTransport.(*http.Transport).Clone() " +
			"is accepted, also when the assertion first defines a local variable, checked or " +
			"not, that is only ever cloned. A reference that a constant fmt format prints " +
			"only with %T names its type and is not reported.",
		example: rules.Example{
			Title: "Inject an owned client",
			Incorrect: "response, err := http.DefaultClient.Do(request)",
			Correct: "response, err := client.Do(request)",
		},
		limitations: []string{
			"Convenience functions such as http.Get, which use the default client, are left to " +
				"call-without-context.",
			"A local variable holding the asserted transport is an owned clone only when " +
				"every use calls Clone on it; passing it anywhere else reports the assertion.",
			"Only fmt's Printf, Sprintf, Errorf, Fprintf and Appendf with a constant format, " +
				"no explicit argument indexes and no spread arguments exempt a %T argument; " +
				"log.Printf, testing's Fatalf and other wrappers still report it.",
		},
	},
	{
		rule: globalgoroutine.Rule,
		construct: fresh(globalgoroutine.Analyzer),
		owner: "platform-runtime",
		documentation: "The analyzer follows only code proven to execute directly from package-level " +
			"variable initializers, including immediately invoked and deferred function literals.",
		example: rules.Example{
			Title: "Start work explicitly",
			Incorrect: "var ready = func() bool { go serve(); return true }()",
			Correct: "var callback = func() { go serve() }",
		},
		limitations: []string{
			"Stored callbacks and calls through named helpers are not followed.",
		},
	},
	{
		rule: cleanupownership.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var constructors []cleanupownership.Constructor
			for _, constructor := range configured.ResourceConstructors {
				constructors = append(
					constructors,
					cleanupownership.Constructor(constructor),
				)
			}
			return cleanupownership.New(
				cleanupownership.Options{Constructors: constructors},
			)
		},
		policyKeys: []string{"resource-constructors"},
		owner: "platform-runtime",
		overlaps: "http-response-body-not-closed owns HTTP response bodies and Glippy's " +
			"resource-not-closed owns database/sql rows and statements; do not configure " +
			"those contracts here.",
		documentation: "Calls to the exact package functions or Type.Method symbols listed in " +
			"resource-constructors are reported when their zero-based cleanup-result position is " +
			"blank or all results are discarded, outside the reviewed allowed-packages. Messages " +
			"number results from 1.",
		example: rules.Example{
			Title: "Keep the cleanup result",
			Incorrect: "resource, _, err := resourceapi.Open()",
			Correct: "resource, cleanup, err := resourceapi.Open()",
		},
		limitations: []string{
			"A named binding is accepted without proving that the cleanup is later called.",
			"Only direct calls are matched; function and method values are not.",
			"Unknown symbols are ignored and cleanup-result is not checked against the result " +
				"count, so an out-of-range position reports only wholly discarded calls.",
			"package and allowed-packages are exact import paths; a trailing /... is accepted but " +
				"matches nothing.",
		},
	},
	{
		rule: lockacrosscall.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var calls []lockacrosscall.Call
			for _, call := range configured.LockSensitiveCalls {
				calls = append(calls, lockacrosscall.Call(call))
			}
			return lockacrosscall.New(lockacrosscall.Options{Calls: calls})
		},
		policyKeys: []string{"lock-sensitive-calls"},
		owner: "platform-runtime",
		overlaps: "go vet copylocks remains authoritative for lock copying and Staticcheck SA2001 " +
			"for empty critical sections. Glippy's lock-held-across-blocking-call reports time.Sleep, " +
			"sync.WaitGroup.Wait, os/exec.Cmd.Wait, and callables with a blocking contract; listing " +
			"the same callable here, or giving it a blocking contract, reports one call twice.",
		documentation: "Calls to the exact package functions or Type.Method symbols listed in " +
			"lock-sensitive-calls are reported when the same sync.Mutex or sync.RWMutex is held on " +
			"every path reaching the call, outside the reviewed allowed-packages. Deferred unlocks " +
			"keep the lock held through the function.",
		example: rules.Example{
			Title: "Release the lock before external calls",
			Incorrect: "mutex.Lock()\nbackend.Call()\nmutex.Unlock()",
			Correct: "state := copyState()\nmutex.Unlock()\nbackend.Call(state)",
		},
		limitations: []string{
			"Locks held on only some paths, deferred and goroutine calls, and lock expressions " +
				"without a stable identity are not reported.",
			"A lock held by the enclosing function is not carried into nested function literals; " +
				"each literal is analyzed with its own locks.",
			"Locks released through helpers, aliases, or method values are treated as still held, " +
				"so following calls can be reported.",
			"package and allowed-packages are exact import paths; a trailing /... is accepted but " +
				"matches nothing, and unknown symbols are ignored.",
			"Analysis fails for a function above 4096 control-flow blocks or 256 lock identities.",
		},
	},
	{
		rule: constructorgoroutine.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var policies []constructorgoroutine.Policy
			for _, constructor := range configured.Constructors {
				policies = append(
					policies,
					constructorgoroutine.Policy(constructor),
				)
			}
			return constructorgoroutine.New(
				constructorgoroutine.Options{Policies: policies},
			)
		},
		policyKeys: []string{"constructors"},
		owner: "platform-runtime",
		documentation: "The constructor functions or Type.Method symbols listed for an exact package in " +
			"constructors must " +
			"not start goroutines. Directly executed flow is followed, including immediate and " +
			"deferred function literals.",
		example: rules.Example{
			Title: "Start work explicitly after construction",
			Incorrect: "func New() *Worker { go run(); return &Worker{} }",
			Correct: "func New() *Worker { return &Worker{} }",
		},
		limitations: []string{
			"Stored or returned callbacks are ignored because their execution is not established.",
			"Calls through named helpers and function literals passed to other calls are not followed.",
			"A trailing /... in a constructors package is accepted but matches nothing, and unknown " +
				"symbols are ignored.",
		},
	},
	{
		rule: noinit.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return noinit.New(
				noinit.Options{AllowedPackages: configured.InitPackages},
			), nil
		},
		policyKeys: []string{"init-packages"},
		owner: "platform-runtime",
		documentation: "Every package init function is reported outside the exact reviewed packages " +
			"listed in init-packages. Move the work into an explicit constructor invoked by the " +
			"composition root.",
		example: rules.Example{
			Title: "Construct explicitly",
			Incorrect: "func init() { register() }",
			Correct: "func NewRegistry() *Registry { return register() }",
		},
		limitations: []string{
			"Only the exact packages in init-packages are exempt; package trees are not.",
			"Any function named init is reported, including a method named init.",
		},
	},
	{
		rule: noprocesscontrol.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return noprocesscontrol.New(
				noprocesscontrol.Options{AllowedPackages: configured.Entrypoints},
			), nil
		},
		policyKeys: []string{"entrypoints"},
		owner: "platform-runtime",
		overlaps: "The restriction rules direct-panic and process-exit report the same calls " +
			"without package exemptions; enable either set, not both.",
		documentation: "panic, the log.Fatal variants, and os.Exit are detected semantically outside " +
			"the exact packages listed in entrypoints. Return a classified error and let the approved " +
			"process entrypoint choose the exit code after cleanup.",
		example: rules.Example{
			Title: "Return the failure to the caller",
			Incorrect: "log.Fatal(err)",
			Correct: "return fmt.Errorf(\"load: %w\", err)",
		},
		limitations: []string{
			"Only the exact packages in entrypoints are exempt; package trees are not.",
			"Only direct calls are reported: calls through a function value, log.Panic, " +
				"runtime.Goexit, and syscall.Exit are not.",
		},
	},
	{
		rule: transactionrollback.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var transactions []transactionrollback.Transaction
			for _, transaction := range configured.Transactions {
				transactions = append(
					transactions,
					transactionrollback.Transaction(transaction),
				)
			}
			return transactionrollback.New(
				transactionrollback.Options{Transactions: transactions},
			)
		},
		policyKeys: []string{"transactions"},
		owner: "platform-runtime",
		overlaps: "Glippy's resource-not-closed covers database/sql rows and statements, and " +
			"pgx-rows-not-closed covers pgx query results. Glippy's " +
			"sql-transaction-not-completed proves " +
			"pgx and database/sql completion on every path; this rule owns the configured " +
			"immediate-defer " +
			"contract, so enabling both can report one missing rollback twice.",
		documentation: "After a call to a constructor listed in transactions, the zero-based result " +
			"must have its rollback-method deferred immediately, either right after the call or after " +
			"one err != nil (or nil != err) guard whose last statement is return, break, continue, or " +
			"goto. A deferred function literal with no arguments counts when one of its " +
			"top-level statements calls rollback-method on the transaction unconditionally " +
			"before any return, goto, panic, or runtime.Goexit, as in " +
			"defer func() { _ = tx.Rollback(ctx) }(), and the constructor's := declared the " +
			"transaction variable and nothing in the function assigns it again, ranges into it, " +
			"increments it, or takes its address. " +
			"Returning the transaction at once " +
			"transfers ownership to the caller.",
		example: rules.Example{
			Title: "Defer rollback before transactional work",
			Incorrect: "tx, err := db.BeginTx(ctx, nil)\nif err != nil { return err }\nreturn tx.Commit()",
			Correct: "tx, err := db.BeginTx(ctx, nil)\nif err != nil { return err }\ndefer tx.Rollback()",
		},
		limitations: []string{
			"The contract is structural: conditional defers, helper defers, work before the defer, " +
				"and a deferred function literal that rolls back only on some paths, such as " +
				"under if, switch, a loop, or after an early return, are reported.",
			"In a deferred function literal, only these statement forms count: an expression " +
				"statement, an assignment, and an if statement's init or condition. Within them the " +
				"call counts as a call argument, the operand of a unary operator, either operand of " +
				"a binary operator other than && and ||, or the left operand of && and ||, and never " +
				"in a constant expression. A rollback in a switch or select init, a var declaration, " +
				"a labelled statement, or any other form is reported.",
			"It does not prove that the rollback runs or succeeds.",
			"Only assignment statements directly inside a {} block are checked; calls in case bodies, " +
				"init statements, var declarations, bare calls, field or index targets, function " +
				"values, and an out-of-range result are not reported.",
		},
	},
	{
		rule: goroutinefanout.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			policies := make(
				[]goroutinefanout.Policy,
				0,
				len(configured.GoroutineFanout),
			)
			for _, entry := range configured.GoroutineFanout {
				policies = append(policies, goroutinefanout.Policy(entry))
			}
			return goroutinefanout.New(goroutinefanout.Options{Policies: policies})
		},
		policyKeys: []string{"goroutine-fanout"},
		owner: "platform-runtime",
		remediation: "Start one goroutine per item under a bound, with errgroup.Group and SetLimit or " +
			"a buffered-channel semaphore, or complete each iteration synchronously.",
		overlaps: "loop-capture remains authoritative for loop-variable capture and waitgroup-misuse " +
			"for WaitGroup.Add inside launched goroutines (go-analysis defers to go vet loopclosure " +
			"and Staticcheck SA2000); waitgroup-misuse does not report launches nested in loops. This " +
			"rule owns configured fan-out bounds, so keep both enabled. A fixed worker pool started by " +
			"a loop whose constant bound is within max-static is not reported by this rule; the " +
			"policy prefers a bounded spawn per item, so enable static-worker-pool, which reports " +
			"pools started by integer or counting loops, to keep them from counting as compliant. " +
			"See its limitations for the pool shapes it misses. A pool sized at run time or above " +
			"max-static is reported by both rules.",
		documentation: "goroutine-fanout lists exact packages or /... trees with a max-static from 1 " +
			"through 1024. Nested loop bounds are multiplied; constant integer ranges, arrays, " +
			"literal slices and maps, constant strings, and canonical counter loops are static. " +
			"Runtime-sized slices, maps, channels, and counters, infinite loops, and static products " +
			"above max-static are reported. Immediately invoked function-literal statements and " +
			"deferred function literals are followed. A positive sync.WaitGroup.Add before the launch with Done in the closure and " +
			"Wait before the next iteration, or a statically sized buffered-channel token sent before " +
			"the launch and received by a deferred closure, is accepted when its bound is within " +
			"max-static.",
		example: rules.Example{
			Title: "Bound a spawn per item with errgroup",
			Incorrect: "for _, item := range request.Items {\n\tgo process(item)\n}",
			Correct: "var group errgroup.Group\ngroup.SetLimit(8)\nfor _, item := range request.Items {\n\tgroup.Go(func() error { return process(item) })\n}\nerr := group.Wait()",
		},
		limitations: []string{
			"Launches through named helpers or spawner APIs such as errgroup.Group.Go are not " +
				"recognized, and loops inside function literals that are passed to calls, returned, " +
				"assigned, launched with go, stored, or used in package-level initializers are not " +
				"analyzed.",
			"The accepted WaitGroup and buffered-channel forms are matched syntactically and do not " +
				"prove release on every path.",
			"Limiters other than the WaitGroup and buffered-channel forms need a reviewed suppression.",
		},
	},
	{
		rule: outboxonly.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return outboxonly.New(
				outboxonly.Options{RelayPackages: configured.OutboxRelayPackages},
			)
		},
		policyKeys: []string{"outbox-relay-packages"},
		owner: "platform-runtime",
		overlaps: "api/forbidden-call could forbid individual publish symbols, but this rule owns the " +
			"broker inventory and relay ownership; do not list the same methods in forbidden-apis.",
		documentation: "Every resolved reference (calls, method values, method expressions, and promoted " +
			"methods) to a broker publish method is reported outside the relay packages or /... trees " +
			"in outbox-relay-packages; with none listed, every direct publish outside the broker " +
			"modules and go-transactional-outbox is reported. Covered, at any module major version: " +
			"go-kafka Producer.Publish, PublishAsync, PublishBatch, PublishRecord and " +
			"Transaction.Publish; go-kafka/kafkaservice and go-kafka/adapters/service " +
			"Producer.Publish; go-rabbitmq-queues and go-rabbitmq-streams Producer.Publish, " +
			"PublishAsync and PublishBatch; amqp091-go Channel.Publish, PublishWithContext, " +
			"PublishWithDeferredConfirm and PublishWithDeferredConfirmWithContext; streadway/amqp " +
			"Channel.Publish; and franz-go kgo Client.Produce, ProduceSync and TryProduce.",
		example: rules.Example{
			Title: "Publish through the outbox",
			Incorrect: "producer.Publish(ctx, message)",
			Correct: "err = writer.Insert(ctx, tx, envelope)\nreturn tx.Commit(ctx)",
		},
		limitations: []string{
			"Publication through an application-declared interface or type-parameter constraint is " +
				"not resolved to the client and is not reported; only an analyzed adapter that calls a " +
				"listed publish method directly is reported, unless it is in a relay package.",
			"The rule does not prove that the outbox write shares the state change's transaction.",
		},
	},
	{
		rule: floatamount.Rule,
		compiledSyntax: true,
		construct: fresh(floatamount.Analyzer),
		owner: "platform-architecture",
		documentation: "Two violations are reported. First, a call to a go-money root package function " +
			"or method, at any major version, whose argument derives from a float32 or float64 value " +
			"(including a named float type or an all-float type parameter), traced by bounded SSA data " +
			"flow through conversions, arithmetic, call arguments and receivers whose used result is a " +
			"string, number, or go-math value, phi nodes, interface boxing, tuple extraction, and " +
			"local or variadic stores; a float is reported once, at the first go-money call it " +
			"reaches. Second, a struct field, parameter, or named result of float type, or a bounded " +
			"pointer, slice, array, or named collection of one, whose last camel-case or underscore " +
			"word is amount, price, fee, cost, total, subtotal, balance, charge, refund, payment, " +
			"payout, or cents, singular or plural; TaxRate, PriceRatio, and TotalWeight are accepted.",
		example: rules.Example{
			Title: "Keep amounts in go-money values",
			Incorrect: "type Invoice struct { Amount float64 }",
			Correct: "type Invoice struct { Amount money.Money }",
		},
		limitations: []string{
			"Data flow does not follow comparisons, struct fields, maps, globals, or stores inside " +
				"closures, stops at another go-money call's result, and stops after 256 values per call; " +
				"a float read from a field or global still counts once it is the loaded value.",
			"Local variables, unnamed parameters and results, maps, embedded fields, names ending in a " +
				"currency code such as PriceUSD, integer amounts, and floats that never reach go-money are " +
				"not reported.",
			"With cgo enabled, findings in files that import C are reported where the line " +
				"directives cgo writes place them; findings in cgo's own generated code are not.",
		},
	},
	{
		rule: metriccardinality.LabelNameRule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return metriccardinality.NewLabelName(
				metriccardinality.LabelNameOptions{
					AttackerControlledTypes: metricTypes(
						configured.MetricLabelNameTypes,
					),
					Sinks: metricSinks(configured.MetricLabelNameSinks),
				},
			)
		},
		policyKeys: []string{"metric-label-name-types", "metric-label-name-sinks"},
		owner: "platform-observability",
		overlaps: "golangci-lint promlinter remains authoritative for static Prometheus naming and " +
			"help conventions; this rule owns typed attacker-controlled label names.",
		documentation: "Values of the exact types in metric-label-name-types must not reach the " +
			"zero-based argument or variadic-from positions of the callables in " +
			"metric-label-name-sinks. Direct conversions are followed to their source; map the input " +
			"through a fixed allowlist instead.",
		example: rules.Example{
			Title: "Map request input to a fixed label name",
			Incorrect: "counter.LabelName(string(requestName), \"value\")",
			Correct: "counter.LabelName(allowedName(requestName), \"value\")",
		},
		limitations: []string{
			"Calls through stored function values and arbitrary helpers are not followed; a helper " +
				"is the review boundary.",
			"The rule is inactive until both its types and sinks keys are set.",
			"Only direct conversions keep the evidence; concatenation, formatting, and other " +
				"expressions drop it.",
			"Values held in interfaces, struct fields, and channels are not tracked.",
		},
	},
	{
		rule: metriccardinality.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return metriccardinality.New(
				metriccardinality.Options{
					HighCardinalityTypes: metricTypes(
						configured.MetricLabelTypes,
					),
					Sinks: metricSinks(configured.MetricLabelSinks),
				},
			)
		},
		policyKeys: []string{"metric-label-types", "metric-label-sinks"},
		owner: "platform-observability",
		overlaps: "golangci-lint promlinter remains authoritative for Prometheus naming and help " +
			"conventions; this rule owns configured typed cardinality flows.",
		documentation: "Values of the exact types in metric-label-types must not reach the zero-based " +
			"argument or variadic-from positions of the callables in metric-label-sinks. Pointer, " +
			"slice, array, and map containers keep the evidence, and direct conversions such as " +
			"string(id) are followed to their source.",
		example: rules.Example{
			Title: "Label with a bounded category",
			Incorrect: "counter.Label(string(userID))",
			Correct: "counter.Label(Bucket(userID))",
		},
		limitations: []string{
			"Calls through stored function values and arbitrary helpers are not followed; a helper " +
				"is the normalization boundary.",
			"The rule is inactive until both its types and sinks keys are set.",
			"Only direct conversions keep the evidence; concatenation, formatting, and other " +
				"expressions drop it.",
			"Values held in interfaces, struct fields, and channels are not tracked.",
		},
	},
	{
		rule: classifiedadaptererror.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return classifiedadaptererror.New(configured.ClassifiedAdapterPackages)
		},
		policyKeys: []string{"classified-adapter-packages"},
		owner: "platform-runtime",
		overlaps: "api/backend-error-boundary requires configured backend errors to be mapped to " +
			"a package-owned error; this rule requires every error leaving an adapter to carry a " +
			"go-retry outcome class. unwrapped-external-error and unwrapped-error-format own wrapping " +
			"syntax.",
		documentation: "Inactive until classified-adapter-packages lists governed packages or /... " +
			"trees. There every non-nil error returned from an exported function other than a New " +
			"constructor, or an exported method of an exported type, must carry a class from the go-retry outcome package, so " +
			"callers can tell an ambiguous outcome from a rejection without per-adapter " +
			"sentinels. A returned error is classified when it is a call to an outcome package " +
			"function such as outcome.Classify or outcome.RateLimitedAfter; a call to a function " +
			"of the same package whose every error return is classified, decided by a fixed point " +
			"over the package; fmt.Errorf with a constant format " +
			"whose every %w operand is classified; errors.Join of classified errors; or a local " +
			"variable or named result whose every assignment is classified. outcome.ClassOf reads " +
			"an unclassified error as Unknown, which callers keep retryable, so an unclassified " +
			"error is never treated as permanent; the rule asks for the explicit decision. Mark a " +
			"deliberate exception with //analysis:classified and a reason on its own line directly " +
			"above the return; a marker without a reason is reported wherever it stands in a " +
			"governed package.",
		example: rules.Example{
			Title: "Classify the carrier failure where the adapter knows what happened",
			Incorrect: "return fmt.Errorf(\"book shipment: status %d\", response.StatusCode)",
			Correct: "return outcome.Classify(\n" +
				"\tfmt.Errorf(\"book shipment: status %d\", response.StatusCode),\n" +
				"\toutcome.FromHTTPStatus(response.StatusCode),\n" +
				")",
		},
		limitations: []string{
			"Constructors, exported functions named New or New followed by an upper-case letter " +
				"that take no context.Context, are not boundaries: their errors are configuration " +
				"failures raised before any call to the external party. A constructor with a " +
				"context is checked.",
			"Only exported methods of exported types are boundaries. A method of an unexported " +
				"type reached through an exported interface, such as a client returned as an " +
				"interface by its constructor, is not checked.",
			"An error stored in a struct field and returned later, as in return c.lastErr, is " +
				"reported even when every assignment to the field is classified, because fields " +
				"are not followed.",
			"Calls through interfaces, function values and closures are not followed, so their " +
				"errors need outcome.Classify or the marker.",
			"Only fmt.Errorf formats that are constant and use neither explicit argument indexes " +
				"nor * widths are interpreted; other wrapping counts as unclassified.",
			"A variable is judged by all its assignments in the function, wherever they are, " +
				"not by the path that reaches the return. A variable whose address is taken, such " +
				"as an errors.As target, a type switch variable, and a variable of a concrete " +
				"type, whose nil is a typed nil, are unclassified.",
			"Policy rules use no analysis facts, so a call into another package, even a governed " +
				"one, is unclassified unless the callee belongs to the go-retry outcome package. " +
				"Classify where the error crosses into the package that returns it.",
		},
		native: true,
	},
	{
		rule: idempotentconsumer.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return idempotentconsumer.New(configured.IdempotentConsumerPackages)
		},
		policyKeys: []string{"idempotent-consumer-packages"},
		owner: "platform-runtime",
		overlaps: "resilience/idempotent-mutation owns HTTP and JSON-RPC registrations; this " +
			"rule owns queue consumer handlers.",
		documentation: "Inactive until idempotent-consumer-packages lists governed packages or /... " +
			"trees. There every argument passed to a parameter of a queue consumer handler type is " +
			"a registration: a go-queue run function (a func(context.Context, core.TaskMessage) " +
			"error, such as a WithRunFunc argument), a go-rabbitmq-queues DeliveryHandler, or a " +
			"go-kafka Handler, HandlerFunc, BatchHandler or BatchHandlerFunc. Queues deliver at " +
			"least once, so every registered handler is presumed to have effects. A registration " +
			"passes when its handler expression refers to a go-idempotency entry point, " +
			"recognized as in resilience/idempotent-mutation, directly or one hop into a " +
			"same-package function or method. A parameter forwarded to such a parameter, nil, and " +
			"the arguments of a function that returns a consumer handler, such as a telemetry " +
			"wrapper, are not registrations; the call that passes the handler or the wrapped " +
			"result on is. Mark a naturally " +
			"idempotent consumer, or one that deduplicates without go-idempotency, with " +
			"//analysis:idempotent and a reason on its own line directly above the registering " +
			"call; a marker without a reason is reported.",
		example: rules.Example{
			Title: "Run the consumer through go-idempotency",
			Incorrect: "valkeystream.WithRunFunc(worker.dispatch)",
			Correct: "// dispatch calls processor.Handle\n" +
				"valkeystream.WithRunFunc(worker.dispatch)",
		},
		limitations: []string{
			"Handlers are recognized only by the parameter type they are passed to. A handler " +
				"set as a struct field, such as go-kafka kafkaservice.ConsumerOptions.Handler or " +
				"go-queue queueservice.HandlerOptions.Handler, is not a registration and is not " +
				"checked.",
			"A handler held in a local variable is judged by the value of its only assignment in " +
				"the package, as in h, err := wrap(w.handle); a variable assigned more than once, " +
				"a package-level variable, or a field is judged by the name alone.",
			"Deduplication behind an application interface, in another package, more than one hop " +
				"away, or without go-idempotency is not recognized and needs the marker.",
			"Calls with a spread variadic argument are not inspected.",
		},
	},
	{
		rule: idempotentmutation.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			return idempotentmutation.New(
				idempotentmutation.Options{
					Packages: configured.IdempotentMutationPackages,
				},
			)
		},
		policyKeys: []string{"idempotent-mutation-packages"},
		owner: "platform-runtime",
		documentation: "Inactive until idempotent-mutation-packages lists governed packages or /... " +
			"trees. There the rule inspects go-jsonrpc Registry.Register calls (RegisterSystem is " +
			"not inspected), net/http ServeMux.Handle and " +
			"HandleFunc and the package-level http.Handle and HandleFunc whose constant pattern starts " +
			"with POST, PUT, PATCH, or DELETE, and go-router Builder.Register calls whose router.Route " +
			"literal lists one of those methods as a constant. A registration passes when its handler " +
			"expression refers to a go-idempotency entry point (Middleware.Handler, Middleware.Call, " +
			"Middleware.Handle, Runner.Run, Processor.Handle, or Service.Begin) directly, through a " +
			"wrapping call, a method value, a function literal, or one hop into a same-package " +
			"function, method, or ServeHTTP body, or when the registry, builder, or mux variable or " +
			"field is passed directly to an entry point, to jsonrpc.NewDispatcher with a routing " +
			"WithMiddleware option, or assigned from router.New with one; the wrapped result need " +
			"not be the handler that is served. Mark a naturally idempotent operation with " +
			"//analysis:idempotent and a reason on its own line directly above the registration; a " +
			"marker without a reason is reported. go-jsonrpc has no read or write flag, so a " +
			"method's name is its declaration, as the method is for HTTP: a constant name whose " +
			"operation, the part after its last . or /, starts with a read verb (get, list, query, " +
			"search, find, fetch, lookup, retrieve, read, count, describe, show, or suggest) in " +
			"snake, kebab, or camel case and has no later or or and word, such as " +
			"list_orders or orders.get, declares a read and is not inspected. Every other method, " +
			"including get_or_create_cart and any non-constant name, is presumed to mutate. A " +
			"POST, PUT, PATCH, or DELETE route whose handler expression, or go-router Handler " +
			"field, holds a go-jsonrpc HTTPHandler, as a value or a wrapped argument outside " +
			"function literals, mounts the dispatcher and is not reported; its methods are " +
			"checked where they are registered in a governed package.",
		example: rules.Example{
			Title: "Route mutations through go-idempotency",
			Incorrect: "return registry.Register(\"orders.create\", createHandler(service))",
			Correct: "// createHandler calls middleware.Call\n" +
				"return registry.Register(\"orders.create\", createHandler(middleware))",
		},
		limitations: []string{
			"Other routers, go-router Mount, routes built outside the Register argument, non-constant " +
				"methods, net/http patterns without a method (which accept every method), go-router " +
				"routes whose constant Methods list no mutating method, and registrations whose " +
				"arguments come from one multi-value call are not inspected.",
			"Idempotency behind an application interface, in another package, more than one hop " +
				"away, in a go-router group's middleware, or without go-idempotency is not recognized; registration through an " +
				"application-declared registrar interface is not reported.",
			"Referring to go-idempotency keys, constants, or errors without beginning the operation " +
				"does not count as routing.",
			"A method named as a read is trusted to read; a read-named method that writes is not " +
				"reported. A read with a non-constant name or another verb needs the marker.",
			"A dispatcher held only as an http.Handler, or built inside another function, is not " +
				"recognized as a mount.",
		},
	},
	{
		rule: mutableglobal.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			var policies []mutableglobal.Policy
			for _, mutable := range configured.MutableGlobals {
				policies = append(policies, mutableglobal.Policy(mutable))
			}
			return mutableglobal.New(mutableglobal.Options{Policies: policies})
		},
		policyKeys: []string{"mutable-globals"},
		owner: "platform-architecture",
		overlaps: "golangci-lint gochecknoglobals owns a blanket style prohibition; disable it for " +
			"packages governed by this rule to avoid duplicate diagnostics.",
		documentation: "Package variables whose effective type is a pointer, slice, map, channel, " +
			"function, non-error interface, struct, array, or unsafe.Pointer are reported in the exact " +
			"packages or trailing /... trees listed in mutable-globals; overlapping entries are " +
			"rejected. Scalars, constants, and variables of the predeclared error type are " +
			"accepted; sentinels of other error types are reported.",
		example: rules.Example{
			Title: "Inject shared state",
			Incorrect: "var clients = map[string]*Client{}",
			Correct: "var defaultPort = 443",
		},
		limitations: []string{
			"The rule is inactive until mutable-globals lists a package.",
			"It does not decide whether a composite value is actually mutated at runtime.",
		},
	},
	{
		rule: nounsafe.Rule,
		construct: fresh(nounsafe.Analyzer),
		owner: "platform-security",
		overlaps: "gosec G103 may remain enabled as advisory detail on individual unsafe calls; " +
			"this rule owns the policy prohibition.",
		documentation: "Imports of unsafe and cgo and go:linkname directives are reported. Isolate a " +
			"required bridge behind a narrow, reviewed suppression.",
		example: rules.Example{
			Title: "Use a safe representation API",
			Incorrect: "import \"unsafe\"",
			Correct: "import \"encoding/binary\"",
		},
		limitations: []string{
			"The rule reports the import or directive, not each unsafe operation.",
		},
	},
	{
		rule: sensitivesink.Rule,
		construct: func(configured policy.Policy) (*goanalysis.Analyzer, error) {
			// The policy element types declare the same fields as the upstream
			// option types, so each element converts directly.
			var types []sensitivesink.SensitiveType
			for _, sensitive := range configured.SensitiveTypes {
				types = append(types, sensitivesink.SensitiveType(sensitive))
			}
			var sinks []sensitivesink.Sink
			for _, sink := range configured.SensitiveSinks {
				sinks = append(sinks, sensitivesink.Sink(sink))
			}
			return sensitivesink.New(
				sensitivesink.Options{SensitiveTypes: types, Sinks: sinks},
			)
		},
		policyKeys: []string{"sensitive-types", "sensitive-sinks"},
		owner: "platform-security",
		overlaps: "gosec G101 remains authoritative for hardcoded credentials; this rule owns " +
			"typed values flowing into configured sinks.",
		documentation: "Configure exact sensitive-types and sink callables with zero-based arguments " +
			"or variadic-from; the rule reports nothing until both are set. Pointers, arrays, slices, " +
			"and maps of configured types keep the evidence; messages number arguments from 1.",
		example: rules.Example{
			Title: "Log an explicit representation",
			Incorrect: "slog.Any(\"token\", token) // with Token and slog.Any configured",
			Correct: "slog.String(\"token\", token.Redacted())",
		},
		limitations: []string{
			"An explicit conversion to an unannotated type removes the evidence; expose reviewed " +
				"redaction APIs instead.",
			"Structs that only reference a configured type are not themselves sensitive.",
			"Values held in interfaces and calls through function values are not tracked.",
		},
	},
}

// metricTypes and metricSinks convert the policy elements, which declare the
// same fields as the upstream metric option types.
func metricTypes(configured []policy.NamedTypePolicy) []metriccardinality.HighCardinalityType {
	var converted []metriccardinality.HighCardinalityType
	for _, named := range configured {
		converted = append(converted, metriccardinality.HighCardinalityType(named))
	}
	return converted
}

func metricSinks(configured []policy.MetricLabelSinkPolicy) []metriccardinality.Sink {
	var converted []metriccardinality.Sink
	for _, sink := range configured {
		converted = append(converted, metriccardinality.Sink(sink))
	}
	return converted
}

func newImportBoundary(configured policy.Policy) (*goanalysis.Analyzer, error) {
	var options importboundary.Options
	for _, entry := range configured.Packages {
		if entry.Layer != "" || entry.Context != "" {
			class := importboundary.PackageClass{
				Package: entry.Pattern,
				Layer: entry.Layer,
				Context: entry.Context,
			}
			options.Packages = append(options.Packages, class)
		}
		if len(entry.DenyImports) > 0 {
			deny := importboundary.Policy{
				Package: entry.Pattern,
				DenyImports: entry.DenyImports,
				AllowImports: entry.AllowImports,
			}
			options.Policies = append(options.Policies, deny)
		}
	}
	for _, client := range configured.BackendClients {
		restricted := importboundary.RestrictedDependency(client)
		options.RestrictedDependencies = append(options.RestrictedDependencies, restricted)
	}
	for _, layer := range configured.Layers {
		options.Layers = append(options.Layers, importboundary.Direction(layer))
	}
	for _, context := range configured.Contexts {
		options.Contexts = append(options.Contexts, importboundary.Direction(context))
	}
	return importboundary.New(options)
}
