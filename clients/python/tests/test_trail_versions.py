"""The version a trail reader refuses by, and the member it names, as the Go readers do."""

from __future__ import annotations

import unittest
from collections.abc import Callable
from dataclasses import dataclass

from guardana_control.trail import (
    InputError,
    _exports,
    read_checkpoint_export,
    read_evidence_export,
)
from guardana_control.trail._anchor import ANCHOR_FORMAT, read_anchor
from guardana_control.trail._checkpoint import parse_envelope
from tests import trail_build as tb

# As internal/checkpointfile cuts a name it prints.
NAME_BYTES = 64
# The longest line each export's reader takes.
BOUNDS = {
    "evidence export": _exports.MAX_EVIDENCE_LINE_BYTES,
    "checkpoint export": _exports.MAX_EXPORT_LINE_BYTES,
}


@dataclass(frozen=True)
class Versioned:
    """A versioned format: its reader, a document it reads and the version that names."""

    read: Callable[[bytes], object]
    document: bytes
    version: str
    any_minor: bool = True

    def at(self, version: str, members: str = "") -> bytes:
        """The document with version, a JSON value, in place of its own and members before it."""
        named = f'"version":"{self.version}"'.encode()
        if named not in self.document:
            raise AssertionError(f"the document names no {self.version}")
        return self.document.replace(named, f'{members}"version":{version}'.encode(), 1)

    def departures(self) -> dict[str, Callable[[str], bytes]]:
        """What another major may change, each as a document of the version, a JSON value, given."""
        raw = self.document
        head = raw[raw.index(b'"format":') : raw.index(b',"version"')].decode()
        return {
            "an added member": lambda v: self.at(v, '"sealed_by":1,'),
            "an added null member": lambda v: self.at(v, '"sealed_by":null,'),
            "a member given twice": lambda v: self.at(v, head + ","),
            "no other member": lambda v: f'{{{head},"version":{v}}}\n'.encode(),
        }

    def holding(self, at: bytes, member: bytes) -> bytes:
        """The document with member first in the object that at opens."""
        opened = at.index(b"{") + 1
        return self.document.replace(at, at[:opened] + member + b"," + at[opened:])


def _versioned() -> dict[str, Versioned]:
    envelope = tb.checkpoints([[]])[0]
    plane = (
        b'{"plane_id":"plane-a","tenant_id":"acme","project_id":"orders","sequence":1,"envelopes":['
        + envelope
        + b"]}"
    )
    return {
        "evidence export": Versioned(
            lambda raw: read_evidence_export(raw, 10),
            tb.evidence_export([tb.event("e-1", "req-1", tb.PROPOSED)]),
            "1.1",
        ),
        "checkpoint export": Versioned(
            lambda raw: read_checkpoint_export(raw, 10),
            tb.checkpoint_export([envelope]),
            "0.1",
        ),
        "checkpoint anchor": Versioned(
            read_anchor,
            f'{{"format":"{ANCHOR_FORMAT}","version":"1.0","planes":['.encode() + plane + b"]}",
            "1.0",
            any_minor=False,
        ),
    }


def _refusal(read: Callable[[bytes], object], raw: bytes) -> str:
    """The InputError reading raw raises, as text; empty when raw is read."""
    try:
        read(raw)
    except InputError as exc:
        return str(exc)
    return ""


