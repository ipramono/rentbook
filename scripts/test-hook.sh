#!/bin/sh
# Proves .githooks/pre-commit blocks real-data files, using a throwaway repo.
# Run via `make test-hook`. Requires git and gitleaks.
set -eu

here=$(cd "$(dirname "$0")/.." && pwd)
hooks="$here/.githooks"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

cd "$tmp"
git init -q
git config user.email "hook-test@example.invalid"
git config user.name "hook test"
git config commit.gpgsign false
mkdir -p .githooks
cp "$hooks/pre-commit" "$hooks/commit-msg" .githooks/
chmod +x .githooks/pre-commit .githooks/commit-msg
git add .githooks
git commit -q -m "init" # committed before the hook is enabled, so cleanup keeps it
git config core.hooksPath .githooks

mkdir -p private
# Fake deny-list entry; obviously not a real name.
printf '# test deny-list\nZanzibar Fakename\n' >private/denylist.txt
printf '# generated\nQuentin Placeholder\n4444\n' >private/denylist.auto.txt
printf '4444\n' >private/denylist.allow.txt   # owner exception

passed=0
failed=0

# try <expect: reject|accept> <label> <path> <content>
try() {
	expect=$1 label=$2 path=$3 content=$4
	mkdir -p "$(dirname "$path")"
	printf '%s\n' "$content" >"$path"
	git add -f "$path"
	if git commit -q -m "test: $label" >/dev/null 2>&1; then
		got=accept
	else
		got=reject
	fi
	if [ "$got" = "$expect" ]; then
		echo "ok   $label ($got)"
		passed=$((passed + 1))
	else
		echo "FAIL $label: expected $expect, got $got"
		failed=$((failed + 1))
	fi
	# Leave the index and worktree clean for the next case.
	git reset -q --hard HEAD
	git clean -qfdx -e private/
}

# A token in GitHub PAT shape, generated at runtime so this script never contains one.
token="ghp_$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 36)"

try reject "csv outside testdata" "exports/bank.csv" "Date,Description,Amount"
try reject "uppercase CSV outside testdata" "exports/BANK.CSV" "Date,Description,Amount"
try reject "pdf statement" "docs/statement.pdf" "%PDF-1.4"
try reject "xlsx workbook" "book.xlsx" "not really a workbook"
try reject "sqlite db" "data/rentbook.db" "SQLite format 3"
try reject "file under private/" "private/config.yaml" "entity: x"
try reject "secret in source" "internal/x/key.go" "package x
const token = \"$token\""
try reject "deny-listed name" "notes.md" "Paid zanzibar FAKENAME for repairs"
try reject "name from the generated deny-list" "notes2.md" "Rent from quentin placeholder"
try accept "allowed exception (in allow-list)" "notes3.md" "Room 4444 repainted"
try accept "csv inside testdata" "testdata/fixtures/sample.csv" "Date,Description,Amount"
try accept "nested testdata csv" "internal/importer/testdata/x.csv" "Date,Description,Amount"
try accept "plain go file" "main.go" "package main"

# Commit messages are checked against the deny-list too.
# trymsg <expect: reject|accept> <label> <message>
trymsg() {
	expect=$1 label=$2 message=$3
	printf 'x\n' >msg-test.go
	git add -f msg-test.go
	if git commit -q -m "$message" >/dev/null 2>&1; then got=accept; else got=reject; fi
	if [ "$got" = "$expect" ]; then
		echo "ok   $label ($got)"
		passed=$((passed + 1))
	else
		echo "FAIL $label: expected $expect, got $got"
		failed=$((failed + 1))
	fi
	git reset -q --hard HEAD
	git clean -qfdx -e private/
}
trymsg reject "deny-listed name in commit message" "Fix import for ZANZIBAR   fakename's rent"
trymsg reject "deny-listed name in message body" "Fix import

Rent from Zanzibar Fakename was miscategorized"
trymsg accept "ordinary commit message" "Fix import of Amex sign"

# Fail closed: with gitleaks off PATH, even a harmless commit must be rejected.
nogl_path=/usr/bin:/bin
if PATH=$nogl_path command -v git >/dev/null 2>&1 && ! PATH=$nogl_path command -v gitleaks >/dev/null 2>&1; then
	printf 'package main\n' >ok.go
	git add ok.go
	if PATH=$nogl_path git commit -q -m "test: no gitleaks" >/dev/null 2>&1; then
		echo "FAIL missing gitleaks: expected reject, got accept"
		failed=$((failed + 1))
	else
		echo "ok   missing gitleaks (reject)"
		passed=$((passed + 1))
	fi
	git reset -q --hard HEAD
	git clean -qfdx -e private/
else
	echo "skip missing gitleaks (cannot build a PATH without gitleaks here)"
fi

echo "hook test: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
