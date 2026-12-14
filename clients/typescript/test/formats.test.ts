import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { EnvelopeError, parseEnvelope } from "../src/dsse.ts";
import { IncidentRefusal, readIncidentPackage } from "../src/incident.ts";
import { NoticeRefusal, readNotice } from "../src/notice.ts";
import { parseLine } from "../src/stopline.ts";
import { MAX_ROUTE_BYTES, StopRefusal, parseRoute } from "../src/stoproute.ts";
import { FORMAT_READERS, formatsDir } from "./fixtures.ts";

// What a refusal names: the member or refusal a reader reports, which must
// be one of those the fixture's name allows.
type Read = (raw: Uint8Array) => void;
type Named = (e: unknown) => string | undefined;

const stopRefusal: Named = (e) => (e instanceof StopRefusal ? e.refusal : undefined);

// Each format's reader and, for each refusal case of its fixtures, what the
// refusal must name.
const readers: Record<string, { read: Read; named: Named; want: Record<string, string> }> = {
  notifier: {
    read: (raw) => void readNotice(raw),
    named: (e) => (e instanceof NoticeRefusal ? e.member : undefined),
    want: { kind: "kind" },
  },
  "incident-package": {
    read: (raw) => void readIncidentPackage(raw),
    named: (e) => (e instanceof IncidentRefusal ? e.refused : undefined),
    want: { kind: "version" },
  },
  "stop-list": {
    read: (raw) => {
      for (const line of new TextDecoder().decode(raw).replace(/\n$/, "").split("\n")) parseLine(line);
    },
    named: stopRefusal,
    want: { major: "line_version", retired: "list_retired" },
  },
  "reaction-route": {
    read: (raw) => void parseRoute(parseEnvelope(raw, MAX_ROUTE_BYTES).payload),
    named: stopRefusal,
    want: { kind: "route_kind", retired: "route_retired" },
  },
  "signed-envelope": {
    read: (raw) => void parseEnvelope(raw, MAX_ROUTE_BYTES),
    named: (e) => (e instanceof EnvelopeError && /member/.test(e.message) ? "member" : undefined),
    want: { key: "member" },
  },
};

test("the formats this runner reads are the ones the inventory requires", () => {
  assert.deepEqual(Object.keys(readers).sort(), [...FORMAT_READERS].sort());
});

for (const [slug, r] of Object.entries(readers)) {
  test(`formats ${slug}`, () => {
    const dir = join(formatsDir(), slug);
    const names = readdirSync(dir).sort();
    assert.ok(names.some((n) => n.startsWith("read")) && names.some((n) => n.startsWith("refuse-")), `${slug}: no read or no refuse fixture`);
    for (const name of names) {
      const raw = readFileSync(join(dir, name));
      const stem = name.replace(/\.[^.]+$/, "");
      if (stem === "read" || stem.startsWith("read-")) {
        r.read(raw);
        continue;
      }
      const refusal = /^refuse-([a-z]+)-/.exec(stem)?.[1];
      assert.ok(refusal !== undefined && r.want[refusal] !== undefined, `${slug}/${name} is not a fixture this runner knows`);
      let named: string | undefined = "read";
      try {
        r.read(raw);
      } catch (e) {
        named = r.named(e);
        if (named === undefined) throw e;
      }
      assert.equal(named, r.want[refusal], `${slug}/${name}`);
    }
  });
}
