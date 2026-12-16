# Plain `make` lists the commands.

SHELL := /bin/bash

# Go keeps its caches under the home folder. Where that is not writable (an
# agent's sandbox), keep them in the git-ignored .cache/ instead. Variables
# that are already set win. -modcacherw lets the modules be deleted normally.
# It takes both tests: `test -w` can say yes in a sandbox that then refuses the
# write, and `mkdir -p` says yes to a read-only folder that already exists.
ifneq ($(shell mkdir -p "$$HOME/go" "$$HOME/.cache/go-build" 2>/dev/null && test -w "$$HOME/go" && test -w "$$HOME/.cache/go-build" && echo yes),yes)
export GOPATH ?= $(CURDIR)/.cache/go-path
export GOCACHE ?= $(CURDIR)/.cache/go-build
export GOFLAGS += -modcacherw
endif

# Go's own toolchain comes out read-only in .cache/ even with -modcacherw, and
# then the checkout cannot be deleted. Start every recipe that runs Go with
# this, and keep it one command line: the trap ends with its shell. The
# recipe's exit status stays, and the home folder's caches are never touched.
UNLOCK_CACHE = trap '[ ! -d .cache ] || find .cache -type d ! -perm -u+w -exec chmod u+w {} +' EXIT;

help:
	@grep --no-filename -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'
.PHONY: help

.PHONY: test lint restore-check-test

test: ## Run the tests: Go, then the deploy rules (needs git, curl and python3)
	$(UNLOCK_CACHE) go test ./... && tests/deploy_rules_test.sh

lint: ## Run go vet
	$(UNLOCK_CACHE) go vet ./...

restore-check-test: ## Test the restore check on real backups (downloads MinIO and Litestream)
	$(UNLOCK_CACHE) tests/restore_check_test.sh --plain
