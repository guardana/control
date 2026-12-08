import assert from "node:assert/strict";
import { test } from "node:test";
import { foldKey, foldTable } from "../src/casefold.ts";

test("the fold table is the 1512 mappings of Unicode 17.0.0's simple folding classes", () => {
  const t = foldTable();
  assert.equal(t.size, 1512);
  for (const [from, to] of t) {
    assert.ok(to < from, `U+${from.toString(16)} maps to a greater code point`);
    assert.equal(t.has(to), false, `U+${to.toString(16)} is not the least member of its class`);
    assert.ok(from < 0xd800 || from > 0xdfff, "a surrogate in the table");
  }
});

// Read from CaseFolding.txt 17.0.0, statuses C and S, and written out.
const together: [string, string][] = [
  ["amount", "AMOUNT"], ["k", "K"], ["K", "K"], ["s", "ſ"], ["σ", "ς"], ["Σ", "ς"],
  ["µ", "μ"], ["ẞ", "ß"], ["ǅ", "ǆ"], ["Ǆ", "ǅ"], ["Ω", "ω"],
  ["Å", "å"], ["ϑ", "θ"], ["\u{10400}", "\u{10428}"], ["Ꭰ", "ꭰ"], ["ᲀ", "в"],
  ["refund_Amount", "refund_amount"],
];
const apart: [string, string][] = [
  ["ß", "ss"], ["ﬀ", "ff"], ["ı", "I"], ["İ", "i"], ["İ", "I"], ["amount", "a_mount"],
  ["ssn", "sn"], ["ẞ", "ss"],
];

test("names that fold together share a key, and names that do not keep their own", () => {
  for (const [a, b] of together) assert.equal(foldKey(a), foldKey(b), `${a} and ${b}`);
  for (const [a, b] of apart) assert.notEqual(foldKey(a), foldKey(b), `${a} and ${b}`);
});
