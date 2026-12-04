# RentBook

RentBook turns a quarter's bank and credit-card CSV exports into reviewed books for each property
of a small real-estate partnership. It runs locally as a Go CLI and a localhost web UI. It
imports the exports, sorts each transaction by property and category, and asks you to review
only what is new or uncertain.

> **No real financial data is in this repo.** Every CSV, account label, name and amount here
> is generated or made up. Real data stays on the owner's machine in the gitignored `private/`
> folder.

## What it does

- **Import** bank and card CSVs. Each bank's format is set in config by header name, so a new
  format doesn't need new code. Duplicate rows are skipped, and a malformed row is reported by
  file and line instead of being skipped silently.
- **Categorize** each transaction by property, category and booking period, using rules
  ([longest match wins](SPEC.md#5-categorization-pipeline)). When the property or category is
  ambiguous, the row goes to the review queue; the tool never guesses.
- **Review** in the terminal or the browser. Accepting a decision can create a rule for next
  quarter.
- **Reconcile** money that moves between properties: card payments, card shares that one
  property pays for another, transfers, and who owes whom.
- **Export** ledger and totals CSVs in the exact format of the owner's existing spreadsheet,
  plus an annual summary.
- **Optional AI suggestions** for rows that no rule matched. Before anything is sent to the
  Claude API, it is redacted and checked against the deny-list. Run it with `--dry-run` to see
  the request without sending it.
- **Eval**: the pipeline is scored against golden labels from a seeded fake-data generator.
  CI requires 100% accuracy and zero wrong rows that weren't sent to review.

## How real data is kept out

The repo is public and the tool works on real bank data, so several independent layers keep
real data out of the repo:

1. **`private/` is gitignored.** Real exports, `config.yaml`, `rules.yaml`, the SQLite
   database, outputs and deny-lists live only there. The repo has fake versions in
   `examples/`.
2. **Deny-lists.** `private/denylist.txt` is kept by hand: names, addresses and other values
   that don't appear in the data. `private/denylist.auto.txt` is regenerated on every import
   from config and transactions: account digits, property names, and people paid by Zelle or
   ACH.
3. **Git hooks** (`make hooks`). The `pre-commit` hook blocks data files outside `testdata/`,
   anything under `private/`, secrets (through `gitleaks`, and the hook fails if `gitleaks`
   isn't installed), and any deny-list entry in the staged changes. The `commit-msg` hook
   checks commit messages against the same lists. When a hook blocks something, it reports
   the file and line, never the matched value. `make test-hook` checks the hook in a
   throwaway repo.
4. **Fake test data only.** Fixtures come from a seeded generator (`rentbook fixtures gen`),
   and a check fails if they differ from its output. CI runs `gitleaks` over the full history.
5. **The UI is local.** `rentbook serve` listens on localhost only. It loads no CDNs, external
   fonts, analytics or telemetry. Screenshots and demos use fixture data.

## Built agent-first with Claude Code

RentBook is built agent-first. The owner wrote the requirements ([`BRIEF.md`](BRIEF.md)), and an
interview turned them into a build contract, [`SPEC.md`](SPEC.md). [Claude
Code](https://claude.com/claude-code) writes the code from that spec, phase by phase, and
[`CLAUDE.md`](CLAUDE.md) holds the rules it works under: privacy, architecture, and the test
and eval bar. When the owner changes a decision, the spec changes in the same commit (SPEC §15
lists the decisions), so the spec always matches the code.

## Quick start (fake data)

```sh
brew install gitleaks golangci-lint   # the pre-commit hook requires gitleaks
make hooks                            # enable the repo's git hooks
make check                            # tests, lint, hook test, fixture check, eval, secrets scan

go run ./cmd/rentbook fixtures gen --seed 1 --config examples/config.yaml --out /tmp/rb-demo
go run ./cmd/rentbook eval            # pipeline vs. golden labels
make build && ./bin/rentbook serve    # local web UI (building the UI needs Node)
```

See [`SPEC.md` §10](SPEC.md#10-cli-surface) for the full CLI.

## Status

Phases 0–3 are done: import, rules, review, AI suggestions, eval, reconciliation and reports.
Phase 4a, the local web UI, is in progress.

## License

MIT
