// A client of the enforcement API: one run speaking to one receiver over its
// Unix socket. It runs a tool only on an EXECUTE answer it can read in full,
// with exactly the authorized bytes, and never sends an admit, a complete or
// an abort twice.

import { Buffer } from "node:buffer";
import { request } from "node:http";
import { encodeUtf8 } from "./json.ts";
import { type Decoded, type Schema, type Seconds, encodeMessage } from "./protojson.ts";
import {
  API_VERSION, AbortCause, AbortRequest, AbortResponse, AdmitRequest, AdmitResponse, CompleteRequest, CompleteResponse,
  CompletionStatus, Ending, ErrorCode, MAX_ANSWER_BYTES, PATH_ABORT, PATH_ADMIT, PATH_COMPLETE,
  RUN_TOKEN_HEADER, type Answer, type Refusal, decodeAnswer, declared,
} from "./wire.ts";

export class ConfigError extends Error {}

// What a tool throws when it knows its bytes never left, so the call is
// aborted instead of completed. Any other error means it cannot tell.
export class NotSentError extends Error {}

export interface ClientConfig {
  socket: string;
  token: string;
  // Bounds each request, including the complete or abort sent after the
  // caller gave up.
  timeoutMs: number;
  // The clock an execution's expiry is held to, and the start and end of a
  // run that does not report its own. A clock coarser than a millisecond can
  // start a tool late by up to its own unit. Absent, it is the system clock.
  now?: () => Date;
}

// What a tool reports of one run. A status that is not a declared
// COMPLETION_STATUS_ name other than UNSPECIFIED is completed as UNKNOWN; a
// missing time is the client's clock. resultHash is absent or "sha256:" and
// 64 lower-case hex digits, a time a Date in years 1 to 9999 and the
// confirmation a well-formed string of at most 1024 bytes of UTF-8. With
// anything else the run is completed UNKNOWN with neither the hash nor the
// confirmation, and the error says badResult.
export interface ToolResult {
  status?: string;
  startedAt?: Date;
  endedAt?: Date;
  resultHash?: string;
  sideEffectConfirmation?: string;
}

export type Exec = (authorized: Uint8Array, signal: AbortSignal) => ToolResult | Promise<ToolResult>;

// The error kinds a call returns; none is no error.
export type ErrorKind =
  | "blocked" | "pending" | "refused" | "aborted" | "abort_owed" | "not_recorded" | "malformed_answer" | "tool_error"
  | "transport" | "cancelled";

export interface CallError {
  kind: ErrorKind;
  message: string;
  // The receiver's refusal, when one was answered.
  refusal?: Refusal;
  // The cause of an abort the client sent.
  abortCause?: string;
  // What the tool threw, or its result as it was read. It and badResult are
  // set whatever became of the complete.
  toolError?: unknown;
  // The tool's result could not be reported as it stood.
  badResult?: boolean;
}

export interface CallResult {
  // As this client read it: anything but EXECUTE or PENDING reads as BLOCK.
  outcome: "OUTCOME_EXECUTE" | "OUTCOME_BLOCK" | "OUTCOME_PENDING";
  decision?: Decoded;
  pending?: { approvalId: string; actionDigest: string; expiresAt?: Seconds; retryAfter?: Seconds };
  // The tool was run, so an effect may have happened.
  ran: boolean;
  result?: ToolResult;
  // How the receiver said the execution ended, when it named a declared
  // ending: from a complete or abort answer, or a HANDLE_SPENT refusal.
  ending?: string;
  error?: CallError;
}

export interface Admission {
  result: CallResult;
  handle?: string;
  authorized?: Uint8Array;
  // Present whenever handle is: the first instant the receiver no longer
  // knows handle at, so the tool starts before it or not at all.
  expiresAt?: Seconds;
  // The cause of the abort the caller owes instead of a run.
  abortOwed?: string;
  // What the clock threw as the answer was read, when that is why the abort
  // is owed.
  clockThrew?: { error: unknown };
}

type Reply = { kind: "answer"; status: number; body: Uint8Array } | { kind: "transport"; reason: string };

const RESULT_HASH = /^sha256:[0-9a-f]{64}$/;
// The receiver's bound on a confirmation.
const MAX_CONFIRMATION_BYTES = 1024;
const quiet = new AbortController().signal;

export class Client {
  #socket: string;
  #token: string;
  #timeoutMs: number;
  #now: () => Date;
  // The clock's reading as the answer of an admission was read.
  #readAt = new WeakMap<Admission, Date>();

