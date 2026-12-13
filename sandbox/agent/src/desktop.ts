// Desktop mode: installs an app from a download URL, runs it full screen,
// reads its UI through the accessibility API (AT-SPI on Linux, UI Automation
// on Windows) and drives it with the mouse and keyboard. Apps without
// accessibility support still work through screenshots and x/y coordinates.

import { execFile, spawn, type ChildProcess } from "node:child_process";
import { tmpdir } from "node:os";
import { platform, type Element } from "./platform.js";
import { createHash } from "node:crypto";
import {
  createWriteStream,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  writeFileSync,
  statSync,
  chmodSync,
  rmSync,
  renameSync,
  openSync,
  readSync,
  closeSync,
} from "node:fs";
import { join, dirname, basename } from "node:path";
import { promisify } from "node:util";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";

const run = promisify(execFile);
const appsDir = process.env.APPS_DIR ?? join(tmpdir(), "rehearse-apps");
const windows = process.platform === "win32";

export type DesktopApp = { url?: string; launch?: string };
let proc: ChildProcess | undefined;
let output = ""; // the app's recent stdout/stderr, for error messages
let elements: Element[] = [];

// Kind is what a download turned out to be, judged by its first bytes
// rather than its name: download links often have no extension
// ("/download?get=linux").
export type Kind = "appimage" | "elf" | "deb" | "tar" | "zip" | "msi" | "exe" | "script";

const hostArch = process.arch === "x64" ? "x86_64" : process.arch === "arm64" ? "arm64" : process.arch;

// elfArch reads the CPU type from an ELF header.
function elfArch(head: Buffer): string {
  const machine = head.readUInt16LE(18);
  return machine === 0x3e ? "x86_64" : machine === 0xb7 ? "arm64" : machine === 0x03 ? "x86" : `ELF machine ${machine}`;
}

// sniff identifies a download. It throws a helpful error for web pages
// and macOS-only downloads.
export function sniff(head: Buffer, pageURL: string): { kind: Kind; arch?: string } {
  const text = head.subarray(0, 512).toString("latin1").trimStart().toLowerCase();
  if (text.startsWith("<!doctype html") || text.startsWith("<html") || text.startsWith("<head") || text.startsWith("<?xml")) {
    throw new WebPageError(pageURL);
  }
  if (head.length >= 20 && head.readUInt32BE(0) === 0x7f454c46) {
    // AppImages (type 2) mark byte 8-10 with "AI\x02".
    const appimage = head[8] === 0x41 && head[9] === 0x49 && head[10] === 0x02;
    return { kind: appimage ? "appimage" : "elf", arch: elfArch(head) };
  }
  if (head.subarray(0, 21).toString("latin1") === "!<arch>\ndebian-binary") return { kind: "deb" };
  if (head[0] === 0x1f && head[1] === 0x8b) return { kind: "tar" }; // gzip
  if (head.subarray(0, 6).equals(Buffer.from([0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00]))) return { kind: "tar" }; // xz
  if (head.subarray(0, 3).toString("latin1") === "BZh") return { kind: "tar" };
  if (head.length > 262 && head.subarray(257, 262).toString("latin1") === "ustar") return { kind: "tar" };
  if (head.subarray(0, 4).toString("latin1") === "PK\x03\x04") return { kind: "zip" };
  if (head.readUInt32BE(0) === 0xd0cf11e0) return { kind: "msi" };
  if (head.subarray(0, 2).toString("latin1") === "MZ") return { kind: "exe" };
  if (head.subarray(0, 4).toString("latin1") === "xar!") {
    throw new Error("this is a macOS installer (.pkg); rehearse runs Linux and Windows apps: use the Linux download link instead");
  }
  if (text.startsWith("#!")) return { kind: "script" };
  throw new Error(
    "the download isn't an app rehearse recognises (AppImage, .deb, .tar.gz, .zip, a Linux program, or on Windows .exe/.msi); " +
      "a macOS .dmg won't work: use the Linux download link",
  );
}

