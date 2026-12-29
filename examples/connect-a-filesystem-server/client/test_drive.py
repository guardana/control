"""Holds the judge of drive.py: the verdict of each kind of observation, the exit
status that goes with it, and the result file.

The program runs as a process of its own, since its exit status is what the check
reads. The MCP SDK it imports is stood in for by empty names: no test here opens
a session. The last line is the verdict of the run.

    python -I -B test_drive.py
"""

import hashlib
import json
import os
import platform
import shutil
import subprocess
import sys
import tempfile
import unittest
from typing import Any

HERE = os.path.dirname(os.path.abspath(__file__))
DRIVE = os.path.join(HERE, "drive.py")
TRACKED = os.path.join(HERE, "..", "..", "..", "adapters", "mcp", "qualification", "cases.json")

# How many tests this file holds, so that one that goes missing fails the run.
TESTS = 14

WITHOUT_SDK = """
import runpy, sys, types
for name, members in {
    "mcp": ("ClientSession", "McpError", "StdioServerParameters"),
    "mcp.client": (),
    "mcp.client.stdio": ("stdio_client",),
    "mcp.client.streamable_http": ("streamable_http_client",),
}.items():
    module = types.ModuleType(name)
    for member in members:
        setattr(module, member, type(member, (Exception,), {}))
    sys.modules[name] = module
del sys.argv[0]
runpy.run_path(sys.argv[0], run_name="__main__")
"""

CASES: dict[str, Any] = {
    "transports": ["http", "stdio"],
    "cases": [
        {
            "id": "read",
            "steps": [
                {"do": "call", "tool": "t", "arguments": {}, "expected": {"n": 1, "text": "a"}},
                {"do": "file", "file": "f", "expected": None},
            ],
            "trail": [],
        },
        {
            "id": "write",
            "steps": [
                {"do": "replace", "file": "f"},
                {"do": "approve", "expected": "PENDING"},
            ],
            "trail": [],
        },
    ],
}

# What a run in which every step went as CASES expects observes.
RIGHT: dict[tuple[str, str], Any] = {
    ("http", "read"): [{"text": "a", "n": 1}, None],
    ("http", "write"): ["PENDING"],
    ("stdio", "read"): [{"text": "a", "n": 1}, None],
    ("stdio", "write"): ["PENDING"],
}

WRONG: dict[str, dict[str, Any]] = {
    "read": {
        "a member with another value": [{"n": 1, "text": "b"}, None],
        "a member with a value of another type": [{"n": True, "text": "a"}, None],
        "a member missing": [{"n": 1}, None],
        "a member more": [{"n": 1, "text": "a", "more": ""}, None],
        "a step missing": [{"n": 1, "text": "a"}],
        "a step more": [{"n": 1, "text": "a"}, None, None],
        "the steps in another order": [None, {"n": 1, "text": "a"}],
        "text where there is no file": [{"n": 1, "text": "a"}, ""],
    },
    "write": {
        "another state": ["APPROVED"],
        "no step": [],
        "nothing": [None],
    },
}


