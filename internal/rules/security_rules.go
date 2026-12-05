package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// securityMetadata describes a suspicious-preset rule that reports a
// security weakness.
func securityMetadata(
	id string,
	summary string,
	documentation string,
	interests []NodeKind,
	limitations []string,
	example Example,
) Metadata {
	return Metadata{
		ID: id,
		Summary: summary,
		Documentation: documentation,
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: interests,
		Categories: []Category{CategorySafety, CategorySuspicious},
		KnownLimitations: limitations,
		Examples: []Example{example},
	}
}

func isTestSourceFile(ctx *TypesContext) bool {
	return ctx.File() != nil && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go")
}

// isConstantTrue reports whether expression is a boolean constant true.
func isConstantTrue(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	return value != nil && value.Kind() == constant.Bool && constant.BoolVal(value)
}

type tlsInsecureSkipVerifyRule struct{}

// NewTLSInsecureSkipVerifyRule constructs the rule for tls.Config values that
// switch off certificate verification.
func NewTLSInsecureSkipVerifyRule() Rule {
	return tlsInsecureSkipVerifyRule{}
}

func (tlsInsecureSkipVerifyRule) Metadata() Metadata {
	return securityMetadata(
		"tls-insecure-skip-verify",
		"detects tls.Config values that switch off certificate verification",
		"Setting InsecureSkipVerify to true makes a TLS client accept any certificate for any host, so anyone on the network path can read and change the traffic. Trust a private certificate authority through RootCAs instead, or keep InsecureSkipVerify and verify the peer yourself in VerifyConnection or VerifyPeerCertificate. gosec reports the same setting as G402.",
		[]NodeKind{NodeCompositeLit, NodeAssignStmt},
		[]string{
			"Only the constant true is reported; a value read from configuration or a flag is a deliberate choice and is not reported.",
			"A tls.Config that the same function gives a non-nil VerifyConnection or VerifyPeerCertificate is not reported, whether either setting is made in the literal or by assigning the field. The config is identified by the variable or field chain the literal is bound to with =, :=, or var, or the chain the field is assigned through; a config passed through a call, a slice, or a map is not matched. The exemption is refused when the chain or any prefix of it is bound more than once in the function, when the verifier is assigned before the binding, or when the config is copied before the verifier is set, so rebinding and switch branches are reported.",
			"Test files are not reported, because tests commonly talk to httptest servers with self-signed certificates.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Trust the private certificate authority",
			Incorrect: "config := &tls.Config{InsecureSkipVerify: true}",
			Correct: "config := &tls.Config{RootCAs: pool}",
		},
	)
}

func (tlsInsecureSkipVerifyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"tls-insecure-skip-verify requires a composite literal or assignment and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	var reported []ast.Node
	switch node := node.(type) {
	case *ast.CompositeLit:
		if !isTLSConfigType(info.TypeOf(node)) {
			return nil, nil
		}
		var skip ast.Node
		for _, element := range node.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := pair.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "InsecureSkipVerify":
				if isConstantTrue(info, pair.Value) {
					skip = pair
				}
			case "VerifyConnection", "VerifyPeerCertificate":
				if !isNilIdentifier(info, pair.Value) {
					return nil, nil
				}
			}
		}
		if skip == nil {
			return nil, nil
		}
		body := enclosingFunctionBody(ctx.Syntax(), node)
		if key := boundConfigKey(info, body, node);
			key != "" && verifierExempts(info, body, key) {
			return nil, nil
		}
		reported = append(reported, skip)
	case *ast.AssignStmt:
		if node.Tok != token.ASSIGN || len(node.Lhs) != len(node.Rhs) {
			return nil, nil
		}
		body := enclosingFunctionBody(ctx.Syntax(), node)
		for index, target := range node.Lhs {
			selector, ok := ast.Unparen(target).(*ast.SelectorExpr)
			if !ok ||
				!isTLSConfigField(info, selector, "InsecureSkipVerify") ||
				!isConstantTrue(info, node.Rhs[index]) {
				continue
			}
			if key := fieldConfigKey(info, selector);
				key != "" && verifierExempts(info, body, key) {
				continue
			}
			reported = append(reported, target)
		}
	default:
		return nil, fmt.Errorf("tls-insecure-skip-verify does not handle %T", node)
	}
	findings := make([]Finding, 0, len(reported))
	for _, at := range reported {
		range_, err := ctx.Range(at)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "insecure-skip-verify",
				Message: "TLS certificate verification is switched off, so any certificate is accepted",
				Range: range_,
				Help: "trust the server's certificate authority through RootCAs, or verify the peer in VerifyConnection",
			},
		)
	}
	return findings, nil
}

