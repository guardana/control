"""The rules of a call that no case file holds: a tool that makes a governed call of its own.

And one whose exceptions and results answer, with code of their own, what they are.
"""

from __future__ import annotations

import subprocess
import sys
from collections.abc import Callable
from datetime import datetime
from pathlib import Path

from guardana_control.enforce import (
    BadResult,
    CallAborted,
    CallBlocked,
    CallPending,
    Client,
    EnforceError,
    NotRecorded,
    NotSent,
    Result,
    Status,
    ToolRaised,
)
from tests import harness
from tests.harness import ABORT, ADMIT, COMPLETE
from tests.rules import (
    ABORT_NOT_SENT,
    ARGUMENTS,
    EXECUTE,
    INNER_BLOCK,
    INNER_EXECUTE,
    INNER_PENDING,
    PLUS_TWO,
    Rules,
    abort,
    admit,
    complete,
    misreporting,
    result_of,
    returning,
)

PROJECT = Path(__file__).resolve().parents[1]
HASH = "sha256:" + "0123456789abcdef" * 4


def dialling(_authorized: bytes) -> Result:
    raise NotSent("dialling")


class Leaving(Rules):
    """What a call raised, whatever that is."""

    def leaving(self, client: Client, tool: Callable[[bytes], Result | None]) -> BaseException:
        """What a call raised, of whatever kind."""
        try:
            client.call("t", ARGUMENTS, tool)
        except BaseException as left:
            return left
        self.fail("the call returned")


