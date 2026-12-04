// Package outboxonly restricts direct message-broker publication to configured
// transactional-outbox relay packages.
//
// Use New or Analyzer to report every resolved reference to a known broker
// publish method: calls, method values and method expressions, including
// methods promoted through embedding. The inventory covers go-kafka including
// its kafkaservice and adapters/service producers, go-rabbitmq-queues,
// go-rabbitmq-streams, franz-go and the amqp091-go and streadway AMQP clients
// at any module major version. Configured relay packages, packages inside the
// broker client and go-transactional-outbox modules, and _test.go files are
// exempt. Publication through an application-declared interface is not
// resolved to its concrete client and is therefore not reported; the rule does
// not prove that outbox writes share the state change's database transaction.
//
// Analyzer descriptors and Rule metadata are exported mutable records. Configure
// before execution and do not mutate descriptors or shared metadata concurrently.
// Checks use supplied syntax/types; package loading and policy enforcement belong
// to the caller or driver, not this package.
package outboxonly

import (
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"path"
	"strings"

	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"golang.org/x/tools/go/analysis"
)

const ruleID = "messaging/outbox-only"

// Options configures the packages that own outbox relay publication.
type Options struct {
	// RelayPackages lists exact import paths or trailing /... package trees that
	// may publish directly; nil grants none.
	RelayPackages []string
}

// Rule is the stable metadata for transactional-outbox publication policy.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryMessaging,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Publishing to a broker outside the transactional outbox can emit events for " +
		"state changes that roll back, or lose events for changes that commit.",
	Remediation: "Write the event to the transactional outbox in the state change's database " +
		"transaction and let a configured relay package publish it.",
	IntroducedVersion: "1.3.0",
	Configuration: shared.ConfigurationSchema{
		Properties: map[string]shared.ConfigurationProperty{
			"outbox_relay_packages": {
				Type: shared.ConfigurationArray,
				Description: "Exact packages or trailing /... trees that own outbox relay publication.",
			},
		},
	},
}

// Analyzer reports direct broker publication with no relay packages configured.
var Analyzer, _ = New(Options{})

type publisherModule struct {
	module string
	// subpackage selects one package below the module root at any major
	// version; empty selects the module root package.
	subpackage string
	methods map[string]map[string]struct{}
}

// publisherModules is the governed broker inventory. Matching resolves the
// declaring package and receiver type, so local types named Producer and
// unrelated Publish methods are never reported.
var publisherModules = []publisherModule{
	{
		module: "github.com/faustbrian/go-kafka",
		methods: map[string]map[string]struct{}{
			"Producer": set("Publish", "PublishAsync", "PublishBatch", "PublishRecord"),
			"Transaction": set("Publish"),
		},
	},
	{
		module: "github.com/faustbrian/go-kafka",
		subpackage: "kafkaservice",
		methods: map[string]map[string]struct{}{"Producer": set("Publish")},
	},
	{
		module: "github.com/faustbrian/go-kafka/adapters/service",
		methods: map[string]map[string]struct{}{"Producer": set("Publish")},
	},
	{
		module: "github.com/faustbrian/go-rabbitmq-queues",
		methods: map[string]map[string]struct{}{
			"Producer": set("Publish", "PublishAsync", "PublishBatch"),
		},
	},
	{
		module: "github.com/faustbrian/go-rabbitmq-streams",
		methods: map[string]map[string]struct{}{
			"Producer": set("Publish", "PublishAsync", "PublishBatch"),
		},
	},
	{
		module: "github.com/rabbitmq/amqp091-go",
		methods: map[string]map[string]struct{}{
			"Channel": set(
				"Publish",
				"PublishWithContext",
				"PublishWithDeferredConfirm",
				"PublishWithDeferredConfirmWithContext",
			),
		},
	},
	{
		module: "github.com/streadway/amqp",
		methods: map[string]map[string]struct{}{"Channel": set("Publish")},
	},
	{
		module: "github.com/twmb/franz-go",
		subpackage: "pkg/kgo",
		methods: map[string]map[string]struct{}{
			"Client": set("Produce", "ProduceSync", "TryProduce"),
		},
	},
}

// exemptModules own broker clients or the outbox relay itself; their internal
// publication is the mechanism this rule routes applications toward.
var exemptModules = []string{
	"github.com/faustbrian/go-kafka",
	"github.com/faustbrian/go-rabbitmq-queues",
	"github.com/faustbrian/go-rabbitmq-streams",
	"github.com/faustbrian/go-transactional-outbox",
	"github.com/rabbitmq/amqp091-go",
	"github.com/streadway/amqp",
	"github.com/twmb/franz-go",
}

