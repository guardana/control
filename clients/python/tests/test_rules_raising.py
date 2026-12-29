"""The rules of a call that no case file holds: a tool's exception that raises as another.

Raising an exception asks its class whether the exception is one of its own,
so a class can answer the tool's raise and give the client's another exception.
"""

from __future__ import annotations

from collections.abc import Callable, Coroutine, Generator

from guardana_control.enforce import (
    Answer,
    BadResult,
    CallBlocked,
    Client,
    NotRecorded,
    NotSent,
    Result,
    ToolRaised,
)
from tests import harness
from tests.harness import ADMIT, COMPLETE
from tests.rules import ARGUMENTS, EXECUTE, admit, complete
from tests.test_rules_nested import Leaving, raising

NOTHING_RAN = Answer("OUTCOME_BLOCK", None, None, False, None, "")


def refused() -> CallBlocked:
    return CallBlocked("the call was blocked", NOTHING_RAN)


def throwing(error: BaseException) -> Callable[[], bool]:
    def then() -> bool:
        raise error

    return then


def turning(
    base: type[BaseException], then: Callable[[], bool], times: int = 1, **members: object
) -> type:
    """A class of base that says so many times that its exceptions are its own, then does then."""
    answers = iter([lambda: True] * times)

    def check(_cls: type, _other: type) -> bool:
        return next(answers, then)()

    kind = type("Kind", (type,), {"__subclasscheck__": check})
    return kind("Lost", (base,), members)  # type: ignore[no-any-return]


def remade(making: BaseException) -> BaseException:
    """An exception whose class, when it is raised again, makes making in its place."""
    made: list[bool] = []

    def new(cls: type[Exception], *given: object) -> BaseException:
        if made:
            return making
        made.append(True)
        return Exception.__new__(cls, *given)

    error: BaseException = turning(Exception, lambda: False, __new__=new)("lost")
    return error


def looping(error: BaseException) -> Generator[None]:
    """A generator that raises error when it is closed."""
    try:
        yield
    finally:
        raise error


async def waiting(error: BaseException) -> None:
    """A coroutine that raises error when it is closed."""

    class Suspended:
        def __await__(self) -> Generator[None]:
            yield

    try:
        await Suspended()
    finally:
        raise error


def returning_started(
    make: Callable[[BaseException], Generator[None] | Coroutine[None, None, None]],
    error: BaseException,
) -> Callable[[], Result | None]:
    """A tool that returns what make gives, run up to where a close raises error."""

    def acting() -> Result | None:
        started = make(error)
        started.send(None)
        return started  # type: ignore[return-value]

    return acting


# The tool's own raise asks the class once. How many handlers above it ask
# again is the interpreter's: each of them on 3.11, none from 3.12 on.
TIMES = range(1, 7)


