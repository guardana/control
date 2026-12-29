import assert from "node:assert/strict";
import { Buffer } from "node:buffer";
import { mkdtempSync, rmSync } from "node:fs";
import { type Server, createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { type TestContext, test } from "node:test";
import { Client, type Exec, NotSentError, type ToolResult } from "../src/client.ts";
import { encodeUtf8 } from "../src/json.ts";
import { PATH_ABORT, PATH_ADMIT, PATH_COMPLETE } from "../src/wire.ts";
import { canonical, harnessNow } from "./harness.ts";
import { type Receiver, type Scripted, serve } from "./receiver.ts";

const EXECUTE = '{"outcome":"OUTCOME_EXECUTE","decision":{"schemaVersion":"1.0","verdict":"VERDICT_ALLOW"},"execution":{"handle":"h-1","expiresAt":"2026-10-11T12:05:00Z","authorizedArguments":"eyJhIjoxfQ=="}}';
const RECORDED = '{"ending":"ENDING_RECORDED"}';
const ARGS = encodeUtf8('{"a":1}');
const NOW = "2026-10-11T12:00:10Z";
const complete = (raw = RECORDED, status = 200): Scripted => ({ for: PATH_COMPLETE, status, raw });

// admitted is a client whose one call is admitted, and the receiver that
// answers its complete with second.
async function admitted(t: TestContext, second = complete()): Promise<{ r: Receiver; client: Client }> {
  const r = await serve(t, [{ for: PATH_ADMIT, status: 200, raw: EXECUTE }, second]);
  return { r, client: new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now: harnessNow }) };
}

function oneComplete(r: Receiver, status: string, what: string, more: object = {}) {
  assert.deepEqual(r.got.map((g) => g.path), [PATH_ADMIT, PATH_COMPLETE], what);
  assert.deepEqual(canonical(PATH_COMPLETE, r.got[1].body), {
    handle: "h-1", sentArguments: "eyJhIjoxfQ==", status, startedAt: NOW, endedAt: NOW, ...more,
  }, what);
}

test("a confirmation is held to 1024 bytes of UTF-8 before anything writes it", async (t) => {
  const atBound = "\u017c".repeat(512);
  for (const [what, said, taken] of [
    ["1024 bytes", atBound, true],
    ["1025 bytes in 513 characters", `${atBound}x`, false],
    ["1025 characters", "x".repeat(1025), false],
    ["more than a JSON string can hold", "\0".repeat(1e8), false],
  ] as [string, string, boolean][]) {
    const { r, client } = await admitted(t);
    const res = await client.call("t", ARGS, () => ({ status: "COMPLETION_STATUS_SUCCESS", sideEffectConfirmation: said }));
    assert.deepEqual([res.ran, res.error?.badResult, res.ending], [true, taken ? undefined : true, "ENDING_RECORDED"], what);
    oneComplete(r, taken ? "COMPLETION_STATUS_SUCCESS" : "COMPLETION_STATUS_UNKNOWN", what, taken ? { sideEffectConfirmation: said } : {});
  }
});

test("what a tool throws is a tool error, whatever it is", async (t) => {
  const revoked = Proxy.revocable({}, {});
  revoked.revoke();
  for (const [what, thrown] of [["null", null], ["undefined", undefined], ["a number", 0], ["a revoked proxy", revoked.proxy]] as [string, unknown][]) {
    for (const exec of [() => { throw thrown; }, () => Promise.reject(thrown)] as Exec[]) {
      const { r, client } = await admitted(t);
      const res = await client.call("t", ARGS, exec);
      assert.deepEqual([res.ran, res.error?.kind, res.ending], [true, "tool_error", "ENDING_RECORDED"], what);
      assert.ok(res.error !== undefined && "toolError" in res.error && res.error.toolError === thrown, what);
      oneComplete(r, "COMPLETION_STATUS_UNKNOWN", what);
    }
  }
});

