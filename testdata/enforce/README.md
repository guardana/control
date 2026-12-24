# Conformance cases for the enforcement API

The cases of [ADR-0051](../../docs/adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md).
The record wins where they disagree. `cases.json` lists each case's side,
contract version, rule and negative control: a defect that must fail it.
`go test ./internal/enforceclient/` runs the client's;
[receiver/](receiver/README.md) holds the receiver's.

## A client case

`client/<case>/call.json`: tool, proposed arguments as text, run token,
optional `deadline_ms`, and `tool_does`: a status and times, nothing, or the
error `timed_out` (effect unknown), `context` with `cancel_caller`, or
`not_sent` (never reached).

`answers.jsonl`: one answer per request, in order: `for`, `status`, and `body`
as JSON or `raw` as text. Any other request gets 400 `ERROR_CODE_MALFORMED`.
`then` first cancels the caller (`cancel_caller`) or expires its deadline
(`await_caller`).

`expect.json`: whether the tool was reached and its bytes; each request, in
order, carrying `Run-Token`; the abort cause or completion status; and
`returns.error`: `none`, `blocked`, `pending`, `refused`, `aborted`,
`not_recorded`, `malformed_answer` or `tool_error`. Bodies are decoded
strictly and compared as protojson writes them; `"*"` matches any present
value; an unnamed member must be absent.

## The clock

Give the client a clock reading `2026-10-11T12:00:10Z`. It starts nothing at
or past `expires_at`, and sends one abort: `ABORT_CAUSE_NOT_SENT`, unless an
obligation or the bytes give another cause. `ERROR_CODE_HANDLE_UNKNOWN` is
then expected: `aborted`, no `code`, nothing sent again. A clock coarser than
the expiry cuts the expiry to its own unit, so the client errs early. An
`EXECUTE` with no `expires_at` is a `malformed_answer`. The check is repeated
directly before the tool; only a moving clock tests that.

## Answer vectors

`answers/vectors.jsonl` holds one answer a line:

```
{"id": "<unique>",
 "for": "admit" | "complete" | "abort",               <- complete follows the admit answer of execute-plain,
                                                         abort that of unknown-obligation
 "status": 200,                                       <- a 3xx carries Location: /enforce/v1/admit
 "raw": "<the body>",
 "raw_repeat": [{"text": "<a part>", "times": 3}],    <- in place of raw: the parts, joined
 "class": "read" | "refused" | "may_refuse",          <- may_refuse: a client other than the reference may
                                                         return malformed_answer, sending nothing more
 "expect": {"tool_reached": true, "tool_received": "<text, if reached>",    <- what every client does
            "requests": ["admit", "complete" | "abort"], "returns": "<an error>",
            "code": "<declared ERROR_CODE_, if any>", "ending": "<declared ENDING_, if any>"}}
```

Each is one call: `refund`, `{"amount":10,"to":"acct-7"}`, `run-token-1`, a
tool reporting `COMPLETION_STATUS_SUCCESS`. What follows an `admit` vector gets
200 `{"ending":"ENDING_RECORDED"}`.

## Another language

Serve the script on a Unix socket, record the requests, call with a tool that
does `tool_does`, and compare. Then break each rule and watch its case fail.