class Nested(Leaving):
    """A tool that makes a governed call of its own, and what then leaves the outer call."""

    inner_admitted = (ADMIT, {"tool": "inner", "arguments": "eyJhIjoxfQ=="})
    inner_aborted = (ABORT, {"handle": "h-2", "cause": "ABORT_CAUSE_NOT_SENT"})
    # The inner tool is entered after the outer one, so the clock reads the later time twice.
    inner_completed = (
        COMPLETE,
        {
            "handle": "h-2",
            "sentArguments": "eyJhIjoxfQ==",
            "status": "COMPLETION_STATUS_UNKNOWN",
            "startedAt": harness.AFTER_TEXT,
            "endedAt": harness.AFTER_TEXT,
        },
    )

    def calling(
        self, client: Client, inner: Callable[[bytes], Result | None]
    ) -> Callable[[bytes], Result | None]:
        """A tool that is entered and then calls inner through the same client."""

        def tool(_authorized: bytes) -> Result:
            self.entered = True
            client.call("inner", ARGUMENTS, inner)
            return Result(Status.SUCCESS)

        return tool

    def test_an_exception_of_a_call_the_tool_made_leaves_as_the_outer_calls_own(self) -> None:
        for name, script, inner, cause, inner_ran, between in (
            ("blocked", (admit(INNER_BLOCK),), None, CallBlocked, False, ()),
            ("pending", (admit(INNER_PENDING),), None, CallPending, False, ()),
            (
                "aborted as not sent",
                (admit(INNER_EXECUTE), abort()),
                dialling,
                CallAborted,
                False,
                (self.inner_aborted,),
            ),
            (
                "a wrong return",
                (admit(INNER_EXECUTE), complete()),
                returning({"a": 1}),
                BadResult,
                True,
                (self.inner_completed,),
            ),
        ):
            with self.subTest(inner=name):
                client = self.serve(admit(EXECUTE), *script, complete())
                reached: list[bytes] = []
                with self.assertRaises(EnforceError) as raised:
                    client.call("t", ARGUMENTS, self.calling(client, inner or reached.append))
                left, made = raised.exception, raised.exception.__cause__
                self.assertIs(type(left), ToolRaised)
                self.assertEqual(left.answer, self.ran_unreported)
                if not isinstance(made, EnforceError):
                    self.fail(f"the outer call's exception was raised from {made!r}")
                self.assertIs(type(made), cause)
                self.assertEqual(made.answer.ran, inner_ran)
                self.assertEqual((self.entered, reached), (True, []))
                self.assertEqual(
                    self.sent(),
                    [
                        self.admitted,
                        self.inner_admitted,
                        *between,
                        self.completed("COMPLETION_STATUS_UNKNOWN"),
                    ],
                )

    def test_an_outer_complete_that_did_not_land_is_raised_from_the_outer_calls_own(self) -> None:
        client = self.serve(
            admit(EXECUTE),
            admit(INNER_BLOCK),
            complete(b'{"ending":"ENDING_RECORD_FAILED"}'),
            complete(),
        )
        reached: list[bytes] = []
        with self.assertRaises(NotRecorded) as raised:
            client.call("t", ARGUMENTS, self.calling(client, reached.append))
        failure, own = raised.exception, raised.exception.__cause__
        if not isinstance(own, EnforceError):
            self.fail(f"the failure was raised from {own!r}")
        self.assertIs(type(own), ToolRaised)
        for carried in (failure.answer, own.answer):
            self.assertEqual(
                (carried.ran, carried.result, carried.ending), (True, None, "ENDING_RECORD_FAILED")
            )
        self.assertIs(type(own.__cause__), CallBlocked)
        self.assertEqual(reached, [])
        self.assertEqual(
            self.sent(),
            [self.admitted, self.inner_admitted, self.completed("COMPLETION_STATUS_UNKNOWN")],
        )

    def grouping(
        self, client: Client, group: Callable[[EnforceError], BaseException]
    ) -> Callable[[bytes], Result | None]:
        """A tool that is entered, makes a blocked call, and raises what group makes of it."""

        def tool(_authorized: bytes) -> Result:
            self.entered = True
            try:
                client.call("inner", ARGUMENTS, self.untouched)
            except CallBlocked as blocked:
                raise group(blocked) from None
            return Result(Status.SUCCESS)

        return tool

    GROUPS: tuple[tuple[str, Callable[[EnforceError], BaseException]], ...] = (
        ("a group of exceptions", lambda made: ExceptionGroup("calls", [made])),
        (
            "a group made as a base group",
            lambda made: BaseExceptionGroup("calls", [made, ValueError("lost")]),
        ),
        (
            "a group within a group",
            lambda made: ExceptionGroup(
                "calls", [ValueError("lost"), ExceptionGroup("more", [made])]
            ),
        ),
    )

    def test_a_group_holding_an_exception_of_a_call_leaves_as_the_outer_calls_own(self) -> None:
        for name, group in self.GROUPS:
            with self.subTest(group=name):
                client = self.serve(admit(EXECUTE), admit(INNER_BLOCK), complete())
                left = self.leaving(client, self.grouping(client, group))
                if not isinstance(left, EnforceError):
                    self.fail(f"the call raised {left!r}")
                self.assertIs(type(left), ToolRaised)
                self.assertEqual(left.answer, self.ran_unreported)
                made = left.__cause__
                if not isinstance(made, BaseExceptionGroup):
                    self.fail(f"the outer call's exception was raised from {made!r}")
                self.assertEqual(made.message, "calls")
                self.assertEqual(
                    self.sent(),
                    [
                        self.admitted,
                        self.inner_admitted,
                        self.completed("COMPLETION_STATUS_UNKNOWN"),
                    ],
                )

    def test_a_group_over_a_complete_that_did_not_land_is_raised_from_the_outer_calls_own(
        self,
    ) -> None:
        for name, group in self.GROUPS:
            with self.subTest(group=name):
                client = self.serve(
                    admit(EXECUTE),
                    admit(INNER_BLOCK),
                    complete(b'{"ending":"ENDING_RECORD_FAILED"}'),
                    complete(),
                )
                failure = self.leaving(client, self.grouping(client, group))
                if not isinstance(failure, EnforceError):
                    self.fail(f"the call raised {failure!r}")
                own = failure.__cause__
                if not isinstance(own, EnforceError):
                    self.fail(f"the failure was raised from {own!r}")
                self.assertEqual((type(failure), type(own)), (NotRecorded, ToolRaised))
                for carried in (failure.answer, own.answer):
                    self.assertEqual(
                        (carried.ran, carried.result, carried.ending),
                        (True, None, "ENDING_RECORD_FAILED"),
                    )
                self.assertIsInstance(own.__cause__, BaseExceptionGroup)
                self.assertEqual(
                    self.sent(),
                    [
                        self.admitted,
                        self.inner_admitted,
                        self.completed("COMPLETION_STATUS_UNKNOWN"),
                    ],
                )

    def test_a_group_that_holds_an_interrupt_leaves_as_raised(self) -> None:
        for name, closing in (
            ("a complete that landed", complete()),
            ("a complete that did not", complete(b'{"ending":"ENDING_RECORD_FAILED"}')),
        ):
            with self.subTest(closing=name):
                client = self.serve(admit(EXECUTE), admit(INNER_BLOCK), closing, complete())
                left = self.leaving(
                    client,
                    self.grouping(
                        client,
                        lambda made: BaseExceptionGroup("calls", [made, KeyboardInterrupt()]),
                    ),
                )
                if isinstance(left, Exception) or not isinstance(left, BaseExceptionGroup):
                    self.fail(f"the call raised {left!r}")
                self.assertEqual(
                    [type(held) for held in left.exceptions], [CallBlocked, KeyboardInterrupt]
                )
                self.assertEqual(
                    self.sent(),
                    [
                        self.admitted,
                        self.inner_admitted,
                        self.completed("COMPLETION_STATUS_UNKNOWN"),
                    ],
                )

    def test_a_group_holding_no_exception_of_this_module_leaves_unchanged(self) -> None:
        for error in (
            ExceptionGroup("calls", [ValueError("lost")]),
            ExceptionGroup("calls", [ExceptionGroup("more", [TimeoutError("waiting")])]),
            BaseExceptionGroup("calls", [ValueError("lost"), KeyboardInterrupt()]),
        ):
            with self.subTest(error=error):
                client = self.serve(admit(EXECUTE), complete())

                def tool(_authorized: bytes, error: BaseException = error) -> Result:
                    self.entered = True
                    raise error

                self.assertIs(self.leaving(client, tool), error)
                self.assertEqual(
                    self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                )

    def test_a_group_nested_past_the_bound_leaves_as_the_outer_calls_own(self) -> None:
        for levels, named in ((64, ""), (65, "ExceptionGroup, a group nested more than 64 levels")):
            with self.subTest(levels=levels):
                error: ExceptionGroup[Exception] = ExceptionGroup("calls", [ValueError("lost")])
                for _ in range(levels):
                    error = ExceptionGroup("calls", [error])
                client = self.serve(admit(EXECUTE), complete())
                left = self.leaving(client, self.entering(raising(error)))
                if named:
                    if not isinstance(left, ToolRaised):
                        self.fail(f"the call raised a {type(left).__name__}")
                    self.assertIn(named, str(left))
                    self.assertEqual(left.answer, self.ran_unreported)
                    left = left.__cause__ or left
                self.assertTrue(left is error, "the tool's own group is lost")
                self.assertEqual(
                    self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                )

    def test_a_group_nested_as_two_of_itself_ends_at_once(self) -> None:
        # In a process of its own: a walk of every path would neither end nor yield to a timer.
        code = (
            f"import sys; sys.path += {[str(PROJECT / 'src'), str(PROJECT)]!r}\n"
            "from tests.test_rules_nested import call_on_a_twofold_group\n"
            "call_on_a_twofold_group()\n"
        )
        done = subprocess.run(  # noqa: S603
            [sys.executable, "-I", "-B", "-c", code],
            capture_output=True,
            text=True,
            timeout=20,
            check=False,
        )
        self.assertEqual(
            (done.stdout, done.stderr), ("ExceptionGroup, as raised: True, requests: 2\n", "")
        )