// WebPageError means the URL served a web page, usually a download page
// with buttons, instead of the app itself.
export class WebPageError extends Error {
  links: string[] = [];
  constructor(public pageURL: string) {
    super("");
    this.update();
  }
  update() {
    this.message =
      `${this.pageURL} is a web page, not an app download. Use the direct link to the Linux build ` +
      `(an .AppImage, .deb or .tar.gz)` +
      (this.links.length ? `. Links on that page that look like downloads: ${this.links.join(", ")}` : "");
  }
}

// downloadLinks pulls likely Linux download links out of a page.
function downloadLinks(html: string, base: string): string[] {
  const out = new Set<string>();
  for (const m of html.matchAll(/href\s*=\s*["']([^"']+)["']/gi)) {
    const href = m[1].replace(/&amp;/g, "&");
    if (!/(linux|appimage|\.deb\b|\.rpm\b|\.tar\.(gz|xz|bz2)|\.tgz|[?&](get|os|platform)=)/i.test(href)) continue;
    if (/(mac|darwin|osx|dmg|win|exe|msi|pkg)/i.test(href)) continue;
    try {
      out.add(new URL(href, base).href);
    } catch {
      // not a URL
    }
  }
  return [...out].slice(0, 6);
}

export class ArchError extends Error {}

// checkArch fails early, with advice, when the app is built for another CPU.
export function checkArch(appArch: string | undefined, host = hostArch): void {
  if (!appArch || appArch === host || appArch === "all") return;
  const fix =
    host === "arm64" && appArch === "x86_64"
      ? " This machine (Apple Silicon, or another ARM computer) can run it through emulation: set SANDBOX_PLATFORM=linux/amd64 in .env " +
        "and run `docker compose up -d --build sandbox`. On a Mac with Colima, start Colima with --vz-rosetta first so emulation is fast. " +
        "Or use an arm64 build of the app if there is one."
      : " Use a build of the app for " + host + ".";
  throw new ArchError(`the app is built for ${appArch}, but the sandbox runs on ${host}.` + fix);
}

const debArch = (a: string) => (a === "amd64" ? "x86_64" : a === "arm64" ? "arm64" : a === "i386" ? "x86" : a);

// download fetches the app into a per-URL folder (cached) and identifies it.
async function download(url: string): Promise<{ file: string; kind: Kind; arch?: string }> {
  const dir = join(appsDir, createHash("sha256").update(url).digest("hex").slice(0, 16));
  const meta = join(dir, "download.json");
  if (existsSync(meta)) {
    const m = JSON.parse(readFileSync(meta, "utf8"));
    if (existsSync(m.file)) return m;
  }
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  const res = await fetch(url, { redirect: "follow" });
  if (!res.ok || !res.body) throw new Error(`download failed: ${res.status} ${res.statusText}`);
  // The name, for messages and for programs that care: from the server's
  // Content-Disposition, else the final URL after redirects.
  const disposition = res.headers.get("content-disposition") ?? "";
  const named = disposition.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i)?.[1];
  const name = basename(decodeURIComponent(named ?? new URL(res.url || url).pathname)) || "app";
  const file = join(dir, name.replace(/[^\w.+-]/g, "_"));
  await pipeline(Readable.fromWeb(res.body as never), createWriteStream(file + ".part"));
  renameSync(file + ".part", file);

  const head = Buffer.alloc(4096);
  const fd = openSync(file, "r");
  const n = readSync(fd, head, 0, head.length, 0);
  closeSync(fd);
  let info: { kind: Kind; arch?: string };
  try {
    info = sniff(head.subarray(0, n), url);
  } catch (e) {
    if (e instanceof WebPageError) {
      e.links = downloadLinks(readFileSync(file, "latin1").slice(0, 2 << 20), res.url || url);
      e.update();
    }
    rmSync(dir, { recursive: true, force: true }); // don't cache a bad download
    throw e;
  }
  if (info.kind === "deb" && !windows) {
    const { stdout } = await run("dpkg-deb", ["-f", file, "Architecture"]);
    info.arch = debArch(stdout.trim());
  }
  const result = { file, ...info };
  writeFileSync(meta, JSON.stringify(result));
  return result;
}

