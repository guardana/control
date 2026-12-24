import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { DESCRIPTOR_PAYLOAD_TYPE, DetectorRefusal, readDescriptorFile } from "../src/detector.ts";
import { EnvelopeError, parseEnvelope } from "../src/dsse.ts";
import { IncidentRefusal, readIncidentPackage } from "../src/incident.ts";
import { NoticeRefusal, readNotice } from "../src/notice.ts";
import { DescriptorRefusal, readDescriptor } from "../src/sensor.ts";
import { parseLine } from "../src/stopline.ts";
import { MAX_ROUTE_BYTES, StopRefusal, parseRoute } from "../src/stoproute.ts";
import { SIGNED_LIFT_PAYLOAD_TYPE, readSignedLift, signedBody, verifyLift } from "../src/stopsign.ts";
import { FORMAT_READERS, SRC_READERS, formatsDir } from "./fixtures.ts";
import { type Reader, endsIn, readFixtures, run } from "./formatrule.ts";

// The format readers of src. The table takes them from an object, since a
// module's binding cannot be replaced and an object's member can.
const sources = {
  parseEnvelope, parseLine, parseRoute, readDescriptor, readDescriptorFile, readIncidentPackage, readNotice, readSignedLift,
  verifyLift,
};
type Sources = typeof sources;

const bytes = (read: (raw: Uint8Array) => unknown) => (path: string) => void read(readFileSync(path));
const lines = (src: Sources, path: string) =>
  readFileSync(path, "utf8").replace(/\n$/, "").split("\n").map((l) => src.parseLine(l));
const stopRefusal = (e: unknown) => (e instanceof StopRefusal ? e.refusal : undefined);

// readLifts reads each lift of a list.jsonl under the route.json beside it,
// as the list's judge does before it asks who signed an operator's lift.
function readLifts(src: Sources, dir: string): void {
  const route = src.parseRoute(src.parseEnvelope(readFileSync(join(dir, "route.json")), MAX_ROUTE_BYTES).payload);
  const list = lines(src, join(dir, "list.jsonl"));
  if (list[0]?.kind !== "header") throw new Error("the list opens with no header");
  let lifts = 0;
  for (const l of list) {
    if (l.kind !== "lift") continue;
    lifts++;
    if (route.format === "v1alpha4") src.verifyLift(l.lift.envelope, route.liftKey);
    else src.readSignedLift(signedBody(l.lift.envelope, SIGNED_LIFT_PAYLOAD_TYPE), route.format === "v1alpha2");
  }
  if (lifts === 0) throw new Error("the list holds no lift");
}

// descriptorFile is the file a detector descriptor's body is read from: its
// envelope, under a signature this reader does not verify.
function descriptorFile(body: Uint8Array): Uint8Array {
  const sig = Buffer.alloc(64).toString("base64");
  return new TextEncoder().encode(JSON.stringify({
    payload: Buffer.from(body).toString("base64"), payloadType: DESCRIPTOR_PAYLOAD_TYPE,
    signatures: [{ keyid: "ed25519-0000000000000000", sig }],
  }));
}

// Each format's reader, what stands in for a refusal that does not name its
// token, and where the client reads less than the format holds.
const table = (src: Sources): Record<string, Reader> => ({
  notifier: {
    read: bytes(src.readNotice),
    standIn: (e) => (e instanceof NoticeRefusal ? e.member : undefined),
    want: { kind: "kind" },
  },
  "incident-package": {
    read: bytes(src.readIncidentPackage),
    standIn: (e) => (e instanceof IncidentRefusal ? e.refused : undefined),
    want: { kind: "version" },
  },
  "stop-list": {
    read: (path) => void lines(src, path),
    standIn: stopRefusal,
    want: { major: "line_version", retired: "list_retired" },
  },
  "reaction-route": {
    read: bytes((raw) => src.parseRoute(src.parseEnvelope(raw, MAX_ROUTE_BYTES).payload)),
    standIn: stopRefusal,
    want: { kind: "route_kind", retired: "route_retired" },
    noTwin: { retired: "a retired route has members no route this client reads has" },
  },
  "signed-envelope": {
    read: bytes((raw) => src.parseEnvelope(raw, MAX_ROUTE_BYTES)),
    standIn: (e) => (e instanceof EnvelopeError ? e.message : undefined),
    want: { key: "the envelope holds a member DSSE does not have, or lacks one it requires" },
  },
  "source-descriptor": {
    read: bytes(src.readDescriptor),
    standIn: (e) => (e instanceof DescriptorRefusal ? e.member : undefined),
    want: { major: "schema_version", version: "schema_version" },
    reads: ["0.1"],
  },
  "detector-descriptor": {
    read: bytes((raw) => src.readDescriptorFile(descriptorFile(raw))),
    standIn: (e) => (e instanceof DetectorRefusal ? `${e.stage} ${e.cause}` : undefined),
    want: {},
    nameless: { kind: "the reader refuses every descriptor it cannot take as descriptor malformed" },
  },
  lift: {
    read: (path) => readLifts(src, path),
    standIn: stopRefusal,
    want: { kind: "lift_kind" },
  },
});
const readers = table(sources);

