// Exercise the actual JS and Go FFI, including both encodings of UTF-16 pairs.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
const points = await import(
  "data:text/javascript;base64," +
    Buffer.from(readFileSync(new URL("../src/Data/String/CodePoints.js", import.meta.url))).toString("base64")
);

const units = (s) => Array.from({ length: s.length }, (_, i) => s.charCodeAt(i));
function hex(s, separateUnits) {
  const bytes = [];
  const values = separateUnits ? units(s) : Array.from(s, (c) => c.codePointAt(0));
  for (const cp of values) {
    if (cp >= 0xd800 && cp <= 0xdfff) bytes.push(0xed, 0x80 | ((cp >> 6) & 63), 0x80 | (cp & 63));
    else bytes.push(...Buffer.from(String.fromCodePoint(cp)));
  }
  return Buffer.from(bytes).toString("hex");
}
const inputs = [
  "",
  "abc",
  "a😀é",
  "\ud800",
  "\udfff",
  "a\ud800z",
  "\ud800\ud800\udc00\udfff",
  "\udc00\ud800",
  "😀😀",
  "a\0é\uffff",
  "\udbff\udfff",
  "\ud800\udc00",
  "\ufffd",
  "e\u0301",
  "汉字",
];
const alphabet = [0, 97, 233, 0xd7ff, 0xd800, 0xd83d, 0xdbff, 0xdc00, 0xde00, 0xdfff, 0xe000, 0xffff];
let seed = 0x25ab71;
for (let i = 0; i < 128; i++) {
  let s = "";
  for (let j = 0; j < 1 + (i % 12); j++) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    s += String.fromCharCode(alphabet[seed % alphabet.length]);
  }
  inputs.push(s);
}
const fallback = () => {
  throw new Error("Unexpected JS fallback");
};
const first = points._unsafeCodePointAt0(fallback);
const toArray = points._toCodePointArray(fallback)(first);
const cases = [];
for (const input of inputs) {
  const cps = Array.from(input, (c) => c.codePointAt(0));
  assert.equal(points.length(input), cps.length);
  assert.deepEqual(toArray(input), cps);
  const counts = Array.from({ length: cps.length + 4 }, (_, i) => i - 2);
  const takes = counts.map((n) => ({ n, want: units(points._take(fallback)(n)(input)) }));
  const indices = counts.map((index) => ({
    index,
    want: points._codePointAt(fallback)((x) => x)(null)(first)(index)(input),
  }));
  const prefix = points._countPrefix(fallback)(first)((cp) => cp !== 97)(input);
  for (const separate of [false, true]) cases.push({ input: hex(input, separate), cps, takes, indices, prefix });
}

function resolveRuntimeDir() {
  for (const url of [
    new URL("../output/gopurs_runtime", import.meta.url),
    new URL("../../gopurs/runtime", import.meta.url),
  ]) {
    const dir = fileURLToPath(url);
    if (existsSync(dir)) return dir;
  }
  throw new Error(
    "gopurs runtime directory not found (checked output/gopurs_runtime and ../gopurs/runtime)",
  );
}

function copyRuntimeFiles(targetDir) {
  const runtimeDir = resolveRuntimeDir();
  mkdirSync(targetDir, { recursive: true });
  for (const entry of readdirSync(runtimeDir)) {
    if (entry.endsWith("_test.go")) continue;
    if (entry.endsWith(".go") || entry.endsWith(".s")) {
      copyFileSync(join(runtimeDir, entry), join(targetDir, entry));
    }
  }
}

const workspace = mkdtempSync(join(tmpdir(), "gopurs-code-points-"));
try {
  for (const [source, destination] of [
    ["../src/Data/String/CodePoints.go", "code_points.go"],
    ["./code-points-native_test.go", "code_points_test.go"],
  ]) {
    copyFileSync(fileURLToPath(new URL(source, import.meta.url)), join(workspace, destination));
  }
  copyRuntimeFiles(join(workspace, "gopurs_runtime"));
  writeFileSync(join(workspace, "go.mod"), "module gopurs/output\n\ngo 1.22\n");
  writeFileSync(join(workspace, "fixtures.json"), JSON.stringify(cases));
  execFileSync("go", ["test", "-count=1", ...process.argv.slice(2), "."], { cwd: workspace, stdio: "inherit" });
  console.log(`JS/Go code-point parity: ${cases.length} encoded inputs, Unicode/WTF-8 pairs, indexing, prefixes and take boundaries.`);
} finally {
  rmSync(workspace, { recursive: true, force: true });
}
