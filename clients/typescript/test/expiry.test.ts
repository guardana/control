import assert from "node:assert/strict";
import { type TestContext, test } from "node:test";
import { Client, type Exec, NotSentError } from "../src/client.ts";
import { encodeUtf8 } from "../src/json.ts";
import { PATH_ABORT, PATH_ADMIT, PATH_COMPLETE } from "../src/wire.ts";
import { canonical } from "./harness.ts";
import { type Receiver, type Scripted, serve } from "./receiver.ts";

const EXPIRY = "2026-10-11T12:05:00Z";
const BEFORE = "2026-10-11T12:04:59.999Z";
const RECORDED = '{"ending":"ENDING_RECORDED"}';
const UNKNOWN = '{"code":"ERROR_CODE_HANDLE_UNKNOWN","message":"no open execution of this run has this handle"}';
const ARGS = encodeUtf8('{"a":1}');

const execute = (expiry: string, more = "") =>
  `{"outcome":"OUTCOME_EXECUTE","decision":{"schemaVersion":"1.0","verdict":"VERDICT_ALLOW"},"execution":{"handle":"h-1",${expiry}"authorizedArguments":"eyJhIjoxfQ=="${more}}}`;
const expiring = (at: string, more = "") => execute(`"expiresAt":"${at}",`, more);
const answer = (path: string, status: number, raw: string): Scripted => ({ for: path, status, raw });

// In a clock's times, a reading that throws broke.
const THROWS = "throws";
const broke = new Error("the clock broke");

// clocked is a client whose clock reads each of times in turn, and the last
// from then on.
async function clocked(t: TestContext, times: string[], answers: Scripted[]) {
  const r = await serve(t, answers);
  let next = 0;
  const now = () => {
    const at = times[Math.min(next++, times.length - 1)];
    if (at === THROWS) throw broke;
    return new Date(at);
  };
  return { r, client: new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now }) };
}

const paths = (r: Receiver) => r.got.map((g) => g.path);

function oneUnsentAbort(r: Receiver, what: string) {
  assert.deepEqual(paths(r), [PATH_ADMIT, PATH_ABORT], what);
  assert.deepEqual(canonical(PATH_ABORT, r.got[1].body), { handle: "h-1", cause: "ABORT_CAUSE_NOT_SENT" }, what);
}

test("the tool starts only before the expiry, read with the answer and again before the tool", async (t) => {
  for (const [what, times, expiry, runs] of [
    ["the last millisecond before the expiry", [BEFORE], EXPIRY, true],
    // The clock holds whole milliseconds, so the real time may already be past
    // an expiry inside the one it reads.
    ["a nanosecond into the expiry's millisecond", [EXPIRY], "2026-10-11T12:05:00.000000001Z", false],
    ["the last nanosecond of the expiry's millisecond", [BEFORE], "2026-10-11T12:04:59.999999999Z", false],
    ["within the expiry's millisecond after the answer is read", [BEFORE, EXPIRY], "2026-10-11T12:05:00.000500Z", false],
    ["the millisecond before one the expiry is inside", [EXPIRY], "2026-10-11T12:05:00.001500Z", true],
    ["the expiry itself", [EXPIRY], EXPIRY, false],
    ["the expiry itself, within a second", [BEFORE], "2026-10-11T12:04:59.999Z", false],
    ["an hour past the expiry", ["2026-10-11T13:05:00Z"], EXPIRY, false],
    ["the expiry passes after the answer is read", [BEFORE, EXPIRY], EXPIRY, false],
    ["the clock goes back after the answer is read", [BEFORE, "2026-10-11T12:04:59.998Z"], EXPIRY, false],
    ["the clock reads no time", ["no time"], EXPIRY, false],
    ["the clock reads no time after the answer is read", [BEFORE, "no time"], EXPIRY, false],
  ] as [string, string[], string, boolean][]) {
    const second = runs ? answer(PATH_COMPLETE, 200, RECORDED) : answer(PATH_ABORT, 200, RECORDED);
    const { r, client } = await clocked(t, times, [answer(PATH_ADMIT, 200, expiring(expiry)), second]);
    let ran = 0;
    const res = await client.call("t", ARGS, () => {
      ran++;
      return { status: "COMPLETION_STATUS_SUCCESS" };
    });
    assert.deepEqual([ran, res.ran, res.error?.kind], runs ? [1, true, undefined] : [0, false, "aborted"], what);
    if (runs) {
      assert.deepEqual(paths(r), [PATH_ADMIT, PATH_COMPLETE], what);
    } else {
      assert.equal(res.error?.abortCause, "ABORT_CAUSE_NOT_SENT", what);
      oneUnsentAbort(r, what);
    }
  }
});

