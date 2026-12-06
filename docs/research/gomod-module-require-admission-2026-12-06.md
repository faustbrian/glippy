# go.mod Module Require Admission, 2026-12-06

## Defect

Two checks from ruleslint's go.mod rules had no glippy equivalent, because
every finding anchored in a loaded Go file:

- **Must require.** A list of modules each main module's go.mod must
  require, such as the shared telemetry module every service reports
  through. A module that drops it drifts away from the shared
  implementation without any import to report.
- **Deny a go.mod entry.** A `require` line for a denied module that no
  package imports. It is not in the build yet, but it is one import away,
  and the line itself is the policy violation a reviewer sees.

DEVELOP-6550 tracks both.

## Existing Coverage

`architecture/module-dependency-deny` reports imports of a denied module,
directly or, with `transitive = true`, through other packages. It cannot
report a requirement no package imports, and nothing reported a missing
requirement. The [transitive admission](transitive-module-dependency-deny-admission-2026-12-04.md)
left both to this ticket.

## Design

The alternative was a go.mod check outside glippy, such as a CI script. It
would need its own configuration, suppressions and baselines, and its
findings would not appear in `glippy check` beside the module-dependency
findings they belong with. A go.mod source in glippy reuses all of those.

After the typed package load, every main module that owns an analyzed
package contributes its go.mod file, found through `packages.Module.GoMod`
and parsed with `golang.org/x/mod/modfile`, which gives byte positions for
the `module` line, each `require` line and every comment. The file becomes
one more result beside the Go files, marked as a go.mod result, with
diagnostics at byte ranges in it. Reporters, exit codes, changed-code
filtering, target matrices and baselines therefore handle it like a Go file.
A missing requirement concerns the file as a whole and sits on the
unchanged module line, so `--new-from` counts it as changed whenever go.mod
changed since the merge base; a change that only deletes the requirement
still reports it. Each finding's message key carries the module path, so a
baseline entry for one missing module does not cover another.
Formatting and fixes skip it: `glippy check` reports it unchanged, and
`glippy lint --fix` never snapshots or rewrites it.

Suppressions use the comment positions modfile reports, so the usual
`//glippy:ignore` grammar works on go.mod lines. go.mod has no package
clause, so `ignore-file` may appear anywhere. Staticcheck `//lint:`
directives do not apply. Baselines key on path, rule, message key and a
fingerprint of the flagged text, which needs no Go syntax.

The checks are policy rules with their own adapter, because they run once
per go.mod file rather than once per package through go/analysis. Like the
policy analyzer adapter, it admits only policy-preset, types-tier rules that
accept the empty policy, and the configuration validator constructs them, so
an invalid list fails configuration loading.

Editor support is a follow-up, DEVELOP-6701. The language server analyzes
Go documents only; the go.mod result of an editor package run is ignored, and
a test covers that the Go document keeps its own diagnostics.

## Contract

`architecture/module-require` reads `[[lint.policy.required-modules]]`, each
with a `module` path and a `reason`. A main module's go.mod that requires a
listed module neither directly nor indirectly, and is not that module, is
reported at its `module` line:

```text
go.mod:1:1: warn[architecture/module-require]: architecture/module-require:
github.com/faustbrian/mono/apps/identity does not require
github.com/faustbrian/go-telemetry/v4: every service reports through the
shared telemetry module
```

Module paths are validated with `golang.org/x/mod/module`; a blank reason or
a duplicate module is rejected.

`architecture/module-require-deny` reads the existing `denied-modules`
entries and is enabled separately. Each direct requirement of a module that
belongs to a denied module, with the same major-version separation as the
import rule, is reported at its `require` line, whether or not code imports
it.

## Deliberate Boundaries

- **Indirect requirements are not denied.** A `// indirect` line is there
  because a dependency needs the module; removing it means replacing that
  dependency, which `transitive = true` on the import rule reports at the
  import that brings it in.
- **Any requirement satisfies a required module**, whatever its version and
  whether or not code imports it. Version floors are a separate policy.
- **Main modules only.** Dependencies' go.mod files are not checked, and
  go.work files are not read.
- **Separate rule IDs.** Configuring `denied-modules` for the import rule
  does not start reporting go.mod lines; both rules are opt-in.

## Near Misses

Each has a test: blank lines inside require and replace blocks, two
different missing modules under one baseline, a change that only deletes a
required line under `--new-from`, a required module that is the main module itself, an
indirect requirement satisfying a required module, a required path whose
major-version sibling is required, an indirect requirement of a denied
module, a requirement of the next major version of a denied module, a nested
module under a denied module, which is reported with its parent named, a
suppressed requirement inside a require block, comments before the module
line, inside and after require blocks and at the end of the file, a path
override turning the rule off for go.mod, and a run without either rule,
which adds no go.mod result.

## False-Positive Boundary

A require-deny report names a literal `require` line of the configured
module, so it is a requirement by construction. A module-require report
means the go.mod has no `require` line for the module at all; a module that
legitimately does without it is suppressed on its `module` line with the
reason.

## Preset, Tier, And Exclusions

The opt-in `policy` group, selectable only by exact ID, `warn` by default.
The rules need the types-tier package load because it names the main
modules. Path overrides apply to the go.mod path as to any file.

## Fix

No fix is offered. Adding or removing a requirement changes go.sum and the
build, which `go get` and `go mod tidy` own.

## Frequency, Cost, And Dogfood

A read-only run over the ten applications in the private monorepo and the
golib modules required `github.com/faustbrian/go-telemetry/v4` in the
applications and denied `github.com/pkg/errors`, `github.com/golang/protobuf`,
`gopkg.in/yaml.v2`, `github.com/sirupsen/logrus` and `golang.org/x/exp`
everywhere. It reported one finding: the identity application does not
require the telemetry module, which every other application does. No go.mod
requires a denied module directly; logrus appears only as an indirect
requirement in postal, rate and several golib modules, which the import rule
covers. go-identity, go-passkey and go-library-tools'
compatibility-consumer fail the typed load in the local checkout, so no rule
runs on them, as for every typed rule.

Reading and parsing a go.mod costs well under a millisecond. A run that
enables only go.mod rules still performs the typed package load: about 0.3
seconds warm on the rate application.

## Compatibility

This adds two opt-in rules and one optional `[lint.policy]` key. Existing
configurations report exactly what they did before, so it is a minor change.