test("a result that throws as it is read is a bad result of a tool that ran, NotSentError included", async (t) => {
  for (const lost of [new Error("lost"), new NotSentError("late")]) {
    const { r, client } = await admitted(t);
    const res = await client.call("t", ARGS, () => ({ status: "COMPLETION_STATUS_SUCCESS", get startedAt(): Date { throw lost; } }));
    assert.deepEqual([res.ran, res.error?.kind, res.error?.badResult, res.error?.toolError], [true, "tool_error", true, lost], lost.message);
    oneComplete(r, "COMPLETION_STATUS_UNKNOWN", lost.message);
  }
});

test("a complete that fails too keeps the tool's error or the bad result", async (t) => {
  const lost = new Error("lost");
  const threw: Exec = () => {
    throw lost;
  };
  const bad: Exec = () => ({ resultHash: "tool output" });
  for (const [second, kind] of [
    [complete('{"code":"ERROR_CODE_UNAVAILABLE"}', 503), "refused"],
    [complete('{"ending":"ENDING_RECORD_FAILED"}'), "not_recorded"],
    [complete("not json"), "malformed_answer"],
  ] as [Scripted, string][]) {
    for (const [exec, toolError, badResult] of [[threw, lost, undefined], [bad, undefined, true]] as const) {
      const { r, client } = await admitted(t, second);
      const res = await client.call("t", ARGS, exec);
      assert.deepEqual([res.ran, res.error?.kind, res.error?.toolError, res.error?.badResult], [true, kind, toolError, badResult], kind);
      oneComplete(r, "COMPLETION_STATUS_UNKNOWN", kind);
    }
  }
});

test("a call hands back the tool's result, with the clock's time where the tool gave none", async (t) => {
  const own = new Date("2026-10-11T12:00:09Z");
  const at = harnessNow();
  for (const [what, told, want] of [
    ["no time of its own", { status: "COMPLETION_STATUS_FAILURE" }, { status: "COMPLETION_STATUS_FAILURE", startedAt: at, endedAt: at }],
    ["a start of its own", { startedAt: own }, { startedAt: own, endedAt: at }],
    ["an end of its own", { endedAt: own }, { startedAt: at, endedAt: own }],
    ["nothing", undefined, { startedAt: at, endedAt: at }],
    ["its output in place of a result", "output", { startedAt: at, endedAt: at }],
  ] as [string, unknown, object][]) {
    const { client } = await admitted(t);
    const res = await client.call("t", ARGS, () => told as ReturnType<Exec>);
    assert.deepEqual(res.result, want, what);
  }
});

const SWITCH = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: x\r\nConnection: Upgrade\r\n\r\n";
const http = (body: string) => `HTTP/1.1 200 OK\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n${body}`;

// writes is a server that answers the nth request with raw[n] as it stands
// and holds the connection open.
async function writes(t: TestContext, raw: string[]): Promise<string> {
  const dir = mkdtempSync(join(tmpdir(), "tsc"));
  let next = 0;
  const server: Server = createServer((c) => {
    t.after(() => c.destroy());
    c.on("error", () => {});
    c.once("data", () => c.write(raw[next++]));
  });
  const socket = join(dir, "s");
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  t.after(() => {
    server.close();
    rmSync(dir, { recursive: true, force: true });
  });
  return socket;
}

test("an answer that switches protocols is no answer, and ends the wait at once", { timeout: 10000 }, async (t) => {
  const client = async (...raw: string[]) => new Client({ socket: await writes(t, raw), token: "tok", timeoutMs: 60000, now: harnessNow });
  const adm = await (await client(SWITCH)).admit("t", ARGS);
  assert.deepEqual([adm.result.error?.kind, adm.handle], ["transport", undefined]);
  assert.equal((await (await client(SWITCH)).complete("h-1", ARGS, {})).error?.kind, "transport");
  assert.equal((await (await client(SWITCH)).abort("h-1", "ABORT_CAUSE_NOT_SENT")).error?.kind, "transport");
  const res = await (await client(http(EXECUTE), SWITCH)).call("t", ARGS, () => ({ status: "COMPLETION_STATUS_SUCCESS" }));
  assert.deepEqual([res.ran, res.error?.kind, res.ending], [true, "transport", undefined]);
});