class Judged(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = tempfile.mkdtemp(prefix="drive-")
        self.addCleanup(shutil.rmtree, self.dir, True)
        self.cases = self.keep("cases.json", json.dumps(CASES))
        self.out = os.path.join(self.dir, "result.json")
        self.upstream = self.keep("upstream.txt", "client_name=c\nserver_name=s=1\n")

    def keep(self, name: str, text: str) -> str:
        path = os.path.join(self.dir, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        return path

    def lines(self, seen: dict[tuple[str, str], Any]) -> str:
        return "".join(
            json.dumps({"id": case, "transport": transport, "observed": observed}) + "\n"
            for (transport, case), observed in seen.items()
        )

    def judge(self, observed: str, *more: str) -> tuple[int, list[str], str]:
        """The exit status, the verdict lines and what went to standard error."""
        path = self.keep("observed.jsonl", observed)
        command = [sys.executable, "-I", "-B", "-c", WITHOUT_SDK, DRIVE, "judge"]
        command += ["--cases", self.cases, "--observed", path, *more]
        ran = subprocess.run(command, capture_output=True, text=True, check=False)  # noqa: S603
        verdicts = [line for line in ran.stdout.splitlines() if line.startswith("case ")]
        return ran.returncode, verdicts, ran.stderr

    def refused(self, says: str, observed: str, *more: str) -> None:
        """Holds that the input is refused, by a status that is no verdict's."""
        status, _, err = self.judge(observed, *more)
        self.assertEqual(status, 2, err)
        self.assertIn(says, err)


class Verdicts(Judged):
    def test_a_run_that_saw_what_every_case_expects_passes(self) -> None:
        status, verdicts, err = self.judge(self.lines(RIGHT))
        want = [
            "case read over http: pass",
            "case write over http: pass",
            "case read over stdio: pass",
            "case write over stdio: pass",
        ]
        self.assertEqual((status, verdicts), (0, want), err)

    def others_pass(self, transport: str, case: str, verdict: str, observed: str) -> None:
        """Holds one case to the verdict, the others to pass, and the status to 3."""
        status, verdicts, err = self.judge(observed)
        want = [
            f"case {c} over {t}: {verdict if (t, c) == (transport, case) else 'pass'}"
            for t, c in RIGHT
        ]
        self.assertEqual((status, verdicts), (3, want), err)

    def test_an_observation_that_differs_fails(self) -> None:
        for transport, case in RIGHT:
            for what, observed in WRONG[case].items():
                with self.subTest(case=case, transport=transport, observed=what):
                    seen = {**RIGHT, (transport, case): observed}
                    self.others_pass(transport, case, "fail", self.lines(seen))

    def test_a_case_with_no_observation_is_not_run(self) -> None:
        for transport, case in RIGHT:
            with self.subTest(case=case, transport=transport):
                seen = {key: o for key, o in RIGHT.items() if key != (transport, case)}
                self.others_pass(transport, case, "not run", self.lines(seen))
                seen[transport, case] = None
                self.others_pass(transport, case, "not run", self.lines(seen))

    def test_a_transport_with_no_observation_is_not_run(self) -> None:
        seen = {key: o for key, o in RIGHT.items() if key[0] == "http"}
        status, verdicts, err = self.judge(self.lines(seen))
        want = [
            "case read over http: pass",
            "case write over http: pass",
            "case read over stdio: not run",
            "case write over stdio: not run",
        ]
        self.assertEqual((status, verdicts), (3, want), err)

    def test_a_run_that_observed_nothing_is_no_pass(self) -> None:
        status, verdicts, err = self.judge("")
        self.assertEqual(status, 3, err)
        self.assertEqual([line.split(": ")[1] for line in verdicts], ["not run"] * 4)

    def test_no_tracked_case_passes_on_nothing(self) -> None:
        with open(TRACKED, encoding="utf-8") as f:
            tracked = json.load(f)
        self.cases = TRACKED
        ids = [(t, case["id"]) for t in tracked["transports"] for case in tracked["cases"]]
        self.assertGreater(len(ids), 1)
        status, verdicts, err = self.judge(self.lines({key: [] for key in ids}))
        self.assertEqual((status, verdicts), (3, [f"case {c} over {t}: fail" for t, c in ids]), err)


class Refused(Judged):
    def test_an_observation_of_no_case_is_refused(self) -> None:
        for key in (("http", "delete"), ("carrier pigeon", "read")):
            with self.subTest(observed=key):
                self.refused("does not hold", self.lines({**RIGHT, key: [None]}))

    def test_a_case_observed_twice_is_refused(self) -> None:
        again = self.lines({("http", "read"): RIGHT["http", "read"]})
        self.refused("case read over http was observed twice", self.lines(RIGHT) + again)

    def test_a_case_file_that_judges_nothing_is_refused(self) -> None:
        read, write = CASES["cases"]
        silent = {"id": "read", "steps": [{"do": "replace", "file": "f"}]}
        unstated = {"id": "read", "steps": [*read["steps"], {"do": "file", "file": "g"}]}
        unknown = {"id": "read", "steps": [{"do": "wait", "expected": None}]}
        for says, change in {
            "holds no case": {"cases": []},
            "two of one id": {"cases": [read, write, read]},
            "names no transport": {"transports": []},
            "or one twice": {"transports": ["http", "http"]},
            "case read expects nothing": {"cases": [silent, write]},
            "states what it expects": {"cases": [unstated, write]},
            "the unknown step 'wait'": {"cases": [unknown, write]},
        }.items():
            with self.subTest(says):
                self.cases = self.keep("cases.json", json.dumps({**CASES, **change}))
                self.refused(says, "")


class Result(Judged):
    def write(self, seen: dict[tuple[str, str], Any], tree: str = "ab" * 20) -> int:
        named = ["--cases-name", "a/cases.json", "--upstream", self.upstream, "--tree", tree]
        ran = ["--ran", "os=one two", "--ran", "date=a=b"]
        return self.judge(self.lines(seen), "--out", self.out, *named, *ran)[0]

    def test_the_result_holds_what_was_judged(self) -> None:
        self.assertEqual(self.write(RIGHT), 0)
        with open(self.out, encoding="utf-8") as f:
            result = json.load(f)
        with open(self.cases, "rb") as f:
            digest = hashlib.sha256(f.read()).hexdigest()
        read = {"id": "read", "expected": [{"n": 1, "text": "a"}, None], "verdict": "pass"}
        read["observed"] = [{"n": 1, "text": "a"}, None]
        write = {"id": "write", "expected": ["PENDING"], "observed": ["PENDING"], "verdict": "pass"}
        want = {
            "upstream": {"client_name": "c", "server_name": "s=1"},
            "cases": "a/cases.json",
            "cases_digest": digest,
            "tree": "ab" * 20,
            "transports": ["http", "stdio"],
            "os": "one two",
            "date": "a=b",
            "results": [
                {**read, "transport": "http"},
                {**write, "transport": "http"},
                {**read, "transport": "stdio"},
                {**write, "transport": "stdio"},
            ],
        }
        self.assertEqual(result, want)

    def test_the_result_of_a_run_that_did_not_pass_says_so(self) -> None:
        seen = {**RIGHT, ("http", "write"): ["APPROVED"]}
        del seen["stdio", "read"]
        self.assertEqual(self.write(seen), 3)
        with open(self.out, encoding="utf-8") as f:
            results = json.load(f)["results"]
        got = [(r["transport"], r["id"], r["observed"], r["verdict"]) for r in results]
        want = [
            ("http", "read", [{"n": 1, "text": "a"}, None], "pass"),
            ("http", "write", ["APPROVED"], "fail"),
            ("stdio", "read", None, "not run"),
            ("stdio", "write", ["PENDING"], "pass"),
        ]
        self.assertEqual(got, want)

    def test_a_file_already_there_is_not_written_over(self) -> None:
        self.keep("result.json", "earlier")
        # 1 is Python's own status for an error: neither a pass nor a verdict.
        self.assertEqual(self.write(RIGHT), 1)
        with open(self.out, encoding="utf-8") as f:
            self.assertEqual(f.read(), "earlier")

    def test_a_link_already_there_is_not_followed(self) -> None:
        target = os.path.join(self.dir, "target")
        os.symlink(target, self.out)
        self.assertEqual(self.write(RIGHT), 1)
        self.assertFalse(os.path.lexists(target))

    def test_a_result_that_would_name_nothing_is_not_written(self) -> None:
        for tree in ("", "ab" * 19 + "a", "AB" * 20, "ab" * 20 + "\n"):
            with self.subTest(tree=tree):
                self.assertEqual(self.write(RIGHT, tree), 2)
        for upstream in ("client_name=c\nclient_name=d\n", "client_name=\n", "client_name\n"):
            with self.subTest(upstream=upstream):
                self.keep("upstream.txt", upstream)
                self.assertEqual(self.write(RIGHT), 2)
        self.assertFalse(os.path.lexists(self.out))


def main() -> int:
    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules["__main__"])
    result = unittest.TextTestRunner().run(suite)
    marked = len(result.expectedFailures) + len(result.unexpectedSuccesses)
    verdict = f"drive_tests: python {platform.python_version()}: {result.testsRun} tests"
    if result.testsRun != TESTS or not result.wasSuccessful() or result.skipped or marked:
        bad = len(result.failures) + len(result.errors)
        skipped = len(result.skipped)
        print(f"{verdict}, want {TESTS}; {bad} failed, {skipped} skipped, {marked} marked")
        return 1
    print(f"{verdict}, 0 skipped")
    return 0


if __name__ == "__main__":
    sys.exit(main())
