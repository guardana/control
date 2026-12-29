"""What a run records about itself, and what it is refused for before the
runtime starts. qualify.sh runs here as it stands, in a repository of its own,
against a plane and tools that only answer; the stub runtime counts its starts."""

import hashlib
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest

import harness

HERE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ROOT = os.path.abspath(os.path.join(HERE, *[os.pardir] * 5))
QUALIFICATION = os.path.relpath(HERE, ROOT)

# Every file that decides a case, listed apart from the harness's own patterns.
DECIDING = (
    "controls/allow-all",
    "controls/report-proposed",
    "harness.py",
    "harness_hold.py",
    "harness_judge.py",
    "harness_observed.py",
    "harness_rewrite.py",
    "harness_scrub.py",
    "harness_verdicts.py",
    "invocations.sh",
    "plane.sh",
    "qualify.sh",
    "record-hook",
    "settings.json",
)

STUB_VERSION = "stub-runtime 1 (a model of the hook protocol, not the runtime)"

BRAND = 'const (\n\tCLI = "one"\n\tGateway = "one-gateway"\n\tEnvPrefix = "ONE_"\n)\n'
PINS = "UV_VERSION=1.2.3\nCLIENT_PYTHON_VERSION=3.0.0\n"

UV = """#!/bin/sh
if [ "$1" = --version ]; then echo "uv 1.2.3"; exit 0; fi
mkdir -p "$UV_PROJECT_ENVIRONMENT/bin"
cp "{tools}/python" "$UV_PROJECT_ENVIRONMENT/bin/python"
"""
GO = """#!/bin/sh
mkdir -p "$3"
cp "{tools}/one" "{tools}/one-gateway" "$3"
"""
CONTROL = """#!/bin/sh
case "$1 $2" in
  "policy keygen") mkdir "$4" ;;
  "runs open") printf 'token: t-1\\nrun_id: r-1\\n' ;;
esac
"""
GATEWAY = """#!/bin/sh
case "$1" in
  run) exec "{python}" -I -B "{tools}/healthz.py" "$3" ;;
  collect) exec sleep 60 ;;
  trail) echo '{{"end_reached":true}}' ;;
esac
"""
HEALTHZ = """
import http.server, re, sys
class Healthz(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"spool": {"unacknowledged": 0}}')
    def log_message(self, *args):
        pass
port = re.search(r"^  address: 127.0.0.1:([0-9]+)$", open(sys.argv[1]).read(), re.M)
http.server.HTTPServer(("127.0.0.1", int(port[1])), Healthz).serve_forever()
"""
# Counts each start, does what the test plants at that moment, then is the stub.
# Once it was started, the command after, when there is one, answers --version.
STUB = """
import os, runpy, sys
if sys.argv[1:] == ["--version"]:
    if {after!r} and os.path.exists({starts!r}):
        sys.exit(os.waitstatus_to_exitcode(os.system({after!r})))
else:
    with open({starts!r}, "a") as f:
        f.write("start\\n")
    os.system({during!r})
sys.path.insert(0, {here!r})
runpy.run_path({here!r} + "/stub-runtime", run_name="__main__")
"""


