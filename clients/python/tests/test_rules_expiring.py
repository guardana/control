"""The rules of a call that no case file holds: its times, and an execution's expiry."""

from __future__ import annotations

import asyncio
from datetime import UTC, datetime, timedelta, timezone, tzinfo

from guardana_control.enforce import (
    BadResult,
    CallAborted,
    CallRefused,
    Client,
    NotSent,
    Result,
    Status,
)
from tests import harness
from tests.harness import ABORT, RECORDED
from tests.rules import (
    ABORT_NOT_SENT,
    ARGUMENTS,
    EXECUTE,
    OBLIGED,
    PLUS_TWO,
    Rules,
    Zone,
    abort,
    admit,
    complete,
    misreporting,
    result_of,
    returning,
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

    def test_a_clock_set_back_is_seen_across_a_change_of_its_zone(self) -> None:
        # 02:00 to 03:00 comes twice: first at +02:00, then, with fold=1, at +01:00.
        # The readings share one zone object: Python compares such times by the wall.
        zone = Changing()

        def at(minute: int, fold: int) -> datetime:
            return datetime(2026, 10, 25, 2, minute, tzinfo=zone, fold=fold)

        body = expiring(b"2026-10-25T01:45:00Z")
        for name, read, started, runs in (
            ("50 minutes back, later on the wall", at(30, 1), at(40, 0), False),
            ("20 minutes on, earlier on the wall", at(50, 0), at(10, 1), True),
            ("the expiry reached, later on the wall", at(30, 0), at(45, 1), False),
        ):
            with self.subTest(name=name):
                client = self.serve(
                    admit(body),
                    complete() if runs else abort(),
                    clock=scripted(read, started, started),
                )
                if runs:
                    self.assertEqual(client.call("t", ARGUMENTS, succeed).ran, True)
                    self.assertEqual(
                        self.sent()[1],
                        self.completed(
                            "COMPLETION_STATUS_SUCCESS",
                            startedAt="2026-10-25T01:10:00Z",
                            endedAt="2026-10-25T01:10:00Z",
                        ),
                    )
                    continue
                with self.assertRaises(CallAborted):
                    client.call("t", ARGUMENTS, self.entering(succeed))
                self.assertEqual(self.entered, False)
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])


class Changing(tzinfo):
    """A zone in the hour its clocks go back: +02:00, and +01:00 the second time."""

    def utcoffset(self, at: datetime | None) -> timedelta:
        return timedelta(hours=1 if at is not None and at.fold else 2)

    def dst(self, _at: datetime | None) -> timedelta:
        return timedelta(0)

    def tzname(self, _at: datetime | None) -> str:
        return "changing"


class Odd(datetime):
    """A time whose class answers wrongly for each thing it is asked."""

    def utcoffset(self) -> timedelta | None:
        return timedelta(hours=-5) if self.tzinfo is None else None

    def isoformat(self, sep: str = "T", timespec: str = "auto") -> str:
        return "1999-01-01T00:00:00Z"

    def astimezone(self, _zone: tzinfo | None = None) -> Odd:
        return self

    @property
    def hour(self) -> int:
        return 23


