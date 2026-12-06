# Manual cross-repository checks. CI runs the Go tests and does not use
# this file.

# The glippy checkout normally sits in the golib directory, next to mono.
GOLIB_ROOT ?= $(abspath ..)
MONO_ROOT ?= $(abspath ../../mono)
PARITY_OUT ?=

.PHONY: staticcheck-parity
staticcheck-parity:
	tools/staticcheckparity/compare-all.sh "$(MONO_ROOT)" "$(GOLIB_ROOT)" $(PARITY_OUT)
