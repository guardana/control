"""The MCP client of the check that runs the guide end to end, and its judge.

`ask` opens one session with a plane through the MCP project's Python SDK,
over Streamable HTTP or by starting the plane as its own child on stdio. It
reads one request per line and prints one JSON object per answer, so the steps
a person takes between two calls (an approval, a file changed) happen outside
it. `steps` prints what one case of a case file does, and `judge` holds what
the client observed to what the case file expects.
"""

import argparse
import asyncio
import hashlib
import json
import os
import re
import sys
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from pathlib import Path
from typing import Any

from mcp import ClientSession, McpError, StdioServerParameters
from mcp.client.stdio import stdio_client
from mcp.client.streamable_http import streamable_http_client

# A plane that never answers ends the step instead of the job's budget.
ANSWER_SECONDS = 60

# The steps the client takes itself, and those the check takes beside it.
CLIENT_STEPS = ("list", "call")
OTHER_STEPS = ("approve", "reject", "file", "replace")


class Refused(Exception):
    """An input this program does not read, named in one line."""


def answer_of(result: Any, ns: str) -> dict[str, Any]:
    """The parts of a tool result the check reads.

    A block or a pending state is the plane's only when its meta carries the
    namespace's answer key; an upstream cannot set that key, since the plane
    strips the namespace from what an upstream sends.
    """
    meta = result.meta or {}
    text = "".join(c.text for c in result.content if getattr(c, "type", "") == "text")
    return {
        "is_error": bool(result.isError),
        "answer": meta.get(ns + "answer", ""),
        "reason_code": meta.get(ns + "reason_code", ""),
        "reason_codes": list(meta.get(ns + "reason_codes", [])),
        "approval_id": meta.get(ns + "approval_id", ""),
        "text": text,
    }


@asynccontextmanager
async def connected(args: argparse.Namespace) -> AsyncIterator[tuple[Any, Any]]:
    """The two streams of a plane reached at --url or started from --launch."""
    if args.url:
        async with streamable_http_client(args.url) as (read, write, _):
            yield read, write
        return
    entry = json.loads(Path(args.launch).read_text(encoding="utf-8"))
    server = StdioServerParameters(command=entry["command"], args=entry["args"], env=entry["env"])
    async with stdio_client(server) as (read, write):
        yield read, write


async def answered(session: ClientSession, protocol: str, line: str, ns: str) -> dict[str, Any]:
    request = json.loads(line)
    if request["do"] == "list":
        listed = await session.list_tools()
        return {"protocol": protocol, "tools": sorted(t.name for t in listed.tools)}
    try:
        return answer_of(await session.call_tool(request["tool"], request["arguments"]), ns)
    except McpError as refusal:
        return {"error": refusal.error.code, "message": refusal.error.message}


async def ask(args: argparse.Namespace) -> None:
    loop = asyncio.get_running_loop()
    async with connected(args) as (read, write), ClientSession(read, write) as session:
        init = await asyncio.wait_for(session.initialize(), timeout=ANSWER_SECONDS)
        while line := await loop.run_in_executor(None, sys.stdin.readline):
            answer = await asyncio.wait_for(
                answered(session, init.protocolVersion, line, args.ns), timeout=ANSWER_SECONDS
            )
            print(json.dumps(answer, sort_keys=True), flush=True)


def read_cases(raw: bytes) -> dict[str, Any]:
    """The case file, refused unless it holds cases whose every step this
    program knows and expects something of."""
    cases = json.loads(raw)
    ids = [case["id"] for case in cases["cases"]]
    if not ids or len(set(ids)) != len(ids):
        raise Refused("the case file holds no case, or two of one id")
    if not cases["transports"] or len(set(cases["transports"])) != len(cases["transports"]):
        raise Refused("the case file names no transport, or one twice")
    for case in cases["cases"]:
        if not any("expected" in step for step in case["steps"]):
            raise Refused(f"case {case['id']} expects nothing")
        for step in case["steps"]:
            if step["do"] not in CLIENT_STEPS + OTHER_STEPS:
                raise Refused(f"case {case['id']} holds the unknown step {step['do']!r}")
            if (step["do"] == "replace") == ("expected" in step):
                raise Refused(f"case {case['id']}: every step but a replacement states what it expects")
    return cases


def steps(args: argparse.Namespace) -> None:
    """Prints a line per step of one case, its kind and its argument, and then
    a line per trail row it leaves."""
    for case in read_cases(Path(args.cases).read_bytes())["cases"]:
        if case["id"] != args.case:
            continue
        for step in case["steps"]:
            argument = step.get("file", "")
            if step["do"] in CLIENT_STEPS:
                argument = json.dumps({k: v for k, v in step.items() if k != "expected"}, sort_keys=True)
            print(step["do"], argument, sep="\t")
        for row in case["trail"]:
            print("trail", row, sep="\t")
        return
    raise Refused(f"the case file holds no case {args.case}")


