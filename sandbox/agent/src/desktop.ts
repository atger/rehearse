// Desktop mode: installs an app from a download URL, runs it full screen,
// reads its UI through the accessibility API (AT-SPI on Linux, UI Automation
// on Windows) and drives it with the mouse and keyboard. Apps without
// accessibility support still work through screenshots and x/y coordinates.

import { execFile, spawn, type ChildProcess } from "node:child_process";
import { tmpdir } from "node:os";
import { platform, type Element } from "./platform.js";
import { createHash } from "node:crypto";
import { createWriteStream, existsSync, mkdirSync, readdirSync, readFileSync, statSync, chmodSync, rmSync, renameSync } from "node:fs";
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

// download fetches the installer into a per-URL folder (cached).
async function download(url: string): Promise<string> {
  const dir = join(appsDir, createHash("sha256").update(url).digest("hex").slice(0, 16));
  const name = basename(new URL(url).pathname) || "app";
  const file = join(dir, name);
  if (existsSync(file)) return file;
  mkdirSync(dir, { recursive: true });
  const res = await fetch(url, { redirect: "follow" });
  if (!res.ok || !res.body) throw new Error(`download failed: ${res.status} ${res.statusText}`);
  await pipeline(Readable.fromWeb(res.body as never), createWriteStream(file + ".part"));
  renameSync(file + ".part", file);
  return file;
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

// install unpacks the download and returns the program to run.
async function install(file: string, launch?: string): Promise<string> {
  const root = join(dirname(file), "root");
  rmSync(root, { recursive: true, force: true });
  mkdirSync(root, { recursive: true });
  const lower = file.toLowerCase();
  if (lower.endsWith(".msi")) {
    // Installs silently; the app lands in Program Files, so say what to run.
    await run("msiexec", ["/i", file, "/qn", "/norestart"], { timeout: 15 * 60_000 });
    if (!launch) throw new Error("an .msi installs the app but doesn't say what to run; set the launch command");
    return findLaunch(root, launch);
  }
  if (windows && lower.endsWith(".exe")) {
    // A portable app, or an installer the agent clicks through.
    return file;
  }
  if (lower.endsWith(".appimage")) {
    chmodSync(file, 0o755);
    // No FUSE in containers: extract instead of mounting.
    await run(file, ["--appimage-extract"], { cwd: root, maxBuffer: 1 << 26 });
    return findLaunch(join(root, "squashfs-root"), launch);
  }
  if (lower.endsWith(".deb")) {
    await run("dpkg-deb", ["-x", file, root]);
  } else if (/\.(tar\.gz|tgz|tar\.xz|tar\.bz2|tar)$/.test(lower)) {
    await run("tar", ["-xf", file, "-C", root]);
  } else if (lower.endsWith(".zip")) {
    // Windows' tar reads zip files.
    if (windows) await run("tar", ["-xf", file, "-C", root]);
    else await run("python3", ["-m", "zipfile", "-e", file, root]);
  } else {
    chmodSync(file, 0o755);
    return file; // a bare executable
  }
  return findLaunch(root, launch);
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const fillScreen = (w: number, h: number) => platform.fillScreen(w, h).catch(() => 0);

export async function openDesktop(app: DesktopApp, w: number, h: number): Promise<void> {
  await closeDesktop();
  let program: string;
  if (app.url) {
    program = await install(await download(app.url), app.launch);
  } else if (app.launch) {
    program = app.launch; // a program already in the sandbox
  } else {
    throw new Error("a desktop app needs a download URL or a launch command");
  }
  const args: string[] = [];
  // Electron apps need --no-sandbox in a container.
  if (existsSync(join(dirname(program), "chrome-sandbox")) || existsSync(join(dirname(program), "resources", "app.asar"))) {
    args.push("--no-sandbox");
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
    await observeDesktop();
    e = elements.find((x) => x.role === m[1] && x.name === JSON.parse(`"${m[2]}"`));
    if (!e) throw Object.assign(new Error(`element not found: ${selector}`), { status: 422 });
  }
  if (!e) throw Object.assign(new Error("no target"), { status: 400 });
  const sel = e.name ? `role=${e.role}[name=${JSON.stringify(e.name)}]` : undefined;
  return { x: Math.round(e.x + e.w / 2), y: Math.round(e.y + e.h / 2), selector: sel };
}

