// Computer mode: a fresh Linux desktop (Xfce, Firefox, a file manager and a
// terminal) for installation videos. Nothing is installed in advance: the
// agent downloads and installs the app on camera. Every session starts from
// a clean machine: packages installed by the last session are removed, the
// home folder is restored, and its programs are stopped.
//
// Linux only. Web and desktop-app sessions run without a window manager, so
// the desktop runs only while a computer session is open.

import { execFile, execFileSync, spawn } from "node:child_process";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { promisify } from "node:util";
import { platform } from "./platform.js";
import { observeDesktop } from "./desktop.js";

const run = promisify(execFile);
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const home = process.env.HOME ?? "/home/pwuser";
const homeSnapshot = "/tmp/rehearse-home.tar";
const packagesBaseline = "/etc/rehearse/packages.baseline";

// Processes that were running when the agent started (the display, VNC,
// D-Bus, the agent itself) are never stopped by a reset.
const basePIDs = new Set(pids());
let open = false;
// The programs this module started (the desktop, Firefox). They are the
// agent's children, like its screenshots and recorder, so they're tracked
// here to be told apart.
const started = new Set<number>();

function pids(): number[] {
  return readdirSync("/proc")
    .filter((f) => /^\d+$/.test(f))
    .map(Number);
}

function comm(pid: number): string {
  try {
    return readFileSync(`/proc/${pid}/comm`, "utf8").trim();
  } catch {
    return "";
  }
}

// Helpers the reset must keep: started on demand by D-Bus, shared by all
// sessions.
const keep = /^(at-spi|dbus|xfconfd)/;

// stopSessionProcesses stops every program started since the agent began,
// except shared helpers and the agent's own children (ffmpeg, atspi.py).
async function stopSessionProcesses(): Promise<void> {
  const self = process.pid;
  const victims = () =>
    pids().filter((p) => p !== self && !basePIDs.has(p) && !keep.test(comm(p)) && (ppid(p) !== self || started.has(p)) && !fromOutside(p));
  for (const sig of ["SIGTERM", "SIGKILL"] as const) {
    const list = victims();
    if (!list.length) return;
    for (const p of list) {
      try {
        process.kill(p, sig);
      } catch {
        // gone, or root's (sudo): it ends with its parent
      }
    }
    await sleep(sig === "SIGTERM" ? 1500 : 300);
  }
}

// fromOutside reports whether a process was started from outside the
// container (docker exec): its tree hangs off a parent with PID 0 that
// isn't the container's init.
function fromOutside(pid: number): boolean {
  for (let p = pid, n = 0; p > 1 && n < 64; n++) {
    const parent = ppid(p);
    if (parent === 0) return true;
    p = parent;
  }
  return false;
}

function ppid(pid: number): number {
  try {
    return Number(readFileSync(`/proc/${pid}/stat`, "utf8").split(") ")[1].split(" ")[1]);
  } catch {
    return 0;
  }
}

// The home folder as it is when the agent starts is the clean state.
if (process.platform === "linux" && !existsSync(homeSnapshot)) {
  try {
    execFileSync("tar", ["-cf", homeSnapshot, "-C", home, "."]);
  } catch (e) {
    console.error("computer mode: couldn't save the home folder:", (e as Error).message);
  }
}

// reset returns the machine to the clean state.
async function reset(): Promise<void> {
  await stopSessionProcesses();
  // Packages installed in the last session (and what they pulled in).
  if (existsSync(packagesBaseline)) {
    const base = new Set(readFileSync(packagesBaseline, "utf8").split("\n").filter(Boolean));
    const { stdout } = await run("dpkg-query", ["-W", "-f", "${Package}\n"]);
    const added = stdout.split("\n").filter((p) => p && !base.has(p));
    if (added.length) {
      await run("sudo", ["-n", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "purge", "-y", "-q", ...added], {
        timeout: 10 * 60_000,
        maxBuffer: 1 << 24,
      }).catch((e) => console.error("reset: removing packages failed:", (e as Error).message));
    }
  }
  // Apps unpacked by hand outside the home folder.
  await run("sudo", ["-n", "rm", "-rf", "/opt/rehearse-installed"]).catch(() => {});
  if (!existsSync(homeSnapshot)) throw new Error("no clean copy of the home folder to restore");
  // Keep runtime sockets (the accessibility bus, if it lives here).
  await run("find", [home, "-mindepth", "1", "-not", "-path", `${home}/.cache`, "-not", "-path", `${home}/.cache/at-spi*`, "-delete"]).catch(() => {});
  await run("tar", ["-xf", homeSnapshot, "-C", home]);
}

