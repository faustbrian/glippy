#!/usr/bin/env bash
# Writes standard_library_names.txt: every standard library import path and
# the name its package clause declares, one pair per line. The list is the
# union over several platforms, so it does not depend on the host that runs
# go generate, and it is listed with the toolchain go.mod pins and no
# environment overrides. Vendored paths are left out because no file can
# import them.
set -euo pipefail
toolchain=$(awk '$1 == "toolchain" { print $2 }' ../../go.mod)
if [ -z "$toolchain" ]; then
	echo "standard_library_names.sh: go.mod names no toolchain" >&2
	exit 1
fi
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
for target in aix/ppc64 android/arm64 darwin/arm64 dragonfly/amd64 \
	freebsd/amd64 illumos/amd64 ios/arm64 js/wasm linux/amd64 netbsd/amd64 \
	openbsd/amd64 plan9/amd64 solaris/amd64 wasip1/wasm windows/amd64; do
	output="$scratch/${target%/*}-${target#*/}.txt"
	if ! GOTOOLCHAIN="$toolchain" GOENV=off GOFLAGS= GOEXPERIMENT= CGO_ENABLED=1 \
		GOOS="${target%/*}" GOARCH="${target#*/}" \
		go list -e -f '{{.ImportPath}} {{.Name}}' std >"$output"; then
		echo "standard_library_names.sh: go list std failed for $target" >&2
		exit 1
	fi
done
cat "$scratch"/*.txt | grep -v '^vendor/' | LC_ALL=C sort -u >standard_library_names.txt
