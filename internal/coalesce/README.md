# internal/coalesce — coalesced recompute loop

Status: current
Last verified: 2026-12-04 (at 74067e32)

## Purpose

Holds `Coalescer`, the one shared "recompute, coalescing concurrent triggers
into one rerun" loop. It imports only the standard library so any feature
package can embed it without crossing a package boundary. It is not a debounce
or a timer: nothing waits and no delay is added.

## Published surface

- `Coalescer` (zero value ready) and its `Run` method. Embedded as the
  `recompute` field of the services in `internal/exchange`, `internal/temple`
  and `internal/harvest`.

## Owner decisions

- POE-427: the three copies of this loop in the exchange, temple and harvest
  services were merged into this leaf package (Desk ruling
  poe-dup-cleanup-1119). It must stay free of feature imports so the
  boundary tests of those packages keep holding.

## Gotchas

- A call that arrives during a run returns at once; the in-flight call repeats
  exactly once for however many arrived. That rerun is what keeps the last
  trigger from being lost, because the running read may predate its rows'
  commit (`Coalescer` doc comment).
- A panicking run resets the state and re-panics to the caller, so later calls
  are not dropped (pinned by `TestKeepCritical_panickingRunDoesNotLeaveTheCoalescerRunning`).
