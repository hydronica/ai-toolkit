VERSION ?= $(shell \
	base=$$(git describe --tags --always); \
	if git diff --quiet HEAD -- cmd/cuse cmd/db-query cmd/toolkit Makefile 2>/dev/null \
	   && git diff --cached --quiet -- cmd/cuse cmd/db-query cmd/toolkit Makefile 2>/dev/null; then \
	  printf '%s' "$$base"; \
	else \
	  hash=$$( { git diff HEAD -- cmd/cuse cmd/db-query cmd/toolkit Makefile; \
	             git diff --cached -- cmd/cuse cmd/db-query cmd/toolkit Makefile; } 2>/dev/null \
	           | (command -v shasum >/dev/null 2>&1 && shasum -a 256 || sha256sum) \
	           | awk '{print $$1}' | cut -c1-12); \
	  printf '%s-dirty@%s' "$$base" "$$hash"; \
	fi)
# Install directory for built binaries (not Go's GOBIN env var for go install).
# Override: make toolkit AI_TOOLKIT_BIN=/path
AI_TOOLKIT_BIN ?= $(HOME)/.cursor/ai-toolkit

.PHONY: build clean test test-coverage cuse db-query toolkit

build: cuse db-query toolkit

# Remove stale shell-script stubs from broken installs before go build.
define build-managed-binary
	@mkdir -p $(AI_TOOLKIT_BIN)
	@rm -f $(AI_TOOLKIT_BIN)/$(1) $(AI_TOOLKIT_BIN)/$(1).exe $(AI_TOOLKIT_BIN)/$(1).old $(AI_TOOLKIT_BIN)/$(1).exe.old
	go -C cmd/$(1) build -ldflags "-X main.version=$(VERSION)" -o $(AI_TOOLKIT_BIN)/$(1) .
endef

cuse:
	$(call build-managed-binary,cuse)

db-query:
	$(call build-managed-binary,db-query)

toolkit:
	$(call build-managed-binary,toolkit)

clean:
	rm -f $(AI_TOOLKIT_BIN)/cuse $(AI_TOOLKIT_BIN)/cuse.exe $(AI_TOOLKIT_BIN)/db-query $(AI_TOOLKIT_BIN)/db-query.exe $(AI_TOOLKIT_BIN)/toolkit $(AI_TOOLKIT_BIN)/toolkit.exe

test:
	go -C cmd/cuse test -cover ./...
	go -C cmd/db-query test -cover -race ./...
	go -C cmd/toolkit test -cover ./...

test-coverage:
	go -C cmd/cuse test -coverprofile=coverage.out ./...
	go -C cmd/db-query test -coverprofile=coverage.out ./...
	go -C cmd/db-query tool cover -html=coverage.out -o coverage.html
	go -C cmd/toolkit test -coverprofile=coverage.out ./...
