---
title: Let a decision point veto calls
summary: Point the gateway at an AuthZEN decision point, write the two rules that let it veto a scope, test what each answer does, and check the plane before it serves.
type: how-to
covers: [cmd/guardana-gateway/pdp.go, cmd/guardana-gateway/health.go, cmd/guardana-gateway/health_counters.go, adapters/authzen/**, internal/gatewayconfig/**, internal/gateway/decisionpoint.go, internal/gateway/admit.go]
---

# Let a decision point veto calls

## When to use this

Connect your organization's existing authorization service to the agent's
decision path without replacing the signed local policy. Some of the calls
an agent makes should pass that service too. The gateway can
ask a decision point that speaks the OpenID AuthZEN Authorization API 1.0
about those calls. Its answer can only veto: every grant still comes from a
rule in your signed bundle, and while the decision point is silent, the calls
it governs are blocked in every mode that enforces; `OBSERVE` records the
silence and runs them
([ADR-0017](../adr/0017-an-external-decision-point-can-veto.md)). This is
`implemented`; [status.md](../status.md) is the inventory.

This is the external-veto API. The separate
[Enforcement API](../adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md)
is `experimental`: custom tools ask Control before they act
([guide](decide-a-tool-of-your-own.md)). An operator
management API is another role. Their scopes are described in
[control and supervision](../concepts/control-and-supervision.md#three-api-roles).

## Prerequisites

- A gateway you can run ([run-the-gateway.md](run-the-gateway.md)) and a
  policy you can test ([write-and-test-a-policy.md](write-and-test-a-policy.md)).
- A decision point answering `POST` at its access evaluation endpoint (default
  `/access/v1/evaluation` under its identifier) and echoing `X-Request-ID`;
  missing echoes are refused, blocking governed calls unless you set
  `pdp.allow_missing_request_id` (step 3). Questions send
  `Accept-Encoding: identity`. Turn off compression in the decision point and
  any relay: any `200` with `Content-Encoding` (even `identity` or empty) is
  refused before its body is read (`PDP_ANSWER_REFUSED`), blocking enforced
  calls.
- Its identifier, the `policy_decision_point` its metadata names: an `https`
  URL with no user, query or fragment. Never put a credential in it, since
  every decision that consulted the answer records it. A credential goes in a
  header, in step 3.
- Tools whose calls name a resource id. A call with no resource id is never
  sent to the decision point, so one a veto rule covers is blocked.

## Steps

### 1. Write the two rules

The decision point decides a scope only where the bundle allows it and lets
the decision point veto it. Write both rules over the same scope:

```json
{"id": "refunds", "effect": "ALLOW", "when": {"action": {"name": ["refund"]}}},
{"id": "refunds-vetoed", "effect": "DENY", "when": {"action": {"name": ["refund"]}, "external": {"denies": true}}}
```

`external` is legal on a `DENY` rule only, and `policy lint` refuses it
anywhere else. A call no rule reading `external` covers is never sent
anywhere.

### 2. Test what each answer does

A `policy test` case names the answer the kernel is handed in `external`:
`allowed`, `denied`, `denied_with_obligations`, `timeout`, `unavailable` or
`answer_refused`. Write one case for an allowing answer and one for silence
at least. For a read under the two rules of step 1, with `fail_open_read`
on, a timeout still blocks:

```json
"external": "timeout",
"expect": {"verdict": "INDETERMINATE", "action": "Block", "reason_codes": ["RULE_ALLOW", "RULE_UNDETERMINED", "PDP_TIMEOUT"]}
```

`fail_open_read` covers the bundle's availability, never the decision
point's. An allowing answer decides as if the veto rule were not there,
`ALLOW` with `RULE_ALLOW` and `PDP_ALLOW`. What each answer sets is in
[policy-format.md](../reference/policy-format.md).

### 3. Configure the decision point

```yaml
pdp:
  identifier: https://pdp.example.com
  timeout: 100ms         # silence past it blocks the call
  max_in_flight: 16      # an ask past it is silence at once
```

Set the credential from the environment, never in the file:
`GUARDANA_CONTROL_PDP_HEADERS_AUTHORIZATION` sends an `Authorization` header
on every question, and `doctor` never prints its value. With `Idempotency-Key`
set, the decision point can see one question twice. The other keys:

- `evaluation_endpoint`, when it is not the default path. It must share the
  identifier's scheme, host and port.
- `allow_plaintext`, a risk, for a decision point over `http` on a loopback
  address, and nowhere else: whoever answers there can forge an answer.
- `allow_missing_request_id`, a risk, for a decision point that returns no
  `X-Request-ID`. Only the connection then ties an answer to its question: if
  the decision point, or a balancer in front of it, mixes up two answers, the
  plane acts on the wrong one. An empty, repeated, misspelled or different
  identifier is still refused, in the answer's trailer too, and so are any
  identifier in an interim (`1xx`) response and `proxy` beside this key.
- `proxy`, to send the questions through a proxy. Without it none is used,
  whatever the environment says.
- `informational_context`, the context members an allowing answer may carry.
  None by default: any member but those and `obligations` makes an allow
  unreadable, and the call is blocked. A non-empty `obligations` is a veto.
  An answer that is not UTF-8 is unreadable whatever it says.

While either risk is on, `run`, `dev` and `attempts run` name it on stderr at
start, and `doctor` under the settings before its first check; `dev` and
`attempts run` omit `allow_plaintext` when they set it for their own silent
decision point.

Set `pdp.timeout` above the time a new connection takes, TLS handshake and
proxy included: a connection made too late for its question serves a later one
only if that comes within the timeout and one second of the attempt's start,
and under `allow_missing_request_id` never.

Over HTTP/1.1, `max_in_flight` limits connections to the decision point or
proxy, including those still being made. A connection that stalls while it is
being made keeps one of the `max_in_flight` places for `pdp.timeout` plus one
second. While every place is held, questions end as `PDP_TIMEOUT` without
reaching the decision point. If one of several addresses is silent, take it
out of DNS or raise `pdp.timeout`; under `allow_missing_request_id`, where
every question connects anew, this can block most calls.

Keys, variables and warnings are on
[configuration.md](../reference/configuration.md). The plane refuses to start
with a bundle that reads `external` and no `pdp.identifier`, and with a
`pdp.identifier` no rule reads; the message says which to change. Starting
never contacts the decision point. Its certificate is verified against the
system's roots; there is no setting for a private certificate authority.

### 4. Check it with doctor

```
guardana-gateway doctor --config gateway.yaml
```

With every earlier check `ok`, the last line is `pdp`. `doctor` reads the decision point's published
metadata, `/.well-known/authzen-configuration` followed by the identifier's
path, and compares it with your
identifier and evaluation endpoint: `ok` when it agrees, `fail` when it does
not or leaves one out, `unknown` when it cannot be read or either is not a
string. Only `doctor` reads it, and the plane
starts whatever it says. `doctor` sends no question and no credential, so `ok`
does not mean the decision point accepts your credential. A setting the client
refuses, such as an `http` identifier without `allow_plaintext`, fails the
`seams` line before it.

### 5. Watch the asks

`/healthz` carries `pipeline.asks`: `made`, then how each ask came back
(`allowed`, `denied`, `denied_obligations`, `timed_out`, `unavailable`,
`answer_refused`), `wait_us`, the time spent waiting on them, and
`without_request_id`, the answers read with no identifier. A rise in
`timed_out` or `unavailable` is asks left unanswered, and outside `OBSERVE`
each one blocked its call. A decision that consulted the answer names the
decision point in `pdp_instance` and carries one of the codes on
[reason-codes.md](../reference/reason-codes.md).

## Verify

- `policy test` passes one case per answer you rely on, silence among them.
- `doctor` ends with `ok` on its `pdp` line.
- A call the veto covers, and that no pause, stop, halt or `DENY` of the
  kernel's blocks first, raises `pipeline.asks.made` and one outcome;
  `allowed`, `denied` or `denied_obligations` shows the decision point
  answered. A call it does not cover leaves the counters where they were.

## What the decision point sees

The question carries the principal, the agent, the action, the resource, the
destination, the data labels and the request's ids, as mapping version 1 in
ADR-0017 lists them. It never carries
the call's arguments, their hash, the run context or the delegation chain.

## Roll back

Remove the `external` rules from the bundle and the `pdp.` keys from the
configuration together, since the plane refuses either without the other.
Without the rules, the bundle decides as it did before.