// macOS archives carry "._name" metadata files and __MACOSX folders.
const junk = (name: string) => name.startsWith("._") || name === "__MACOSX" || name === ".DS_Store";
const entries = (dir: string) => readdirSync(dir).filter((f) => !junk(f));

function isExecutable(p: string): boolean {
  try {
    const s = statSync(p);
    if (windows) return s.isFile() && /\.exe$/i.test(p) && !/unins|setup|update|crash/i.test(basename(p));
    return s.isFile() && (s.mode & 0o111) !== 0;
  } catch {
    return false;
  }
}

// findLaunch picks the program to run inside an unpacked app.
function findLaunch(root: string, hint?: string): string {
  if (hint) {
    const p = hint.startsWith("/") ? join(root, hint) : join(root, hint);
    if (existsSync(p)) return p;
    if (existsSync(hint)) return hint;
    throw new Error(`launch path ${hint} not found in the app`);
  }
  if (isExecutable(join(root, "AppRun"))) return join(root, "AppRun");
  // A .desktop file names the program.
  const apps = join(root, "usr/share/applications");
  if (existsSync(apps)) {
    for (const f of entries(apps).filter((f) => f.endsWith(".desktop"))) {
      const m = readFileSync(join(apps, f), "utf8").match(/^Exec=(\S+)/m);
      if (!m) continue;
      const exe = m[1].replace(/^"|"$/g, "");
      for (const c of [join(root, exe), join(root, "usr/bin", exe), join(root, "opt", exe)]) {
        if (isExecutable(c)) return c;
      }
    }
  }
  // Otherwise the only executable near the top.
  for (const dir of [root, join(root, "bin"), join(root, "usr/bin")]) {
    if (!existsSync(dir)) continue;
    const exes = entries(dir)
      .map((f) => join(dir, f))
      .filter((p) => isExecutable(p) && !/\.(so|sh)$/.test(p) && !basename(p).startsWith("chrome"));
    if (exes.length >= 1) return exes[0];
  }
  // One folder inside (most .tar.gz releases).
  const subs = entries(root).filter((f) => statSync(join(root, f)).isDirectory());
  if (subs.length === 1) return findLaunch(join(root, subs[0]));
  throw new Error("can't tell which program to run; set the launch command for this app");
}

// appImageOffset finds where an AppImage's filesystem starts: right after
// the ELF runtime, at the end of its section header table.
export function appImageOffset(file: string): number {
  const h = Buffer.alloc(64);
  const fd = openSync(file, "r");
  readSync(fd, h, 0, 64, 0);
  closeSync(fd);
  if (h[4] === 2) {
    // 64-bit
    return Number(h.readBigUInt64LE(0x28)) + h.readUInt16LE(0x3a) * h.readUInt16LE(0x3c);
  }
  return h.readUInt32LE(0x20) + h.readUInt16LE(0x2e) * h.readUInt16LE(0x30);
}

