GO ?= go
FIXTURES_DIR := testdata/fixtures

.PHONY: build web hooks test lint test-hook fixtures fixtures-check eval secrets check

build: web
	$(GO) build -o bin/rentbook ./cmd/rentbook

## Build the UI (Node needed only here) and stage it for embedding.
web:
	cd web && NEXT_TELEMETRY_DISABLED=1 npm ci --no-audit --no-fund && \
		NEXT_TELEMETRY_DISABLED=1 npm run -s typecheck && \
		NEXT_TELEMETRY_DISABLED=1 npm run -s lint && \
		NEXT_TELEMETRY_DISABLED=1 npm run -s build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R web/out/. internal/webui/dist/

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

## Fail if the fixture files differ from what the generator produces now
## (regenerates into a temp dir; works before committing a generator change).
fixtures-check:
	@tmp=$$(mktemp -d) && \
	$(GO) run ./cmd/rentbook fixtures gen --seed 1 --config examples/config.yaml --out $$tmp >/dev/null && \
	if diff -r -x README.md $$tmp $(FIXTURES_DIR) >/dev/null; then rm -rf $$tmp; \
	else echo "fixtures differ from the generator's output; run make fixtures"; diff -rq -x README.md $$tmp $(FIXTURES_DIR); rm -rf $$tmp; exit 1; fi

## Score the pipeline against the fixtures (fails below the CI bar).
eval:
	$(GO) run ./cmd/rentbook eval

secrets:
	gitleaks git --redact --no-banner .

## Everything CI runs that works locally.
check: test lint test-hook fixtures-check eval secrets