  constructor(config: ClientConfig) {
    if (!config.socket) throw new ConfigError("no socket path");
    if (!config.token) throw new ConfigError("no run token");
    if (!/^[\x21-\x7e]+$/.test(config.token)) throw new ConfigError("the run token holds a byte a header value cannot carry");
    // Node's timers fire at once for a delay above 2^31-1 ms.
    if (!Number.isInteger(config.timeoutMs) || config.timeoutMs < 1 || config.timeoutMs > 2147483647) {
      throw new ConfigError("the request timeout must be a whole number from 1 to 2147483647 milliseconds");
    }
    this.#socket = config.socket;
    this.#token = config.token;
    this.#timeoutMs = config.timeoutMs;
    const now = config.now ?? (() => new Date());
    // A copy, so a Date the clock goes on moving stays the instant it was
    // read at; what is no Date is copied as no time.
    this.#now = () => new Date(milliseconds(now()));
  }

  // call admits tool with args and, on an EXECUTE it can act on, runs exec and
  // reports the run with one complete; it aborts instead when the execution
  // carries an obligation, carries no authorized bytes, has expired, or the
  // caller's signal fired before the answer was read. The expiry is read
  // again directly before exec, where a clock that went back since the answer
  // is no leave to start. When the clock throws at either, call sends the
  // abort and rejects with what it threw; once exec was entered it never
  // rejects. error is absent only when exec returned, nothing it returned was
  // refused as a badResult and the receiver answered ENDING_RECORDED. A return
  // that is no ToolResult, such as a string, a number or an array, reads as one
  // that says nothing: the run is completed UNKNOWN, with no error for it.
  async call(tool: string, args: Uint8Array, exec: Exec, options: { signal?: AbortSignal } = {}): Promise<CallResult> {
    const adm = await this.admit(tool, args, { signal: options.signal, carry: "authorized" });
    if (adm.abortOwed !== undefined) {
      const aborted = await this.#abortCall(adm, adm.abortOwed);
      if (adm.clockThrew !== undefined) {
        throw adm.clockThrew.error;
      }
      return aborted;
    }
    if (adm.result.error !== undefined) {
      return adm.result;
    }
    return this.#run(adm, exec, options.signal);
  }

