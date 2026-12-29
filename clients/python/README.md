# guardana-control

Python client for the Guardana Control enforcement API. Your tool asks a
plane before acting and reports the outcome, under the policy, approvals and
evidence trail MCP calls get.

This `experimental` client speaks `/enforce/v1/`. Planes older than 0.23
refuse it, and the client says so. Use the client from the plane's release.
Python 3.11 or later, no dependencies.

```
pip install guardana-control
```

From a checkout, `pip install ./clients/python` builds
with `flit_core`.

```python
from guardana_control.enforce import (
    CallBlocked,
    CallPending,
    Client,
    Result,
    Status,
)

client = Client(socket="/run/guardana/enforce.sock", token=run_token, timeout=5.0)


def refund(authorized: bytes) -> Result:
    receipt = payments.refund(authorized)  # send exactly these bytes
    return Result(Status.SUCCESS, value=receipt)


try:
    answer = client.call("refund", b'{"order_id":"ord-1"}', refund)
except CallBlocked as blocked:
    ...  # the tool did not run; blocked.answer.decision says why
except CallPending as held:
    ...  # an approver decides; ask again after held.answer.held.retry_after
```

What `call` does:

- Runs the tool only after reading the full `EXECUTE` answer. It uses
  plane-authorized bytes, which differ from yours when a rule rewrites them.
- Starts nothing once its clock reaches the execution's `expires_at`; it sends
  one `abort` and raises `CallAborted` instead.
- Sends one `complete` or `abort`, never both or twice.
- Reports `UNKNOWN` if the tool raises, since the effect is uncertain.
  Raise `NotSent` only when the bytes never left.
- Returns only if the tool ran and the closing record landed, raising
  otherwise. Only `EnforceError` has `answer.ran` (entered without `NotSent`).
- Reads your `Result` once: `answer.result` is a plain copy with UTC times
  and unchanged `value`, not your subclass.
- Reports `UNKNOWN` before reraising tool exceptions or interrupts after
  return, sending `abort` before clock exceptions or earlier interrupts.
  Misuse raises `TypeError` or `ValueError` before sending.
- Raises `ToolRaised`, an `EnforceError` with the outer answer, from an
  escaped inner call's exception (alone or grouped), one whose metaclass
  defines `__subclasscheck__` (like `abc.ABCMeta`), or a group nested
  past 64 levels.

It is cooperative, not a security boundary. It runs in the process it
constrains, so planes report its calls as `decided, not enforced`.

## Verify an evidence trail

`guardana_control.trail` is a second verifier based on
[Trail verification](https://control.guardana.dev/docs/spec/trail-verification/).
It checks evidence exports against checkpoints offline, using only the
standard library.

```text
python -m guardana_control.trail verify --export <file>... \
  --checkpoints <file> --plane <id>=<public-key-file>... \
  --tenant <id> --project <id>
```

See [Decide a tool of your own](https://control.guardana.dev/docs/guides/decide-a-tool-of-your-own/).
Cases in [testdata/enforce](https://github.com/guardana/control/tree/main/testdata/enforce)
show the rules clients follow.