test("admit owes an abort for an expired execution, and another cause outranks the expiry", async (t) => {
  const obliged = expiring(EXPIRY, ',"obligations":[{"type":"x"}]');
  for (const [what, time, raw, args, owed] of [
    ["before the expiry", BEFORE, expiring(EXPIRY), '{"a":1}', undefined],
    ["the expiry itself", EXPIRY, expiring(EXPIRY), '{"a":1}', "ABORT_CAUSE_NOT_SENT"],
    ["the clock reads no time", "no time", expiring(EXPIRY), '{"a":1}', "ABORT_CAUSE_NOT_SENT"],
    ["expired with an obligation", EXPIRY, obliged, '{"a":1}', "ABORT_CAUSE_OBLIGATION"],
    ["expired with other bytes", EXPIRY, expiring(EXPIRY), '{"a":2}', "ABORT_CAUSE_ARGUMENTS_DIFFER"],
  ] as [string, string, string, string, string | undefined][]) {
    const { r, client } = await clocked(t, [time], [answer(PATH_ADMIT, 200, raw)]);
    const adm = await client.admit("t", encodeUtf8(args), { carry: "exact" });
    assert.equal(adm.abortOwed, owed, what);
    assert.equal(adm.handle, "h-1", what);
    assert.deepEqual(adm.expiresAt, { seconds: 1791720300n, nanos: 0 }, what);
    assert.equal(adm.authorized === undefined, owed !== undefined, what);
    assert.deepEqual(paths(r), [PATH_ADMIT], what);
  }
});

test("an unknown handle ends an expired execution, and is a refusal before the expiry", async (t) => {
  const spent = '{"code":"ERROR_CODE_HANDLE_SPENT","ending":"ENDING_ABANDONED"}';
  const unsent: Exec = () => {
    throw new NotSentError("dialling the tool failed");
  };
  for (const [what, times, status, raw, refusal, ending] of [
    ["unknown at the expiry", [EXPIRY], 404, UNKNOWN, undefined, undefined],
    ["unknown at the expiry, the tool not reached", [BEFORE, BEFORE, EXPIRY], 404, UNKNOWN, undefined, undefined],
    ["unknown before the expiry", [BEFORE], 404, UNKNOWN, 404, undefined],
    ["unknown and the clock reads no time", ["no time"], 404, UNKNOWN, 404, undefined],
    ["unknown and the clock then throws", [EXPIRY, THROWS], 404, UNKNOWN, 404, undefined],
    ["unknown, the tool not reached and the clock then throws", [BEFORE, BEFORE, THROWS], 404, UNKNOWN, 404, undefined],
    ["spent at the expiry", [EXPIRY], 409, spent, 409, "ENDING_ABANDONED"],
    ["unavailable at the expiry", [EXPIRY], 503, '{"code":"ERROR_CODE_UNAVAILABLE"}', 503, undefined],
    ["recorded at the expiry", [EXPIRY], 200, RECORDED, undefined, "ENDING_RECORDED"],
  ] as [string, string[], number, string, number | undefined, string | undefined][]) {
    const { r, client } = await clocked(t, times, [
      answer(PATH_ADMIT, 200, expiring(EXPIRY)), answer(PATH_ABORT, status, raw), answer(PATH_ABORT, 200, RECORDED),
    ]);
    const res = await client.call("t", ARGS, unsent);
    assert.deepEqual([res.error?.kind, res.error?.refusal?.status, res.ending, res.ran], ["aborted", refusal, ending, false], what);
    oneUnsentAbort(r, what);
  }
});

test("a clock that throws before the tool starts nothing, sends one abort and is thrown again", async (t) => {
  for (const [what, times, status, raw] of [
    ["with the answer", [THROWS], 200, RECORDED],
    ["with the answer, the handle unknown", [THROWS], 404, UNKNOWN],
    ["before the tool", [BEFORE, THROWS], 200, RECORDED],
    ["before the tool, the handle unknown", [BEFORE, THROWS], 404, UNKNOWN],
  ] as [string, string[], number, string][]) {
    const { r, client } = await clocked(t, times, [answer(PATH_ADMIT, 200, expiring(EXPIRY)), answer(PATH_ABORT, status, raw)]);
    let ran = 0;
    const call = client.call("t", ARGS, () => {
      ran++;
      return {};
    });
    await assert.rejects(call, (e) => e === broke, what);
    assert.equal(ran, 0, what);
    oneUnsentAbort(r, what);
  }
});

