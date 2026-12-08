# ADR-0097: A stateless listener ignores a client's session id

Status: proposed
Date: 2026-12-08

Amends [ADR-0021](0021-a-run-carries-what-it-took-in.md)
on one exit criterion of its validation.

## Context

From 1.9.0, the library's stateless Streamable HTTP server always ignores
session ids and answers `DELETE` with `405`. The debug setting that let it
honour a client's session id is gone. No option restores that behaviour.
ADR-0021's validation case, "a client's own session header under the
library's debug setting", is no longer reachable.

## Decision

- Move the gateway to `github.com/modelcontextprotocol/go-sdk` v1.9.1.
- Replace that clause of ADR-0021's validation. The rest of ADR-0021 stands.

## Security / compatibility impact

The adapter reads no session id on a stateless listener. Two clients
that each send an id of their own choosing share one run. Neither id
reaches the trail.

## Alternatives considered

- Stay on 1.8.0. This keeps the exit criterion runnable but forgoes the
  1.9 fixes for same-origin redirects, frame and line caps, OAuth checks
  and multiple round trips.
- Add a test-only hook that feeds a client-chosen id to the plane. This
  adds a code path for a case the product cannot reach.

## Consequences

- With protocol version `2025-11-25`, the stdio listener refuses requests
  sent before `initialize`, except `ping`. It returns JSON-RPC code
  `-32600` for those refusals. It used code `0`.
  `TestStdioRefusesACallBeforeInitialize` pins the new code.
- `result_hash` covers the decoded upstream result after re-encoding.
  Numbers in a tool's structured content keep their upstream spelling,
  including `1e2` and `3.0`. Large integers stay exact. An empty text
  resource is written with `"text":""`. The same upstream answer can hash
  differently than under 0.21. `digest_v1`, the arguments hash and
  the approval binding are unchanged. They cover action arguments.
- If the upstream returns only a request state, the adapter sends the
  request once. The call ends `input_required` with the gateway's
  `-32603` text. The adapter keeps the library's automatic retry off
  for these answers to avoid repeating non-idempotent effects.

## Validation

`TestAClientsSessionHeaderSplitsNoRun` in `internal/gateway/e2e` still
checks that the clients share one run and neither id reaches the trail.
It also checks that the stateless listener returns no `Mcp-Session-Id`
to either client. It passes on 1.9.1. A listener that echoes the header
fails the test. If a later version honours the header again, the test
fails. Restore the honoured-header case before adopting that version.