class Instants(Rules):
    """A time is taken once, as the instant it names, and sent in the contract's spelling."""

    def test_a_time_is_sent_and_handed_back_as_plain_utc(self) -> None:
        for name, at, sent in (
            ("another offset", datetime(2026, 10, 11, 14, 0, 1, 0, PLUS_TWO), "12:00:01Z"),
            (
                "an offset of seconds",
                datetime(2026, 10, 11, 12, 0, 1, 5000, timezone(timedelta(seconds=-61))),
                "12:01:02.005Z",
            ),
            ("the first of two", datetime(2026, 10, 11, 14, 0, 1, 0, Changing()), "12:00:01Z"),
            ("the second", datetime(2026, 10, 11, 14, 0, 1, 0, Changing(), fold=1), "13:00:01Z"),
            ("a fold in UTC", datetime(2026, 10, 11, 12, 0, 1, 0, UTC, fold=1), "12:00:01Z"),
            ("a subclass", Odd(2026, 10, 11, 12, 0, 1, 0, UTC), "12:00:01Z"),
            ("a subclass elsewhere", Odd(2026, 10, 11, 14, 0, 1, 0, PLUS_TWO), "12:00:01Z"),
        ):
            text = f"2026-10-11T{sent}"
            for member in ("started_at", "ended_at", "the clock"):
                with self.subTest(name=name, member=member):
                    body = expiring(b"2026-10-11T14:00:00Z")
                    if member == "the clock":
                        client = self.serve(admit(body), complete(), clock=scripted(at, at, at))
                        answer = client.call("t", ARGUMENTS, succeed)
                        times = {"startedAt": text, "endedAt": text}
                    else:
                        client = self.serve(admit(body), complete())
                        tool = returning(misreporting(**{member: at}))
                        answer = client.call("t", ARGUMENTS, self.entering(tool))
                        times = {"startedAt" if member == "started_at" else "endedAt": text}
                    self.assertEqual(
                        self.sent()[1], self.completed("COMPLETION_STATUS_SUCCESS", **times)
                    )
                    result = result_of(answer)
                    for kept in (result.started_at, result.ended_at):
                        self.assertIs(type(kept), datetime)
                        self.assertIs(kept.tzinfo if kept else None, UTC)
                        self.assertEqual(kept.fold if kept else None, 0)

    def test_a_time_that_names_no_instant_is_never_sent(self) -> None:
        for name, at in (
            ("naive", datetime(2026, 10, 11, 12, 0, 1)),
            ("naive, of a class that says an offset", Odd(2026, 10, 11, 12, 0, 1)),
            ("of a zone that says none", datetime(2026, 10, 11, 12, 0, 1, 0, Zone(None))),
            ("before the first year", datetime.min.replace(tzinfo=PLUS_TWO)),
            ("past the last year", datetime.max.replace(tzinfo=timezone(timedelta(hours=-2)))),
        ):
            for member in ("started_at", "ended_at"):
                with self.subTest(name=name, member=member):
                    client = self.serve(admit(EXECUTE), complete(), abort())
                    tool = self.entering(returning(misreporting(**{member: at})))
                    with self.assertRaisesRegex(BadResult, f"Result.{member} is not an aware"):
                        client.call("t", ARGUMENTS, tool)
                    self.assertEqual(
                        self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                    )
            with self.subTest(name=name, member="the clock"):
                client = self.serve(admit(EXECUTE), abort(), clock=scripted(at, at, at))
                with self.assertRaisesRegex(TypeError, "the clock must return an aware datetime"):
                    client.call("t", ARGUMENTS, self.untouched)
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])

    def test_a_time_whose_zone_cannot_say_its_offset_is_completed_unknown(self) -> None:
        for says in (NotImplementedError("no offset"), 7200, "+02:00", timedelta(hours=30)):
            for member in ("started_at", "ended_at"):
                with self.subTest(says=says, member=member):
                    client = self.serve(admit(EXECUTE), complete(), abort())
                    at = datetime(2026, 10, 11, 12, 0, 1, tzinfo=Zone(says))
                    tool = self.entering(returning(misreporting(**{member: at})))
                    with self.assertRaisesRegex(BadResult, f"Result.{member}") as raised:
                        client.call("t", ARGUMENTS, tool)
                    self.assertEqual(raised.exception.answer, self.ran_unreported)
                    self.assertEqual(
                        self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                    )

    def test_a_good_time_beside_a_member_that_cannot_be_reported_is_sent_as_given(self) -> None:
        own, text = datetime(2026, 10, 11, 12, 0, 9, tzinfo=UTC), "2026-10-11T12:00:09Z"
        unread = datetime(2026, 10, 11, 12, 0, 1)
        for bad, sent in (
            (misreporting(result_hash="tool output", started_at=own), {"startedAt": text}),
            (misreporting(result_hash="tool output", ended_at=own), {"endedAt": text}),
            (
                misreporting(side_effect_confirmation="x" * 1025, started_at=own, ended_at=own),
                {"startedAt": text, "endedAt": text},
            ),
            (misreporting(started_at=own, ended_at=unread), {"startedAt": text}),
            (misreporting(started_at=unread, ended_at=own), {"endedAt": text}),
        ):
            with self.subTest(bad=bad):
                client = self.serve(admit(EXECUTE), complete(), abort())
                with self.assertRaises(BadResult) as raised:
                    client.call("t", ARGUMENTS, self.entering(returning(bad)))
                self.assertEqual(raised.exception.answer, self.ran_unreported)
                unknown = self.completed("COMPLETION_STATUS_UNKNOWN", **sent)
                self.assertEqual(self.sent(), [self.admitted, unknown])

    def test_a_zone_that_stops_saying_its_offset_still_gets_the_one_complete(self) -> None:
        reported: list[str] = []
        for times in range(8):
            with self.subTest(times=times):
                client = self.serve(admit(EXECUTE), complete(), complete())
                zone = Zone(RuntimeError("no offset any more"), times)
                result = Result(
                    Status.SUCCESS, started_at=datetime(2026, 10, 11, 12, 0, 1, 0, zone)
                )
                try:
                    answer = client.call("t", ARGUMENTS, self.entering(returning(result)))
                    want = self.completed(
                        "COMPLETION_STATUS_SUCCESS", startedAt="2026-10-11T12:00:01Z"
                    )
                    reported.append("its own")
                except BadResult as bad:
                    answer = bad.answer
                    want = self.completed("COMPLETION_STATUS_UNKNOWN")
                    reported.append("unknown")
                self.assertEqual(self.sent(), [self.admitted, want])
                self.assertEqual((answer.ran, answer.ending), (True, "ENDING_RECORDED"))
        # The zone is asked once, so one answer is enough.
        self.assertEqual(reported, ["unknown", *["its own"] * 7])

    def test_the_end_of_a_run_is_its_start_when_the_clock_fails_after_the_tool(self) -> None:
        self.receiver = harness.Receiver([admit(EXECUTE), complete()])
        self.addCleanup(self.receiver.close)
        readings = iter((harness.BEFORE, harness.BEFORE))
        client = Client(self.receiver.socket, "tok", 5.0, clock=lambda: next(readings))
        answer = client.call("t", ARGUMENTS, succeed)
        self.assertEqual(
            answer.result, Result(Status.SUCCESS, None, harness.BEFORE, harness.BEFORE)
        )
        sent = harness.as_object(self.sent()[1][1], "the complete")
        self.assertEqual(
            (sent["startedAt"], sent["endedAt"]), (harness.BEFORE_TEXT, harness.BEFORE_TEXT)
        )

    def test_the_default_clock_reads_now_in_utc(self) -> None:
        far = EXECUTE.replace(b"2026-10-11T12:05:00Z", b"9999-12-31T23:59:59Z")
        self.receiver = harness.Receiver([admit(far), complete()])
        self.addCleanup(self.receiver.close)
        before = datetime.now(UTC)
        answer = Client(self.receiver.socket, "tok", 5.0).call("t", ARGUMENTS, succeed)
        after = datetime.now(UTC)
        started, ended = result_of(answer).started_at, result_of(answer).ended_at
        if started is None or ended is None:
            self.fail("the answer's result carries no times")
        self.assertEqual(started.utcoffset(), timedelta(0))
        self.assertTrue(before <= started <= ended <= after)

    def test_not_sent_aborts_without_reading_the_clock_again(self) -> None:
        self.receiver = harness.Receiver([admit(EXECUTE), abort(), complete()])
        self.addCleanup(self.receiver.close)
        readings: list[datetime] = []
        said = NotSent("dialling")

        def clock() -> datetime:
            readings.append(harness.BEFORE)
            return harness.BEFORE

        def tool(_authorized: bytes) -> Result:
            raise said

        client = Client(self.receiver.socket, "tok", 5.0, clock=clock)
        with self.assertRaises(CallAborted) as raised:
            client.call("t", ARGUMENTS, tool)
        self.assertIs(raised.exception.__cause__, said)
        # With the answer and before the tool; none after it.
        self.assertEqual(readings, [harness.BEFORE] * 2)
        self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])
