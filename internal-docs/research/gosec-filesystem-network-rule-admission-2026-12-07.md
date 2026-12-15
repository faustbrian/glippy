# gosec Filesystem And Network Rule Admission, 2026-12-07

## Candidate

DEVELOP-6739 asked for the gosec v2.29.0 rules that a golangci-lint
configuration runs and Glippy lacks. This record covers the filesystem and
network group: G102, G111, G303, and G122. It admits four restriction rules.

| gosec | Glippy rule | Preset |
| --- | --- | --- |
| G102 | `listen-all-interfaces` | restriction |
| G111 | `http-dir-root` | restriction |
| G303 | `predictable-temp-file` | restriction |
| G122 | `walk-path-race` | restriction |

Each rule was checked against gosec's `testutils` samples for its ID.

## Existing Coverage

`loopback-listen-address` reports the opposite mistake, a service in a main
package that listens only on loopback. `path-traversal` and
`path-traversal-flow` report request data reaching file paths. No rule
reported wildcard listeners, `http.Dir("/")`, predictable temporary files,
or walk callbacks.

## `listen-all-interfaces` (G102)

An address with an empty host, `0.0.0.0`, or `::` accepts connections on
every interface. Containers need that to receive traffic from outside their
network namespace, so a report is a review point rather than a defect, and
the rule is a restriction rule, as the ticket suggests. It reports a
constant address, including a named constant, passed to `net.Listen`,
`tls.Listen`, `http.ListenAndServe`, or `http.ListenAndServeTLS`, or set as
the `Addr` of an `http.Server` literal, whose host, parsed with
`net.SplitHostPort`, is empty or an unspecified IP address according to
`net.ParseIP` and `IsUnspecified`, such as `0.0.0.0`, `::`, `[::0]`, or the
full-zero IPv6 form. An empty address, which the listeners treat as every
interface, is reported too. gosec checks only `net.Listen` and `tls.Listen` and
matches the text against `^(0.0.0.0|:)`, whose unescaped dots also match
hosts such as `0a0b0c0d`, and which misses the bracketed IPv6 forms; the
rule parses the host instead and adds the `net/http` listeners. An
`http.Server` without an `Addr` also listens on every interface but is not
reported, which its limitations say. Near misses with fixtures:
`127.0.0.1`, `localhost`, `10.0.0.1`, `0a0b0c0d`, an address held in a
parameter, an address without a port, `net.ListenPacket`, the
`ListenConfig.Listen` method, an `http.Server` without `Addr`, a slice
literal of addresses, and test files.

## `http-dir-root` (G111)

`http.FileServer(http.Dir("/"))` serves every file the process can read.
gosec matches the source text `http.Dir("/")`; the rule reports a conversion
of the constant `"/"` to `net/http.Dir`, so a named constant is reported and
a local type named `Dir` is not. Near misses with fixtures: another
directory, a parameter, a local `Dir` type, a plain string conversion, and
test files. It is a restriction rule, as the ticket suggests: a tool that
browses the local file system on purpose may serve the root.

## `predictable-temp-file` (G303)

Every user can write to `/tmp`, so another user can create a file or a
symbolic link at a predictable path first, and `os.Create` or `os.WriteFile`
then writes into it or through it. The rule follows gosec's contract: it
reports `os.Create`, `os.WriteFile`, and `ioutil.WriteFile` whose path is a
constant matching `^(/(usr|var))?/tmp(/.*)?$`, `os.TempDir()`, a
concatenation whose leftmost operand is one of these, or a `path.Join` or
`filepath.Join` whose first element is one. Near misses with fixtures:
`/srv/tmp`, `/tmpfile`, a parameter, a `Join` whose temporary directory is
not first, a spread `Join` argument, an empty `Join`, `filepath.Clean`,
`os.CreateTemp`, `os.Open`, and test files. It is a restriction rule, as the
ticket suggests, because a program in a container with a private `/tmp` has
no other user to race.

## `walk-path-race` (G122)

`filepath.Walk`, `filepath.WalkDir`, and `fs.WalkDir` report a path and the
callback acts on it later, so anyone who can write to the tree can swap a
directory for a symbolic link in between and redirect the operation out of
the tree. `os.Root`, from Go 1.24, keeps every operation inside the tree.
gosec G122 resolves callbacks through SSA and reports a call to an `os`
open, create, read, write, remove, make-directory, change-mode, change-owner,
change-times, rename, symlink, or link function, or `ioutil.ReadFile` and
`WriteFile`, when a path argument depends on the callback's path parameter.
The rule reports the same calls inside a function literal passed directly to
a walk, when the argument uses the path parameter or a local variable
declared with `:=` or `var` inside the callback from an expression that
uses it, including every result of a multi-result call such as
`filepath.Split(path)`. Named callbacks, reassignments to existing
variables, and nested function literals are not followed; these limits are
documented. Near misses with fixtures: a named callback, an unnamed or
blank path parameter, `os.Stat`, an `os.OpenRoot` call, a reassigned
variable, an element assignment, a nested function literal, an argument
built in a function literal, `filepath.Glob`, and test files.

It is a restriction rule: most trees a program walks are its own, where no
other user can race it, so the finding is correct only for trees others can
write to.

## Frequency And Classification

A capped, read-only run of the four rules over the 10 application modules
in the external application codebase and the 248 golib modules, nested
modules included, found no findings. A search of the same sources found
only near misses: a test helper package that listens on `127.0.0.1:0`, and walk
callbacks that only collect paths and read them later in another function.

## Presets

All four rules are restriction rules, enabled only by exact ID, as the
ticket suggests for G102, G303, and G111. G122 joins them for the reason
above. All four carry the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

All four rules need types to identify the package functions and
`net/http.Dir`, and visit calls. They skip test files, generated files, and
packages with type errors, support Go 1.25 and later, and honor ordinary
suppressions.

## Fix

None. The right interface, directory, temporary file, or root depends on
the program.

## Compatibility

All four rules are new opt-in restriction rules. None changes a profile, so
this is a minor change.
