# Development tasks for the MACH repository itself. `make help` lists them.
.PHONY: help test test-changed test-serial validate check mach mach-linux mach-windows mach-files go-test

help: ## List these tasks
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/'

test: ## Run every test suite, one process per test class, one worker per core (run before a merge)
	python3 tests/in_parallel.py

test-changed: ## Run only the test classes this branch's changes can affect (says when that is all of them)
	python3 tests/affected.py

test-serial: ## Run every test suite in one process
	python3 -m unittest discover -s tests

validate: ## Check every skill's and agent's front matter, and that the texts name only commands mach has
	cd apps/mach && go test -count=1 -run '^TestTheTexts' ./internal/tree/

check: test validate

# mach, MACH's one program. VERSION=release stamps the release named in the VERSION file at the repository's root
# (its `mach version`); VERSION=<x.y.z> stamps that; without it, it says "dev".
RELEASE := $(shell tr -d '[:space:]' < VERSION)
mach: ## Build mach for this machine into apps/mach/bin/mach (on macOS on Apple silicon, the released build)
	sh apps/mach/build.sh

mach-files: ## Fill apps/mach/internal/setup/files with what `mach install` writes (build.sh does this first)
	cd apps/mach && GOOS= GOARCH= go run ./internal/setup/fill ../..

# Not released: plain builds for machines MACH publishes no program for. Each carries the files it installs.
mach-linux: mach-files ## Build mach for Linux (amd64 and arm64) into apps/mach/bin/; never released
	@cd apps/mach && for arch in amd64 arm64; do \
	  v=$${VERSION:-dev}; [ "$$v" = release ] && v=$(RELEASE); \
	  CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w -X main.version=$$v" -o bin/mach-linux-$$arch ./cmd/mach || exit 1; \
	  echo "built apps/mach/bin/mach-linux-$$arch (not a released build)"; \
	done

mach-windows: mach-files ## Build mach for Windows (amd64 and arm64) into apps/mach/bin/; never released
	@cd apps/mach && for arch in amd64 arm64; do \
	  v=$${VERSION:-dev}; [ "$$v" = release ] && v=$(RELEASE); \
	  CGO_ENABLED=0 GOOS=windows GOARCH=$$arch go build -trimpath -ldflags "-s -w -X main.version=$$v" -o bin/mach-windows-$$arch.exe ./cmd/mach || exit 1; \
	  echo "built apps/mach/bin/mach-windows-$$arch.exe (not a released build)"; \
	done

go-test: ## Run the Go tests of mach, Product Studio's host and the observer
	cd apps/mach && go test ./...
	cd apps/studio && go test ./...
	cd apps/observer && go test ./...