class Repository:
    """A repository holding the harness as it stands, committed once, with
    origin/main at that commit, and tools that only answer."""

    def __init__(self) -> None:
        self.dir = os.path.realpath(tempfile.mkdtemp(prefix="q-"))
        self.root = os.path.join(self.dir, "r")
        self.tools = os.path.join(self.dir, "t")
        self.starts_file = os.path.join(self.dir, "starts")
        self.out = os.path.join(self.dir, "results.json")
        self.works: list[str] = []
        self.env = {
            "PATH": self.tools + os.pathsep + os.environ["PATH"],
            "HOME": self.dir,
            "TMPDIR": self.dir,
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_CONFIG_NOSYSTEM": "1",
            "QUALIFY_ONLY": "allow",
        }
        shutil.copytree(
            HERE, self.path(QUALIFICATION), ignore=shutil.ignore_patterns(".*", "__pycache__")
        )
        self.write("internal/brand/brand.go", BRAND)
        self.write("scripts/tool-versions.env", PINS)
        shutil.copytree(os.path.join(ROOT, "scripts", "lib"), self.path("scripts/lib"))
        with open(os.path.join(HERE, "settings.json"), encoding="utf-8") as f:
            self.write("docs/reference/claude-code-hooks.md", f"```json\n{f.read()}```\n")
        self.stub()
        self.tool("python", f'#!/bin/sh\nexec "{sys.executable}" "$@"\n')
        for name, text in (("uv", UV), ("go", GO), ("one-gateway", GATEWAY)):
            self.tool(name, text.format(tools=self.tools, python=sys.executable))
        self.tool("one", CONTROL)
        self.tool("healthz.py", HEALTHZ)
        self.git("init", "-q")
        self.first = self.commit()
        self.publish()

    def close(self) -> None:
        for path in (self.dir, *self.works):
            shutil.rmtree(path, True)

    def path(self, *parts: str) -> str:
        return os.path.join(self.root, *parts)

    def write(self, name: str, text: str) -> None:
        os.makedirs(os.path.dirname(self.path(name)), exist_ok=True)
        with open(self.path(name), "w", encoding="utf-8") as f:
            f.write(text)

    def tool(self, name: str, text: str) -> None:
        os.makedirs(self.tools, exist_ok=True)
        path = os.path.join(self.tools, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        os.chmod(path, stat.S_IRWXU)

    def stub(self, during: str = "", after: str = "") -> None:
        text = STUB.format(starts=self.starts_file, here=HERE, during=during, after=after)
        self.write(os.path.join(QUALIFICATION, "stub-runtime"), text)

    def pin(self, text: str) -> None:
        self.write(os.path.join(QUALIFICATION, "runtime.txt"), text)

    def git(self, *args: str) -> str:
        who = ("-c", "user.name=a", "-c", "user.email=a@example.invalid")
        ran = subprocess.run(  # noqa: S603
            ["git", "-C", self.root, *who, *args],  # noqa: S607
            env=self.env,
            capture_output=True,
            text=True,
            check=True,
        )
        return ran.stdout.strip()

    def commit(self) -> str:
        self.git("add", "-A")
        self.git("commit", "-q", "--allow-empty", "-m", "a commit")
        return self.git("rev-parse", "HEAD")

    def publish(self) -> None:
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")

    def qualify(self, **env: str) -> "subprocess.CompletedProcess[str]":
        script = self.path(QUALIFICATION, "qualify.sh")
        ran = subprocess.run(  # noqa: S603
            ["/bin/bash", script, "--runtime", "stub", "--out", self.out],
            cwd=self.dir,
            env=self.env | env,
            capture_output=True,
            text=True,
            timeout=120,
            check=False,
        )
        # qualify.sh keeps its work directory, which mktemp may put outside TMPDIR.
        self.works += re.findall(r"^qualify: work directory (/.+)$", ran.stdout, re.M)
        return ran

    def starts(self) -> int:
        if not os.path.exists(self.starts_file):
            return 0
        with open(self.starts_file, encoding="utf-8") as f:
            return len(f.readlines())


class InARepository(unittest.TestCase):
    def setUp(self) -> None:
        self.repo = Repository()
        self.addCleanup(self.repo.close)


class Refused(InARepository):
    def refused(self, why: str, **env: str) -> None:
        ran = self.repo.qualify(**env)
        self.assertEqual(self.repo.starts(), 0, "the runtime was started")
        self.assertEqual(ran.returncode, 2, ran.stderr)
        self.assertIn(why, ran.stderr)
        self.assertFalse(os.path.exists(self.repo.out))

    def test_a_changed_file_is_refused_before_the_first_start(self) -> None:
        self.repo.write("internal/brand/brand.go", BRAND + "// changed\n")
        self.refused("the tree has uncommitted changes")

    def test_a_new_file_is_refused_whatever_git_is_set_to_show(self) -> None:
        self.repo.git("config", "status.showUntrackedFiles", "no")
        self.repo.write("cmd/new.go", "package main\n")
        self.refused("the tree has uncommitted changes")

    def test_a_change_is_seen_when_the_caller_names_another_repository(self) -> None:
        other = Repository()
        self.addCleanup(other.close)
        self.repo.write("internal/brand/brand.go", BRAND + "// changed\n")
        self.refused(
            "the tree has uncommitted changes",
            GIT_DIR=other.path(".git"),
            GIT_WORK_TREE=other.root,
        )

    def test_a_commit_not_on_main_is_refused_before_the_first_start(self) -> None:
        self.repo.commit()
        self.refused("is not on origin/main")

    def test_a_main_that_cannot_be_read_is_refused(self) -> None:
        self.repo.git("update-ref", "-d", "refs/remotes/origin/main")
        self.refused("cannot be told")

    def test_another_version_is_refused_before_the_first_start(self) -> None:
        self.repo.pin("claude=1.2.3\nstub=stub-runtime 2\n")
        self.repo.commit()
        self.repo.publish()
        self.refused('the runtime is "stub-runtime 1", runtime.txt pins "stub-runtime 2"')

    def test_a_pin_that_names_no_one_version_is_refused(self) -> None:
        for text in ("", "claude=1.2.3\n", "stub=\n", "stub=stub-runtime 1\nstub=2\n"):
            with self.subTest(text=text):
                self.repo.pin(text)
                self.repo.commit()
                self.repo.publish()
                self.refused("runtime.txt pins no one version")


class Replaced(InARepository):
    """A runtime may replace itself between two starts."""

    def left_no_result(self, after: str, *said: str) -> None:
        self.repo.stub(after=after)
        self.repo.commit()
        self.repo.publish()
        ran = self.repo.qualify()
        self.assertEqual(self.repo.starts(), 1, ran.stderr)
        left = [n for n in os.listdir(self.repo.dir) if n.startswith("results")]
        self.assertEqual((ran.returncode, left), (2, []), ran.stderr)
        for text in said:
            self.assertIn(text, ran.stderr)

    def test_a_runtime_that_became_another_version_leaves_no_result(self) -> None:
        self.left_no_result("echo stub-runtime 2", f'"{STUB_VERSION}"', '"stub-runtime 2"')

    def test_another_build_of_the_pinned_version_leaves_no_result(self) -> None:
        self.left_no_result("echo stub-runtime 1", f'"{STUB_VERSION}"', '"stub-runtime 1"')

    def test_a_version_that_cannot_be_read_again_leaves_no_result(self) -> None:
        self.left_no_result(f"echo '{STUB_VERSION}'; exit 1", "--version failed")


class Recorded(InARepository):
    def recorded(self) -> dict[str, object]:
        ran = self.repo.qualify()
        self.assertEqual(self.repo.starts(), 1, ran.stderr)
        self.assertTrue(os.path.exists(self.repo.out), ran.stderr)
        with open(self.repo.out, encoding="utf-8") as f:
            doc: dict[str, object] = json.load(f)
        return doc

    def test_a_run_names_its_cases_and_its_tree(self) -> None:
        """The commit is behind origin/main, which holds it all the same."""
        self.repo.commit()
        self.repo.publish()
        self.repo.git("reset", "-q", "--hard", self.repo.first)
        lines = []
        for name in DECIDING:
            with open(self.repo.path(QUALIFICATION, name), "rb") as f:
                lines.append(f"{name} {hashlib.sha256(f.read()).hexdigest()}\n")
        want = {
            "cases_digest": hashlib.sha256("".join(lines).encode()).hexdigest(),
            "tree": self.repo.first,
            "bridge_commit": self.repo.first,
            "tree_dirty": "false",
            "runtime_version": STUB_VERSION,
            "runtime_version_after": STUB_VERSION,
        }
        doc = self.recorded()
        self.assertEqual({key: doc.get(key) for key in want}, want)

    def test_a_tree_that_moved_during_the_run_is_recorded_as_changed(self) -> None:
        moves = "git -c user.name=a -c user.email=a@example.invalid commit -q --allow-empty -m b"
        self.repo.stub(during=f"cd {self.repo.root} && {moves}")
        ran = self.repo.commit()
        self.repo.publish()
        doc = self.recorded()
        self.assertNotEqual(self.repo.git("rev-parse", "HEAD"), ran)
        self.assertEqual((doc["tree"], doc["tree_dirty"]), (ran, "true"))


class Digest(unittest.TestCase):
    def setUp(self) -> None:
        scratch = tempfile.mkdtemp(prefix="qualification-")
        self.addCleanup(shutil.rmtree, scratch, True)
        self.dir = os.path.join(scratch, "q")
        os.makedirs(os.path.join(self.dir, "controls"))
        for name in DECIDING:
            shutil.copy(os.path.join(HERE, name), os.path.join(self.dir, name))
        self.whole = harness.cases_digest(self.dir)

    def add(self, name: str, data: bytes) -> None:
        with open(os.path.join(self.dir, name), "ab") as f:
            f.write(data)

    def test_the_digest_is_of_the_sorted_lines_of_path_and_sha256(self) -> None:
        for name in DECIDING:
            with open(os.path.join(self.dir, name), "wb") as f:
                f.write(name.encode())
        want = "bcf45ec09684371a0502a44db5d39fe8a54fe8c9d77b3fd103c518af1dfac3a4"
        self.assertEqual(harness.cases_digest(self.dir), want)

    def test_one_byte_changed_in_each_file_changes_it(self) -> None:
        seen = {self.whole}
        for name in DECIDING:
            path = os.path.join(self.dir, name)
            with open(path, "rb") as f:
                was = f.read()
            with open(path, "wb") as f:
                f.write(bytes([was[0] ^ 1]) + was[1:])
            seen.add(harness.cases_digest(self.dir))
            with open(path, "wb") as f:
                f.write(was)
        self.assertEqual(harness.cases_digest(self.dir), self.whole)
        self.assertEqual(len(seen), 1 + len(DECIDING))

    def test_a_new_module_and_a_new_control_change_it(self) -> None:
        self.add("harness_new.py", b"")
        with_module = harness.cases_digest(self.dir)
        self.add("controls/new", b"")
        self.assertEqual(len({self.whole, with_module, harness.cases_digest(self.dir)}), 3)

    def test_what_decides_no_case_leaves_it(self) -> None:
        for name in ("stub-runtime", "run_tests.py", "runtime.txt", "1.2.3.json"):
            self.add(name, b"x")
        self.assertEqual(harness.cases_digest(self.dir), self.whole)

    def test_a_file_that_is_not_there_gives_no_digest(self) -> None:
        for name in ("plane.sh", "settings.json"):
            with self.subTest(name=name):
                os.remove(os.path.join(self.dir, name))
                with self.assertRaisesRegex(SystemExit, name):
                    harness.cases_digest(self.dir)
                shutil.copy(os.path.join(HERE, name), os.path.join(self.dir, name))