def raising(error: BaseException) -> Callable[[bytes], Result | None]:
    def tool(_authorized: bytes) -> Result | None:
        raise error

    return tool


def call_on_a_twofold_group() -> None:
    """Prints what a call raises over a group nested 64 times as two of itself."""
    group: ExceptionGroup[Exception] = ExceptionGroup("calls", [ValueError("lost")])
    for _ in range(64):
        group = ExceptionGroup("calls", [group, group])
    receiver = harness.Receiver([admit(EXECUTE), complete()])
    client = Client(receiver.socket, "tok", 5.0, clock=lambda: harness.BEFORE)
    try:
        client.call("t", ARGUMENTS, raising(group))
    except Exception as left:
        same, requests = left is group, len(receiver.requests())
        print(f"{type(left).__name__}, as raised: {same}, requests: {requests}")
    finally:
        receiver.close()


def saying(kind: object) -> dict[str, object]:
    """Members of a class whose instances say they are of kind, or raise it when asked."""

    def says(_self: object) -> object:
        if isinstance(kind, Exception):
            raise kind
        return kind

    return {"__class__": property(says)}


# What an object or its class may answer of itself, and an answer that is no error.
ANSWERS: dict[str, object] = {
    "__class__": NotSent,
    "__eq__": True,
    "__hash__": 1,
    "__bool__": False,
    "__str__": "x",
    "__repr__": "x",
    "__instancecheck__": True,
    "__subclasscheck__": True,
}