func isNilIdentifier(info *types.Info, expression ast.Expr) bool {
	return info.Types[ast.Unparen(expression)].IsNil()
}

func isTLSConfigType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "crypto/tls" &&
		named.Obj().Name() == "Config"
}

func isTLSConfigField(info *types.Info, selector *ast.SelectorExpr, name string) bool {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal || selector.Sel.Name != name {
		return false
	}
	field, _ := selection.Obj().(*types.Var)
	if field == nil || field.Pkg() == nil || field.Pkg().Path() != "crypto/tls" {
		return false
	}
	config, _ := field.Pkg().Scope().Lookup("Config").(*types.TypeName)
	if config == nil {
		return false
	}
	structure, _ := config.Type().Underlying().(*types.Struct)
	if structure == nil {
		return false
	}
	for index := range structure.NumFields() {
		if structure.Field(index) == field {
			return true
		}
	}
	return false
}

// configKey names the variable or field chain an expression such as
// config, s.client.TLS, or (*config) refers to, by object identity, or ""
// when the expression is not such a chain.
func configKey(info *types.Info, expression ast.Expr) string {
	switch current := ast.Unparen(expression).(type) {
	case *ast.Ident:
		object := info.ObjectOf(current)
		if object == nil {
			return ""
		}
		return fmt.Sprintf("%p", object)
	case *ast.StarExpr:
		return configKey(info, current.X)
	case *ast.UnaryExpr:
		if current.Op == token.AND {
			return configKey(info, current.X)
		}
	case *ast.SelectorExpr:
		selection := info.Selections[current]
		if selection == nil || selection.Kind() != types.FieldVal {
			return ""
		}
		base := configKey(info, current.X)
		if base == "" {
			return ""
		}
		for _, index := range selection.Index() {
			base += "." + strconv.Itoa(index)
		}
		return base
	}
	return ""
}

// fieldConfigKey names the tls.Config that a field selector such as
// c.tls.InsecureSkipVerify or a promoted c.InsecureSkipVerify belongs to.
func fieldConfigKey(info *types.Info, selector *ast.SelectorExpr) string {
	selection := info.Selections[selector]
	base := configKey(info, selector.X)
	if selection == nil || base == "" {
		return ""
	}
	index := selection.Index()
	for _, step := range index[:len(index) - 1] {
		base += "." + strconv.Itoa(step)
	}
	return base
}

// boundConfigKey names the chain a tls.Config literal is assigned to with
// =, :=, or var, through an optional &, or "" when it is not bound.
func boundConfigKey(info *types.Info, body *ast.BlockStmt, literal *ast.CompositeLit) string {
	if body == nil {
		return ""
	}
	matches := func(value ast.Expr) bool {
		value = ast.Unparen(value)
		if unary, ok := value.(*ast.UnaryExpr); ok && unary.Op == token.AND {
			value = ast.Unparen(unary.X)
		}
		return value == literal
	}
	key := ""
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if key != "" {
				return false
			}
			switch current := node.(type) {
			case *ast.AssignStmt:
				if len(current.Lhs) != len(current.Rhs) {
					return true
				}
				for index, value := range current.Rhs {
					if matches(value) {
						key = configKey(info, current.Lhs[index])
					}
				}
			case *ast.ValueSpec:
				if len(current.Names) != len(current.Values) {
					return true
				}
				for index, value := range current.Values {
					if matches(value) {
						key = configKey(info, current.Names[index])
					}
				}
			}
			return key == ""
		},
	)
	return key
}

