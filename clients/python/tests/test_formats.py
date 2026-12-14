"""The format fixtures of testdata/formats this client reads, through its own readers."""

from __future__ import annotations

import unittest
from collections.abc import Callable
from pathlib import Path

from guardana_control.trail import (
    InputError,
    _checkpoint,
    read_checkpoint_export,
    read_evidence_export,
)

FORMATS = Path(__file__).resolve().parents[3] / "testdata" / "formats"
LIMIT = 1000

# Each format's reader, and the member a refusal may name in place of the
# value it refuses.
READERS: dict[str, tuple[Callable[[bytes], object], str]] = {
    "evidence-export": (lambda raw: read_evidence_export(raw, LIMIT), "version"),
    "checkpoint-export": (lambda raw: read_checkpoint_export(raw, LIMIT), "version"),
    "checkpoint-envelope": (lambda raw: _checkpoint.parse_envelope(raw.rstrip(b"\n")), "member"),
}


class Fixtures(unittest.TestCase):
    def test_each_read_fixture_is_read_and_each_refuse_fixture_refused(self) -> None:
        for name, (read, member) in READERS.items():
            entries = sorted((FORMATS / name).iterdir())
            kinds = {e.name.split("-", 1)[0].split(".", 1)[0] for e in entries}
            self.assertEqual(kinds, {"read", "refuse"}, f"{name}: want read and refuse fixtures")
            for entry in entries:
                stem = entry.name.rsplit(".", 1)[0]
                with self.subTest(fixture=f"{name}/{entry.name}"):
                    raw = entry.read_bytes()
                    if stem == "read" or stem.startswith("read-"):
                        read(raw)
                        continue
                    self.assertTrue(stem.startswith("refuse-"), f"{entry.name} is no fixture")
                    names = stem.split("-", 2)[2]
                    with self.assertRaises(InputError) as refused:
                        read(raw)
                    text = str(refused.exception)
                    self.assertTrue(
                        names in text or member in text,
                        f"{text!r} names neither {names} nor {member}",
                    )