test("the timeout ends the wait for an answer that began and does not go on", { timeout: 10000 }, async (t) => {
  for (const raw of ["HTTP/1.1 100 Continue\r\n\r\n", "HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\n{"]) {
    const client = new Client({ socket: await writes(t, [http(EXECUTE), raw]), token: "tok", timeoutMs: 300, now: harnessNow });
    const res = await client.call("t", ARGS, () => ({}));
    assert.deepEqual([res.ran, res.error?.kind], [true, "transport"], raw);
    assert.match(res.error?.message ?? "", /no answer within 300 ms/, raw);
  }
});

test("an admission that owes an abort carries an error of its own", async (t) => {
  const obliged = EXECUTE.replace('"handle"', '"obligations":[{"type":"x"}],"handle"');
  const broke = new Error("the clock broke");
  for (const [what, raw, now, args, owed] of [
    ["an obligation", obliged, harnessNow, '{"a":1}', "ABORT_CAUSE_OBLIGATION"],
    ["other bytes", EXECUTE, harnessNow, '{"a":2}', "ABORT_CAUSE_ARGUMENTS_DIFFER"],
    ["expired", EXECUTE, () => new Date("2026-10-11T12:05:00Z"), '{"a":1}', "ABORT_CAUSE_NOT_SENT"],
    ["the clock threw", EXECUTE, () => { throw broke; }, '{"a":1}', "ABORT_CAUSE_NOT_SENT"],
  ] as [string, string, () => Date, string, string][]) {
    const r = await serve(t, [{ for: PATH_ADMIT, status: 200, raw }, { for: PATH_ABORT, status: 200, raw: RECORDED }]);
    const client = new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now });
    const adm = await client.admit("t", encodeUtf8(args), { carry: "exact" });
    assert.deepEqual([adm.result.error?.kind, adm.result.error?.abortCause], ["abort_owed", undefined], what);
    assert.deepEqual([adm.handle, adm.abortOwed, adm.authorized, r.got.length], ["h-1", owed, undefined, 1], what);
  }
});

const HASH = `sha256:${"a".repeat(64)}`;
const EARLIER = "2026-10-11T12:00:09Z";
const REPORTED = { status: "COMPLETION_STATUS_SUCCESS", startedAt: EARLIER, endedAt: EARLIER, resultHash: HASH, sideEffectConfirmation: "done" };
const MEMBERS = ["status", "startedAt", "endedAt", "resultHash", "sideEffectConfirmation"];

// changing is a result whose members answer what REPORTED says the first time
// they are read and something else after, on the object itself or inherited,
// with the reads of each counted in reads.
function changing(where: "own" | "inherited", reads: Record<string, number>): ToolResult {
  const first: Record<string, unknown> = { ...REPORTED, startedAt: new Date(EARLIER), endedAt: new Date(EARLIER) };
  const later: Record<string, unknown> = {
    status: "COMPLETION_STATUS_FAILURE", startedAt: new Date(0), endedAt: new Date(0), resultHash: "tool output", sideEffectConfirmation: "x".repeat(5000),
  };
  const r = {};
  for (const name of MEMBERS) {
    reads[name] = 0;
    Object.defineProperty(r, name, { enumerable: true, get: () => (reads[name]++ === 0 ? first : later)[name] });
  }
  return where === "own" ? r : Object.create(r);
}
const ONCE = { status: 1, startedAt: 1, endedAt: 1, resultHash: 1, sideEffectConfirmation: 1 };

// completing is a client and the receiver that answers its one complete.
async function completing(t: TestContext): Promise<{ r: Receiver; client: Client }> {
  const r = await serve(t, [complete()]);
  return { r, client: new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now: harnessNow }) };
}