// verifierExempts reports whether body gives the tls.Config named by key a
// non-nil VerifyConnection or VerifyPeerCertificate in a way that covers
// it: the key and every prefix of it are bound at most once in body, the
// verifier is set by that binding's literal or assigned after it, and no
// copy of the config is taken before the verifier is set.
func verifierExempts(info *types.Info, body *ast.BlockStmt, key string) bool {
	if body == nil {
		return false
	}
	covers := func(candidate string) bool {
		return candidate != "" &&
			(candidate == key || strings.HasPrefix(key, candidate + "."))
	}
	bindings := 0
	bound := body.Pos()
	var boundValue ast.Expr
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for index, target := range current.Lhs {
					if !covers(configKey(info, target)) {
						continue
					}
					bindings++
					bound = current.Pos()
					boundValue = nil
					if len(current.Lhs) == len(current.Rhs) &&
						configKey(info, target) == key {
						boundValue = current.Rhs[index]
					}
				}
			case *ast.ValueSpec:
				for index, name := range current.Names {
					if !covers(configKey(info, name)) {
						continue
					}
					bindings++
					bound = name.Pos()
					boundValue = nil
					if len(current.Names) == len(current.Values) {
						boundValue = current.Values[index]
					}
				}
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{current.Key, current.Value} {
					if target != nil && covers(configKey(info, target)) {
						bindings += 2
					}
				}
			}
			return true
		},
	)
	if bindings > 1 {
		return false
	}
	verifier := token.NoPos
	if boundValue != nil {
		value := ast.Unparen(boundValue)
		if unary, ok := value.(*ast.UnaryExpr); ok && unary.Op == token.AND {
			value = ast.Unparen(unary.X)
		}
		if literal, ok := value.(*ast.CompositeLit);
			ok && literalSetsVerifier(info, literal) {
			verifier = bound
		}
	}
	if verifier == token.NoPos {
		ast.Inspect(
			body,
			func(node ast.Node) bool {
				assignment, ok := node.(*ast.AssignStmt)
				if !ok ||
					verifier != token.NoPos ||
					assignment.Pos() < bound ||
					len(assignment.Lhs) != len(assignment.Rhs) {
					return verifier == token.NoPos
				}
				for index, target := range assignment.Lhs {
					field, ok := ast.Unparen(target).(*ast.SelectorExpr)
					if ok &&
						!isNilIdentifier(info, assignment.Rhs[index]) &&
						(isTLSConfigField(
							info,
							field,
							"VerifyConnection",
						) ||
							isTLSConfigField(
								info,
								field,
								"VerifyPeerCertificate",
							)) &&
						fieldConfigKey(info, field) == key {
						verifier = assignment.Pos()
					}
				}
				return verifier == token.NoPos
			},
		)
	}
	if verifier == token.NoPos {
		return false
	}
	copied := false
	copies := func(expressions []ast.Expr) {
		for _, expression := range expressions {
			if expression.Pos() > bound &&
				expression.Pos() < verifier &&
				configKey(info, expression) == key {
				copied = true
			}
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				copies(current.Rhs)
			case *ast.ValueSpec:
				copies(current.Values)
			case *ast.CallExpr:
				copies(current.Args)
			case *ast.CompositeLit:
				for _, element := range current.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						element = pair.Value
					}
					copies([]ast.Expr{element})
				}
			}
			return !copied
		},
	)
	return !copied
}

func literalSetsVerifier(info *types.Info, literal *ast.CompositeLit) bool {
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := pair.Key.(*ast.Ident)
		if ok &&
			(key.Name == "VerifyConnection" || key.Name == "VerifyPeerCertificate") &&
			!isNilIdentifier(info, pair.Value) {
			return true
		}
	}
	return false
}

