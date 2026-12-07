# World-Writable Chmod Rule Admission, 2026-12-05

## Candidate

DEVELOP-6609 asked for permissive file modes: files and directories created
world-writable, and secrets created world-readable. gosec reports file
creation and permission changes with modes above `0o600` for files and
`0o750` for directories as G301, G302, and G306.

## Existing Coverage

`non-octal-file-mode` reports decimal literals such as `644` that were meant
as octal. It does not look at which bits a mode grants. The two rules can
both report one argument: `os.Chmod(path, 666)` is decimal and also has the
others-write bit once read as `0o1232`.

## What Is Admitted

The rule reports `os.Chmod`, `(*os.File).Chmod`, and `(*os.Root).Chmod`
whose constant mode has the others-write bit, `0o002`. `Chmod` sets the bits
exactly, so every local user and every process sharing the volume can then
change or replace the file.

## What Is Left To Other Rules

- **Creation modes.** `os.WriteFile`, `os.OpenFile`, `os.Mkdir`, and
  `os.MkdirAll` apply the process umask to their mode. Go's own `os.Create`
  passes `0o666`, and `0o666` for files and `0o777` for directories is the
  documented convention for letting the umask decide, so this
  `suspicious` rule does not report them. The opt-in restriction rule
  `permissive-file-mode` reports them with gosec's thresholds for code that
  does not rely on the umask; see its
  [record](permissive-file-mode-rule-admission-2026-12-05.md).
- **World-readable secrets.** Telling a secret file from another needs the
  file's purpose, which a path or a variable name only hints at, so it
  cannot be detected soundly. `permissive-file-mode` covers the same risk by
  requiring owner-only files everywhere.

## Near Misses

Each has a fixture: modes without the others-write bit such as `0o644` and
`0o770`; modes computed at run time, such as `info.Mode().Perm() &^ 0o222`;
`os.ModeSticky|0o777`, the shared scratch directory pattern; the creation
calls above; a `Chmod` method on another type; and test files. The sticky
exemption needs the others-execute bit, so `os.ModeSticky|0o666` on a file
such as `app.conf` is reported.

The opt-in `permissive-file-mode` reports the same calls, because a
world-writable mode is wider than `0o600`; a project that enables it gets
two findings for such a call, and both rules say so in their limitations.

The octal `0o1000` bit is not `os.ModeSticky`, and `os.Chmod` drops it, so
`0o1777` is world-writable without the sticky bit and is reported.

## Frequency And Classification

A read-only run over the 10 application modules in the monorepo and the 256
golib modules, nested modules included, reported one finding before the test
exemption: an application's `evidencefile/store_test.go` sets a temporary
directory to `0o777` to reproduce a writable Kubernetes `emptyDir` mount. That
is a deliberate test setup, so test files are exempt. Production code has no
finding; the rule is preventive.

## Preset

`suspicious`, with the safety and suspicious categories.

## Tier, Generated Files, Versions, And Suppressions

The rule needs types for the callee and the constant mode. It visits calls,
skips test files, generated files, and packages with type errors, supports
Go 1.25 and later, and honors ordinary suppressions.

## Fix

None. Which bits to keep depends on who must read and write the file.

## Compatibility

New rule in the `suspicious` preset. It does not change the `default` or
`recommended` profiles, so it is a minor change; `strict` and `pedantic`
include it.
