package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

type calleeDropsContextRule struct{}

// NewCalleeDropsContextRule constructs the rule for calls made with a
// context in scope to a same-module function that starts its own root
// context instead of taking one.
func NewCalleeDropsContextRule() Rule {
	return calleeDropsContextRule{}
}

func (calleeDropsContextRule) Metadata() Metadata {
	return Metadata{
		ID: "callee-drops-context",
		Summary: "detects calls that drop the caller's context because the callee starts its own root context",
		Documentation: "A function that holds a context.Context, as a parameter or through an *http.Request parameter, expects cancellation, deadlines and request values to reach everything it calls. When it calls a function of the same module that takes no context and builds its own with context.Background() or context.TODO(), directly or through other same-module helpers, that work escapes the caller's cancellation and deadline. The rule reports the call in the function that has the context. It is the part of contextcheck that follows calls across functions; the local cases are covered by context-background and context/no-background. Give the callee a context parameter and pass the caller's context, or context.WithoutCancel(ctx) when the work must outlive the caller.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"A callee counts only when it is declared in the same module as the call, takes no context.Context or *http.Request parameter, returns no context.Context, and calls context.Background or context.TODO in its own body, or makes a static call to another such function of the module; calls inside function literals in the callee, including goroutines it starts for detached work, are not followed.",
			"Only static calls to declared functions and methods are checked; calls through interfaces or function values are not.",
			"A caller has a context in scope only through its own or an enclosing function's context.Context or *http.Request parameter; a context held in a local variable or a struct field does not count.",
			"Test files are neither checked for calls nor used to learn callees.",
		},
		Examples: []Example{
			{
				Title: "Pass the caller's context",
				Incorrect: "func (s *Service) Handle(ctx context.Context) error {\n\treturn s.refresh()\n}\n\nfunc (s *Service) refresh() error {\n\treturn s.store.Load(context.Background())\n}",
				Correct: "func (s *Service) Handle(ctx context.Context) error {\n\treturn s.refresh(ctx)\n}\n\nfunc (s *Service) refresh(ctx context.Context) error {\n\treturn s.store.Load(ctx)\n}",
			},
		},
	}
}

// rootContextFact records why one function starts its own root context: the
// context constructor it calls itself, or the next same-module function in
// the chain that does.
type rootContextFact struct {
	name string
	constructor string
	next string
}

// rootContextFacts maps a function's full name to its fact, and a package
// path to the module that declares it.
type rootContextFacts struct {
	facts map[string]rootContextFact
	modules map[string]string
}

type rootContextDeclaration struct {
	key string
	name string
	module string
	declaration *ast.FuncDecl
	info *types.Info
}

func (calleeDropsContextRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("callee-drops-context requires type information")
	}
	module := packageModulePath(ctx)
	if module == "" {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"callee-drops-context",
		func() (any, error) {
			views, _ := ctx.ProgramPackages()
			return learnRootContextFacts(views), nil
		},
	)
	if err != nil {
		return nil, err
	}
	facts := value.(*rootContextFacts)
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		found, err := calleeDropsContextFile(ctx.Info(), file, module, facts)
		if err != nil {
			return nil, err
		}
		findings = append(findings, found...)
	}
	return findings, nil
}

func calleeDropsContextFile(
	info *types.Info,
	file PackageFile,
	module string,
	facts *rootContextFacts,
) ([]PackageFinding, error) {
	findings := make([]PackageFinding, 0)
	var failure error
	var visit func(node ast.Node, scoped bool)
	visit = func(node ast.Node, scoped bool) {
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if failure != nil {
					return false
				}
				switch value := child.(type) {
				case *ast.FuncDecl:
					if value.Body != nil {
						visit(
							value.Body,
							functionHoldsContext(
								info.TypeOf(value.Name),
							),
						)
					}
					return false
				case *ast.FuncLit:
					visit(
						value.Body,
						scoped || functionHoldsContext(info.TypeOf(value)),
					)
					return false
				case *ast.CallExpr:
					if !scoped {
						return true
					}
					callee := typeutil.StaticCallee(info, value)
					if callee == nil || callee.Pkg() == nil {
						return true
					}
					key := callee.Origin().FullName()
					fact, rooted := facts.facts[key]
					if !rooted || facts.modules[callee.Pkg().Path()] != module {
						return true
					}
					range_, err := file.Range(value)
					if err != nil {
						failure = err
						return false
					}
					findings = append(
						findings,
						PackageFinding{
							File: file,
							Finding: Finding{
								MessageKey: "callee-drops-context",
								Message: fmt.Sprintf(
									"%s starts its own root context (%s), so this call drops the context in scope",
									fact.name,
									facts.chain(fact),
								),
								Range: range_,
								Help: "give the callee a context.Context parameter and pass the caller's context, or context.WithoutCancel(ctx) for work that must outlive it",
							},
						},
					)
				}
				return true
			},
		)
	}
	visit(file.Syntax(), false)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// chain renders the calls from a function to the context constructor that
