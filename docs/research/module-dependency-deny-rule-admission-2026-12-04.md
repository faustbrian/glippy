# Module Dependency Deny Rule Admission, 2026-12-04

## Defect

A project that has decided against a module, such as `github.com/pkg/errors`
after moving to the standard `errors` package, has no gate that stops new
code from importing it again:

```go
import "github.com/pkg/errors"
```

`go mod tidy` adds the requirement back as soon as one package imports it.
Tit Petric's ruleslint checks `require` and `deny` entries in go.mod for this
reason; DEVELOP-6491 tracks the Glippy equivalent.

## Existing Coverage

`architecture/import-boundary` can deny imports per package tree, but every
tree needs its own entry and a deny list must be repeated for each.
`api/forbidden-call` denies single functions. Neither denies a module for the
whole project in one entry.

## Contract

`architecture/module-dependency-deny` is a native `policy` rule configured by
`[lint.policy] denied-modules`:

```toml
[[lint.policy.denied-modules]]
module = "github.com/pkg/errors"
reason = "use the standard errors package"
```

Every import of a package that belongs to a denied module is reported at the
import path, with the module and reason. A package belongs to a module when
its import path equals the module path or continues it after a slash, so
`example.com/a` does not cover `example.com/ab`. The path is the imported
package's path from type information.

Validation rejects an empty or unclean module path, whitespace, backslashes,
`*`, braces, or `...` in it, a blank reason, overlapping module paths, and
more than 1024 entries.

## Deliberate Boundaries

- **Direct imports only.** Policy rules see dependencies through export data,
  which omits imports used only in function bodies. On the forex
  application, `golang.org/x/sys/unix` reaches the build through
  `go.opentelemetry.io/otel/sdk/resource` and grpc, yet neither package's
  export data lists it. A transitive check built on that data would report
  some paths and silently miss others, so the rule does not claim it.
- **No go.mod checks.** Glippy diagnostics anchor in loaded Go source, so a
  requirement that no package imports, and a "must require" list, have no
  location to report. Both, with transitive denial, are tracked in
  DEVELOP-6508.

## Near Misses

Each has a fixture: imports of packages outside the denied module, an
allowed package whose own dependencies include the denied module, a sibling
module path that shares a prefix, a denied module that nothing imports, and
cgo's `import "C"`.

## False-Positive Boundary

A report is an exact import of a configured module, so every report is a
policy violation by construction. A nested module under a denied module path
counts as denied; a project that needs one exempted uses a reasoned
suppression or a path override.

## Preset, Tier, And Exclusions

The rule belongs to the opt-in `policy` group, which is selectable only by
exact rule ID, defaults to `warn`, runs at the types tier through the policy
analyzer adapter, analyzes generated files, and never analyzes test files,
like every policy rule (ADR 0023). Test-only dependencies such as assertion
libraries are therefore out of reach.

## Fix

No fix is offered. The replacement API differs per module.

## Frequency, Cost, And Dogfood

A read-only run on the ten Go applications in the private monorepo and the
93 golib modules, denying `github.com/pkg/errors`,
`github.com/sirupsen/logrus`, `github.com/golang/protobuf`,
`gopkg.in/yaml.v2`, `github.com/satori/go.uuid`,
`github.com/stretchr/testify`, and `golang.org/x/exp`, reported nothing. A
probe that denied `github.com/jackc/pgx/v5` on forex reported its 13 direct
imports. One golib module failed to type-check under its committed
workspace, which is filed separately; it is not a rule finding.

Each import costs one comparison per denied module.

## Compatibility

This is a new opt-in policy rule and a new optional `[lint.policy]` key. It
changes no existing rule, default, or configuration identity for projects
that do not set `denied-modules`, so it is a minor change.
