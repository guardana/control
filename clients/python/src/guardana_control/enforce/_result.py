"""Takes what a tool returned or raised as plain values.

A tool's object is told by its real type, never by isinstance, which believes
an object's own __class__. Of the tool's code only the members of its Result
and the zones of its times are run, each once.
"""

from __future__ import annotations

import re
from dataclasses import replace
from datetime import UTC, datetime
from typing import Final, TypeGuard, TypeVar

from ._ops import Report
from ._types import EnforceError, Result, Status

_T = TypeVar("_T")

_RESULT_HASH: Final = re.compile(r"(sha256:[0-9a-f]{64})?")
# The receiver's bound on a confirmation.
_CONFIRMATION_BYTES: Final = 1024
_DECLARED: Final = (
    Status.SUCCESS,
    Status.FAILURE,
    Status.TIMEOUT,
    Status.CANCELLED,
    Status.UNKNOWN,
)
# How many groups deep, below the one raised, an exception is looked for.
_GROUP_LEVELS: Final = 64

# Read through the built-in types, so that no override of a tool's class runs.
_TYPE_NAME: Final = type.__dict__["__name__"]
_TYPE_MRO: Final = type.__dict__["__mro__"]
_TYPE_DICT: Final = type.__dict__["__dict__"]
_HELD: Final = BaseExceptionGroup.__dict__["exceptions"]


class _UnfitError(Exception):
    """A member that cannot be reported; the text says which and why."""


def is_a(value: object, kind: type[_T]) -> TypeGuard[_T]:
    """Whether value's real type is kind or a subclass of it."""
    return issubclass(type(value), kind)


def type_name(value: object) -> str:
    """The name of value's real type."""
    return str.__str__(_TYPE_NAME.__get__(type(value)))


def plain_text(value: object) -> str | None:
    """value as a plain string, or None when it is none that UTF-8 can carry."""
    if not is_a(value, str):
        return None
    text = str.__str__(value)
    try:
        text.encode("utf-8")
    except UnicodeEncodeError:
        return None
    return text


def instant(at: object) -> datetime | None:
    """at as a plain datetime in UTC, or None when it names no instant."""
    if not is_a(at, datetime):
        return None
    local = datetime.combine(datetime.date(at), datetime.timetz(at))
    try:
        offset = local.utcoffset()
        if offset is None:
            return None
        return (local.replace(tzinfo=None) - offset).replace(tzinfo=UTC)
    except Exception:
        return None


def _text(name: str, value: object) -> str:
    text = plain_text(value)
    if text is None:
        raise _UnfitError(f"the tool's Result.{name} is not a string that UTF-8 can carry")
    return text


def _hash(value: object) -> str:
    text = _text("result_hash", value)
    if not _RESULT_HASH.fullmatch(text):
        raise _UnfitError(
            "the tool's Result.result_hash is not empty or sha256: and 64 lower-case hex digits"
        )
    return text


def _confirmation(value: object) -> str:
    text = _text("side_effect_confirmation", value)
    if len(text.encode("utf-8")) > _CONFIRMATION_BYTES:
        raise _UnfitError(
            f"the tool's Result.side_effect_confirmation is over {_CONFIRMATION_BYTES} bytes"
        )
    return text


def told(returned: object, started: datetime, ended: datetime) -> tuple[Result | None, Report, str]:
    """What the tool returned as a plain Result, what a complete says of it, and why it is none.

    Every member is read once, before any is judged, so what is judged is what
    is sent. A member that raises when it is read raises here. One that cannot
    be reported leaves no Result and a report of UNKNOWN, with neither the hash
    nor the confirmation, and the given time in place of a bad one alone.
    """
    report = Report(Status.UNKNOWN, started, ended)
    if returned is None:
        returned = Result()
    if not is_a(returned, Result):
        return None, report, f"the tool returned {type_name(returned)}, not a Result or None"
    status, value = returned.status, returned.value
    own_start, own_end = returned.started_at, returned.ended_at
    result_hash, confirmation = returned.result_hash, returned.side_effect_confirmation
    start = started if own_start is None else instant(own_start)
    end = ended if own_end is None else instant(own_end)
    report = Report(Status.UNKNOWN, start or started, end or ended)
    try:
        result_hash, confirmation = _hash(result_hash), _confirmation(confirmation)
        for name, at in (("started_at", start), ("ended_at", end)):
            if at is None:
                raise _UnfitError(f"the tool's Result.{name} is not an aware datetime")
    except _UnfitError as unfit:
        return None, report, str(unfit)
    reported = Status.UNKNOWN
    if is_a(status, str):
        status = str.__str__(status)
        if status in _DECLARED:
            reported = status
    report = replace(
        report,
        status=reported,
        result_hash=result_hash,
        side_effect_confirmation=confirmation,
    )
    result = Result(status, value, report.started_at, report.ended_at, result_hash, confirmation)
    return result, report, ""


def _raises_as_itself(fault: BaseException) -> bool:
    """Whether raising fault, and catching it anywhere above, runs no code of its class.

    Python asks the class whether the exception is one of its own, on 3.11 at
    every handler on the way. A __subclasscheck__ other than type's can answer
    by raising another exception, or have one made, which then takes its place.
    """
    for kind in _TYPE_MRO.__get__(type(type(fault))):
        if "__subclasscheck__" in _TYPE_DICT.__get__(kind):
            return kind is type
    return False


def carried(fault: BaseException) -> str:
    """The name of fault when it is, may hold or may become an exception of this module, or nothing.

    A group nested past the bound is not looked through, so it may hold one. A
    group that holds an interrupt is one, and is not looked through either.
    """
    name = type_name(fault)
    if not _raises_as_itself(fault):
        return f"{name}, whose class can raise another exception in its place"
    if not is_a(fault, Exception):
        return ""
    seen: set[int] = set()
    level: list[BaseException] = [fault]
    depth = 0
    while level:
        below: list[BaseException] = []
        for held in level:
            if is_a(held, EnforceError):
                return name
            # A group met again is not opened again: the paths to it can double at each level.
            if not is_a(held, BaseExceptionGroup) or id(held) in seen:
                continue
            if depth > _GROUP_LEVELS:
                return f"{name}, a group nested more than {_GROUP_LEVELS} levels deep"
            seen.add(id(held))
            below += _HELD.__get__(held)
        level, depth = below, depth + 1
    return ""