class Versions(unittest.TestCase):
    def test_another_major_is_refused_by_its_version_whatever_it_holds(self) -> None:
        for name, f in _versioned().items():
            for what, depart in f.departures().items():
                with self.subTest(format=name, departure=what):
                    self.assertIn("version 7.3: major 7", _refusal(f.read, depart('"7.3"')))
                    control = _refusal(f.read, depart(f'"{f.version}"'))
                    self.assertNotEqual(control, "")
                    self.assertNotIn("version", control)

    def test_a_later_minor_that_adds_a_member_is_refused(self) -> None:
        for name, f in _versioned().items():
            later = f.version.partition(".")[0] + ".9"
            with self.subTest(format=name):
                want = f"version {later}: a minor"
                if f.any_minor:
                    want = '"sealed_by"'
                    f.read(f.at(f'"{later}"'))
                self.assertIn(want, _refusal(f.read, f.at(f'"{later}"', '"sealed_by":1,')))

    def test_a_version_that_is_not_major_and_minor_is_refused_in_its_place(self) -> None:
        for name, f in _versioned().items():
            major = f.version.partition(".")[0]
            for version in (
                '""',
                f'"{major}"',
                f'"{major}."',
                f'"{major}.x"',
                f'"{major}.01"',
                '"x.0"',
                '"07.0"',
                '"7"',
                '"7.\\u001b[2J"',
                '"7.1234567890"',
                '"\u0667.0"',
                "7.3",
                '["7.3"]',
            ):
                with self.subTest(format=name, version=version):
                    refusal = _refusal(f.read, f.at(version))
                    self.assertIn("version: not", refusal)
                    self.assertTrue(refusal.isascii() and refusal.isprintable(), repr(refusal))

    def test_another_major_is_refused_before_a_later_line_is_judged(self) -> None:
        formats = _versioned()
        for name, bound in BOUNDS.items():
            f = formats[name]
            for other_major in (False, True):
                raw = f.at('"7.3"') if other_major else f.document
                first, second, rest = raw.split(b"\n", 2)
                for departed, refusal in (
                    (b"\n".join([first, second, b"n" * (bound + 1), rest]), f"past {bound} bytes"),
                    (raw[:-1], "cut short: no line end"),
                ):
                    with self.subTest(format=name, refusal=refusal, other_major=other_major):
                        want = f"line 3: {refusal}"
                        if other_major:
                            want = "line 1: version 7.3: major 7 is not one this reader reads"
                        self.assertEqual(_refusal(f.read, departed), want)

    def test_the_first_line_is_held_to_its_own_bound_before_its_version(self) -> None:
        formats = _versioned()
        for name, bound in BOUNDS.items():
            header, rest = formats[name].at('"7.3"').split(b"\n", 1)
            for first, refusal in (
                (header.ljust(bound) + b"\n" + rest, "line 1: version 7.3: "),
                (header.ljust(bound + 1) + b"\n" + rest, f"line 1: past {bound} bytes"),
                (header, "line 1: cut short: no line end"),
            ):
                with self.subTest(format=name, refusal=refusal):
                    got = _refusal(formats[name].read, first)
                    self.assertTrue(got.startswith(refusal), got)

    def test_another_format_is_not_refused_by_its_version(self) -> None:
        for name, f in _versioned().items():
            with self.subTest(format=name):
                other = f.at('"7.3"').replace(b'"format":"', b'"format":"x', 1)
                self.assertIn("format: not ", _refusal(f.read, other))


class Members(unittest.TestCase):
    def test_each_object_names_the_member_it_does_not_have(self) -> None:
        formats = _versioned()
        evidence, export = formats["evidence export"], formats["checkpoint export"]
        anchor = formats["checkpoint anchor"]
        envelope = Versioned(parse_envelope, tb.checkpoints([[]])[0], "")
        for f, at in (
            (evidence, b'{"type":"header"'),
            (evidence, b'"query":{"limit"'),
            (evidence, b'{"type":"event"'),
            (evidence, b'"counts":{"event"'),
            (export, b'{"type":"header"'),
            (export, b'{"type":"checkpoint"'),
            (export, b'"envelope":{"payloadType"'),
            (export, b'{"type":"trailer"'),
            (anchor, b'{"format"'),
            (anchor, b'{"plane_id"'),
            (envelope, b'{"payloadType"'),
            (envelope, b'{"keyid"'),
        ):
            with self.subTest(at=at):
                self.assertEqual(_refusal(f.read, f.document), "")
                self.assertEqual(f.document.count(at), 1)
                named = _refusal(f.read, f.holding(at, b'"sealed_by":1'))
                self.assertIn('"sealed_by"', named)
                for hostile in (
                    b'"\\u001b[2J\\u009b' + b"n" * 5000 + b'":1',
                    b'"\\u001b[2J":1,"\\u001b[2J":1',
                    b'"\\u001b[2J":null',
                ):
                    refusal = _refusal(f.read, f.holding(at, hostile))
                    self.assertIn('"\\x1b[2J', refusal)
                    self.assertTrue(refusal.isascii() and refusal.isprintable(), repr(refusal))
                    self.assertLess(len(refusal), 400)

    def test_a_record_names_what_its_type_does_not_have_or_lacks(self) -> None:
        good = tb.checkpoint_export(tb.checkpoints([[]])).split(b"\n")
        for line, value, why in (
            (1, good[1][:-1] + b',"next":1}', 'a member this record does not have: "next"'),
            (1, b'{"type":"checkpoint"}', "envelope: required"),
            (2, good[2][:-1] + b',"envelope":{}}', 'does not have: "envelope"'),
            (2, good[2].replace(b',"next":1', b""), "next: required"),
        ):
            with self.subTest(why=why):
                raw = b"\n".join([*good[:line], value, *good[line + 1 :]])
                self.assertIn(why, _refusal(lambda r: read_checkpoint_export(r, 10), raw))

    def test_a_name_is_cut_and_escaped_as_go_does(self) -> None:
        at = "n" * NAME_BYTES
        for name, printed in (
            (at, at),
            (at + "o", at + "..."),
            ("\u00e9", "\\u00e9"),
            # Two bytes across the cut: the first is printed as the byte it is.
            ("n" * (NAME_BYTES - 1) + "\u00e9", "n" * (NAME_BYTES - 1) + "\\xc3..."),
            # A lone surrogate is U+FFFD, of three bytes, once Go decoded it.
            ("\\ud800" * 22, "\\ufffd" * 21 + "\\xef..."),
        ):
            with self.subTest(name=name):
                raw = f'{{"{name}":1}}'.encode()
                self.assertTrue(_refusal(parse_envelope, raw).endswith(f': "{printed}"'))