function onlyComplete(r: Receiver, want: object, what: string) {
  assert.deepEqual(r.got.map((g) => g.path), [PATH_COMPLETE], what);
  assert.deepEqual(canonical(PATH_COMPLETE, r.got[0].body), { handle: "h-1", sentArguments: "eyJhIjoxfQ==", ...want }, what);
}

test("complete reads each member of a result once", async (t) => {
  for (const where of ["own", "inherited"] as const) {
    const reads: Record<string, number> = {};
    const { r, client } = await completing(t);
    const done = await client.complete("h-1", ARGS, changing(where, reads));
    assert.deepEqual(reads, ONCE, where);
    assert.deepEqual(done, { ending: "ENDING_RECORDED" }, where);
    onlyComplete(r, REPORTED, where);
  }
});

test("a call reads each member of a result once and hands back what it sent", async (t) => {
  for (const where of ["own", "inherited"] as const) {
    const reads: Record<string, number> = {};
    const { r, client } = await admitted(t);
    const res = await client.call("t", ARGS, () => changing(where, reads));
    assert.deepEqual(reads, ONCE, where);
    assert.deepEqual([res.ran, res.error, res.ending], [true, undefined, "ENDING_RECORDED"], where);
    oneComplete(r, REPORTED.status, where, REPORTED);
    assert.deepEqual(res.result, { ...REPORTED, startedAt: new Date(EARLIER), endedAt: new Date(EARLIER) }, where);
  }
});

test("a Date a tool goes on moving is handed back as the time that was sent", async (t) => {
  const moving = new Date(EARLIER);
  const { r, client } = await admitted(t);
  const res = await client.call("t", ARGS, () => ({ status: REPORTED.status, startedAt: moving, endedAt: moving }));
  moving.setTime(0);
  oneComplete(r, REPORTED.status, "a moving Date", { startedAt: EARLIER, endedAt: EARLIER });
  assert.deepEqual([res.result?.startedAt, res.result?.endedAt], [new Date(EARLIER), new Date(EARLIER)]);
});

test("a result that throws as complete reads it is completed UNKNOWN once", async (t) => {
  const revoked = Proxy.revocable({}, {});
  revoked.revoke();
  const lost = new NotSentError("late");
  const threw = new Error("the tool's own");
  const good = { status: REPORTED.status, resultHash: HASH, sideEffectConfirmation: "done", startedAt: new Date(EARLIER), endedAt: new Date(EARLIER) };
  const cases = MEMBERS.map((name) => [name, Object.defineProperty({ ...good }, name, { get: () => { throw lost; } })] as [string, ToolResult]);
  for (const [what, result] of [...cases, ["a revoked proxy", revoked.proxy]] as [string, ToolResult][]) {
    for (const thrown of [undefined, { error: threw }]) {
      const { r, client } = await completing(t);
      const done = await client.complete("h-1", ARGS, result, thrown);
      assert.deepEqual([done.ending, done.error?.kind, done.error?.badResult], ["ENDING_RECORDED", "tool_error", true], what);
      if (thrown !== undefined) {
        assert.ok(done.error?.toolError === threw, what);
      } else if (what !== "a revoked proxy") {
        assert.ok(done.error?.toolError === lost, what);
      }
      onlyComplete(r, { status: "COMPLETION_STATUS_UNKNOWN", startedAt: NOW, endedAt: NOW }, what);
    }
  }
});

test("a complete given what is no result says nothing of the run", async (t) => {
  for (const said of [undefined, null, "output", 7, ["output"]]) {
    const { r, client } = await completing(t);
    assert.deepEqual(await client.complete("h-1", ARGS, said as unknown as ToolResult), { ending: "ENDING_RECORDED" }, String(said));
    onlyComplete(r, { status: "COMPLETION_STATUS_UNKNOWN", startedAt: NOW, endedAt: NOW }, String(said));
  }
});

