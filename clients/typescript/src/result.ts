// What a tool hands back, which a tool written in JavaScript can make
// anything: its result, read once into a copy that is judged in its place,
// and what it throws, told apart without running any code of it.

import { Buffer } from "node:buffer";
import { type Seconds } from "./protojson.ts";

// saysNotSent reports whether thrown was made by NotSentError's constructor,
// a subclass's included. It looks for the private member, which sets off no
// Proxy trap; instanceof would, and a trap can lie, throw or never return.
export let saysNotSent: (thrown: unknown) => boolean;

// What a tool throws when it knows its bytes never left, so the call is
// aborted instead of completed. Any other error means it cannot tell, and so
// does a Proxy for one of these or an object that only inherits from it.
export class NotSentError extends Error {
  #notSent = true;

  static {
    saysNotSent = (thrown) => typeof thrown === "object" && thrown !== null && #notSent in thrown;
  }
}

// What a tool reports of one run. A status that is not a declared
// COMPLETION_STATUS_ name other than UNSPECIFIED is completed as UNKNOWN; a
// missing time is the client's clock. resultHash is absent or "sha256:" and
// 64 lower-case hex digits, a time a Date in years 1 to 9999 and the
// confirmation a well-formed string of at most 1024 bytes of UTF-8. With
// anything else, or a member that throws as it is read, the run is completed
// UNKNOWN with neither the hash nor the confirmation, and the error says
// badResult. Each member is read once, whether the object holds or inherits it.
export interface ToolResult {
  status?: string;
  startedAt?: Date;
  endedAt?: Date;
  resultHash?: string;
  sideEffectConfirmation?: string;
}

// A result as it was read. unread is what it threw, and told is then empty.
export interface Copied {
  told: ToolResult;
  unread?: { error: unknown };
}

const MEMBERS = ["status", "startedAt", "endedAt", "resultHash", "sideEffectConfirmation"] as const;
const RESULT_HASH = /^sha256:[0-9a-f]{64}$/;
// The receiver's bound on a confirmation.
const MAX_CONFIRMATION_BYTES = 1024;

// copyResult reads the members a complete reports.
export function copyResult(from: unknown): Copied {
  return copied(() => (isOutput(from) ? {} : withMembers({}, from)));
}

// copyWhole also keeps what else from holds as its own, for the caller who
// gets the result back.
export function copyWhole(from: unknown): Copied {
  return copied(() => (isOutput(from) ? {} : withMembers({ ...(from as object) }, from)));
}

// isOutput says whether from is a tool's output in place of a result, which
// says nothing of the run. A copy of its members would hold one for each
// character, byte or element, and is made before the complete is sent.
function isOutput(from: unknown): boolean {
  return typeof from === "string" || Array.isArray(from) || ArrayBuffer.isView(from);
}

function copied(read: () => ToolResult): Copied {
  try {
    return { told: read() };
  } catch (error) {
    return { told: {}, unread: { error } };
  }
}

// withMembers completes told with the members of from it does not hold yet. A
// Date is copied too, so one the tool goes on moving stays the time it was.
function withMembers(told: Record<string, unknown>, from: unknown): ToolResult {
  if (from === undefined || from === null) {
    return told;
  }
  for (const name of MEMBERS) {
    const value = Object.hasOwn(told, name) ? told[name] : (from as Record<string, unknown>)[name];
    if (value !== undefined) {
      const ms = milliseconds(value);
      told[name] = Number.isNaN(ms) ? value : new Date(ms);
    }
  }
  return told;
}

// reportable says whether a complete can carry what told says. Judged before
// the text is written, since writing one long enough throws.
export function reportable(told: ToolResult): boolean {
  const hash: unknown = told.resultHash === undefined ? "" : told.resultHash;
  const said: unknown = told.sideEffectConfirmation ?? "";
  return typeof hash === "string" && (hash === "" || RESULT_HASH.test(hash)) &&
    typeof said === "string" && said.isWellFormed() &&
    Buffer.byteLength(said) <= MAX_CONFIRMATION_BYTES &&
    [told.startedAt, told.endedAt].every((d) => d === undefined || d === null || toSeconds(d) !== undefined);
}

// milliseconds is the instant d holds, or NaN when d is no Date.
export function milliseconds(d: unknown): number {
  try {
    return Date.prototype.getTime.call(d);
  } catch {
    return Number.NaN;
  }
}

export function toSeconds(d: unknown): Seconds | undefined {
  const ms = milliseconds(d);
  if (!Number.isFinite(ms) || ms < -62135596800000 || ms > 253402300799999) {
    return undefined;
  }
  const s = Math.floor(ms / 1000);
  return { seconds: BigInt(s), nanos: (ms - s * 1000) * 1000000 };
}