test("the formats this runner reads are the ones the inventory requires", () => {
  assert.deepEqual(Object.keys(readers).sort(), [...FORMAT_READERS]);
});

// unrouted lists where a format's read- fixtures do not go through the reader
// the inventory gives them: read again with that one reader throwing a
// sentinel, each must end in it, and each must have a reader.
function unrouted(entries: typeof table, inventory: typeof SRC_READERS = SRC_READERS): string[] {
  const problems: string[] = [];
  const routed = new Set<string>();
  for (const [name, r] of Object.entries(inventory)) {
    if (!("reads" in r)) continue;
    const sentinel = new Error(`${name} was called`);
    const swapped = entries({ ...sources, [name]: () => { throw sentinel; } });
    const files = r.of ?? readFixtures(join(formatsDir(), r.reads));
    if (files.length === 0) problems.push(`${name} is given no read- fixture of ${r.reads}`);
    for (const file of files) {
      routed.add(`${r.reads}/${file}`);
      if (!endsIn(join(formatsDir(), r.reads, file), swapped[r.reads].read, sentinel)) {
        problems.push(`${r.reads}/${file} does not go through ${name}`);
      }
    }
  }
  for (const slug of FORMAT_READERS) {
    for (const file of readFixtures(join(formatsDir(), slug))) {
      if (!routed.has(`${slug}/${file}`)) problems.push(`${slug}/${file} is given no reader`);
    }
  }
  return problems;
}

test("every reader src exports is in the inventory, and each format reader is the one its fixtures run through", async () => {
  const src = fileURLToPath(new URL("../src/", import.meta.url));
  const exported = readdirSync(src).filter((f) => f.endsWith(".ts")).flatMap((f) =>
    [...readFileSync(join(src, f), "utf8").matchAll(/^export (?:async )?(?:function\s+|const\s+|let\s+)((?:read|parse|verify|load)\w*)/gm)].map((m) => ({ file: f, name: m[1] })));
  assert.ok(exported.length > 0, "src exports no reader");
  assert.deepEqual(exported.map((e) => e.name).sort(), Object.keys(SRC_READERS).sort());
  for (const { file, name } of exported) {
    if (!("reads" in SRC_READERS[name])) continue;
    const module = await import(pathToFileURL(join(src, file)).href);
    assert.ok((sources as Record<string, unknown>)[name] === module[name], `this runner's ${name} is not the one ${file} exports`);
  }
  const problems = unrouted(table);
  assert.ok(problems.length === 0, problems.join("; "));
});

test("a format whose fixtures do not go through its reader is reported", () => {
  const notifier = (read: (src: Sources, path: string) => void) => unrouted((src) => {
    const entries = table(src);
    return { ...entries, notifier: { ...entries.notifier, read: (path) => read(src, path) } };
  });
  const missed = ["notifier/read-v1alpha1.json does not go through readNotice"];
  assert.deepEqual(notifier((src, path) => void [src.readNotice, JSON.parse(readFileSync(path, "utf8"))]), missed);
  assert.deepEqual(notifier(() => { throw new Error("readNotice was called"); }), missed);
  assert.deepEqual(notifier((src, path) => {
    try {
      src.readNotice(readFileSync(path));
    } catch {
      // The sentinel is swallowed here.
    }
  }), missed);
  assert.deepEqual(unrouted(table, { ...SRC_READERS, readNotice: { reads: "notifier", of: [] } }),
    ["readNotice is given no read- fixture of notifier", "notifier/read-v1alpha1.json is given no reader"]);
  assert.deepEqual(unrouted(table, { ...SRC_READERS, verifyLift: { reads: "lift", of: ["read-v1alpha3"] } }),
    ["lift/read-v1alpha3 does not go through verifyLift", "lift/read-v1alpha4 is given no reader"]);
});

for (const [slug, r] of Object.entries(readers)) {
  test(`formats ${slug}`, () => {
    const dir = join(formatsDir(), slug);
    const { problems, ran } = run(dir, r);
    assert.deepEqual(problems, []);
    const entries = readdirSync(dir).length;
    assert.ok(ran === entries && ran >= 2, `${slug}: ${ran} of the ${entries} fixtures ran`);
  });
}
