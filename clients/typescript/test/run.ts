// Runs every test file and fails unless each golden, literal, case and
// vector the fixtures hold was run by a test that passed, each file ran the
// number of tests TEST_COUNTS gives it, and no test failed, was skipped or was
// registered with no function. A function that does nothing cannot be told from
// a test.
// Its last line is its verdict. With --results it also writes what each test
// came to, which the gate holds the promotion evidence of docs/status.md to.
//
//   node test/run.ts [--testdata <dir>] [--results <file>]

import { readdirSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { run } from "node:test";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

// How many tests each file runs, those made from fixtures included, so that a
// test no list of required names holds cannot be deleted unseen. A test added,
// or a fixture that brings one, changes its file's number here.
const TEST_COUNTS: ReadonlyMap<string, number> = new Map(Object.entries({
  "casefold.test.ts": 3,
  "cases.test.ts": 19,
  "client.test.ts": 20,
  "detector.test.ts": 91,
  "digest.test.ts": 73,
  "expiry.test.ts": 9,
  "formats.test.ts": 11,
  "incident.test.ts": 53,
  "notice.test.ts": 8,
  "notifier.test.ts": 56,
  "ran.test.ts": 19,
  "reaction.test.ts": 204,
  "sensor.test.ts": 44,
  "sensorline.test.ts": 12,
  "unicode.test.ts": 1,
  "vectors.test.ts": 241,
  "version.test.ts": 6,
  "webhook.test.ts": 10,
}));

// What the results call this suite: the client's directory in the repository.
const SUITE = "clients/typescript";

const { values } = parseArgs({ options: { testdata: { type: "string" }, results: { type: "string" } }, strict: true });
if (values.testdata !== undefined) {
  process.env.TS_CLIENT_TESTDATA = values.testdata;
}
// Read after the variable is set, so the inventory and the tests read one
// directory.
const { requiredTests, testdata } = await import("./fixtures.ts");

const say = (line: string) => process.stdout.write(`${line}\n`);
const version = process.versions.node;
const verdict = (text: string) => say(`run_tests: node ${version}: ${text}`);

let required: string[];
try {
  required = requiredTests();
} catch (e) {
  say(`run_tests: the fixtures in ${testdata()} cannot be listed: ${(e as Error).message}`);
  verdict("the fixtures are missing or do not agree with their index");
  process.exit(1);
}

const dir = fileURLToPath(new URL(".", import.meta.url));
const files = readdirSync(dir).filter((f) => f.endsWith(".test.ts")).sort().map((f) => join(dir, f));
if (files.length === 0) {
  verdict("no test file found");
  process.exit(1);
}

const passed = new Set<string>();
const ran = new Map<string, number>(files.map((f) => [basename(f), 0]));
const results: object[] = [];
let tests = 0;
let failed = 0;
let skipped = 0;
const execArgv = ["--import", new URL("bodies.ts", import.meta.url).href];
for await (const event of run({ files, isolation: "process", concurrency: true, execArgv })) {
  if (event.type !== "test:pass" && event.type !== "test:fail") {
    continue;
  }
  const d = event.data as { name: string; nesting: number; skip?: unknown; todo?: unknown; file?: string; details: { type?: string; error?: Error } };
  if (d.details.type === "suite") {
    continue;
  }
  tests++;
  // Node reports a file that defines no test as one test named by its path.
  if (d.name !== d.file) {
    const file = basename(d.file ?? "no file");
    ran.set(file, (ran.get(file) ?? 0) + 1);
  }
  // A subtest is no test a checklist can name, and its name could be the one
  // of a test that is gone; left out, it leaves the results short of the verdict.
  if (d.nesting === 0) {
    const result = d.skip !== undefined || d.todo !== undefined ? "skip" : event.type === "test:pass" ? "pass" : "fail";
    results.push({ file: `${SUITE}/test/${basename(d.file ?? "no file")}`, test: d.name, result });
  }
  if (d.skip !== undefined || d.todo !== undefined) {
    skipped++;
    say(`skipped: ${d.name}`);
  } else if (event.type === "test:fail") {
    failed++;
    const cause = (d.details.error as { cause?: unknown } | undefined)?.cause ?? d.details.error;
    say(`not ok: ${d.name}: ${cause instanceof Error ? cause.message : String(cause)}`);
  } else {
    passed.add(d.name);
  }
}

if (values.results !== undefined) {
  const lines = [{ suite: SUITE, runtime: version }, ...results, { ran: results.length }];
  // A file that is already there holds another run's results.
  writeFileSync(values.results, lines.map((l) => `${JSON.stringify(l)}\n`).join(""), { flag: "wx" });
}

const unrun = required.filter((name) => !passed.has(name));
for (const name of unrun.slice(0, 20)) {
  say(`not run: ${name}`);
}
const miscounted = [...new Set([...TEST_COUNTS.keys(), ...ran.keys()])].sort()
  .filter((file) => ran.get(file) !== TEST_COUNTS.get(file))
  .map((file) => `test/${file}: want ${TEST_COUNTS.get(file) ?? "a count in TEST_COUNTS"}, ran ${ran.get(file) ?? 0}`);
if (failed > 0 || skipped > 0 || unrun.length > 0 || miscounted.length > 0 || tests === 0) {
  verdict(`${tests} tests, ${failed} failed, ${skipped} skipped, ${unrun.length} required test(s) did not pass, ` +
    `${miscounted.length} file(s) off their count${miscounted.map((m) => `; ${m}`).join("")}`);
  process.exit(1);
}
verdict(`${tests} tests, 0 skipped, every required test ran`);
