// Platform: the OS-specific parts of the sandbox agent. Linux uses an X
// display (xdotool for input, AT-SPI for the UI tree, x11grab for capture);
// Windows uses one long-running PowerShell helper (Win32 input, UI
// Automation for the UI tree) and gdigrab for capture.

import { execFile, spawn, type ChildProcess } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { createInterface } from "node:readline";
import { promisify } from "node:util";

const run = promisify(execFile);
const here = dirname(fileURLToPath(import.meta.url));

// Element is one visible UI element from the accessibility tree.
export type Element = {
  role: string;
  name: string;
  x: number;
  y: number;
  w: number;
  h: number;
  value?: string;
  checked?: boolean;
  disabled?: boolean;
};

export type Button = "left" | "right";

export interface Platform {
  readonly name: "linux" | "windows";
  // FFmpeg input arguments that capture the whole screen.
  captureArgs(size: string): string[];
  // The screen size, e.g. "1920x1080".
  screenSize(): Promise<string>;
  uiElements(): Promise<Element[]>;
  // fillScreen moves the app's windows over the whole screen and returns how
  // many windows it found.
  fillScreen(w: number, h: number): Promise<number>;
  move(x: number, y: number): Promise<void>;
  click(button: Button, count: number): Promise<void>;
  down(): Promise<void>;
  up(): Promise<void>;
  type(text: string, delayMs: number): Promise<void>;
  // key presses a combination such as "Enter" or "Control+S".
  key(combo: string): Promise<void>;
  scroll(clicks: number, up: boolean, delayMs: number): Promise<void>;
  // kill stops a launched app and everything it started.
  kill(proc: ChildProcess): void;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// ---- Linux -----------------------------------------------------------------

const xdoKeys: Record<string, string> = {
  enter: "Return", return: "Return", escape: "Escape", esc: "Escape", tab: "Tab", backspace: "BackSpace",
  delete: "Delete", space: "space", arrowup: "Up", arrowdown: "Down", arrowleft: "Left", arrowright: "Right",
  up: "Up", down: "Down", left: "Left", right: "Right", home: "Home", end: "End", pageup: "Prior", pagedown: "Next",
  control: "ctrl", ctrl: "ctrl", shift: "shift", alt: "alt", meta: "super", cmd: "super", command: "super",
};

// xdoKey turns a key name from the model ("Enter", "Control+S") into xdotool's.
export function xdoKey(key: string): string {
  return key
    .split("+")
    .map((k) => xdoKeys[k.trim().toLowerCase()] ?? (k.trim().length === 1 ? k.trim().toLowerCase() : k.trim()))
    .join("+");
}

async function xdo(...args: string[]): Promise<string> {
  const { stdout } = await run("xdotool", args);
  return stdout.trim();
}

const buttonNumber = (b: Button) => (b === "right" ? "3" : "1");

class Linux implements Platform {
  readonly name = "linux" as const;
  constructor(private display: string) {}
  captureArgs(size: string) {
    return ["-f", "x11grab", "-video_size", size, "-framerate", "30", "-i", this.display];
  }
  async screenSize() {
    return process.env.SCREEN_SIZE ?? "1920x1080";
  }
  async uiElements() {
    const { stdout } = await run("python3", [join(here, "..", "atspi.py")], { timeout: 15_000, maxBuffer: 1 << 24 });
    return JSON.parse(stdout) as Element[];
  }
  async fillScreen(w: number, h: number) {
    // There is no window manager, so new windows appear wherever the app puts them.
    const ids = (await xdo("search", "--onlyvisible", "--name", ".").catch(() => "")).split("\n").filter(Boolean);
    for (const id of ids) {
      await xdo("windowmove", id, "0", "0").catch(() => {});
      await xdo("windowsize", id, String(w), String(h)).catch(() => {});
    }
    if (ids.length) await xdo("windowactivate", ids[ids.length - 1]).catch(() => {});
    return ids.length;
  }
  async move(x: number, y: number) {
    await xdo("mousemove", String(x), String(y));
  }
  async click(b: Button, count: number) {
    await xdo("click", "--repeat", String(count), "--delay", "80", buttonNumber(b));
  }
  async down() {
    await xdo("mousedown", "1");
  }
  async up() {
    await xdo("mouseup", "1");
  }
  async type(text: string, delayMs: number) {
    await xdo("type", "--delay", String(delayMs), "--", text);
  }
  async key(combo: string) {
    await xdo("key", "--clearmodifiers", xdoKey(combo));
  }
  async scroll(clicks: number, up: boolean, delayMs: number) {
    await xdo("click", "--repeat", String(clicks), "--delay", String(delayMs), up ? "4" : "5");
  }
  kill(proc: ChildProcess) {
    if (!proc.pid) return;
    try {
      process.kill(-proc.pid, "SIGTERM"); // the whole process group
    } catch {
      /* already gone */
    }
  }
}

// ---- Windows ---------------------------------------------------------------

// SendKeys names for keys the model may use.
const sendKeys: Record<string, string> = {
  enter: "{ENTER}", return: "{ENTER}", escape: "{ESC}", esc: "{ESC}", tab: "{TAB}", backspace: "{BACKSPACE}",
  delete: "{DELETE}", space: " ", arrowup: "{UP}", arrowdown: "{DOWN}", arrowleft: "{LEFT}", arrowright: "{RIGHT}",
  up: "{UP}", down: "{DOWN}", left: "{LEFT}", right: "{RIGHT}", home: "{HOME}", end: "{END}", pageup: "{PGUP}",
  pagedown: "{PGDN}", f1: "{F1}", f2: "{F2}", f3: "{F3}", f4: "{F4}", f5: "{F5}", f6: "{F6}", f7: "{F7}",
  f8: "{F8}", f9: "{F9}", f10: "{F10}", f11: "{F11}", f12: "{F12}",
};
const modifiers: Record<string, string> = { control: "^", ctrl: "^", shift: "+", alt: "%" };

// sendKeysEscape makes text literal for SendKeys.
export function sendKeysEscape(text: string): string {
  return text.replace(/[+^%~(){}[\]]/g, (c) => `{${c}}`).replace(/\n/g, "{ENTER}");
}

// sendKeysCombo turns "Control+S" into SendKeys' "^s".
export function sendKeysCombo(combo: string): string {
  const parts = combo.split("+").map((p) => p.trim());
  let prefix = "";
  for (const p of parts.slice(0, -1)) prefix += modifiers[p.toLowerCase()] ?? "";
  const last = parts[parts.length - 1];
  const key = sendKeys[last.toLowerCase()] ?? (last.length === 1 ? sendKeysEscape(last.toLowerCase()) : `{${last.toUpperCase()}}`);
  return prefix + key;
}

// Windows talks to windows.ps1, which reads one JSON request per line and
// answers with one JSON line. Starting PowerShell takes a second, so it is
// started once and reused.
class Windows implements Platform {
  readonly name = "windows" as const;
  private ps?: ChildProcess;
  private queue: Promise<unknown> = Promise.resolve();
  private lines?: AsyncIterator<string>;

