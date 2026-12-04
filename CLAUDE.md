# CLAUDE.md — rentbook

A local Go CLI that turns quarterly bank/card CSV exports into reviewed per-property books for a
three-property partnership. **`SPEC.md` is the build contract**; `BRIEF.md` is background. If code
and SPEC disagree, stop and ask. Don't silently pick one. When the owner changes a decision,
update `SPEC.md` (including §15) in the same change.

## Hard rules: privacy (public repo)

- **Never put real financial data in any tracked file, test, fixture, commit message, issue or
  PR.** That includes real CSV rows, account digits, tenant/partner/owner names, property
  names/addresses, and real amounts.
- `private/` holds real data (exports, `config.yaml`, `rules.yaml`, `denylist.txt`, DB,
  outputs, backtests). You may read it and run the tool on it when the owner asks, but **never
  copy its contents** into tracked files or into examples in your replies beyond what's needed.
  When a real-data case reveals a bug, write the regression test with **invented** values that
  reproduce the shape.
- Test data comes only from `internal/fixtures` (deterministic, fake) under `testdata/`. Don't
  hand-write CSVs that imitate real rows.
- Never bypass the hooks (`--no-verify`). If one blocks something, fix the cause.
- Hooks check file contents and commit messages, but not PR descriptions or issues. Before
  `gh pr create` or `gh issue create`, check the body against `private/denylist.txt`.
- API keys come only from env vars (`ANTHROPIC_API_KEY`). Tests and CI never call the real API.
- AI requests go through `internal/redact` and the deny-list guard. Never add a field to the AI
  payload without updating the redaction tests.

## Architecture rules

- Core packages (`core`, `importer`, `rules`, `categorize`, `reconcile`, `report`, `sheet`,
  `redact`) must not import `cli`, `store/sqlite`, the Anthropic client, `net/http`, or DB
  drivers. A test enforces this; don't weaken it.
- Storage goes only through the `store.Store` interface. AI goes only through `ai.Suggester`.
- `cmd/rentbook` and `internal/cli` stay thin: parse flags, call core, print.
- Money is `int64` cents (`core.Money`). Never use `float64` for amounts. Money out is negative.
- Bank formats are config (column mapping by header name). Prefer extending config over adding
  format-specific code.
- Rule precedence is longest match → more conditions → conflicting tie goes to review. Never
  guess: ambiguous property or category always goes to the review queue.
- Dependencies are limited to the stdlib, `modernc.org/sqlite`, `gopkg.in/yaml.v3` and
  `anthropic-sdk-go/v2` (only in `internal/ai/anthropic`). Ask before adding anything else,
  including a CLI framework or test library.
- Never run `rentbook suggest` without `--dry-run` unless the owner asks: it sends data to the
  Claude API and costs money.
- Phases 0–3 are done. **Phase 4a** (local UI, SPEC §17) is next: Go HTTP API + embedded
  Next.js UI on localhost. Don't build Phase 4b pieces (Postgres, Temporal, AWS, deployment,
  login) or AppFolio support, or abstractions for them, until 4b is specced.
- The UI shows real data only in the owner's browser. UI tests, screenshots and demos use
  fixture data only. No CDNs, external fonts, analytics or telemetry.

## Commands

```
make hooks        # enable .githooks (run once per clone)
make test         # go test ./...
make lint         # go vet + golangci-lint
make test-hook    # prove the pre-commit hook blocks real-data files (throwaway repo)
make eval         # rentbook eval: pipeline vs. golden labels (CI bar: 100%, 0 false-confident)
make fixtures     # regenerate testdata/fixtures (must be byte-identical unless the generator changed)
make check        # everything CI runs that works locally — run before saying a change is done
```

## Conventions

- Tests are table-driven and live next to the code. Every importer edge case and rule-precedence
  case needs a test. Bug fixes start with a failing test.
- Errors include file and line for input problems. Never silently skip a malformed row.
- When you add a hard case to the fixture generator, add its golden label in the same change.
  Golden labels are the generator's own truth, keyed by `file:line`. Never derive them by running
  the rules.
- Output formats (dates `MM/DD/YYYY`, amounts `-$1,234.56`, `TRUE`/`FALSE`) are part of the
  contract with the owner's Google Sheet. Change them only via the sheet profile and with the
  owner's OK.
- Commit only when asked. Branch off `main` first.
