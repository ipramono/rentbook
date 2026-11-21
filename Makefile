GO ?= go
FIXTURES_DIR := testdata/fixtures

.PHONY: build hooks test lint test-hook fixtures fixtures-check eval secrets check

build:
	$(GO) build -o bin/rentbook ./cmd/rentbook

## Enable the repo's pre-commit hook (once per clone).
hooks:
	git config core.hooksPath .githooks

test:
	$(GO) test -count=1 ./...  # -count=1: archtest shells out to go list, which the test cache cannot see

lint:
	$(GO) vet ./...
	golangci-lint run

## Prove the pre-commit hook blocks real-data files, in a throwaway repo.
test-hook:
	sh scripts/test-hook.sh

## Regenerate the fake fixtures (deterministic).
fixtures:
	$(GO) run ./cmd/rentbook fixtures gen --seed 1 --config examples/config.yaml --out $(FIXTURES_DIR)

## Fail if regenerating fixtures changes anything compared to what is committed.
fixtures-check: fixtures
	@if [ -n "$$(git status --porcelain -- $(FIXTURES_DIR))" ]; then \
		echo "fixtures differ from the committed version:"; \
		git status --short -- $(FIXTURES_DIR); exit 1; \
	fi

## Score the pipeline against the fixtures (fails below the CI bar).
eval:
	$(GO) run ./cmd/rentbook eval

secrets:
	gitleaks git --redact --no-banner .

## Everything CI runs that works locally.
check: test lint test-hook fixtures-check eval secrets