func set(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

type packagePattern struct {
	prefix string
	tree bool
}

// New validates relay package patterns and constructs an analyzer.
// Configuration collections are copied into the analyzer; pass syntax/type data
// is borrowed for each run. No caller collection is mutated.
func New(options Options) (*analysis.Analyzer, error) {
	relays := make([]packagePattern, 0, len(options.RelayPackages))
	for _, value := range options.RelayPackages {
		pattern, err := compilePattern(value)
		if err != nil {
			return nil, fmt.Errorf("outbox relay package %q: %w", value, err)
		}
		for _, existing := range relays {
			if pattern.overlaps(existing) {
				return nil, fmt.Errorf(
					"outbox relay package %q overlaps another entry",
					value,
				)
			}
		}
		relays = append(relays, pattern)
	}

	return &analysis.Analyzer{
		Name: "outboxonly",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if exempt(pass.Pkg.Path(), relays) {
				return nil, nil
			}
			for _, file := range pass.Files {
				if strings.HasSuffix(
					pass.Fset.Position(file.Pos()).Filename,
					"_test.go",
				) {
					continue
				}
				ast.Inspect(
					file,
					func(node ast.Node) bool {
						selector, ok := node.(*ast.SelectorExpr)
						if ok {
							reportSelector(pass, selector)
						}
						return true
					},
				)
			}
			return nil, nil
		},
	}, nil
}

func exempt(packagePath string, relays []packagePattern) bool {
	for _, relay := range relays {
		if relay.matches(packagePath) {
			return true
		}
	}
	for _, module := range exemptModules {
		if packagePath == module || strings.HasPrefix(packagePath, module + "/") {
			return true
		}
	}
	return false
}

func reportSelector(pass *analysis.Pass, selector *ast.SelectorExpr) {
	method, ok := pass.TypesInfo.Uses[selector.Sel].(*types.Func)
	// Universe methods such as error.Error have no declaring package.
	if !ok || method.Pkg() == nil {
		return
	}
	method = method.Origin()
	receiverName, ok := receiverTypeName(method)
	if !ok || !publishMethod(method.Pkg().Path(), receiverName, method.Name()) {
		return
	}
	pass.Reportf(
		selector.Sel.Pos(),
		"%s: %s.%s.%s publishes directly to a broker outside a configured outbox relay package",
		ruleID,
		method.Pkg().Path(),
		receiverName,
		method.Name(),
	)
}

// receiverTypeName returns the named receiver of a concrete method. Interface
// methods and package functions have no governed receiver.
func receiverTypeName(method *types.Func) (string, bool) {
	receiver := method.Type().(*types.Signature).Recv()
	if receiver == nil {
		return "", false
	}
	receiverType := receiver.Type()
	if pointer, ok := receiverType.(*types.Pointer); ok {
		receiverType = pointer.Elem()
	}
	named, ok := receiverType.(*types.Named)
	if !ok {
		return "", false
	}
	return named.Obj().Name(), true
}

func publishMethod(packagePath, receiver, method string) bool {
	for _, publisher := range publisherModules {
		if !publisherPackage(packagePath, publisher.module, publisher.subpackage) {
			continue
		}
		methods, ok := publisher.methods[receiver]
		if !ok {
			return false
		}
		_, ok = methods[method]
		return ok
	}
	return false
}

// publisherPackage matches module[/vN][/subpackage] and module/subpackage/vN
// for any major version.
func publisherPackage(packagePath, module, subpackage string) bool {
	rest, ok := strings.CutPrefix(packagePath, module)
	if !ok {
		return false
	}
	if rest != "" {
		if !strings.HasPrefix(rest, "/") {
			return false
		}
		rest = rest[1:]
		if major, after, _ := strings.Cut(rest, "/"); majorVersion(major) {
			rest = after
		}
	}
	if rest == subpackage {
		return true
	}
	// A subpackage released as its own module carries the major version last.
	head, major, found := cutLast(rest, "/")
	return found && head == subpackage && majorVersion(major)
}

func cutLast(value, separator string) (string, string, bool) {
	index := strings.LastIndex(value, separator)
	if index == -1 {
		return value, "", false
	}
	return value[:index], value[index + len(separator):], true
}

func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	if !ok || digits == "" || digits[0] == '0' {
		return false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	// Go module paths carry no /v1 or /v0 suffix.
	return digits != "1"
}

func compilePattern(value string) (packagePattern, error) {
	if value == "" || strings.Contains(value, "*") {
		return packagePattern{}, errors.New(
			"pattern must be exact or use a package-tree suffix",
		)
	}
	tree := strings.HasSuffix(value, "/...")
	prefix := strings.TrimSuffix(value, "/...")
	if strings.Contains(prefix, "...") ||
		path.Clean(prefix) != prefix ||
		strings.HasPrefix(prefix, "/") ||
		prefix == "." {
		return packagePattern{}, errors.New("pattern must be a clean import path")
	}

	return packagePattern{prefix: prefix, tree: tree}, nil
}

func (pattern packagePattern) matches(value string) bool {
	return value == pattern.prefix ||
		(pattern.tree && strings.HasPrefix(value, pattern.prefix + "/"))
}

func (pattern packagePattern) overlaps(other packagePattern) bool {
	return pattern.matches(other.prefix) || other.matches(pattern.prefix)
}
