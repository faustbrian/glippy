#!/bin/sh
# Writes standard_library_names.txt: every standard library import path and
# the name its package clause declares, one pair per line. The list is the
# union over several platforms, so it does not depend on the host that runs
# go generate. Vendored paths are left out because no file can import them.
set -eu
for target in aix/ppc64 android/arm64 darwin/arm64 dragonfly/amd64 \
	freebsd/amd64 illumos/amd64 ios/arm64 js/wasm linux/amd64 netbsd/amd64 \
	openbsd/amd64 plan9/amd64 solaris/amd64 wasip1/wasm windows/amd64; do
	GOOS=${target%/*} GOARCH=${target#*/} \
		go list -e -f '{{.ImportPath}} {{.Name}}' std
done | grep -v '^vendor/' | LC_ALL=C sort -u >standard_library_names.txt