// enclosingFunctionBody returns the body of the innermost function
// declaration or literal in file that contains node.
func enclosingFunctionBody(file *ast.File, node ast.Node) *ast.BlockStmt {
	if file == nil {
		return nil
	}
	var body *ast.BlockStmt
	ast.Inspect(
		file,
		func(candidate ast.Node) bool {
			if candidate == nil ||
				candidate.Pos() > node.Pos() ||
				candidate.End() < node.End() {
				return false
			}
			switch function := candidate.(type) {
			case *ast.FuncDecl:
				body = function.Body
			case *ast.FuncLit:
				body = function.Body
			}
			return true
		},
	)
	return body
}

type worldWritableChmodRule struct{}

// NewWorldWritableChmodRule constructs the rule for permission changes that
// make a file or directory writable by every user.
func NewWorldWritableChmodRule() Rule {
	return worldWritableChmodRule{}
}

func (worldWritableChmodRule) Metadata() Metadata {
	return securityMetadata(
		"world-writable-chmod",
		"detects permission changes that make a file writable by every user",
		"Chmod sets permission bits exactly, without the process umask, so a mode with the others-write bit (0o002) lets every local user and every process in a shared container change or replace the file. Drop the bit, or create the file with the mode you need. File creation calls such as os.WriteFile, os.OpenFile, and os.MkdirAll are not reported: their mode passes through the umask, and 0o666 or 0o777 there is the Go convention for letting the umask decide. gosec reports permissive modes as G302.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only os.Chmod, (*os.File).Chmod, and (*os.Root).Chmod with a constant mode are reported; a mode computed at run time is not.",
			"A mode with os.ModeSticky and the others-execute bit set, as for a shared scratch directory, is not reported; os.ModeSticky|0o666 on a file is. The octal 0o1000 bit is not os.ModeSticky and os.Chmod ignores it, so 0o1777 is reported.",
			"The opt-in permissive-file-mode also reports these calls, because a world-writable mode is wider than 0o600; enabling both reports such a call twice.",
			"Test files are not reported, because tests reproduce shared mounts such as a writable Kubernetes emptyDir.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Leave out the others-write bit",
			Incorrect: "err := os.Chmod(path, 0o666)",
			Correct: "err := os.Chmod(path, 0o644)",
		},
	)
}

func (worldWritableChmodRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"world-writable-chmod requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "os" ||
		function.Name() != "Chmod" {
		return nil, nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil ||
		signature.Params().Len() == 0 ||
		len(call.Args) != signature.Params().Len() {
		return nil, nil
	}
	modeIndex := signature.Params().Len() - 1
	if !isStandardFileMode(signature.Params().At(modeIndex).Type()) {
		return nil, nil
	}
	argument := call.Args[modeIndex]
	value := info.Types[argument].Value
	if value == nil {
		return nil, nil
	}
	mode, exact := constant.Uint64Val(constant.ToInt(value))
	if !exact || mode & 0o002 == 0 || mode & uint64(1 << 20) != 0 && mode & 0o001 != 0 {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "world-writable-mode",
			Message: fmt.Sprintf(
				"mode 0o%o lets every user write to the file",
				mode & 0o7777,
			),
			Range: range_,
			Help: "drop the others-write bit, for example 0o644 for a file or 0o755 for a directory",
		},
	}, nil
}

type permissiveFileModeRule struct{}

// NewPermissiveFileModeRule constructs the restriction rule for file and
// directory modes wider than owner-only files and owner-and-group
// directories.
func NewPermissiveFileModeRule() Rule {
	return permissiveFileModeRule{}
}

