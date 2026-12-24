"""The rules of a call that no case file holds: an execution whose expiry is reached."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime, timedelta

from guardana_control.enforce import CallAborted, CallRefused, NotSent, Result
from tests.harness import ABORT, RECORDED
from tests.rules import (
    ABORT_NOT_SENT,
    ARGUMENTS,
    EXECUTE,
    OBLIGED,
    PLUS_TWO,
    Rules,
    abort,
    admit,
    complete,
    scripted,
    succeed,
)

EXPIRY = datetime(2026, 10, 11, 12, 5, tzinfo=UTC)
LAST = EXPIRY - timedelta(microseconds=1)
UNKNOWN = b'{"code":"ERROR_CODE_HANDLE_UNKNOWN","message":"no open execution"}'


def expiring(at: bytes) -> bytes:
    return EXECUTE.replace(b"2026-10-11T12:05:00Z", at)


class Expiring(Rules):
    """Nothing starts at or past the expiry, and the handle is given up once."""

    def test_the_tool_starts_only_before_the_expiry(self) -> None:
        for name, body, readings, runs in (
            ("the last microsecond", EXECUTE, (LAST, LAST, LAST), True),
            ("the expiry itself", EXECUTE, (EXPIRY,), False),
            ("the expiry itself in another zone", EXECUTE, (EXPIRY.astimezone(PLUS_TWO),), False),
            ("an hour past the expiry", EXECUTE, (EXPIRY + timedelta(hours=1),), False),
            ("it passes after the answer is read", EXECUTE, (LAST, EXPIRY), False),
            (
                "the clock goes back after the answer is read",
                EXECUTE,
                (LAST, LAST - timedelta(microseconds=1), LAST),
                False,
            ),
            # Digits past the microsecond are dropped, so the expiry is early and never late.
            (
                "within its microsecond",
                expiring(b"2026-10-11T12:05:00.000000999Z"),
                (EXPIRY,),
                False,
            ),
            ("a microsecond on", expiring(b"2026-10-11T12:05:00.000001Z"), (EXPIRY,) * 3, True),
        ):
            with self.subTest(name=name):
                client = self.serve(
                    admit(body), complete() if runs else abort(), clock=scripted(*readings)
                )
                if runs:
                    self.assertEqual(client.call("t", ARGUMENTS, succeed).ran, True)
                    self.assertEqual(len(self.sent()), 2)
                    continue
                with self.assertRaises(CallAborted) as raised:
                    client.call("t", ARGUMENTS, self.untouched)
                self.assertEqual(
                    (raised.exception.cause, raised.exception.answer.ran, self.entered),
                    ("ABORT_CAUSE_NOT_SENT", False, False),
                )
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])

    def test_the_caller_is_not_read_again_once_the_execution_has_expired(self) -> None:
        answers = iter((False, True))
        client = self.serve(admit(EXECUTE), abort(), clock=lambda: EXPIRY)
        with self.assertRaises(CallAborted):
            client.call("t", ARGUMENTS, self.untouched, gone=lambda: next(answers))
        self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])
        self.assertEqual(next(answers), True, "the caller was read again")

    def test_the_expiry_is_read_after_the_caller(self) -> None:
        now = [LAST]

        def gone() -> bool:
            if self.receiver.requests():
                now[0] = EXPIRY
            return False

        client = self.serve(admit(EXECUTE), abort(), clock=lambda: now[0])
        with self.assertRaises(CallAborted):
            client.call("t", ARGUMENTS, self.untouched, gone=gone)
        self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])

    def test_an_obligation_and_missing_bytes_outrank_the_expiry(self) -> None:
        for body, cause in (
            (OBLIGED, "ABORT_CAUSE_OBLIGATION"),
            (
                EXECUTE.replace(b',"authorizedArguments":"eyJhIjoxfQ=="', b""),
                "ABORT_CAUSE_ARGUMENTS_DIFFER",
            ),
        ):
            with self.subTest(cause=cause):
                client = self.serve(admit(body), abort(UNKNOWN, 404), clock=lambda: EXPIRY)
                with self.assertRaises(CallAborted) as raised:
                    client.call("t", ARGUMENTS, self.untouched)
                self.assertEqual(
                    (raised.exception.cause, raised.exception.__cause__), (cause, None)
                )
                self.assertEqual(
                    self.sent(), [self.admitted, (ABORT, {"handle": "h-1", "cause": cause})]
                )

    def test_only_an_expired_execution_ends_at_an_unknown_handle(self) -> None:
        spent = b'{"code":"ERROR_CODE_HANDLE_SPENT","ending":"ENDING_ABANDONED"}'
        down = b'{"code":"ERROR_CODE_UNAVAILABLE"}'
        said = NotSent("dialling")

        def unsent(_authorized: bytes) -> Result:
            raise said

        late, started = (EXPIRY, EXPIRY), (LAST, LAST)
        for name, readings, answer, refused, ending in (
            ("unknown", late, abort(UNKNOWN, 404), 0, ""),
            ("unknown, not sent", (*started, EXPIRY), abort(UNKNOWN, 404), 0, ""),
            ("unknown before", (*started, LAST), abort(UNKNOWN, 404), 404, ""),
            ("unknown, no clock", (*started, OSError("broke")), abort(UNKNOWN, 404), 404, ""),
            ("spent", late, abort(spent, 409), 409, "ENDING_ABANDONED"),
            ("unavailable", late, abort(down, 503), 503, ""),
            ("recorded", late, abort(RECORDED), 0, "ENDING_RECORDED"),
        ):
            with self.subTest(name=name):
                client = self.serve(admit(EXECUTE), answer, abort(), clock=scripted(*readings))
                with self.assertRaises(CallAborted) as raised:
                    client.call("t", ARGUMENTS, unsent)
                aborted, cause = raised.exception, raised.exception.__cause__
                self.assertEqual(cause.status if isinstance(cause, CallRefused) else 0, refused)
                if not refused:
                    self.assertIs(cause, said if len(readings) > len(late) else None)
                self.assertEqual((aborted.answer.ran, aborted.answer.ending), (False, ending))
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])

    def test_an_interrupt_in_the_clock_before_the_tool_aborts_and_is_raised_again(self) -> None:
        interrupts: tuple[BaseException, ...] = (
            KeyboardInterrupt(),
            asyncio.CancelledError(),
            RuntimeError("the clock broke"),
        )
        for interrupt in interrupts:
            with self.subTest(interrupt=interrupt):
                client = self.serve(
                    admit(EXECUTE), abort(UNKNOWN, 404), clock=scripted(LAST, interrupt)
                )
                with self.assertRaises(type(interrupt)) as raised:
                    client.call("t", ARGUMENTS, self.untouched)
                self.assertIs(raised.exception, interrupt)
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])