  private start() {
    this.ps = spawn(
      "powershell.exe",
      ["-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", join(here, "..", "windows.ps1")],
      { stdio: ["pipe", "pipe", "inherit"] },
    );
    this.lines = createInterface({ input: this.ps.stdout! })[Symbol.asyncIterator]();
    this.ps.on("exit", () => {
      this.ps = undefined;
      this.lines = undefined;
    });
  }

  private call<T>(op: string, args: Record<string, unknown> = {}): Promise<T> {
    const next = this.queue.then(async () => {
      if (!this.ps) this.start();
      this.ps!.stdin!.write(JSON.stringify({ op, ...args }) + "\n");
      const { value, done } = await this.lines!.next();
      if (done) throw new Error("the Windows helper exited");
      const res = JSON.parse(value) as { ok: boolean; result?: T; error?: string };
      if (!res.ok) throw new Error(res.error ?? `${op} failed`);
      return res.result as T;
    });
    this.queue = next.catch(() => {});
    return next;
  }

  captureArgs() {
    return ["-f", "gdigrab", "-framerate", "30", "-draw_mouse", "1", "-i", "desktop"];
  }
  async screenSize() {
    const s = await this.call<{ w: number; h: number }>("screen");
    return `${s.w}x${s.h}`;
  }
  async uiElements() {
    return (await this.call<Element[] | null>("elements")) ?? [];
  }
  fillScreen(w: number, h: number) {
    return this.call<number>("fill", { w, h });
  }
  move(x: number, y: number) {
    return this.call<void>("move", { x, y });
  }
  async click(b: Button, count: number) {
    for (let i = 0; i < count; i++) {
      await this.call("click", { button: b });
      if (i + 1 < count) await sleep(80);
    }
  }
  down() {
    return this.call<void>("down");
  }
  up() {
    return this.call<void>("up");
  }
  async type(text: string, delayMs: number) {
    if (delayMs <= 10) return this.call<void>("keys", { keys: sendKeysEscape(text) });
    for (const ch of text) {
      await this.call("keys", { keys: sendKeysEscape(ch) });
      await sleep(delayMs);
    }
  }
  key(combo: string) {
    return this.call<void>("keys", { keys: sendKeysCombo(combo) });
  }
  async scroll(clicks: number, up: boolean, delayMs: number) {
    for (let i = 0; i < clicks; i++) {
      await this.call("wheel", { delta: up ? 120 : -120 });
      await sleep(delayMs);
    }
  }
  kill(proc: ChildProcess) {
    if (proc.pid) execFile("taskkill", ["/pid", String(proc.pid), "/T", "/F"], () => {});
  }
}

export const platform: Platform =
  process.platform === "win32" ? new Windows() : new Linux(process.env.DISPLAY ?? ":99");