  // admit sends one admit and never a complete or an abort. A result with no
  // error lets the caller run the tool with exactly authorized and report it
  // with one complete on handle; with an error of kind abort_owed, abortOwed
  // names the cause of the one abort the caller must send on handle instead,
  // and with any other nothing is owed. expiresAt was held to the clock as
  // the answer was read; a caller that starts the tool later holds it again.
  async admit(
    tool: string,
    args: Uint8Array,
    options: { signal?: AbortSignal; requestKey?: string; carry?: "authorized" | "exact" } = {},
  ): Promise<Admission> {
    const result: CallResult = { outcome: "OUTCOME_BLOCK", ran: false };
    if (options.signal?.aborted) {
      result.error = { kind: "cancelled", message: "the caller gave up before the admit was sent" };
      return { result };
    }
    const body = encodeMessage({ tool, arguments: args, requestKey: options.requestKey ?? "" }, AdmitRequest);
    const answer = await this.#exchange(PATH_ADMIT, body, AdmitResponse);
    if (answer.kind !== "message") {
      result.error = answerError(answer);
      return { result };
    }
    const m = answer.message;
    result.decision = m.decision as Decoded | undefined;
    if (m.outcome === 3) {
      const p = (m.pending as Decoded | undefined) ?? {};
      result.outcome = "OUTCOME_PENDING";
      result.pending = {
        approvalId: (p.approvalId as string) ?? "",
        actionDigest: (p.actionDigest as string) ?? "",
        expiresAt: p.expiresAt as Seconds | undefined,
        retryAfter: p.retryAfter as Seconds | undefined,
      };
      result.error = { kind: "pending", message: "the call is held for approval" };
      return { result };
    }
    if (m.outcome !== 1) {
      result.error = { kind: "blocked", message: "the call was blocked" };
      return { result };
    }
    if (m.decision === undefined) {
      result.error = { kind: "malformed_answer", message: "an EXECUTE answer with no decision" };
      return { result };
    }
    const ex = (m.execution as Decoded | undefined) ?? {};
    const handle = (ex.handle as string | undefined) ?? "";
    if (handle === "") {
      result.error = { kind: "malformed_answer", message: "an EXECUTE answer with no handle" };
      return { result };
    }
    const expiresAt = ex.expiresAt as Seconds | undefined;
    if (expiresAt === undefined) {
      result.error = { kind: "malformed_answer", message: "an EXECUTE answer with no expiry" };
      return { result };
    }
    result.outcome = "OUTCOME_EXECUTE";
    const authorized = (ex.authorizedArguments as Uint8Array | undefined) ?? new Uint8Array();
    let owed: string | undefined;
    let clockThrew: { error: unknown } | undefined;
    let readAt: Date | undefined;
    if (((ex.obligations as unknown[] | undefined) ?? []).length > 0) {
      owed = "ABORT_CAUSE_OBLIGATION";
    } else if (authorized.length === 0 || (options.carry !== "authorized" && !sameBytes(authorized, args))) {
      owed = "ABORT_CAUSE_ARGUMENTS_DIFFER";
    } else {
      try {
        if (options.signal?.aborted || expired(expiresAt, (readAt = this.#now())) !== false) {
          owed = "ABORT_CAUSE_NOT_SENT";
        }
      } catch (error) {
        owed = "ABORT_CAUSE_NOT_SENT";
        clockThrew = { error };
      }
    }
    if (owed !== undefined) {
      result.error = { kind: "abort_owed", message: `the execution is owed an abort: ${owed}` };
      return { result, handle, expiresAt, abortOwed: owed, clockThrew };
    }
    const adm: Admission = { result, handle, expiresAt, authorized };
    this.#readAt.set(adm, readAt as Date);
    return adm;
  }

  async #run(adm: Admission, exec: Exec, signal?: AbortSignal): Promise<CallResult> {
    const result = adm.result;
    const authorized = adm.authorized as Uint8Array;
    const handed = authorized.slice();
    let started: Date;
    try {
      started = this.#now();
    } catch (e) {
      await this.#abortCall(adm, "ABORT_CAUSE_NOT_SENT");
      throw e;
    }
    // A clock that went back no longer says how much of the execution's
    // lifetime has passed.
    if (expired(adm.expiresAt, started) !== false || started < (this.#readAt.get(adm) as Date)) {
      return this.#abortCall(adm, "ABORT_CAUSE_NOT_SENT");
    }
    let returned: unknown;
    let thrown: { error: unknown } | undefined;
    try {
      returned = await exec(handed, signal ?? quiet);
    } catch (error) {
      if (saysNotSent(error)) {
        return this.#abortCall(adm, "ABORT_CAUSE_NOT_SENT");
      }
      thrown = { error };
    }
    let told: ToolResult = {};
    let unread: { error: unknown } | undefined;
    try {
      // A string would be copied character by character.
      told = typeof returned === "string" ? {} : { ...(returned as ToolResult) };
    } catch (error) {
      unread = { error };
    }
    // From here the complete is owed whatever the clock or the result does: a
    // call that rejects would not say the tool ran.
    const ended = this.#timeNow() ?? started;
    result.ran = true;
    result.result = { ...told, startedAt: told.startedAt ?? started, endedAt: told.endedAt ?? ended };
    const done = await this.#report(adm.handle as string, authorized, told, started, ended, thrown, unread);
    result.ending = done.ending;
    if (done.error !== undefined) {
      result.error = done.error;
    }
    return result;
  }

  // complete sends one complete for handle, reporting sent as the bytes that
  // left. A tool that threw could not tell whether the effect happened, so the
  // status is UNKNOWN. error is absent only when r was not refused as a
  // badResult, the tool did not throw and the receiver answered
  // ENDING_RECORDED. A string, a number or an array passed as r reads as one
  // that says nothing: the run is completed UNKNOWN, with no error for it. A
  // time neither r nor the clock gives is left out.
  async complete(handle: string, sent: Uint8Array, r: ToolResult, thrown?: { error: unknown }): Promise<{ ending?: string; error?: CallError }> {
    const now = this.#timeNow();
    return this.#report(handle, sent, r, now, now, thrown);
  }

  // #report sends the complete, with started and ended in place of a time r
  // does not give or that cannot be reported. unread is what r threw as it was
  // read.
  async #report(
    handle: string, sent: Uint8Array, r: ToolResult, started?: Date, ended?: Date, thrown?: { error: unknown },
    unread?: { error: unknown },
  ): Promise<{ ending?: string; error?: CallError }> {
    let status = CompletionStatus.values.get(r.status ?? "") ?? 0;
    if (status === 0 || thrown !== undefined) {
      status = CompletionStatus.values.get("COMPLETION_STATUS_UNKNOWN") as number;
    }
    const bad = unread !== undefined || !reportable(r);
    const failed = thrown ?? unread;
    const own = { ...(failed && { toolError: failed.error }), ...(bad && { badResult: true }) };
    const req: Decoded = {
      handle,
      sentArguments: sent,
      status: bad ? CompletionStatus.values.get("COMPLETION_STATUS_UNKNOWN") : status,
      startedAt: toSeconds(r.startedAt) ?? toSeconds(started),
      endedAt: toSeconds(r.endedAt) ?? toSeconds(ended),
      resultHash: bad ? "" : (r.resultHash ?? ""),
      sideEffectConfirmation: bad ? "" : (r.sideEffectConfirmation ?? ""),
    };
    const answer = await this.#exchange(PATH_COMPLETE, encodeMessage(req, CompleteRequest), CompleteResponse);
    if (answer.kind !== "message") {
      return { ending: refusedEnding(answer), error: { ...answerError(answer), ...own } };
    }
    const n = answer.message.ending as number | undefined;
    const ending = declared(Ending, n);
    if (n !== 1) {
      return { ending, error: { kind: "not_recorded", message: `the closing record did not land: ${ending ?? "an unspecified ending"}`, ...own } };
    }
    if (thrown !== undefined || bad) {
      return { ending, error: { kind: "tool_error", message: thrown !== undefined ? "the tool failed" : "the tool's result cannot be reported", ...own } };
    }
    return { ending };
  }

  // abort sends one abort for handle with cause, a declared ABORT_CAUSE_ name.
  async abort(handle: string, cause: string): Promise<{ ending?: string; error?: CallError }> {
    const n = AbortCause.values.get(cause);
    if (n === undefined || n === 0) {
      throw new ConfigError(`${cause} is not an abort cause`);
    }
    const answer = await this.#exchange(PATH_ABORT, encodeMessage({ handle, cause: n }, AbortRequest), AbortResponse);
    if (answer.kind !== "message") {
      return { ending: refusedEnding(answer), error: answerError(answer) };
    }
    return { ending: declared(Ending, answer.message.ending as number | undefined) };
  }

  // #abortCall sends the one abort. The receiver forgets an execution at its
  // expiry and records it abandoned, so an unknown handle is then how it
  // ended and no refusal of the abort.
  async #abortCall(adm: Admission, cause: string): Promise<CallResult> {
    const result = adm.result;
    const done = await this.abort(adm.handle as string, cause);
    result.ending = done.ending;
    const e = done.error;
    if (e !== undefined && e.kind !== "refused") {
      result.error = { ...e, abortCause: cause };
    } else if (declared(ErrorCode, e?.refusal?.code) === "ERROR_CODE_HANDLE_UNKNOWN" && expired(adm.expiresAt, this.#timeNow()) === true) {
      result.error = { kind: "aborted", message: `the execution was aborted: ${cause}: the execution had expired`, abortCause: cause };
    } else {
      result.error = { kind: "aborted", message: `the execution was aborted: ${cause}`, abortCause: cause, refusal: e?.refusal };
    }
    return result;
  }

  // #timeNow is the clock's time, or undefined when it throws or reads none.
  #timeNow(): Date | undefined {
    try {
      const now = this.#now();
      return toSeconds(now) === undefined ? undefined : now;
    } catch {
      return undefined;
    }
  }

