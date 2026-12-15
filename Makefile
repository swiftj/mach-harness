# Development tasks for the MACH repository itself. `make help` lists them.
.PHONY: help test validate release-check check mach mach-linux mach-windows mach-files

help: ## List these tasks
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/'

# go test runs the packages of each module in parallel and remembers the ones that have not changed since they last
# passed, so `make test` while working runs only what a change can affect; -count=1 runs everything again.
test: ## Run the Go tests of mach, Product Studio's host and the observer
	cd apps/mach && go test -timeout 40m ./...
	cd apps/studio && go test ./...
	cd apps/observer && go test ./...
	@echo "The web tests run from web/: pnpm typecheck, pnpm lint, pnpm build, pnpm --filter @mach/product-studio test, pnpm --filter @mach/factory-floor test"

release-check: ## Before tagging: VERSION, the README, the release notes and the status file name the same release (TAG=v<x.y.z> checks a tag too)
	@sh scripts/release-check.sh "$(TAG)"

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
