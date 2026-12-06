# Manual cross-repository checks. CI runs the Go tests and does not use
# this file.

# APP_ROOT is a checkout of the private application monorepo. The glippy
# checkout normally sits in the golib directory.
APP_ROOT ?=
GOLIB_ROOT ?= $(abspath ..)
PARITY_OUT ?=

.PHONY: staticcheck-parity
staticcheck-parity:
	$(if $(APP_ROOT),,$(error set APP_ROOT to the application monorepo checkout))
	tools/staticcheckparity/compare-all.sh "$(APP_ROOT)" "$(GOLIB_ROOT)" $(PARITY_OUT)
