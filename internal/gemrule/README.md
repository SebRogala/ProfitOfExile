# internal/gemrule — gem rules shared across packages

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Holds gem rules that several packages apply and no single domain package can
own. Today that is one rule: Heist-only ("of Trarthus") gems are unobtainable in
league play. It is not a general gem catalogue; gem names and colours live in
`gem_colors` and `internal/price/gemcolor`.

## Published surface

- `IsHeistOnlyName`: used by `internal/collector/ninja.go` (refuses to store
  those gems) and `internal/lab/eligibility.go` (lab eligibility).
- `SQLNotHeistOnly`: the SQL form of the same rule, used by
  `internal/lab/eligibility.go`, `cmd/backtest` and `cmd/run-v2`.

## Owner decisions

- POE-428: the Heist-only rule moved here from `internal/lab`; lab now
  delegates to it. Package collector does not import package lab, so the
  rule needed a neutral home (`internal/lab/eligibility.go` comment).

## Gotchas

- The Go predicate and the SQL fragment must stay equivalent.
  `TestSQLExclusionsMatchGoPredicates` in `internal/lab` (integration tag)
  pins the pair against a real database.
- `gem_colors` still carries seeded Trarthus names. Any surface that reads
  `gem_colors` instead of snapshots must apply this rule itself
  (`IsHeistOnlyName` doc comment).
