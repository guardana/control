# ADR-0114: The MCP boundary is declared for each mode

Status: accepted
Date: 2026-12-28

Builds on [ADR-0013](0013-mcp-interception-approvals-and-modes.md).
Amends [ADR-0090](0090-a-listener-authenticator-names-the-principal-a-stop-and-a-pause-match.md)
on "the listener has no TLS setting": that stays true in 0.25 and gets a
schedule.

## Context

The plane's MCP listener speaks `stdio` or plain HTTP over TCP. It has no
TLS key and no TLS setting. The default address is `127.0.0.1:8080`.

`mcp-gateway` is promoted to `implemented` in 0.25. A promoted component's
row states every known limit. What the plane claims at the listener depends
on how the operator runs it.

Under [ADR-0096](0096-the-trail-is-hash-linked-and-sealed-by-signed-checkpoints.md)
the gateway binary may hold no standard private-key parser. In
`cmd/guardana-gateway`, `TestTheGatewayBinaryHoldsNoStandardKeyParser`
checks the built binary for `tls.X509KeyPair`, `tls.LoadX509KeyPair` and
the `x509` private-key parsers. An ordinary PEM key file for TLS would
fail that check.

The listener bounds each connection's send buffer through a method a TLS
connection does not have. Adding TLS would lose the bound unless the same
change repairs it.

## Decision

In 0.25 the plane declares what it claims for each mode.

| Mode | What the listener does | Claimed | Not claimed |
| --- | --- | --- | --- |
| `stdio` | The peer is whoever started the process. The principal is `listener.principal.id`. | Every call on the pipe is decided and recorded as the configured principal. | Who is at the other end. |
| HTTP on loopback | Any local account that reaches the port is served, unless `token_file` or `runs.dir` is on. | The same. With `token_file` (`experimental`, refused under `approvals.authority: signed`), a caller is the principal of its token, and a caller without a token is refused before any upstream. | Separation between local accounts without `token_file`. |
| HTTP off loopback | The same, in the clear. | The decision and the record only. `run` and `doctor` warn. | Confidentiality, integrity in transit, or who called. Put a proxy that terminates TLS in front. |

- `run` and `doctor` warn when the listener is off loopback. The warning
  names `listener.address` and says what is exposed. The plane still starts.
- `mcp-gateway` is promoted to `implemented` in 0.25 with this limit stated
  in its row of `docs/status.md`.
- TLS on the listener is `planned` for 0.26 under [B66](../backlog.md),
  with a key format of its own so the binary check stands. The 0.26 plan
  puts TLS first, since a token sent in the clear is no identity.
- Under [B66](../backlog.md) 0.26 is then to add an identity for an HTTP
  caller under `approvals.authority: signed`. The new `experimental`
  authenticator kind planned for 0.26 is to take a list of callers, each
  with a token digest and a principal, signed by an operator named by the
  roster.

## Security / compatibility impact

Nothing changes on the wire or in a configuration in 0.25. A plane that
listens off loopback starts as before and now warns.

Until 0.26 an operator who needs confidentiality or a caller's identity
off loopback puts a proxy that terminates TLS in front of the plane and
binds the listener to loopback or lets the proxy alone reach it.

## Alternatives considered

- TLS in 0.25 needs a key format of its own since the binary check rules
  out a PEM key. It also needs a command to make or import a key, the
  repair of the send-buffer bound and two reviews, in the same release
  as the repair of the tool list on the same component.
- Relaxing the binary check for TLS weakens a gate.
- Refusing to start off loopback breaks the setup in
  [run in a container](../guides/run-in-a-container.md). The plane listens
  on all addresses inside the container and the port is published to the
  host's loopback.

## Consequences

The limit stands in the component's status row and on the threat model's
page. [B66](../backlog.md) covers the work for 0.26.
`listener-authenticator` stays `experimental`.

## Validation

In `cmd/guardana-gateway`, `TestAListenerOffLoopbackIsWarnedOf` checks the
warning and `TestAListenerOffLoopbackIsNotRefused` checks that the plane
still starts. `TestTheGatewayBinaryHoldsNoStandardKeyParser` holds the
rule on the built binary.

No test holds the 0.26 design. It was checked against the standard
library's source only.
