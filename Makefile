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
# Default install location; override with make GOBIN=/path for CI or tests.
GOBIN ?= $(HOME)/.cursor/ai-toolkit

.PHONY: build clean test test-coverage cuse db-query toolkit

build: cuse db-query toolkit

cuse:
	@mkdir -p $(GOBIN)
	go -C cmd/cuse build -ldflags "-X main.version=$(VERSION)" -o $(GOBIN)/cuse .

db-query:
	@mkdir -p $(GOBIN)
	go -C cmd/db-query build -ldflags "-X main.version=$(VERSION)" -o $(GOBIN)/db-query .

toolkit:
	@mkdir -p $(GOBIN)
	go -C cmd/toolkit build -ldflags "-X main.version=$(VERSION)" -o $(GOBIN)/toolkit .

# With the default GOBIN, clean removes binaries from ~/.cursor/ai-toolkit.
clean:
	rm -f $(GOBIN)/cuse $(GOBIN)/db-query $(GOBIN)/toolkit

test:
	go -C cmd/cuse test -cover ./...
	go -C cmd/db-query test -cover -race ./...
	go -C cmd/toolkit test -cover ./...

test-coverage:
	go -C cmd/cuse test -coverprofile=coverage.out ./...
	go -C cmd/db-query test -coverprofile=coverage.out ./...
	go -C cmd/db-query tool cover -html=coverage.out -o coverage.html
	go -C cmd/toolkit test -coverprofile=coverage.out ./...
