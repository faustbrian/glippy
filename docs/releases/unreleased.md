# Glippy Unreleased Changes

Status: draft notes for the next release

## Baseline Generation Refuses Incomplete Runs

`glippy lint --generate-baseline` no longer writes a baseline when a
package fails to load or type check, or a source file fails validation.
It exits with status 2, as `glippy lint` does for the same tree, and
leaves an existing baseline unchanged. Before, it wrote a baseline
without the findings of the packages that failed and exited 0, so a
later run reported those findings as new once the packages loaded. A
cgo source file still does not block generation: glippy's own typed
analysis is unavailable for it on every run, so the baseline misses
nothing a later run can report.
