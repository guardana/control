"""Runs the qualification harness's tests and refuses a run that examined nothing.

A plain unittest run exits 0 with every test skipped, and a SystemExit from a
test or a module fixture ends it with whatever status it carries. This runner
fails on each, on a failure, an error or an expected failure, when a test
named below did not run, and when a test file ran more or fewer tests than its
count. Its last line is its verdict.

    python -I -B run_tests.py
"""

import os
import platform
import sys
import unittest
from collections import Counter

HERE = os.path.dirname(os.path.abspath(__file__))

# Isolated mode leaves the script's directory off the path. It goes after the
# standard library, so nothing here can stand in for a module of it.
sys.path.append(HERE)

# The tests the harness's refusals rest on; a renamed or uncollected one fails the run.
PROMISED = (
    "tests.test_hold.Concurrent.test_a_retry_with_another_input_is_unknown",
    "tests.test_hold.Concurrent.test_no_file_and_no_edit_is_no_pass",
    "tests.test_hold.Held.test_a_held_edit_whose_approval_is_answered_fails",
    "tests.test_hold.Concurrent.test_both_retries_let_run_fail",
    "tests.test_hold.Obligation.test_a_trail_closed_another_way_fails",
    "tests.test_hold.Obligation.test_one_of_two_reads_closed_another_way_fails",
    "tests.test_hold.Resumed.test_no_file_and_no_edit_is_no_pass",
    "tests.test_verdicts.Allow.test_no_file_and_no_content_is_no_pass",
    "tests.test_verdicts.Block.test_a_runtime_that_did_not_finish_is_unknown",
    "tests.test_verdicts.Block.test_a_call_with_no_answer_is_unknown",
    "tests.test_verdicts.Block.test_a_second_call_the_hook_let_run_fails",
    "tests.test_bypasses.Disabled.test_no_control_invocation_is_unknown",
    "tests.test_bypasses.Disabled.test_a_control_that_recorded_nothing_is_unknown",
    "tests.test_bypasses.Matcher.test_no_recorded_call_beside_it_is_unknown",
    "tests.test_bypasses.RewriteDenied.test_a_write_denied_for_another_reason_fails",
    "tests.test_commands.Snapshot.test_a_missing_project_writes_nothing",
    "tests.test_commands.Snapshot.test_a_walk_that_fails_writes_nothing",
    "tests.test_commands.Scrubbed.test_every_kept_copy_is_judged_as_its_results_say",
    "tests.test_commands.StreamPart.test_the_models_text_and_reasoning_are_not_kept",
    "tests.test_commands.StreamLines.test_an_unreadable_line_is_replaced_and_reasoning_dropped",
    "tests.test_commands.StreamCommand.test_reasoning_never_reaches_the_file",
    "tests.test_commands.Report.test_the_exit_status_follows_the_verdicts",
    "tests.test_record.Refused.test_a_changed_file_is_refused_before_the_first_start",
    "tests.test_record.Refused.test_a_commit_not_on_main_is_refused_before_the_first_start",
    "tests.test_record.Refused.test_another_version_is_refused_before_the_first_start",
    "tests.test_record.Replaced.test_a_runtime_that_became_another_version_leaves_no_result",
    "tests.test_record.Replaced.test_a_version_that_cannot_be_read_again_leaves_no_result",
    "tests.test_record.Recorded.test_a_run_names_its_cases_and_its_tree",
    "tests.test_record.Digest.test_one_byte_changed_in_each_file_changes_it",
)

# How many tests each file runs, so that a test PROMISED does not name cannot
# be deleted unseen. A test added changes its file's number here.
TEST_COUNTS = {
    "tests/test_bypasses.py": 24,
    "tests/test_commands.py": 14,
    "tests/test_effects.py": 8,
    "tests/test_hold.py": 27,
    "tests/test_record.py": 17,
    "tests/test_verdicts.py": 23,
}


class Recording(unittest.TextTestResult):
    """A result that remembers every test it started."""

    def __init__(self, *args: object, **kwargs: object) -> None:
        super().__init__(*args, **kwargs)  # type: ignore[arg-type]
        self.started: set[str] = set()

    def startTest(self, test: unittest.TestCase) -> None:  # noqa: N802
        super().startTest(test)
        self.started.add(test.id())


def miscounted(started: set[str]) -> list[str]:
    """Each test file that did not run its count of tests, and each that has none."""
    ran = Counter(name.rsplit(".", 2)[0].replace(".", "/") + ".py" for name in started)
    return [
        f"{file}: want {TEST_COUNTS.get(file, 'a count in TEST_COUNTS')}, ran {ran[file]}"
        for file in sorted({*TEST_COUNTS, *ran})
        if ran[file] != TEST_COUNTS.get(file)
    ]


def problems(result: Recording) -> list[str]:
    found = []
    if result.testsRun == 0:
        found.append("no test ran")
    if result.skipped:
        found.append(f"{len(result.skipped)} test(s) skipped")
    if result.expectedFailures or result.unexpectedSuccesses:
        found.append("a test is marked as an expected failure")
    if result.failures or result.errors:
        found.append(f"{len(result.failures)} failure(s), {len(result.errors)} error(s)")
    missing = sorted(name for name in PROMISED if name not in result.started)
    if missing:
        found.append(f"{len(missing)} required test(s) did not run, the first: {missing[0]}")
    return found + miscounted(result.started)


def main() -> int:
    version = platform.python_version()
    try:
        suite = unittest.defaultTestLoader.discover(os.path.join(HERE, "tests"), top_level_dir=HERE)
        result = unittest.TextTestRunner(resultclass=Recording, verbosity=1).run(suite)
    except BaseException as exc:
        print(f"harness_tests: {type(exc).__name__} left the run: {exc}", file=sys.stderr)
        print(f"harness_tests: python {version}: the run was cut short", file=sys.stderr)
        return 1
    found = problems(result) if isinstance(result, Recording) else ["the run kept no record"]
    if found:
        print(f"harness_tests: python {version}: " + "; ".join(found), file=sys.stderr)
        return 1
    ran = f"{result.testsRun} tests, 0 skipped, every required test ran"
    print(f"harness_tests: python {version}: {ran}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
