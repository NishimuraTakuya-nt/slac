.PHONY: install check fmt test lint lint-fix help

GOLANGCI_LINT := go tool -modfile=go.tool.mod golangci-lint

install: ## Install slac to GOBIN
	go install .

check: fmt test lint ## Check code formatting, run tests, and lint

fmt: ## Check code formatting with gofmt
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

test: ## Test
	go test -race ./...

lint: ## Lint with golangci-lint
	$(GOLANGCI_LINT) run -v

lint-fix: ## Lint with golangci-lint and fix
	$(GOLANGCI_LINT) run -v --fix

help: ## display this help.
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