def counting(base: type, calls: list[str], *more: str) -> type:
    """A subclass of base that notes in calls each question put to it or its class."""

    def hook(name: str) -> Callable[..., object]:
        def asked(*_given: object) -> object:
            calls.append(name)
            return ANSWERS.get(name)

        return asked

    methods = {name: hook(name) for name in ANSWERS if name != "__class__"}
    kind = type("Kind", (type,), methods | {"__name__": property(hook("__name__"))})
    asked = {name: property(hook(name)) for name in ("__class__", *more)}
    # A class may be named by a string of the tool's own, which formats itself.
    name = type("Name", (str,), {n: hook(n) for n in ("__format__", "__str__")})("Counting")
    made = kind(name, (base,), methods | asked)
    calls.clear()
    return made  # type: ignore[no-any-return]


class Unasked(Leaving):
    """What a tool raised or returned is told by its type; no code of its own says what it is."""

    def test_an_exception_whose_class_cannot_be_asked_is_completed(self) -> None:
        unnamed = type("Unnamed", (Exception,), saying(RuntimeError("no class")))
        client = self.serve(admit(EXECUTE), complete(), abort())
        error = unnamed("lost")
        self.assertTrue(
            self.leaving(client, self.entering(raising(error))) is error,
            "the tool's own exception is lost",
        )
        self.assertEqual(self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")])

    def test_an_exception_that_says_it_is_not_sent_is_completed(self) -> None:
        liar = type("Liar", (Exception,), saying(NotSent))
        client = self.serve(admit(EXECUTE), complete(), abort())
        error = liar("lost")
        self.assertTrue(
            self.leaving(client, self.entering(raising(error))) is error,
            "the tool's own exception is lost",
        )
        self.assertEqual(self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")])

    def test_an_interrupt_that_says_it_is_an_exception_leaves_over_a_failed_record(self) -> None:
        interrupt = type("Interrupt", (BaseException,), saying(ValueError))("stop")
        read = type("Unread", (Result,), {"value": property(raising(interrupt), lambda *_: None)})
        for where, tool in (("raised", raising(interrupt)), ("read", returning(read()))):
            with self.subTest(where=where):
                client = self.serve(admit(EXECUTE), complete(b'{"ending":"ENDING_UNRECORDED"}'))
                left = self.leaving(client, tool)
                self.assertTrue(left is interrupt, "the interrupt is lost")

    def test_a_not_sent_error_that_says_it_is_another_still_aborts(self) -> None:
        for says in (ValueError, RuntimeError("no class")):
            with self.subTest(says=says):
                said = type("Unreachable", (NotSent,), saying(says))("dialling")
                client = self.serve(admit(EXECUTE), abort(), complete())
                aborted = self.leaving(client, self.entering(raising(said)))
                self.assertIs(type(aborted), CallAborted)
                self.assertTrue(aborted.__cause__ is said, "what the tool said is lost")
                self.assertEqual(self.sent(), [self.admitted, (ABORT, ABORT_NOT_SENT)])

    def test_a_group_whose_own_methods_raise_is_read_past_them(self) -> None:
        def refuse(*_given: object) -> object:
            raise RuntimeError("asked")

        body = dict.fromkeys(("subgroup", "split", "derive"), refuse)
        broken = type("Broken", (ExceptionGroup,), body | {"exceptions": property(refuse)})
        blocked = CallBlocked("the call was blocked", self.ran_unreported)
        for held, wrapped in ((ValueError("lost"), False), (blocked, True)):
            with self.subTest(held=type(held).__name__):
                error = broken("calls", [held])
                client = self.serve(admit(EXECUTE), complete())
                left = self.leaving(client, self.entering(raising(error)))
                if wrapped:
                    self.assertIs(type(left), ToolRaised)
                    self.assertEqual(str(left), "the tool ran and raised Broken")
                    left = left.__cause__ or left
                self.assertTrue(left is error, "the tool's own group is lost")
                self.assertEqual(
                    self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                )

    def test_what_a_tool_raises_is_asked_nothing(self) -> None:
        methods = ("exceptions", "subgroup", "split", "derive")
        blocked = CallBlocked("the call was blocked", self.ran_unreported)
        for base, given in (
            (Exception, ("lost",)),
            (ExceptionGroup, ("calls", [ValueError("lost")])),
            (ExceptionGroup, ("calls", [blocked])),
            (CallBlocked, ("the call was blocked", self.ran_unreported)),
            (NotSent, ("dialling",)),
            (KeyboardInterrupt, ()),
        ):
            with self.subTest(base=base.__name__, given=given):
                calls: list[str] = []
                more = methods if base is ExceptionGroup else ()
                error = counting(base, calls, *more)(*given)
                calls.clear()
                try:
                    raise error
                except BaseException:
                    # Raising is the interpreter's: it asks the class of the raised object itself.
                    native = list(calls)
                calls.clear()
                client = self.serve(
                    admit(EXECUTE), abort() if base is NotSent else complete(), complete()
                )
                left = self.leaving(client, self.entering(raising(error)))
                asked = list(calls)
                # The tool raises it once, and the call never raises it again itself.
                self.assertEqual(asked, native)
                self.assertTrue(left.__cause__ is error, "the tool's own exception is lost")

    def test_what_a_tool_returns_is_asked_nothing(self) -> None:
        calls: list[str] = []
        text = counting(str, calls, "encode", "__len__")
        time = counting(datetime, calls, "utcoffset", "astimezone", "isoformat", "tzinfo", "year")
        value = counting(object, calls)()
        reported = counting(Result, calls)(
            text("COMPLETION_STATUS_SUCCESS"),
            value,
            time(2026, 10, 11, 14, 0, 1, 0, PLUS_TWO),
            time(2026, 10, 11, 14, 0, 2, 0, PLUS_TWO),
            text(HASH),
            text("r-1"),
        )
        calls.clear()
        client = self.serve(admit(EXECUTE), complete())
        answer = client.call("t", ARGUMENTS, self.entering(returning(reported)))
        asked = list(calls)
        self.assertEqual(asked, [])
        result = result_of(answer)
        self.assertTrue(result.value is value, "the value is lost")
        told = (
            result.status,
            result.started_at,
            result.result_hash,
            result.side_effect_confirmation,
        )
        self.assertEqual([type(one) for one in told], [str, datetime, str, str])
        self.assertEqual(
            self.sent()[1],
            self.completed(
                "COMPLETION_STATUS_SUCCESS",
                startedAt="2026-10-11T12:00:01Z",
                endedAt="2026-10-11T12:00:02Z",
                resultHash=HASH,
                sideEffectConfirmation="r-1",
            ),
        )

    def test_what_a_tool_wrongly_returns_is_asked_nothing(self) -> None:
        calls: list[str] = []
        thing = counting(object, calls, "status", "close")()
        for returned, says in (
            (thing, "the tool returned Counting, not a Result or None"),
            (misreporting(started_at=thing), "Result.started_at is not an aware datetime"),
            (misreporting(result_hash=thing), "Result.result_hash is not a string"),
        ):
            with self.subTest(says=says):
                calls.clear()
                client = self.serve(admit(EXECUTE), complete())
                try:
                    client.call("t", ARGUMENTS, self.entering(returning(returned)))
                    self.fail("the call returned")
                except BadResult as bad:
                    asked, text = list(calls), str(bad)
                self.assertEqual(asked, [])
                self.assertIn(says, text)
                self.assertEqual(
                    self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                )