  async #exchange(path: string, body: string, schema: Schema): Promise<Answer | { kind: "transport"; reason: string }> {
    const reply = await this.#post(path, body);
    if (reply.kind === "transport") {
      return reply;
    }
    return decodeAnswer(reply.status, reply.body, schema);
  }

  // #post is detached from the caller's signal and bounded by the client's
  // timeout: an answer lost to the caller giving up would leave an execution
  // only the receiver's sweep can close, and only as unknown.
  #post(path: string, body: string): Promise<Reply> {
    const payload = encodeUtf8(body);
    return new Promise((resolve) => {
      let answering = false;
      // Resolving again does nothing, so the first to settle is the reply.
      const settle = (r: Reply) => {
        clearTimeout(timer);
        resolve(r);
      };
      const req = request({
        socketPath: this.#socket,
        path,
        method: "POST",
        agent: false,
        headers: { "Content-Type": "application/json", "Content-Length": payload.length, [RUN_TOKEN_HEADER]: this.#token },
      });
      req.on("error", (e) => settle({ kind: "transport", reason: e.message }));
      // Node closes a connection whose answer switches protocols with neither
      // a response nor an error. A response ends by its own events, which may
      // follow the request's close.
      req.on("close", () => {
        if (!answering) {
          settle({ kind: "transport", reason: "the connection closed with no answer" });
        }
      });
      req.on("response", (res) => {
        answering = true;
        const chunks: Buffer[] = [];
        let size = 0;
        res.on("data", (c: Buffer) => {
          size += c.length;
          if (size > MAX_ANSWER_BYTES) {
            settle({ kind: "answer", status: res.statusCode ?? 0, body: new Uint8Array(MAX_ANSWER_BYTES + 1) });
            req.destroy();
            return;
          }
          chunks.push(c);
        });
        res.on("error", (e) => settle({ kind: "transport", reason: e.message }));
        res.on("aborted", () => settle({ kind: "transport", reason: "the answer was cut off" }));
        res.on("end", () => settle({ kind: "answer", status: res.statusCode ?? 0, body: new Uint8Array(Buffer.concat(chunks)) }));
      });
      const timer = setTimeout(() => {
        settle({ kind: "transport", reason: `no answer within ${this.#timeoutMs} ms` });
        req.destroy();
      }, this.#timeoutMs);
      req.end(payload);
    });
  }
}