// gives it its fact, as in "Service.refresh -> load -> context.Background".
// Facts only point at functions learned earlier, so the chain ends.
func (f *rootContextFacts) chain(fact rootContextFact) string {
	names := []string{fact.name}
	for fact.next != "" {
		fact = f.facts[fact.next]
		names = append(names, fact.name)
	}
	return strings.Join(append(names, fact.constructor), " -> ")
}

// rootContextFunctionName names a function as its callers write it, with
// the receiver's type name for a method.
func rootContextFunctionName(function *types.Func) string {
	signature := function.Signature()
	if signature.Recv() == nil {
		return function.Name()
	}
	receiver := types.TypeString(
		signature.Recv().Type(),
		func(*types.Package) string {
			return ""
		},
	)
	receiver, _, _ = strings.Cut(strings.TrimPrefix(receiver, "*"), "[")
	return receiver + "." + function.Name()
}

// learnRootContextFacts finds every function of a module in the load that
// starts its own root context, directly or through other functions of the
// same module, repeating until no new function is found.
func learnRootContextFacts(views []PackageDependency) *rootContextFacts {
	facts := &rootContextFacts{
		facts: make(map[string]rootContextFact),
		modules: make(map[string]string),
	}
	declarations := make([]rootContextDeclaration, 0)
	for _, view := range views {
		if view.Package() == nil || view.Info() == nil || view.ModulePath() == "" {
			continue
		}
		facts.modules[view.Package().Path()] = view.ModulePath()
		for _, file := range view.Files() {
			if file.Syntax() == nil ||
				file.Source() == nil ||
				strings.HasSuffix(file.Source().Path(), "_test.go") {
				continue
			}
			for _, declaration := range file.Syntax().Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				object, _ := view.Info().Defs[function.Name].(*types.Func)
				if object == nil || !rootContextCandidate(object) {
					continue
				}
				declarations = append(
					declarations,
					rootContextDeclaration{
						key: object.Origin().FullName(),
						name: rootContextFunctionName(object),
						module: view.ModulePath(),
						declaration: function,
						info: view.Info(),
					},
				)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, candidate := range declarations {
			if _, known := facts.facts[candidate.key]; known {
				continue
			}
			if fact, rooted := facts.rootsContext(candidate); rooted {
				facts.facts[candidate.key] = fact
				changed = true
			}
		}
	}
	return facts
}

// rootContextCandidate reports whether a function could start a root context
// that its callers lose: it takes no context and does not hand one back.
func rootContextCandidate(function *types.Func) bool {
	signature := function.Signature()
	if functionSignatureHoldsContext(signature) {
		return false
	}
	results := signature.Results()
	for index := range results.Len() {
		if isContextType(results.At(index).Type()) {
			return false
		}
	}
	return true
}

// rootsContext reports the first call in the declaration's own body, outside
// function literals, to context.Background, context.TODO or a same-module
// function already known to start a root context.
func (f *rootContextFacts) rootsContext(candidate rootContextDeclaration) (rootContextFact, bool) {
	var fact rootContextFact
	found := false
	ast.Inspect(
		candidate.declaration.Body,
		func(node ast.Node) bool {
			if found {
				return false
			}
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			callee := typeutil.StaticCallee(candidate.info, call)
			if callee == nil || callee.Pkg() == nil {
				return true
			}
			if callee.Pkg().Path() == "context" &&
				(callee.Name() == "Background" || callee.Name() == "TODO") {
				fact = rootContextFact{
					name: candidate.name,
					constructor: "context." + callee.Name(),
				}
				found = true
				return false
			}
			key := callee.Origin().FullName()
			if _, rooted := f.facts[key];
				rooted &&
					key != candidate.key &&
					f.modules[callee.Pkg().Path()] == candidate.module {
				fact = rootContextFact{name: candidate.name, next: key}
				found = true
				return false
			}
			return true
		},
	)
	return fact, found
}

// functionHoldsContext reports whether a function's type has a
// context.Context or *http.Request parameter.
func functionHoldsContext(type_ types.Type) bool {
	signature, _ := type_.(*types.Signature)
	return signature != nil && functionSignatureHoldsContext(signature)
}

func functionSignatureHoldsContext(signature *types.Signature) bool {
	parameters := signature.Params()
	for index := range parameters.Len() {
		type_ := parameters.At(index).Type()
		if isContextType(type_) || isHTTPRequestType(type_) {
			return true
		}
	}
	return false
}
