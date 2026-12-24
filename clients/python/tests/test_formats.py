"""The format fixtures of testdata/formats this client reads, through its own readers."""

from __future__ import annotations

import ast
import contextlib
import importlib
import json
import re
import sys
import tempfile
import unittest
from collections.abc import Callable
from pathlib import Path
from unittest import mock

from guardana_control.trail import InputError, read_checkpoint_export, read_evidence_export
from guardana_control.trail._anchor import read_anchor
from guardana_control.trail._checkpoint import parse_envelope, parse_public

from .formatrule import Reader, run, unrouted

FORMATS = Path(__file__).resolve().parents[3] / "testdata" / "formats"
SRC = Path(__file__).resolve().parents[1] / "src" / "guardana_control"
LIMIT = 1000
# A format's fixtures are at least one it reads and one it refuses.
LEAST_FIXTURES = 2

# Every read, parse, verify and load function src defines at module level,
# async or bound to a lambda included: the fixture directory whose format it
# reads, or why it runs none.
SRC_READERS: dict[str, tuple[str, str]] = {
    "trail/_exports.py:read_evidence_export": ("reads", "evidence-export"),
    "trail/_exports.py:read_checkpoint_export": ("reads", "checkpoint-export"),
    "trail/_anchor.py:read_anchor": ("reads", "checkpoint-anchor"),
    "trail/_checkpoint.py:parse_envelope": ("reads", "checkpoint-envelope"),
    "trail/_checkpoint.py:parse_public": ("reads", "public-key-line"),
    "trail/_line.py:parse_line": (
        "none",
        "an evidence line's members, not its schema_version: it reads the wire-messages "
        "refusal of major 2.0, so it is no reader of that format's fixtures",
    ),
    "trail/_line.py:parse_timestamp": ("none", "a timestamp member of an evidence line"),
    "trail/_members.py:loads": ("none", "JSON text, which the trail readers above read through"),
    "trail/_cli.py:parse_flags": ("none", "the command's flags"),
    "trail/_cli.py:read_regular": ("none", "a regular file's bytes, of any format"),
    "trail/_cli.py:read_input": ("none", "the files the command names, through the readers above"),
    "trail/_verify.py:verify": ("none", "a trail against checkpoints the readers above read"),
    "trail/_ed25519.py:verify": ("none", "a signature over bytes, no format of its own"),
    "enforce/_wire.py:parse": ("none", "an enforcement API answer, whose row has no fixtures"),
    "enforce/_wire.py:read": ("none", "an enforcement API answer, whose row has no fixtures"),
}


def _defined(node: ast.stmt) -> list[str]:
    """The names a module-level statement defines as a function."""
    if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
        return [node.name]
    if isinstance(node, ast.Assign) and isinstance(node.value, ast.Lambda):
        return [t.id for t in node.targets if isinstance(t, ast.Name)]
    return []


def _member(exc: Exception) -> str | None:
    """The member an InputError's text names first, as in "line 1: version: ..."."""
    m = re.match(r"(?:line [0-9]+: )?([a-z_]+): ", str(exc))
    return m.group(1) if isinstance(exc, InputError) and m else None


READERS: dict[str, Reader] = {
    "evidence-export": Reader(
        read=lambda p: read_evidence_export(p.read_bytes(), LIMIT),
        stand_in=_member,
        want={"major": "version"},
    ),
    "checkpoint-export": Reader(
        read=lambda p: read_checkpoint_export(p.read_bytes(), LIMIT),
        stand_in=_member,
        want={"major": "version"},
    ),
    "checkpoint-anchor": Reader(
        read=lambda p: read_anchor(p.read_bytes()),
        stand_in=_member,
    ),
    "checkpoint-envelope": Reader(
        read=lambda p: parse_envelope(p.read_bytes().rstrip(b"\n")),
        stand_in=_member,
        nameless={"key": "the reader refuses every member set but its own alike"},
    ),
    "public-key-line": Reader(
        read=lambda p: parse_public(p.read_text(encoding="ascii")),
        stand_in=_member,
    ),
}


def _bypassed(readers: dict[str, Reader]) -> list[str]:
    """Where a format's read- fixtures do not go through the reader SRC_READERS gives them.

    Each is read again with that one reader, where the table looks it up,
    replaced by one that raises a sentinel, and must end in the sentinel.
    """
    problems = []
    here = sys.modules[__name__]
    for key, (kind, slug) in SRC_READERS.items():
        if kind != "reads":
            continue
        path, name = key.split(":")
        module = "guardana_control." + path.removesuffix(".py").replace("/", ".")
        if getattr(here, name, None) is not getattr(importlib.import_module(module), name):
            problems.append(f"{name} here is not the one {path} defines")
            continue
        sentinel = RuntimeError(f"{name} was called")
        with mock.patch.object(here, name, side_effect=sentinel):
            missed = unrouted(FORMATS / slug, readers[slug], sentinel)
        problems += [f"{slug}: {fixture} does not go through {name}" for fixture in missed]
    return problems


class Fixtures(unittest.TestCase):
    def test_each_read_fixture_is_read_and_each_refuse_fixture_refused(self) -> None:
        for name, reader in READERS.items():
            with self.subTest(format=name):
                problems, ran = run(FORMATS / name, reader)
                self.assertEqual(problems, [])
                entries = len(list((FORMATS / name).iterdir()))
                self.assertTrue(
                    ran == entries and ran >= LEAST_FIXTURES, f"{ran} of the {entries} fixtures ran"
                )

    def test_every_reader_src_defines_is_in_the_inventory(self) -> None:
        defined = sorted(
            f"{path.relative_to(SRC).as_posix()}:{name}"
            for path in SRC.rglob("*.py")
            for node in ast.parse(path.read_text(encoding="utf-8")).body
            for name in _defined(node)
            if re.match(r"(read|parse|verify|load)", name)
        )
        self.assertTrue(defined, "src defines no reader")
        self.assertEqual(defined, sorted(SRC_READERS))
        reads = {slug for kind, slug in SRC_READERS.values() if kind == "reads"}
        self.assertEqual(reads, set(READERS))
        self.assertEqual(_bypassed(READERS), [])

    def test_a_format_whose_fixtures_do_not_go_through_its_reader_is_reported(self) -> None:
        def swallowing(p: Path) -> None:
            with contextlib.suppress(RuntimeError):
                read_anchor(p.read_bytes())

        def refusing(_: Path) -> None:
            raise RuntimeError("read_anchor was called")

        readers: dict[str, Callable[[Path], object]] = {
            "only parses JSON": lambda p: (read_anchor, json.loads(p.read_bytes())),
            "swallows the sentinel": swallowing,
            "raises an error of its own": refusing,
        }
        for name, read in readers.items():
            with self.subTest(reader=name):
                planted = {**READERS, "checkpoint-anchor": Reader(read=read, stand_in=_member)}
                self.assertEqual(
                    _bypassed(planted),
                    ["checkpoint-anchor: read-1.0.json does not go through read_anchor"],
                )
        with mock.patch.object(sys.modules[__name__], "read_anchor", lambda raw: raw):
            self.assertEqual(
                _bypassed(READERS), ["read_anchor here is not the one trail/_anchor.py defines"]
            )
        with tempfile.TemporaryDirectory(prefix="formats-") as empty:
            missed = unrouted(Path(empty), READERS["checkpoint-anchor"], RuntimeError())
        self.assertEqual(missed, ["no read- fixture"])
