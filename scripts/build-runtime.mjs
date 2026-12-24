import { createHash } from "node:crypto";
import { cp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const source = root;
const embedDir = path.join(source, "embed");
const buildCacheDir = path.join(source, ".build-cache");
const officePdfVersion = "1.2.21";
const outputRoot = path.join(root, "artifacts", "officepdf-runtime", officePdfVersion);
const pdfjs = {
  version: "5.6.205",
  url: "https://registry.npmjs.org/pdfjs-dist/-/pdfjs-dist-5.6.205.tgz",
  integrity: "sha512-tlUj+2IDa7G1SbvBNN74UHRLJybZDWYom+k6p5KIZl7huBvsA4APi6mKL+zCxd3tLjN5hOOEE9Tv7VdzO88pfg==",
};
const unicodeFont = {
  name: "Noto Sans SC",
  revision: "google/fonts@ec626514f79f831f1ab848a82114a0ce7e2d6372",
  url: "https://raw.githubusercontent.com/google/fonts/ec626514f79f831f1ab848a82114a0ce7e2d6372/ofl/notosanssc/NotoSansSC%5Bwght%5D.ttf",
  licenseUrl: "https://raw.githubusercontent.com/google/fonts/ec626514f79f831f1ab848a82114a0ce7e2d6372/ofl/notosanssc/OFL.txt",
  sha256: "a3041811a78c361b1de50f953c805e0244951c21c5bd412f7232ef0d899af0da",
  licenseSha256: "1c05c68c34f9708415aada51f17e1b0092d2cea709bf4a94cd38114f9e73d7d9",
};
const platforms = [
  { key: "win-x64", goos: "windows", goarch: "amd64", file: "officepdf-win-x64.exe" },
  { key: "win-arm64", goos: "windows", goarch: "arm64", file: "officepdf-win-arm64.exe" },
  { key: "mac-x64", goos: "darwin", goarch: "amd64", file: "officepdf-mac-x64" },
  { key: "mac-arm64", goos: "darwin", goarch: "arm64", file: "officepdf-mac-arm64" },
  { key: "linux-x64", goos: "linux", goarch: "amd64", file: "officepdf-linux-x64" },
  { key: "linux-arm64", goos: "linux", goarch: "arm64", file: "officepdf-linux-arm64" },
  { key: "linux-alpine-x64", goos: "linux", goarch: "amd64", file: "officepdf-linux-alpine-x64" },
  { key: "linux-alpine-arm64", goos: "linux", goarch: "arm64", file: "officepdf-linux-alpine-arm64" },
];
const requestedPlatform = process.argv.includes("--platform")
  ? process.argv[process.argv.indexOf("--platform") + 1]
  : null;
const selectedPlatforms = requestedPlatform
  ? platforms.filter((platform) => platform.key === requestedPlatform)
  : platforms;
if (requestedPlatform && selectedPlatforms.length === 0) {
  throw new Error(`Unknown --platform ${requestedPlatform}`);
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { cwd: source, stdio: "inherit", windowsHide: true, shell: false, ...options });
  if (result.status !== 0) throw new Error(`${command} failed with exit ${result.status ?? result.signal}`);
}

async function fetchBytes(url, { timeoutMs, label, attempts = 3 }) {
  let lastError;
  for (let attempt = 1; attempt <= attempts; attempt += 1) {
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(timeoutMs) });
      if (!response.ok) throw new Error(`${label} download failed: HTTP ${response.status}`);
      return Buffer.from(await response.arrayBuffer());
    } catch (error) {
      lastError = error;
      if (attempt < attempts) await new Promise((resolveDelay) => setTimeout(resolveDelay, attempt * 1_000));
    }
  }
  throw new Error(`${label} download failed after ${attempts} attempts`, { cause: lastError });
}

