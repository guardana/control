import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { type Server, createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { type TestContext, test } from "node:test";
import { Client, type Exec, NotSentError } from "../src/client.ts";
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
  const { r, client } = await admitted(t);
  const res = await client.call("t", ARGS, () => {
    throw revoked.proxy;
  });
  assert.deepEqual([res.ran, res.error?.kind, res.ending], [true, "tool_error", "ENDING_RECORDED"]);
  assert.ok(res.error?.toolError === revoked.proxy);
  oneComplete(r, "COMPLETION_STATUS_UNKNOWN", "a revoked proxy");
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
