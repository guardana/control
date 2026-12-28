// A program that installed the package: it imports every entry by its public
// name, holds each to the names below, and asks for every other module, which
// the package has to refuse. scripts/build-typescript-dist.sh type-checks it
// against the packed declarations and runs it, naming the package's modules.
//
//   node consumer.ts <module>...

import assert from "node:assert/strict";
import * as client from "@guardana/control";
import * as detector from "@guardana/control/detector";
import * as digest from "@guardana/control/digest";
import * as incident from "@guardana/control/incident";
import * as notice from "@guardana/control/notice";
import * as sensor from "@guardana/control/sensor";
import * as stoplist from "@guardana/control/stoplist";
import * as webhook from "@guardana/control/webhook";

const PACKAGE = "@guardana/control";

// Each entry with the values it exports, in the order JavaScript lists them.
// A name added or taken away changes what a program can rely on, so it changes
// this table and the one of internal/docscheck, which also holds the types.
const SURFACE: Readonly<Record<string, readonly [object, readonly string[]]>> = {
  "": [client, ["Client", "ConfigError", "NotSentError"]],
  detector: [detector, [
    "BATCH_KIND", "BATCH_PAYLOAD_TYPE", "DESCRIPTOR_KIND", "DESCRIPTOR_PAYLOAD_TYPE", "DetectorRefusal", "MAX_ANCHOR_FIELDS",
    "MAX_ANCHOR_FIELD_BYTES", "MAX_BATCH_FILE_BYTES", "MAX_BATCH_FINDINGS", "MAX_DESCRIPTOR_FILE_BYTES", "MAX_LINE_BYTES",
    "MAX_REFS", "MAX_SERIAL", "MAX_STRING_BYTES", "RECORD_SCHEMA", "buildBatch", "checkLineSizes", "findingId", "outsideId",
    "readDescriptorFile",
  ]],
  digest: [digest, [
    "ARGUMENTS_TAG", "ActionEnvelope", "BINDING_TAG", "DIGEST_TAG", "DigestError", "approvalBinding", "argumentsHashV1",
    "canonicalAction", "digestV1", "readEnvelope", "validDigest",
  ]],
  incident: [incident, [
    "COUNTED", "INCIDENT_KIND", "IncidentRefusal", "MAX_PACKAGE_BYTES", "MAX_PACKAGE_RECORDS", "NEVER_STORED", "NOT_VERIFIED",
    "ORDER", "SHAPES", "STATE_COMPLETE", "STATE_GAPPED", "STATE_MISSING", "readIncidentPackage",
  ]],
  notice: [notice, [
    "MAX_VALUE_BYTES", "NOTICE_KIND", "NoticeRefusal", "SOURCE_FINDING", "SOURCE_HELD", "identifierProblem", "noticeId",
    "noticeKey", "readNotice",
  ]],
  sensor: [sensor, [
    "DESCRIPTOR_VERSION", "DescriptorRefusal", "LineRefusal", "MAX_LINE_BYTES", "MAX_TEXT_BYTES", "OBSERVATION_RECORDS",
    "RECORD_VERSION", "buildLine", "copyableText", "observationId", "readDescriptor",
  ]],
  stoplist: [stoplist, [
    "MAX_LIST_BYTES", "MAX_LIST_LINES", "active", "checkListFloor", "checkRouteFloor", "judge", "judgeFrom",
  ]],
  webhook: [webhook, [
    "MIN_SECRET_BYTES", "RECEIVER_WINDOW_SECONDS", "SIGNATURE_HEADER", "TIMESTAMP_HEADER", "checkPost",
  ]],
};

const text = new TextEncoder();
const zeros = `sha256:${"0".repeat(64)}`;

// One use of each entry as its declarations give it.
const config: client.ClientConfig = { socket: "/run/enforce.sock", token: "run-token-1", timeoutMs: 5000 };
const tool: client.Exec = async (authorized: Uint8Array, signal: AbortSignal): Promise<client.ToolResult> => {
  if (signal.aborted) throw new client.NotSentError("not sent");
  return { status: "COMPLETION_STATUS_SUCCESS", sideEffectConfirmation: `${authorized.length} bytes` };
};
const call: (c: client.Client) => Promise<client.CallResult> = (c) => c.call("refund", text.encode("{}"), tool);
const binding: string = digest.approvalBinding(zeros, zeros);
const hash: string = digest.argumentsHashV1(text.encode("{}"));
const post: webhook.PostCheck = webhook.checkPost("s".repeat(webhook.MIN_SECRET_BYTES), {
  timestamp: "0", signature: undefined, body: text.encode("{}"),
}, new Date(0));
const refusal = (read: () => notice.Notice | sensor.SensorDescriptor | detector.DetectorDescriptor | incident.IncidentPackage): unknown => {
  try {
    return read();
  } catch (e) {
    return e;
  }
};
const listed: (l: stoplist.List) => readonly stoplist.Entry[] = (l) => stoplist.active(l, 0);

assert.ok(new client.Client(config) instanceof client.Client);
assert.throws(() => new client.Client({ ...config, token: "" }), client.ConfigError);
assert.equal(typeof call, "function");
assert.equal(typeof listed, "function");
assert.ok(digest.validDigest(binding));
assert.ok(hash);
assert.deepEqual(post, { ok: false, refused: "signature" });
assert.ok(refusal(() => notice.readNotice("{}")) instanceof notice.NoticeRefusal);
assert.ok(refusal(() => sensor.readDescriptor(text.encode("{}"))) instanceof sensor.DescriptorRefusal);
assert.ok(refusal(() => detector.readDescriptorFile(text.encode("{}"))) instanceof detector.DetectorRefusal);
assert.ok(refusal(() => incident.readIncidentPackage(text.encode("{}"))) instanceof incident.IncidentRefusal);

for (const [entry, [module, names]] of Object.entries(SURFACE)) {
  assert.deepEqual(Object.keys(module), names, `${PACKAGE}${entry && `/${entry}`} exports other names`);
}

const modules = process.argv.slice(2);
assert.ok(modules.length > 0, "no module of the package was named");
const paths = ["package.json", "dist", ...modules.flatMap((m) => [`dist/${m}.js`, `dist/${m}`, m])].filter((p) => !(p in SURFACE));
for (const path of paths) {
  await assert.rejects(import(`${PACKAGE}/${path}`), { code: "ERR_PACKAGE_PATH_NOT_EXPORTED" }, `${PACKAGE}/${path} can be imported, and no entry names it`);
}
process.stdout.write(`consumer: ${Object.keys(SURFACE).length} entries hold their names, ${paths.length} other paths are refused\n`);
