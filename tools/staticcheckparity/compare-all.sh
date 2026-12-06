#!/bin/sh
# Runs the Staticcheck parity comparison over every mono application and
# every golib go-* module, one module at a time, so a module that fails to
# load is reported and the run continues.
#
#	tools/staticcheckparity/compare-all.sh MONO_ROOT GOLIB_ROOT [OUT_DIR]
#
# MONO_ROOT is a mono checkout; its apps/* modules are compared. GOLIB_ROOT
# holds the go-* repositories; each go-*/go.mod and go-*/*/go.mod module is
# compared. Both checkouts are only read. OUT_DIR, a new temporary
# directory by default, receives one report per module and summary.txt,
# whose last line totals the run.
#
# Exit status: 0 every module matches; 1 a module differs or failed to
# run; 2 a tool could not be built; 64 usage error.

set -eu

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
	printf 'usage: %s MONO_ROOT GOLIB_ROOT [OUT_DIR]\n' "$0" >&2
	exit 64
fi
mono=$(CDPATH='' cd "$1" && pwd)
golib=$(CDPATH='' cd "$2" && pwd)
out=${3:-$(mktemp -d "${TMPDIR:-/tmp}/staticcheckparity-all.XXXXXX")}
mkdir -p "$out"
out=$(CDPATH='' cd "$out" && pwd)
tool=$(CDPATH='' cd "$(dirname "$0")" && pwd)
root=$(CDPATH='' cd "$tool/../.." && pwd)
bin="$out/bin"
mkdir -p "$bin"

version=$(sed -n 's/^const StaticcheckVersion = "\(.*\)"$/\1/p' "$tool/main.go")
if ! (cd "$root" && go build -o "$bin/glippy" ./cmd/glippy) ||
	! (cd "$tool" && GOWORK=off go build -o "$bin/staticcheckparity" .) ||
	! env GOBIN="$bin" GOWORK=off GOFLAGS= GOOS= GOARCH= GOTOOLCHAIN=local \
		go install "honnef.co/go/tools/cmd/staticcheck@$version"; then
	printf 'staticcheckparity: building the tools failed\n' >&2
	exit 2
fi

modules="$out/modules.txt"
{
	for module in "$mono"/apps/*/go.mod; do
		[ -f "$module" ] && dirname "$module"
	done
	for module in "$golib"/go-*/go.mod "$golib"/go-*/*/go.mod; do
		[ -f "$module" ] && dirname "$module"
	done
} > "$modules"

summary="$out/summary.txt"
: > "$summary"
matched=0
differed=0
failed=0
while IFS= read -r module; do
	name=$(printf '%s' "$module" | tr '/' '_')
	status=0
	"$bin/staticcheckparity" compare -glippy "$bin/glippy" \
		-staticcheck "$bin/staticcheck" "$module" \
		> "$out/$name.txt" 2>&1 || status=$?
	case "$status" in
		0) matched=$((matched + 1)) ;;
		1) differed=$((differed + 1)) ;;
		*)
			failed=$((failed + 1))
			printf '%s: failed to run\n' "$module" >> "$summary"
			continue
			;;
	esac
	cat "$out/$name.txt" >> "$summary"
done < "$modules"
total=$((matched + differed + failed))
findings=$(awk '
	/: [0-9]+ staticcheck, [0-9]+ glippy, / {
		staticcheck += $(NF - 9); glippy += $(NF - 7)
		only_staticcheck += $(NF - 5); only_glippy += $(NF - 2)
	}
	END {
		printf "%d staticcheck, %d glippy, %d only staticcheck, %d only glippy",
			staticcheck, glippy, only_staticcheck, only_glippy
	}
' "$summary")
printf '%d modules: %d match, %d differ, %d failed to run; %s\n' \
	"$total" "$matched" "$differed" "$failed" "$findings" >> "$summary"
tail -n 1 "$summary"
printf 'reports: %s\n' "$out"
if [ "$differed" -ne 0 ] || [ "$failed" -ne 0 ]; then
	exit 1
fi