// install unpacks the download and returns the program to run.
async function install(file: string, kind: Kind, launch?: string): Promise<string> {
  const root = join(dirname(file), "root");
  rmSync(root, { recursive: true, force: true });
  mkdirSync(root, { recursive: true });
  switch (kind) {
    case "msi":
      if (!windows) throw new Error("this is a Windows installer (.msi): add the app as a Windows app, or use the Linux download link");
      // Installs silently; the app lands in Program Files, so say what to run.
      await run("msiexec", ["/i", file, "/qn", "/norestart"], { timeout: 15 * 60_000 });
      if (!launch) throw new Error("an .msi installs the app but doesn't say what to run; set the launch command");
      return findLaunch(root, launch);
    case "exe":
      if (!windows) throw new Error("this is a Windows program (.exe): add the app as a Windows app, or use the Linux download link");
      return file; // a portable app, or an installer the agent clicks through
    case "appimage":
      // No FUSE in containers: extract instead of mounting. Unpack the
      // embedded filesystem directly rather than running the AppImage: its
      // "AI" marker in the ELF header stops emulators (Rosetta, QEMU) from
      // recognising it, so an x64 AppImage can't run itself on ARM.
      try {
        await run("unsquashfs", ["-q", "-n", "-d", join(root, "squashfs-root"), "-o", String(appImageOffset(file)), file], {
          maxBuffer: 1 << 26,
        });
      } catch (e) {
        rmSync(join(root, "squashfs-root"), { recursive: true, force: true });
        chmodSync(file, 0o755);
        try {
          await run(file, ["--appimage-extract"], { cwd: root, maxBuffer: 1 << 26 });
        } catch {
          throw new Error(`couldn't unpack the AppImage: ${(e as Error).message}`);
        }
      }
      return findLaunch(join(root, "squashfs-root"), launch);
    case "deb":
      await run("dpkg-deb", ["-x", file, root]);
      break;
    case "tar":
      await run("tar", ["-xf", file, "-C", root]);
      break;
    case "zip":
      // Windows' tar reads zip files.
      if (windows) await run("tar", ["-xf", file, "-C", root]);
      else await run("python3", ["-m", "zipfile", "-e", file, root]);
      break;
    default:
      chmodSync(file, 0o755);
      return file; // a bare program or script
  }
  return findLaunch(root, launch);
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const fillScreen = (w: number, h: number) => platform.fillScreen(w, h).catch(() => 0);

export async function openDesktop(app: DesktopApp, w: number, h: number): Promise<void> {
  await closeDesktop();
  let program: string;
  if (app.url) {
    const d = await download(app.url);
    checkArch(d.arch);
    program = await install(d.file, d.kind, app.launch);
    // Programs inside archives and packages can be built for another CPU too.
    if (!windows && existsSync(program)) {
      const head = Buffer.alloc(20);
      const fd = openSync(program, "r");
      const n = readSync(fd, head, 0, 20, 0);
      closeSync(fd);
      if (n === 20 && head.readUInt32BE(0) === 0x7f454c46) checkArch(elfArch(head));
    }
  } else if (app.launch) {
    program = app.launch; // a program already in the sandbox
  } else {
    throw new Error("a desktop app needs a download URL or a launch command");
  }
  const args: string[] = [];
  // Electron apps need --no-sandbox in a container.
  if (existsSync(join(dirname(program), "chrome-sandbox")) || existsSync(join(dirname(program), "resources", "app.asar"))) {
    // --force-renderer-accessibility exposes the page content (buttons,
    // fields) to AT-SPI; without it only the native menu bar is visible.
    args.push("--no-sandbox", "--force-renderer-accessibility");
  }
  const parts = program.includes(" ") && !existsSync(program) ? program.split(" ") : [program];
  proc = spawn(parts[0], [...parts.slice(1), ...args], {
    cwd: existsSync(dirname(parts[0])) ? dirname(parts[0]) : undefined,
    stdio: ["ignore", "pipe", "pipe"],
    env: {
      ...process.env,
      // Ask toolkits to expose their UI to AT-SPI.
      ACCESSIBILITY_ENABLED: "1",
      QT_LINUX_ACCESSIBILITY_ALWAYS_ON: "1",
      QT_ACCESSIBILITY: "1",
      GTK_MODULES: "gail:atk-bridge",
      NO_AT_BRIDGE: "0",
    },
    // Its own process group on Linux, so closing it stops its children too.
    detached: !windows,
  });
  output = "";
  const keep = (d: Buffer) => (output = (output + d.toString()).slice(-2000));
  proc.stdout?.on("data", keep);
  proc.stderr?.on("data", keep);
  let exitInfo = "";
  proc.on("error", (e) => ((exitInfo = e.message), (proc = undefined)));
  proc.on("exit", (code, sig) => ((exitInfo ||= `exit code ${code ?? sig}`), (proc = undefined)));
  // Wait for a window, then fill the screen with it. Some programs are
  // launchers that exit once the real app is up; that's fine if a window
  // appeared.
  for (let i = 0; ; i++) {
    await sleep(500);
    if ((await fillScreen(w, h)) > 0) break;
    if (!proc) {
      const tail = output.trim().split("\n").slice(-6).join("\n");
      throw new Error(`the app exited without opening a window (${exitInfo})${tail ? ":\n" + tail : ""}`);
    }
    if (i >= 120) throw new Error("the app didn't open a window within a minute");
  }
  await sleep(1500);
  await fillScreen(w, h);
}

export async function closeDesktop(): Promise<void> {
  if (proc) platform.kill(proc);
  proc = undefined;
  elements = [];
}

export function desktopOpen(): boolean {
  return !!proc;
}

export async function screenshot(size: string): Promise<Buffer> {
  const { stdout } = await run(
    "ffmpeg",
    ["-hide_banner", "-loglevel", "error", ...platform.captureArgs(size), "-frames:v", "1", "-f", "image2", "-c:v", "png", "-"],
    { encoding: "buffer", maxBuffer: 1 << 26 },
  );
  return stdout as unknown as Buffer;
}

export async function observeDesktop(): Promise<string> {
  try {
    elements = await platform.uiElements();
  } catch {
    elements = []; // no accessibility info: the model uses the screenshot
  }
  return elements
    .map((e, i) => {
      if (e.role === "heading") return `# ${e.name}`;
      let line = `[${i + 1}] ${e.role} "${e.name}"`;
      if (e.role === "terminal") {
        // Terminal output, last lines indented under the element.
        const out = (e.value ?? "").split("\n").map((l) => "    | " + l).join("\n");
        return line + ` @(${Math.round(e.x + e.w / 2)},${Math.round(e.y + e.h / 2)})` + (out ? "\n" + out : "");
      }
      if (e.value !== undefined) line += ` value="${e.value}"`;
      if (e.checked !== undefined) line += e.checked ? " checked" : " unchecked";
      if (e.disabled) line += " disabled";
      return line + ` @(${Math.round(e.x + e.w / 2)},${Math.round(e.y + e.h / 2)})`;
    })
    .join("\n");
}

// locate returns the centre of an element by number (from the last
// observation) or by a role=...[name="..."] selector.
export async function locate(elementID?: string, selector?: string): Promise<{ x: number; y: number; selector?: string }> {
  let e: Element | undefined;
  if (elementID) {
    e = elements[Number(elementID) - 1];
    if (!e) throw Object.assign(new Error(`element not found: ${elementID}`), { status: 422 });
  } else if (selector) {
    const m = selector.match(/^role=(.+?)\[name="(.*)"\]$/);
    if (!m) throw Object.assign(new Error(`unsupported desktop selector: ${selector}`), { status: 422 });
    const name = JSON.parse(`"${m[2]}"`);
    // Windows and dialogs can take a moment to appear: retry for a while.
    for (let i = 0; ; i++) {
      await observeDesktop();
      e = elements.find((x) => x.role === m[1] && x.name === name);
      if (e) break;
      if (i >= 10) throw Object.assign(new Error(`element not found: ${selector}`), { status: 422 });
      await sleep(1000);
    }
  }
  if (!e) throw Object.assign(new Error("no target"), { status: 400 });
  const sel = e.name ? `role=${e.role}[name=${JSON.stringify(e.name)}]` : undefined;
  return { x: Math.round(e.x + e.w / 2), y: Math.round(e.y + e.h / 2), selector: sel };
}