// The session environment: accessibility on, and AppImages unpack
// themselves instead of mounting (there is no FUSE in a container).
function sessionEnv(): NodeJS.ProcessEnv {
  return {
    ...process.env,
    XDG_CURRENT_DESKTOP: "XFCE",
    XDG_SESSION_DESKTOP: "xfce",
    GNOME_ACCESSIBILITY: "1",
    ACCESSIBILITY_ENABLED: "1",
    GTK_MODULES: "gail:atk-bridge",
    NO_AT_BRIDGE: "0",
    APPIMAGE_EXTRACT_AND_RUN: "1",
    MOZ_ENABLE_WAYLAND: "0",
  };
}

function start(cmd: string, args: string[] = []): void {
  const p = spawn(cmd, args, { env: sessionEnv(), stdio: "ignore", detached: true, cwd: home });
  if (p.pid) started.add(p.pid);
  p.on("error", (e) => console.error(`${cmd}: ${e.message}`));
  p.on("exit", () => p.pid && started.delete(p.pid));
  p.unref();
}

async function waitForWindow(pattern: string, seconds: number): Promise<boolean> {
  for (let i = 0; i < seconds * 2; i++) {
    const { stdout } = await run("xdotool", ["search", "--onlyvisible", "--class", pattern]).catch(() => ({ stdout: "" }));
    if (stdout.trim()) return true;
    await sleep(500);
  }
  return false;
}

// openComputer starts a clean desktop, and Firefox at startURL if given.
export async function openComputer(startURL?: string): Promise<void> {
  if (process.platform !== "linux") throw new Error("computer mode needs the Linux sandbox");
  await reset();
  start("xfwm4", ["--replace"]);
  start("xfsettingsd");
  await sleep(500);
  // The large pointer (see XCURSOR_* in the Dockerfile) for Xfce and GTK
  // apps too, which take the cursor from the settings daemon.
  const cursor = [
    ["/Gtk/CursorThemeName", "string", process.env.XCURSOR_THEME ?? "DMZ-White"],
    ["/Gtk/CursorThemeSize", "int", process.env.XCURSOR_SIZE ?? "48"],
  ];
  for (const [prop, type, value] of cursor) {
    await run("xfconf-query", ["-c", "xsettings", "-p", prop, "-n", "-t", type, "-s", value]).catch(() => {});
  }
  start("xfdesktop");
  start("xfce4-panel");
  if (!(await waitForWindow("xfce4-panel", 30))) throw new Error("the desktop didn't start (no panel after 30 seconds)");
  open = true;
  if (startURL) {
    start("firefox", ["--new-window", startURL]);
    if (!(await waitForWindow("firefox", 60))) throw new Error("Firefox didn't open within a minute");
    await sleep(1500);
    await run("wmctrl", ["-x", "-r", "firefox", "-b", "add,maximized_vert,maximized_horz"]).catch(() => {});
  }
  await sleep(2000); // let the desktop finish drawing
}

export async function closeComputer(): Promise<void> {
  if (!open) return;
  open = false;
  await stopSessionProcesses();
}

export function computerOpen(): boolean {
  return open;
}

// windowTitles lists the titles of visible windows.
async function windowTitles(): Promise<string[]> {
  const { stdout } = await run("wmctrl", ["-l"]).catch(() => ({ stdout: "" }));
  return stdout
    .split("\n")
    .map((l) => l.split(/\s+/).slice(3).join(" "))
    .filter(Boolean);
}

// windowIDs lists the open windows.
async function windowIDs(): Promise<string> {
  const { stdout } = await run("wmctrl", ["-l"]).catch(() => ({ stdout: "" }));
  return stdout
    .split("\n")
    .map((l) => l.split(/\s+/)[0])
    .filter(Boolean)
    .sort()
    .join(",");
}

// settleAfterClick waits for a window a click opens (a launcher, a menu
// item), so typing that follows goes into it rather than the old one.
export async function settleAfterClick(before: string): Promise<void> {
  for (let i = 0; i < 12; i++) {
    await sleep(500);
    if ((await windowIDs()) !== before) {
      await sleep(1500); // let it draw and take focus
      return;
    }
  }
}

export async function windowsBefore(): Promise<string> {
  return open ? windowIDs() : "";
}

// screenText is everything readable on screen: element names and values
// (including terminal output) and window titles.
async function screenText(): Promise<string> {
  const tree = await observeDesktop().catch(() => "");
  return (tree + "\n" + (await windowTitles()).join("\n")).toLowerCase();
}

// waitForText waits until text appears on screen. Used for slow steps
// (downloads, installs) so replays stay in sync however long they take.
export async function waitForText(text: string, timeoutMS: number): Promise<void> {
  const want = text.toLowerCase();
  const end = Date.now() + timeoutMS;
  for (;;) {
    if ((await screenText()).includes(want)) return;
    if (Date.now() > end) {
      throw Object.assign(new Error(`"${text}" didn't appear within ${Math.round(timeoutMS / 1000)} seconds`), { status: 422 });
    }
    await sleep(1000);
  }
}

// The platform helper is shared with desktop mode; re-exported for clarity.
export { platform };