async function ensurePdfJs() {
  await mkdir(embedDir, { recursive: true });
  await mkdir(buildCacheDir, { recursive: true });
  const temporary = path.join(source, ".build-pdfjs");
  await rm(temporary, { recursive: true, force: true });
  await mkdir(temporary, { recursive: true });
  const archive = path.join(buildCacheDir, `pdfjs-dist-${pdfjs.version}.tgz`);
  let bytes;
  try {
    const cached = await readFile(archive);
    const cachedIntegrity = `sha512-${createHash("sha512").update(cached).digest("base64")}`;
    if (cachedIntegrity === pdfjs.integrity) bytes = cached;
  } catch {
    // A missing build cache is expected on a clean checkout.
  }
  if (!bytes) {
    bytes = await fetchBytes(pdfjs.url, { timeoutMs: 60_000, label: "PDF.js" });
    await writeFile(archive, bytes);
  }
  const actual = `sha512-${createHash("sha512").update(bytes).digest("base64")}`;
  if (actual !== pdfjs.integrity) throw new Error(`PDF.js integrity mismatch: ${actual}`);
  run("tar", [
    "-xzf",
    path.relative(source, archive).replaceAll("\\", "/"),
    "-C",
    path.relative(source, temporary).replaceAll("\\", "/"),
  ]);
  await cp(path.join(temporary, "package", "build", "pdf.min.mjs"), path.join(embedDir, "pdf.min.mjs"));
  await cp(path.join(temporary, "package", "build", "pdf.worker.min.mjs"), path.join(embedDir, "pdf.worker.min.mjs"));
  const fontPath = path.join(embedDir, "NotoSansSC.ttf");
  let fontBytes;
  try {
    const existing = await readFile(fontPath);
    if (createHash("sha256").update(existing).digest("hex") === unicodeFont.sha256) fontBytes = existing;
  } catch {
    // A missing build cache is expected on a clean checkout.
  }
  if (!fontBytes) {
    fontBytes = await fetchBytes(unicodeFont.url, { timeoutMs: 180_000, label: "Unicode font" });
    const fontDigest = createHash("sha256").update(fontBytes).digest("hex");
    if (fontDigest !== unicodeFont.sha256) throw new Error(`Unicode font integrity mismatch: ${fontDigest}`);
    await writeFile(fontPath, fontBytes);
  }
  const fontLicensePath = path.join(embedDir, "NotoSansSC-OFL.txt");
  let fontLicense;
  try {
    const existing = await readFile(fontLicensePath, "utf8");
    if (createHash("sha256").update(existing).digest("hex") === unicodeFont.licenseSha256) fontLicense = existing;
  } catch {
    // A missing build cache is expected on a clean checkout.
  }
  if (!fontLicense) {
    fontLicense = (await fetchBytes(unicodeFont.licenseUrl, { timeoutMs: 180_000, label: "Unicode font license" })).toString("utf8");
    const licenseDigest = createHash("sha256").update(fontLicense).digest("hex");
    if (licenseDigest !== unicodeFont.licenseSha256) throw new Error(`Unicode font license integrity mismatch: ${licenseDigest}`);
    await writeFile(fontLicensePath, fontLicense, "utf8");
  }
  const pdfjsLicense = await readFile(path.join(temporary, "package", "LICENSE"), "utf8");
  const pdfcpuModule = spawnSync("go", ["env", "GOMODCACHE"], { encoding: "utf8", windowsHide: true, shell: false });
  if (pdfcpuModule.status !== 0) throw new Error("go env GOMODCACHE failed");
  run("go", ["mod", "download", "github.com/pdfcpu/pdfcpu@v0.13.0"]);
  run("go", ["mod", "download", "github.com/chromedp/chromedp@v0.16.0"]);
  const moduleRoot = path.join(pdfcpuModule.stdout.trim(), "github.com", "pdfcpu", "pdfcpu@v0.13.0");
  const pdfcpuLicense = await readFile(path.join(moduleRoot, "LICENSE.txt"), "utf8");
  const chromedpRoot = path.join(pdfcpuModule.stdout.trim(), "github.com", "chromedp", "chromedp@v0.16.0");
  const chromedpLicense = await readFile(path.join(chromedpRoot, "LICENSE"), "utf8");
  await writeFile(path.join(embedDir, "THIRD_PARTY_NOTICES.txt"), [
    `officepdf-cli ${officePdfVersion}\n`,
    `PDF.js ${pdfjs.version} (Apache-2.0)\n${pdfjsLicense}`,
    `\npdfcpu 0.13.0 (Apache-2.0)\n${pdfcpuLicense}`,
    `\nchromedp 0.16.0 (MIT)\n${chromedpLicense}`,
    `\n${unicodeFont.name} (${unicodeFont.revision}, SIL Open Font License 1.1)\n${fontLicense}`,
  ].join("\n"), "utf8");
  await rm(temporary, { recursive: true, force: true });
}

await ensurePdfJs();
await mkdir(outputRoot, { recursive: true });
const checksums = [];
const hostTarget = {
  goos: process.platform === "win32" ? "windows" : process.platform,
  goarch: process.arch === "x64" ? "amd64" : process.arch,
};
if (!["windows", "darwin", "linux"].includes(hostTarget.goos) || !["amd64", "arm64"].includes(hostTarget.goarch)) {
  throw new Error(`Unsupported build host ${process.platform}-${process.arch}`);
}
const embeddedPdfcpu = path.join(embedDir, "pdfcpu.bin");
const hostEnv = { ...process.env, GOOS: hostTarget.goos, GOARCH: hostTarget.goarch, CGO_ENABLED: "0" };
run("go", ["build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", embeddedPdfcpu, "github.com/pdfcpu/pdfcpu/cmd/pdfcpu"], { env: hostEnv });
const hostPdfcpu = await readFile(embeddedPdfcpu);
try {
  for (const platform of selectedPlatforms) {
    const env = { ...process.env, GOOS: platform.goos, GOARCH: platform.goarch, CGO_ENABLED: "0" };
    run("go", ["build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", embeddedPdfcpu, "github.com/pdfcpu/pdfcpu/cmd/pdfcpu"], { env });
    const output = path.join(outputRoot, platform.file);
    run("go", ["build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", output, "."], { env });
    const bytes = await readFile(output);
    checksums.push(`${createHash("sha256").update(bytes).digest("hex")}  ${platform.file}`);
  }
} finally {
  // `pdfcpu.bin` is a generated embed input. Restore a runnable host binary so
  // a cross-platform release build cannot poison subsequent local validation.
  await writeFile(embeddedPdfcpu, hostPdfcpu);
}
await writeFile(path.join(outputRoot, "SHA256SUMS"), `${checksums.join("\n")}\n`, "utf8");
console.log(`Built ${selectedPlatforms.length} officepdf runtime binaries in ${outputRoot}`);