function sameBytes(a: Uint8Array, b: Uint8Array): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

// expired says whether now is at or past expiresAt, so the expiry itself is
// already too late. A Date drops what is under a millisecond, so the expiry is
// cut to one too: the tool may be stopped early and never starts late. It is
// undefined when either is no time, which is no leave to start.
function expired(expiresAt: Seconds | undefined, now: Date | undefined): boolean | undefined {
  const at = toSeconds(now);
  if (expiresAt === undefined || at === undefined) {
    return undefined;
  }
  const expiry = expiresAt.nanos - (expiresAt.nanos % 1000000);
  return at.seconds === expiresAt.seconds ? at.nanos >= expiry : at.seconds > expiresAt.seconds;
}

// saysNotSent guards instanceof, which throws on a revoked Proxy.
function saysNotSent(thrown: unknown): boolean {
  try {
    return thrown instanceof NotSentError;
  } catch {
    return false;
  }
}

// reportable says whether a complete can carry what r says, which a tool
// written in JavaScript can make anything. Judged before the text is written,
// since writing one long enough throws.
function reportable(r: ToolResult): boolean {
  const hash: unknown = r.resultHash === undefined ? "" : r.resultHash;
  const said: unknown = r.sideEffectConfirmation ?? "";
  return typeof hash === "string" && (hash === "" || RESULT_HASH.test(hash)) &&
    typeof said === "string" && said.isWellFormed() &&
    Buffer.byteLength(said) <= MAX_CONFIRMATION_BYTES &&
    [r.startedAt, r.endedAt].every((d) => d === undefined || d === null || toSeconds(d) !== undefined);
}

// milliseconds is the instant d holds, or NaN when d is no Date.
function milliseconds(d: unknown): number {
  try {
    return Date.prototype.getTime.call(d);
  } catch {
    return Number.NaN;
  }
}

function toSeconds(d: unknown): Seconds | undefined {
  const ms = milliseconds(d);
  if (!Number.isFinite(ms) || ms < -62135596800000 || ms > 253402300799999) {
    return undefined;
  }
  const s = Math.floor(ms / 1000);
  return { seconds: BigInt(s), nanos: (ms - s * 1000) * 1000000 };
}

function refusedEnding(a: Answer | { kind: "transport" }): string | undefined {
  return a.kind === "refusal" ? declared(Ending, a.refusal.ending) : undefined;
}

function answerError(a: Answer | { kind: "transport"; reason: string }): CallError {
  switch (a.kind) {
    case "transport":
      return { kind: "transport", message: `no answer from the receiver: ${a.reason}` };
    case "malformed":
      return { kind: "malformed_answer", message: `the receiver's answer is malformed: ${a.reason}` };
    case "refusal": {
      const code = declared(ErrorCode, a.refusal.code) ?? "an unspecified code";
      // This client sends only its own version's paths, so the refusal means
      // the plane serves another one.
      const version = code === "ERROR_CODE_UNSUPPORTED_VERSION"
        ? `; the plane does not serve /enforce/${API_VERSION}/: it is older than this client or serves another version of the API`
        : "";
      return { kind: "refused", message: `the receiver refused the request: ${a.refusal.status} ${code}${version}`, refusal: a.refusal };
    }
    case "message":
      throw new Error("an answer that was read is not an error");
  }
}