// telling is held with two members of its own whose reads it notes in read. A
// copy of its members, one for each byte or element, reads them too.
function telling(held: object): { held: ToolResult; read: string[] } {
  const read: string[] = [];
  for (const [name, value] of [["status", REPORTED.status], ["receipt", "r-1"]]) {
    Object.defineProperty(held, name, { enumerable: true, get: () => { read.push(name); return value; } });
  }
  return { held, read };
}

test("bytes or an array in place of a result say nothing, and none of their members is read", async (t) => {
  for (const [what, make] of [
    ["a Buffer of ten million bytes", () => Buffer.alloc(1e7)],
    ["an array of ten million", () => new Array(1e7).fill(0)],
    ["a DataView", () => new DataView(new ArrayBuffer(8))],
    ["an empty array", () => []],
  ] as [string, () => object][]) {
    const called = telling(make());
    const { r, client } = await admitted(t);
    const res = await client.call("t", ARGS, () => called.held);
    assert.deepEqual(called.read, [], what);
    assert.deepEqual([res.ran, res.error, res.ending], [true, undefined, "ENDING_RECORDED"], what);
    assert.deepEqual(res.result, { startedAt: harnessNow(), endedAt: harnessNow() }, what);
    oneComplete(r, "COMPLETION_STATUS_UNKNOWN", what);

    const given = telling(make());
    const direct = await completing(t);
    assert.deepEqual(await direct.client.complete("h-1", ARGS, given.held), { ending: "ENDING_RECORDED" }, what);
    assert.deepEqual(given.read, [], what);
    onlyComplete(direct.r, { status: "COMPLETION_STATUS_UNKNOWN", startedAt: NOW, endedAt: NOW }, what);
  }
});

test("a call hands back what a result holds beside the members a complete reports", async (t) => {
  const receipt = { number: 7 };
  const { r, client } = await admitted(t);
  const res = await client.call("t", ARGS, () => ({ ...REPORTED, startedAt: new Date(EARLIER), endedAt: new Date(EARLIER), receipt, note: "kept" }));
  assert.deepEqual(res.result, { ...REPORTED, startedAt: new Date(EARLIER), endedAt: new Date(EARLIER), receipt, note: "kept" });
  assert.ok((res.result as { receipt?: object }).receipt === receipt);
  assert.equal(res.error, undefined);
  oneComplete(r, REPORTED.status, "a receipt", REPORTED);
});

// watched is a Proxy for target and the traps anything set off on it.
function watched(target: object, answers: ProxyHandler<object> = {}): { proxy: object; traps: string[] } {
  const traps: string[] = [];
  const handler = new Proxy(answers, {
    get(own, trap) {
      traps.push(String(trap));
      return Reflect.get(own, trap);
    },
  });
  return { proxy: new Proxy(target, handler), traps };
}

test("what a tool throws is never asked what it is", async (t) => {
  const asking: [string, (thrown: object) => Exec][] = [
    ["thrown", (thrown) => () => { throw thrown; }],
    ["rejected with", (thrown) => () => Promise.reject(thrown)],
    ["thrown as its result is read", (thrown) => () => ({ get status(): string { throw thrown; } })],
  ];
  for (const [how, exec] of asking) {
    for (const [what, made] of [
      ["an object", () => watched({})],
      ["a function", () => watched(() => {})],
      ["a stand-in for a NotSentError", () => watched(new NotSentError("dialling the tool failed"))],
      ["one that claims to be a NotSentError", () => watched({}, { getPrototypeOf: () => NotSentError.prototype })],
    ] as [string, () => ReturnType<typeof watched>][]) {
      const { proxy, traps } = made();
      const { r, client } = await admitted(t);
      const res = await client.call("t", ARGS, exec(proxy));
      assert.deepEqual(traps, [], `${what}, ${how}`);
      assert.deepEqual([res.ran, res.error?.kind, res.ending], [true, "tool_error", "ENDING_RECORDED"], `${what}, ${how}`);
      assert.ok(res.error?.toolError === proxy, `${what}, ${how}`);
      oneComplete(r, "COMPLETION_STATUS_UNKNOWN", `${what}, ${how}`);
    }
  }
  const { proxy, traps } = watched({});
  const { r, client } = await completing(t);
  const done = await client.complete("h-1", ARGS, { status: REPORTED.status }, { error: proxy });
  assert.deepEqual([traps, done.error?.kind], [[], "tool_error"]);
  assert.ok(done.error?.toolError === proxy);
  onlyComplete(r, { status: "COMPLETION_STATUS_UNKNOWN", startedAt: NOW, endedAt: NOW }, "given to complete");
});