func (permissiveFileModeRule) Metadata() Metadata {
	metadata := securityMetadata(
		"permissive-file-mode",
		"detects file modes that grant group or other users access and directory modes wider than 0o750",
		"Some deployments require every file a service writes to be readable only by its owner, so that another process or user on the host cannot read keys, exports, or temporary data. This restriction rule reports file creation and permission changes whose constant mode grants group or other users more than 0o600 allows for a file or 0o750 for a directory, the thresholds gosec uses for G301, G302, and G306. Go's own convention passes 0o666 and 0o777 and lets the umask narrow them, so the rule is opt-in for code that does not rely on the umask.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"os.WriteFile, io/ioutil.WriteFile, os.OpenFile, os.Chmod, (*os.File).Chmod, and the matching (*os.Root) methods are checked against 0o600; os.Mkdir, os.MkdirAll, and the matching (*os.Root) methods against 0o750. os.Create and os.CreateTemp take no mode and are not reported.",
			"Chmod cannot tell a file from a directory, so it is held to 0o600 like a file; a directory that needs 0o750 needs a suppression.",
			"OpenFile with a constant flag that lacks os.O_CREATE is not reported, because the mode is used only when the file is created.",
			"world-writable-chmod also reports a Chmod whose mode has the others-write bit; enabling both reports such a call twice.",
			"Only group and other bits are compared, so an owner-only mode such as 0o700 for an executable is not reported. Only constant modes are reported, and the umask is not taken into account.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Create the file for its owner only",
			Incorrect: "err := os.WriteFile(path, data, 0o644)",
			Correct: "err := os.WriteFile(path, data, 0o600)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

var permissiveFileModeLimits = map[string]uint64{
	"WriteFile": 0o600,
	"OpenFile": 0o600,
	"Chmod": 0o600,
	"Mkdir": 0o750,
	"MkdirAll": 0o750,
}

func (permissiveFileModeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"permissive-file-mode requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil, nil
	}
	switch function.Pkg().Path() {
	case "os":
	case "io/ioutil":
		if function.Name() != "WriteFile" {
			return nil, nil
		}
	default:
		return nil, nil
	}
	limit, found := permissiveFileModeLimits[function.Name()]
	if !found {
		return nil, nil
	}
	if function.Name() == "OpenFile" && !mayCreate(info, function, call) {
		return nil, nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil ||
		signature.Params().Len() == 0 ||
		len(call.Args) != signature.Params().Len() {
		return nil, nil
	}
	modeIndex := signature.Params().Len() - 1
	if !isStandardFileMode(signature.Params().At(modeIndex).Type()) {
		return nil, nil
	}
	argument := call.Args[modeIndex]
	value := info.Types[argument].Value
	if value == nil {
		return nil, nil
	}
	mode, exact := constant.Uint64Val(constant.ToInt(value))
	if !exact || mode & 0o077 &^ (limit & 0o077) == 0 {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	key, kind := "permissive-file-mode", "file mode"
	switch {
	case limit == 0o750:
		key, kind = "permissive-directory-mode", "directory mode"
	case function.Name() == "Chmod":
		key, kind = "permissive-mode", "mode"
	}
	return []Finding{
		{
			MessageKey: key,
			Message: fmt.Sprintf(
				"%s 0o%o grants more than 0o%o",
				kind,
				mode & 0o777,
				limit,
			),
			Range: range_,
			Help: fmt.Sprintf("use 0o%o or narrower", limit),
		},
	}, nil
}

// mayCreate reports whether an OpenFile call's flag may include O_CREATE:
// it does when the flag is not constant or has the bit set.
func mayCreate(info *types.Info, function *types.Func, call *ast.CallExpr) bool {
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || len(call.Args) < 2 {
		return true
	}
	flag := info.Types[call.Args[len(call.Args) - 2]].Value
	create, _ := function.Pkg().Scope().Lookup("O_CREATE").(*types.Const)
	if flag == nil || create == nil {
		return true
	}
	flagValue, flagExact := constant.Int64Val(constant.ToInt(flag))
	createValue, createExact := constant.Int64Val(constant.ToInt(create.Val()))
	return !flagExact || !createExact || flagValue & createValue != 0
}
