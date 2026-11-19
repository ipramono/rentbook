# rentbook

A local CLI that turns a quarter's bank and credit-card CSV exports into reviewed,
per-property books for a small real-estate partnership. You only review what is new or
uncertain. See [`SPEC.md`](SPEC.md) for the full specification.

> **No real financial data in this repo, ever.** Everything here (fixtures, examples, tests)
> is generated or invented. Real exports, config, rules and the database live in the
> gitignored `private/` directory on the owner's machine.

## Setup

```sh
brew install gitleaks golangci-lint   # the pre-commit hook requires gitleaks
make hooks                            # enable the repo's pre-commit hook
make check                            # tests, lint, hook test, fixture check, secrets scan
```

## Status

Phase 0: repo skeleton, guardrails, CI, and the fake-data generator.

```sh
go run ./cmd/rentbook fixtures gen --seed 1 --out testdata/fixtures
```

## License

MIT