test("a NotSentError or a subclass of it aborts the call, and what only inherits from one does not", async (t) => {
  class DialError extends NotSentError {
    get name(): string {
      throw new Error("asked for its name");
    }
  }
  for (const thrown of [new NotSentError("dialling the tool failed"), new DialError("no route")]) {
    for (const exec of [() => { throw thrown; }, () => Promise.reject(thrown)] as Exec[]) {
      const r = await serve(t, [{ for: PATH_ADMIT, status: 200, raw: EXECUTE }, { for: PATH_ABORT, status: 200, raw: RECORDED }]);
      const client = new Client({ socket: r.socket, token: "tok", timeoutMs: 5000, now: harnessNow });
      const res = await client.call("t", ARGS, exec);
      assert.deepEqual([res.ran, res.error?.kind, res.error?.abortCause], [false, "aborted", "ABORT_CAUSE_NOT_SENT"], thrown.message);
      assert.deepEqual(r.got.map((g) => g.path), [PATH_ADMIT, PATH_ABORT], thrown.message);
    }
  }
  const { r, client } = await admitted(t);
  const res = await client.call("t", ARGS, () => {
    throw Object.create(NotSentError.prototype);
  });
  assert.deepEqual([res.ran, res.error?.kind], [true, "tool_error"]);
  oneComplete(r, "COMPLETION_STATUS_UNKNOWN", "an heir no constructor made");
});

test("what a tool's result or error holds beside the contract's members is not sent, said or printed", async (t) => {
  const SECRET = "tool-output-4711";
  const printed = [t.mock.method(process.stdout, "write"), t.mock.method(process.stderr, "write")];
  for (const [what, exec, bad] of [
    ["another member", () => ({ status: REPORTED.status, value: SECRET, message: SECRET }), false],
    ["a status of its own", () => ({ status: SECRET }), false],
    ["a hash that is none", () => ({ status: REPORTED.status, resultHash: SECRET }), true],
    ["a confirmation past the bound", () => ({ status: REPORTED.status, sideEffectConfirmation: SECRET.repeat(100) }), true],
    ["a confirmation that is no text", () => ({ status: REPORTED.status, sideEffectConfirmation: { toString: () => SECRET, toJSON: () => SECRET } }), true],
    ["a time that is none", () => ({ status: REPORTED.status, startedAt: SECRET }), true],
    ["an accessor's error", () => ({ get status(): string { throw new Error(SECRET); } }), true],
    ["an error", () => { throw new Error(SECRET); }, true],
    ["a text it threw", () => { throw SECRET; }, true],
  ] as [string, Exec, boolean][]) {
    const { r, client } = await admitted(t);
    const res = await client.call("t", ARGS, exec);
    assert.deepEqual([res.ran, res.error?.kind], [true, bad ? "tool_error" : undefined], what);
    assert.ok(!(res.error?.message ?? "").includes(SECRET), what);
    assert.equal(r.got.length, 2, what);
    assert.ok(!Buffer.from(r.got[1].body).toString("latin1").includes(SECRET), what);
  }
  for (const { mock } of printed) {
    assert.ok(!mock.calls.some((c) => String(c.arguments[0]).includes(SECRET)), "something was printed");
  }
});

// It has no function, so it fails, and it passes for failing with that text alone.
test("a test registered with no function is refused", { expectFailure: /the test is registered with no function/ });
