// Runs every case of the incident suite: the case's records, each written
// as one line as the suite states them, the line repeat names standing that
// many times and the member pad names lengthened to the size it names,
// through readIncidentPackage, held to the refusal its want names or to the
// state of each input it names. It fails on a rule it does not know and on a
// case it did not run.

import assert from "node:assert/strict";
import { test } from "node:test";
import {
  COUNTED, INCIDENT_KIND, IncidentRefusal, MAX_PACKAGE_BYTES, MAX_PACKAGE_RECORDS, NEVER_STORED, ORDER, SHAPES, type Shape, type Spec,
  readIncidentPackage,
} from "../src/incident.ts";
import { encodeUtf8 } from "../src/json.ts";
import { INCIDENT_FREE, INCIDENT_KEYS, type PortCase, portCases, portLines, readSuite } from "./fixtures.ts";

const SUITE = "testdata/ports/incident/cases.json";

const RULES = ["kind-version", "unknown-member", "input-state", "never-stored", "record-origin",
  "checkpoint-verification", "trailer-counts", "no-verdict", "order", "bounds", "strict-object", "input-once"];

interface Want {
  refused?: string;
  inputs?: Record<string, string>;
}

interface Repeat {
  line: number;
  times: number;
}

interface Pad {
  line: number;
  member: string;
  bytes: number;
}

// packageBytes is the case's lines, each followed by a newline, the line
// repeat names standing that many times, and the string member pad names
// lengthened with x so the package is pad's size; a repeat or pad that
// cannot be met fails the case.
function packageBytes(c: PortCase, lines: string[]): Uint8Array {
  const repeat = c.repeat as Repeat | undefined;
  const pad = c.pad as Pad | undefined;
  const times = (i: number) => (repeat !== undefined && repeat.line === i ? repeat.times : 1);
  if (repeat !== undefined) {
    assert.ok(Number.isInteger(repeat.line) && repeat.line >= 0 && repeat.line < lines.length && Number.isInteger(repeat.times) &&
      repeat.times >= 1 && repeat.times <= MAX_PACKAGE_RECORDS + 1, `a repeat of line ${repeat.line} ${repeat.times} times`);
  }
  const out = [...lines];
  if (pad !== undefined) {
    const size = lines.reduce((n, l, i) => n + (encodeUtf8(l).length + 1) * times(i), 0);
    assert.ok(Number.isInteger(pad.line) && pad.line >= 0 && pad.line < lines.length && pad.line !== repeat?.line &&
      Number.isInteger(pad.bytes) && pad.bytes >= size && pad.bytes <= MAX_PACKAGE_BYTES + 1, `a pad of line ${pad.line} to ${pad.bytes} bytes`);
    const at = lines[pad.line].indexOf(`"${pad.member}":"`);
    assert.ok(at >= 0, `line ${pad.line} has no string member ${pad.member}`);
    const cut = at + pad.member.length + 4;
    out[pad.line] = lines[pad.line].slice(0, cut) + "x".repeat(pad.bytes - size) + lines[pad.line].slice(cut);
  }
  return encodeUtf8(out.map((l, i) => `${l}\n`.repeat(times(i))).join(""));
}

function runCase(c: PortCase, lines: string[]): void {
  const want = c.want as Want;
  assert.ok((want.refused === undefined) !== (want.inputs === undefined), "the case names neither or both of a refusal and input states");
  assert.equal(c.control === true, want.refused === undefined, "a control is read, and only a control");
  const bytes = packageBytes(c, lines);
  if (want.refused !== undefined) {
    assert.ok(["version", "package"].includes(want.refused), `refusal ${want.refused} is not one this runner knows`);
    assert.throws(() => readIncidentPackage(bytes), (e: unknown) => {
      assert.ok(e instanceof IncidentRefusal, `not a refusal: ${String(e)}`);
      assert.equal(e.refused, want.refused, e.message);
      return true;
    });
    return;
  }
  const p = readIncidentPackage(bytes);
  const states = Object.fromEntries(p.inputs.map((i) => [i.id, i.state]));
  assert.ok(Object.keys(want.inputs ?? {}).length > 0, "the case names no input");
  for (const [id, state] of Object.entries(want.inputs ?? {})) {
    assert.equal(states[id], state, `input ${id}`);
  }
}

const cases: PortCase[] = portCases(SUITE, "incident", INCIDENT_KEYS, INCIDENT_FREE);
const lines = portLines(SUITE);
const ran = new Set<string>();

