// Loaded in each test's process before the test file. Node.js gives a test
// registered with no function its own Function.prototype to run, which passes;
// it reads a function's length just before it runs it, and here that throws.
// ran.test.ts holds a test that passes only while this works.
Object.defineProperty(Function.prototype, "length", {
  get() {
    throw new Error("the test is registered with no function");
  },
});