def read_upstream(path: str) -> dict[str, str]:
    pairs = [line.partition("=") for line in Path(path).read_text(encoding="utf-8").splitlines()]
    upstream = {key: value for key, _, value in pairs}
    if len(upstream) != len(pairs) or not all(key and value for key, value in upstream.items()):
        raise Refused(f"{path} is not one key=value a line, each key once")
    return upstream


def observations(path: str) -> dict[tuple[str, str], list[Any]]:
    """What each case that ran to its end observed, by transport and id."""
    seen: dict[tuple[str, str], list[Any]] = {}
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        ran = json.loads(line)
        key = (ran["transport"], ran["id"])
        if key in seen:
            raise Refused(f"case {key[1]} over {key[0]} was observed twice")
        seen[key] = ran["observed"]
    return seen


def same(observed: Any, expected: Any) -> bool:
    """Equality as JSON text, where 1 and true differ."""
    return json.dumps(observed, sort_keys=True) == json.dumps(expected, sort_keys=True)


def judged(cases: dict[str, Any], seen: dict[tuple[str, str], list[Any]]) -> list[dict[str, Any]]:
    """A verdict for every case on every transport. A case nothing was
    observed of is `not run`."""
    results = []
    for transport in cases["transports"]:
        for case in cases["cases"]:
            expected = [step["expected"] for step in case["steps"] if "expected" in step]
            observed = seen.pop((transport, case["id"]), None)
            verdict = "not run" if observed is None else "pass" if same(observed, expected) else "fail"
            results.append(
                {
                    "id": case["id"],
                    "transport": transport,
                    "expected": expected,
                    "observed": observed,
                    "verdict": verdict,
                }
            )
    if seen:
        raise Refused(f"observed {sorted(seen)}, which the case file does not hold")
    return results


def create(path: str, result: dict[str, Any]) -> None:
    """Writes the result to a file of its own making: anything at the path, a
    link that leads nowhere included, is an error and stays as it is."""
    text = json.dumps(result, indent=2, ensure_ascii=False) + "\n"
    with open(path, "x", encoding="utf-8") as out:
        try:
            out.write(text)
            out.flush()
            os.fsync(out.fileno())
        except OSError:
            os.unlink(path)
            raise


def judge(args: argparse.Namespace) -> int:
    """0 when every case passed and 3 when one did not, so that neither an
    input this program refuses nor its own failure reads as a verdict."""
    raw = Path(args.cases).read_bytes()
    cases = read_cases(raw)
    results = judged(cases, observations(args.observed))
    for r in results:
        print(f"case {r['id']} over {r['transport']}: {r['verdict']}")
        if r["verdict"] == "fail":
            print(f"  expected {json.dumps(r['expected'])}\n  observed {json.dumps(r['observed'])}")
    if args.out:
        if not re.fullmatch(r"[0-9a-f]{40}", args.tree):
            raise Refused(f"the tree {args.tree!r} is not a commit of 40 lowercase hex digits")
        create(
            args.out,
            {
                "upstream": read_upstream(args.upstream),
                "cases": args.cases_name,
                "cases_digest": hashlib.sha256(raw).hexdigest(),
                "tree": args.tree,
                "transports": cases["transports"],
                **dict(pair.split("=", 1) for pair in args.ran),
                "results": results,
            },
        )
    return 0 if all(r["verdict"] == "pass" for r in results) else 3


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="op", required=True)
    client = sub.add_parser("ask", help="answer each request line on standard input over one session")
    plane = client.add_mutually_exclusive_group(required=True)
    plane.add_argument("--url", help="the plane's MCP endpoint")
    plane.add_argument("--launch", help="a client's configuration entry, as JSON: command, args and env")
    client.add_argument("--ns", required=True, help="the plane's meta namespace, with its trailing slash")
    case = sub.add_parser("steps", help="print the steps of one case and the trail rows it leaves")
    case.add_argument("--cases", required=True)
    case.add_argument("case")
    verdicts = sub.add_parser("judge", help="hold the observations to the case file")
    verdicts.add_argument("--cases", required=True)
    verdicts.add_argument("--observed", required=True)
    verdicts.add_argument("--out", help="a new file for the result; what follows is read only with it")
    verdicts.add_argument("--cases-name", default="")
    verdicts.add_argument("--upstream", default="")
    verdicts.add_argument("--tree", default="")
    verdicts.add_argument("--ran", action="append", default=[], metavar="KEY=VALUE")
    args = parser.parse_args()
    try:
        if args.op == "ask":
            asyncio.run(ask(args))
        elif args.op == "steps":
            steps(args)
        else:
            return judge(args)
    except Refused as why:
        print(f"drive: {why}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