assert.equal(lines.length, cases.length, "the suite's cases and their lines disagree");
cases.forEach((c, i) => {
  const id = `${c.rule}/${c.case}`;
  test(`incident ${id}`, () => {
    assert.ok(RULES.includes(c.rule), `rule ${c.rule} is not one this runner knows`);
    assert.ok(c.want !== undefined && lines[i].length > 0, "the case lacks a want or lines");
    runCase(c, lines[i]);
    ran.add(id);
  });
});

test("incident: every case of the suite ran", () => {
  assert.equal(ran.size, cases.length);
  for (const c of cases) assert.ok(ran.has(`${c.rule}/${c.case}`), `${c.rule}/${c.case} not run`);
});

// edgePackage is the suite's first control with checkpoints added until it
// holds lines lines, its trailer counting them.
function edgePackage(total: number): Uint8Array {
  const i = cases.findIndex((c) => c.control === true);
  const base = lines[i].map((l) => JSON.parse(l) as Record<string, unknown>);
  const trailer = base.pop() as { counts: Record<string, number> };
  const checkpoint = base.find((r) => r.type === "checkpoint");
  assert.ok(checkpoint !== undefined && trailer.counts !== undefined, "the control holds no checkpoint or trailer");
  const added = total - base.length - 1;
  for (let n = 0; n < added; n++) base.push({ ...checkpoint, sequence: 1000 + n });
  trailer.counts.checkpoints += added;
  return encodeUtf8([...base, trailer].map((r) => `${JSON.stringify(r)}\n`).join(""));
}

const refusedPackage = (raw: Uint8Array) => assert.throws(() => readIncidentPackage(raw),
  (e: unknown) => e instanceof IncidentRefusal && e.refused === "package");

test("incident: a package of the most lines is read, and one line more is refused", () => {
  const most = edgePackage(10_000);
  assert.equal(most.reduce((n, b) => (b === 0x0a ? n + 1 : n), 0), 10_000);
  assert.equal(readIncidentPackage(most).inputs.length, 8);
  refusedPackage(edgePackage(10_001));
});

test("incident: a package of the most bytes is read, one byte more is refused, and one not ending in a newline", () => {
  const raw = edgePackage(20);
  readIncidentPackage(raw);
  refusedPackage(raw.subarray(0, raw.length - 1));
  // A checkpoint's plane id grown by the bytes the package lacks of its bound.
  const sized = (bytes: number) => {
    const text = new TextDecoder().decode(raw);
    const grown = text.replace('"plane_id":"plane-1"', `"plane_id":"plane-1${"x".repeat(bytes - raw.length)}"`);
    return encodeUtf8(grown);
  };
  const most = sized(16 << 20);
  assert.equal(most.length, 16 << 20);
  readIncidentPackage(most);
  refusedPackage(sized((16 << 20) + 1));
});

interface About {
  text: string; kind: string; bounds: { bytes: number; lines: number };
  records: { type: string; counted_as?: string; members: unknown }[]; never_stored: string[];
}

// spelled is a reader's shape in the words of the suite's about.
function spelled(shape: Shape): Record<string, unknown> {
  const word = (spec: Spec): unknown => {
    if (typeof spec === "string") return { s: "string", i64: "int64", u64: "uint64", u32: "uint32", ss: "strings" }[spec];
    return "obj" in spec ? { object: spelled(spec.obj) } : { objects: spelled(spec.arr) };
  };
  return Object.fromEntries(Object.entries(shape).map(([k, v]) => [k, word(v)]));
}

// canonical is v as JSON with every object's members sorted, so two
// spellings of one shape compare equal.
function canonical(v: unknown): string {
  if (Array.isArray(v)) return `[${v.map(canonical).join(",")}]`;
  if (typeof v === "object" && v !== null) {
    return `{${Object.keys(v).sort().map((k) => `${JSON.stringify(k)}:${canonical((v as Record<string, unknown>)[k])}`).join(",")}}`;
  }
  return JSON.stringify(v);
}

test("incident: the suite's about states the format this reader reads", () => {
  const a = readSuite(SUITE, INCIDENT_KEYS, INCIDENT_FREE).about as About;
  assert.ok(a.text !== "", "the about text is empty");
  assert.deepEqual([a.kind, a.bounds.bytes, a.bounds.lines], [INCIDENT_KIND, MAX_PACKAGE_BYTES, MAX_PACKAGE_RECORDS], "kind and bounds");
  assert.deepEqual([...a.never_stored], [...NEVER_STORED], "never_stored");
  assert.deepEqual(a.records.map((r) => r.type), [...ORDER], "the record types in their order");
  for (const r of a.records) {
    assert.equal(canonical(r.members), canonical(spelled(SHAPES[r.type])), `${r.type}: members`);
    assert.equal(r.counted_as, COUNTED[r.type], `${r.type}: counted_as`);
  }
});