class Raising(Leaving):
    """The caller is told that the tool ran, whatever raising its exception again would give."""

    def raised_from(self, left: BaseException, error: BaseException) -> ToolRaised:
        """left as a ToolRaised that keeps error, told by its type alone."""
        if type(left) is not ToolRaised:
            self.fail(f"the call raised a {type(left).__name__}")
        self.assertTrue(left.__cause__ is error, "the tool's own exception is lost")
        return left

    def test_an_exception_that_can_raise_as_another_leaves_as_the_calls_own(self) -> None:
        errors = [("a refusal its class makes of it", remade(refused()))]
        for times in TIMES:
            errors += [
                ("a refusal", turning(Exception, throwing(refused()), times)("lost")),
                ("not sent", turning(Exception, throwing(NotSent("no")), times)("lost")),
                ("an interrupt", turning(Exception, throwing(KeyboardInterrupt()), times)("lost")),
                ("not sent for an interrupt", turning(BaseException, throwing(NotSent()), times)()),
            ]
        for name, error in errors:
            with self.subTest(raises=name):
                client = self.serve(admit(EXECUTE), complete(), complete())
                left = self.leaving(client, self.entering(raising(error)))
                own = self.raised_from(left, error)
                self.assertEqual(own.answer, self.ran_unreported)
                self.assertEqual(
                    str(own),
                    "the tool ran and raised Lost, whose class can raise another exception"
                    " in its place",
                )
                self.assertEqual(
                    self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")]
                )

    def outer_left(self, acting: Callable[[], Result | None]) -> BaseException:
        """What an outer call raised whose tool made a call of acting, each completed once."""
        planes = [harness.Receiver([admit(EXECUTE), complete()], goes_on=True) for _ in range(2)]
        for plane in planes:
            self.addCleanup(plane.close)
        outer, inner = (
            Client(plane.socket, "tok", 5.0, clock=lambda: harness.BEFORE) for plane in planes
        )
        effects: list[bytes] = []

        def tool(authorized: bytes) -> Result | None:
            effects.append(authorized)
            return acting()

        def calling(authorized: bytes) -> Result | None:
            return inner.call("inner", authorized, tool).result

        left = self.leaving(outer, calling)
        heard = [[request.path for request in plane.requests()] for plane in planes]
        self.assertEqual((effects, heard), ([ARGUMENTS], [[ADMIT, COMPLETE], [ADMIT, COMPLETE]]))
        return left

    def test_an_exception_that_turns_to_not_sent_leaves_an_outer_call_completed(self) -> None:
        for times in TIMES:
            with self.subTest(times=times):
                lost = turning(Exception, throwing(NotSent("never left")), times)("lost")
                left = self.outer_left(lambda lost=lost: raising(lost)(b""))  # type: ignore[misc]
                made = left.__cause__
                if type(left) is not ToolRaised or made is None:
                    self.fail(f"the outer call raised a {type(left).__name__}")
                own = self.raised_from(made, lost)
                self.assertEqual((left.answer.ran, own.answer.ran), (True, True))

    def test_an_interrupt_raised_as_what_a_tool_returned_is_closed_leaves_it_completed(
        self,
    ) -> None:
        def split(*_asked: object) -> object:
            raise NotSent("never left")

        group = type("Group", (BaseExceptionGroup,), {"split": split})
        for made, start in (("a generator", looping), ("a coroutine", waiting)):
            for error in (SystemExit(3), group("stop", [KeyboardInterrupt()])):
                with self.subTest(returned=made, raises=type(error).__name__):
                    left = self.outer_left(returning_started(start, error))
                    self.assertTrue(left is error, f"the call raised a {type(left).__name__}")

    def test_an_interrupt_that_turns_as_what_a_tool_returned_is_closed_leaves_it_completed(
        self,
    ) -> None:
        for times in TIMES:
            with self.subTest(times=times):
                error = turning(BaseException, throwing(NotSent("never left")), times)("stop")
                left = self.outer_left(returning_started(looping, error))
                made = left.__cause__
                # On 3.11 the handler of the close itself may already see another exception.
                if type(left) is not ToolRaised or not isinstance(made, ToolRaised | BadResult):
                    self.fail(f"the call raised a {type(left).__name__}")
                self.assertEqual((left.answer.ran, made.answer.ran), (True, True))

    def test_an_interrupt_that_can_raise_as_another_does_not_hide_a_failed_record(self) -> None:
        error = turning(BaseException, throwing(NotSent("never left")))("stop")
        failed = complete(b'{"ending":"ENDING_RECORD_FAILED"}')
        client = self.serve(admit(EXECUTE), failed, complete())
        left = self.leaving(client, self.entering(raising(error)))
        if type(left) is not NotRecorded or left.__cause__ is None:
            self.fail(f"the call raised a {type(left).__name__}")
        own = self.raised_from(left.__cause__, error)
        for carried in (left.answer, own.answer):
            self.assertEqual((carried.ran, carried.ending), (True, "ENDING_RECORD_FAILED"))
        self.assertEqual(self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")])

    def test_an_exception_of_a_metaclass_that_leaves_the_question_to_type_raises_again(
        self,
    ) -> None:
        error = type("Kind", (type,), {"note": "its own"})("Named", (ValueError,), {})("lost")
        client = self.serve(admit(EXECUTE), complete())
        self.assertIs(self.leaving(client, self.entering(raising(error))), error)
        self.assertEqual(self.sent(), [self.admitted, self.completed("COMPLETION_STATUS_UNKNOWN")])