test("admit hands back the handle of an execution its clock threw on, and owes the abort", async (t) => {
  const { r, client } = await clocked(t, [THROWS], [answer(PATH_ADMIT, 200, expiring(EXPIRY))]);
  const adm = await client.admit("t", ARGS);
  assert.deepEqual([adm.handle, adm.abortOwed, adm.authorized], ["h-1", "ABORT_CAUSE_NOT_SENT", undefined]);
  assert.equal(adm.clockThrew?.error, broke);
  assert.deepEqual(paths(r), [PATH_ADMIT]);
});

test("a clock that cannot be read once the tool ran leaves one complete, at the start it was read before", async (t) => {
  const lost = new Error("lost");
  const at = "2026-10-11T12:04:59.999Z";
  for (const last of [THROWS, "no time"]) {
    for (const [what, exec, status, kind] of [
      ["the tool returned", () => ({ status: "COMPLETION_STATUS_SUCCESS" }), "COMPLETION_STATUS_SUCCESS", undefined],
      ["the tool returned nothing", () => undefined, "COMPLETION_STATUS_UNKNOWN", undefined],
      ["the tool threw", () => { throw lost; }, "COMPLETION_STATUS_UNKNOWN", "tool_error"],
      ["the tool rejected", () => Promise.reject(lost), "COMPLETION_STATUS_UNKNOWN", "tool_error"],
    ] as [string, Exec, string, string | undefined][]) {
      const { r, client } = await clocked(t, [BEFORE, BEFORE, last], [answer(PATH_ADMIT, 200, expiring(EXPIRY)), answer(PATH_COMPLETE, 200, RECORDED)]);
      const res = await client.call("t", ARGS, exec);
      assert.deepEqual([res.ran, res.error?.kind, res.ending], [true, kind, "ENDING_RECORDED"], `${what}: ${last}`);
      assert.equal(res.error?.toolError, kind && lost, what);
      assert.deepEqual(paths(r), [PATH_ADMIT, PATH_COMPLETE], what);
      assert.deepEqual(canonical(PATH_COMPLETE, r.got[1].body), { handle: "h-1", sentArguments: "eyJhIjoxfQ==", status, startedAt: at, endedAt: at }, what);
    }
  }
});

test("a Date the clock goes on moving is the instant it was read at", async (t) => {
  const r = await serve(t, [answer(PATH_ADMIT, 200, expiring(EXPIRY)), answer(PATH_COMPLETE, 200, RECORDED)]);
  const moving = new Date("2026-10-11T12:00:00Z");
  const client = new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now: () => moving });
  await client.call("t", ARGS, () => {
    moving.setTime(Date.parse("2026-10-11T12:01:00Z"));
    return {};
  });
  const body = canonical(PATH_COMPLETE, r.got[1].body);
  assert.deepEqual([body.startedAt, body.endedAt], ["2026-10-11T12:00:00Z", "2026-10-11T12:01:00Z"]);
});

test("complete goes out without a time neither the caller nor the clock can give", async (t) => {
  const { r, client } = await clocked(t, [THROWS], [answer(PATH_COMPLETE, 200, RECORDED), answer(PATH_COMPLETE, 200, RECORDED)]);
  const own = { status: "COMPLETION_STATUS_SUCCESS", startedAt: new Date(BEFORE), endedAt: new Date(BEFORE) };
  assert.deepEqual(await client.complete("h-1", ARGS, { status: own.status }), { ending: "ENDING_RECORDED" });
  assert.deepEqual(await client.complete("h-1", ARGS, own), { ending: "ENDING_RECORDED" });
  const sent = { handle: "h-1", sentArguments: "eyJhIjoxfQ==", status: own.status };
  assert.deepEqual(r.got.map((g) => canonical(PATH_COMPLETE, g.body)), [sent, { ...sent, startedAt: BEFORE, endedAt: BEFORE }]);
});

test("an EXECUTE whose expiry is absent or no time is malformed and sends nothing", async (t) => {
  for (const [what, raw] of [
    ["absent", execute("")],
    ["null", execute('"expiresAt":null,')],
    ["empty", expiring("")],
    ["no time", expiring("tomorrow")],
    ["a number", execute('"expiresAt":1791720300,')],
  ]) {
    const { r, client } = await clocked(t, [BEFORE], [answer(PATH_ADMIT, 200, raw)]);
    const res = await client.call("t", ARGS, () => {
      throw new Error("the tool was run");
    });
    assert.deepEqual([res.error?.kind, res.outcome, res.ran], ["malformed_answer", "OUTCOME_BLOCK", false], what);
    assert.deepEqual(paths(r), [PATH_ADMIT], what);
  }
});
