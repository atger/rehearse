// rehearse sandbox agent. Runs inside the sandbox container, next to the
// virtual display, and is the only thing that touches the browser or screen.
// The rehearse app calls it over HTTP:
//
//   GET  /health            liveness check
//   POST /session/open      open the app: a web URL in Chromium, or a desktop
//                           app downloaded, installed and launched   -> observation
//   GET  /session/observe   screenshot + UI elements                 -> observation
//   POST /session/act       perform one action                       -> { target }
//   POST /session/close     close the app
//   POST /record/start      start recording the display              -> { file }
//   POST /record/stop       stop recording                           -> { file }
//   GET  /record/file?name= download a finished recording
//
// The Windows sandbox implements the same API.

import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { spawn, type ChildProcess } from "node:child_process";
import { createReadStream, existsSync, mkdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { chromium, type Browser, type Page } from "playwright-core";
import { collectElements, selectorCandidates } from "./page.js";
import * as desktop from "./desktop.js";
import * as computer from "./computer.js";
import { platform } from "./platform.js";

const port = Number(process.env.SANDBOX_PORT ?? 7070);
// On Windows the screen is whatever the VM's display is set to.
const screenSize = await platform.screenSize();
const [screenW, screenH] = screenSize.split("x").map(Number);
const recordingsDir =
  process.env.RECORDINGS_DIR ?? (process.platform === "win32" ? join(tmpdir(), "rehearse-recordings") : "/recordings");

// Action mirrors agent.Action in the Go app.
type Action = {
  kind: string;
  element_id?: string;
  selector?: string;
  label?: string;
  x?: number;
  y?: number;
  to_x?: number;
  to_y?: number;
  text?: string;
  scroll_y?: number;
  wait_ms?: number;
};

// Target is where an action landed, so the storyboard can find the same
// element again during replay (element IDs only live for one observation).
type Target = { selector?: string; x: number; y: number };

class HttpError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

let browser: Browser | undefined;
let page: Page | undefined;
// mode is what the current session runs: a web app, a desktop app, or a
// whole Linux desktop (computer mode, for installation videos).
let mode: "web" | "desktop" | "computer" | undefined;

async function openBrowser(url: string): Promise<void> {
  await closeBrowser();
  browser = await chromium.launch({
    headless: false,
    // Hide the "controlled by automated software" bar so it never appears in a video.
    ignoreDefaultArgs: ["--enable-automation"],
    args: [
      "--no-first-run",
      "--disable-infobars",
      "--disable-session-crashed-bubble",
      `--window-size=${screenW},${screenH}`,
      "--window-position=0,0",
    ],
  });
  // viewport: null makes the page fill the (kiosk) window, so screenshot
  // pixels, mouse coordinates and the recorded screen all line up.
  const context = await browser.newContext({ viewport: null });
  context.on("page", (p) => {
    // Follow new tabs and popups.
    page = p;
    p.on("close", () => {
      const pages = context.pages();
      page = pages[pages.length - 1];
    });
  });
  page = await context.newPage();
  // Fullscreen hides the tab strip and address bar, so the recording shows
  // only the app and page coordinates equal screen coordinates.
  const cdp = await context.newCDPSession(page);
  const { windowId } = await cdp.send("Browser.getWindowForTarget");
  await cdp.send("Browser.setWindowBounds", { windowId, bounds: { windowState: "fullscreen" } });
  await cdp.detach();
  const fullscreenAt = Date.now();
  await page.goto(url, { waitUntil: "domcontentloaded", timeout: 60_000 });
  await settle(page);
  // Chromium shows an "exit full screen" banner for a few seconds after
  // entering fullscreen; keep it out of recordings and screenshots.
  await sleep(Math.max(0, 5_000 - (Date.now() - fullscreenAt)));
}

async function closeBrowser(): Promise<void> {
  const b = browser;
  browser = undefined;
  page = undefined;
  await b?.close().catch(() => {});
}

function currentPage(): Page {
  if (!page || page.isClosed()) throw new HttpError(409, "no browser open: call /session/open first");
  return page;
}

// settle waits briefly for navigation and rendering after an action.
async function settle(p: Page): Promise<void> {
  await p.waitForLoadState("domcontentloaded", { timeout: 10_000 }).catch(() => {});
  await p.waitForLoadState("networkidle", { timeout: 3_000 }).catch(() => {});
  await p.waitForTimeout(300);
}

async function observe() {
  if (mode === "desktop" || mode === "computer") {
    const uiTree = await desktop.observeDesktop();
    return { screenshot: (await desktop.screenshot(screenSize)).toString("base64"), ui_tree: uiTree, url: "", title: "" };
  }
  const p = currentPage();
  const uiTree = await p.evaluate(collectElements).catch(() => "");
  const screenshot = await p.screenshot({ type: "png" });
  return {
    screenshot: screenshot.toString("base64"),
    ui_tree: uiTree,
    url: p.url(),
    title: await p.title().catch(() => ""),
  };
}

// resolveTarget finds the element or point an action refers to.
async function resolveTarget(p: Page, a: Action): Promise<Target | undefined> {
  if (a.element_id) {
    if (!/^\d+$/.test(a.element_id)) throw new HttpError(400, `bad element_id ${JSON.stringify(a.element_id)}`);
    return targetFor(p, `[data-rh-id="${a.element_id}"]`, a.element_id);
  }
  if (a.selector) return targetFor(p, a.selector);
  if (a.x || a.y) return { x: a.x ?? 0, y: a.y ?? 0 };
  return undefined;
}

// targetFor locates an element. elementID is set when the selector is a
// temporary data-rh-id, which is then swapped for a stable selector.
async function targetFor(p: Page, selector: string, elementID?: string): Promise<Target> {
  const el = p.locator(selector).first();
  if ((await el.count()) === 0) throw new HttpError(422, `element not found: ${selector}`);
  await el.scrollIntoViewIfNeeded({ timeout: 5_000 }).catch(() => {});
  const box = await el.boundingBox();
  if (!box) throw new HttpError(422, `element is not visible: ${selector}`);
  const target: Target = { x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2) };
  if (!elementID) {
    target.selector = selector;
    return target;
  }
  // Pick the first stable selector that matches exactly this element.
  for (const c of await el.evaluate(selectorCandidates)) {
    const loc = p.locator(c);
    const unique = (await loc.count().catch(() => 0)) === 1;
    if (unique && (await loc.getAttribute("data-rh-id").catch(() => null)) === elementID) {
      target.selector = c;
      break;
    }
  }
  return target;
}

// The pointer position, so glides start where the cursor really is.
let mouse = { x: Math.round(screenW / 2), y: Math.round(screenH / 2) };

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// glide moves the pointer along an eased path at a human speed.
async function glide(p: Page, x: number, y: number): Promise<void> {
  const from = mouse;
  const dist = Math.hypot(x - from.x, y - from.y);
  const steps = Math.max(12, Math.min(40, Math.round(dist / 30)));
  for (let i = 1; i <= steps; i++) {
    const k = i / steps;
    const e = k < 0.5 ? 4 * k * k * k : 1 - Math.pow(-2 * k + 2, 3) / 2; // ease in-out
    const px = from.x + (x - from.x) * e;
    const py = from.y + (y - from.y) * e;
    await p.mouse.move(px, py);
    await screenPointer(px, py);
    await sleep(10);
  }
  mouse = { x, y };
}

// screenPointer moves the real pointer too. Playwright moves the mouse
// inside Chromium only, so without this the screen recording shows no
// cursor. The browser is fullscreen at 0,0: page and screen coordinates
// are the same.
async function screenPointer(x: number, y: number): Promise<void> {
  if (process.platform !== "linux") return;
  await platform.move(Math.round(x), Math.round(y)).catch(() => {});
}

// Timing is reported relative to the start of the current recording, so
// the renderer can zoom and place narration at the right moments.
// click_ms is when the mouse button went down, for the click ring.
type Timing = { at_ms?: number; end_ms?: number; click_ms?: number };
const since = () => (recorder ? Date.now() - recorder.started : undefined);

// act performs one action. With human set (replay), the mouse glides to
// its target and typing has a natural rhythm, so the recording looks like a
// person using the product.
async function act(a: Action, human: boolean, timing: Timing): Promise<Target | undefined> {
  const p = currentPage();
  const target = await resolveTarget(p, a);
  timing.at_ms = since();
  const move = async (t: Target) => {
    if (human) await glide(p, t.x, t.y);
    else await screenPointer(t.x, t.y);
    mouse = { x: t.x, y: t.y };
  };
  const need = (): Target => {
    if (!target) throw new HttpError(400, `${a.kind} needs element_id, selector or x/y`);
    return target;
  };
  switch (a.kind) {
    case "click": {
      const t = need();
      await move(t);
      timing.click_ms = since();
      await p.mouse.click(t.x, t.y);
      break;
    }
    case "double_click": {
      const t = need();
      await move(t);
      timing.click_ms = since();
      await p.mouse.dblclick(t.x, t.y);
      break;
    }
    case "type":
      if (target) {
        await move(target);
        timing.click_ms = since();
        await p.mouse.click(target.x, target.y);
      }
      await p.keyboard.type(a.text ?? "", { delay: human ? 60 : 0 });
      break;
    case "key":
      await p.keyboard.press(a.text ?? "");
      break;
    case "scroll":
      if (target) await move(target);
      if (human) {
        // Several small wheel events read as a smooth scroll on video.
        const total = a.scroll_y || 400;
        for (let i = 0; i < 8; i++) {
          await p.mouse.wheel(0, total / 8);
          await sleep(30);
        }
      } else {
        await p.mouse.wheel(0, a.scroll_y || 400);
      }
      break;
    case "navigate":
      await p.goto(a.text ?? "", { waitUntil: "domcontentloaded", timeout: 60_000 });
      break;
    case "wait":
      if (a.text) await p.getByText(a.text).first().waitFor({ timeout: untilTimeout(a) });
      else await p.waitForTimeout(Math.min(a.wait_ms || 1000, 30_000));
      break;
    case "drag": {
      const t = need();
      await move(t);
      await p.mouse.down();
      if (human) await glide(p, a.to_x ?? t.x, a.to_y ?? t.y);
      else await p.mouse.move(a.to_x ?? t.x, a.to_y ?? t.y, { steps: 5 });
      mouse = { x: a.to_x ?? t.x, y: a.to_y ?? t.y };
      await p.mouse.up();
      break;
    }
    case "done":
      break;
    default:
      throw new HttpError(400, `unknown action kind ${JSON.stringify(a.kind)}`);
  }
  timing.end_ms = since();
  await settle(currentPage());
  return target;
}

// untilTimeout is how long a wait-for-text step may take: wait_ms when
// set (at most 15 minutes), else 5 minutes.
function untilTimeout(a: Action): number {
  return a.wait_ms && a.wait_ms > 0 ? Math.min(a.wait_ms, 15 * 60_000) : 5 * 60_000;
}

// actDesktop performs an action on a desktop app with xdotool.
async function actDesktop(a: Action, human: boolean, timing: Timing): Promise<Target | undefined> {
  let target: Target | undefined;
  if (a.kind === "wait") {
    // Waits have no target; a wait for text matches anywhere on screen.
  } else if (a.element_id || a.selector) {
    try {
      target = await desktop.locate(a.element_id, a.selector);
    } catch (e) {
      const err = e as Error & { status?: number };
      if (a.x || a.y) target = { x: a.x ?? 0, y: a.y ?? 0 }; // fall back to the recorded point
      else throw new HttpError(err.status ?? 422, err.message);
    }
  } else if (a.x || a.y) {
    target = { x: a.x ?? 0, y: a.y ?? 0 };
  }
  timing.at_ms = since();
  const moveTo = async (t: Target) => {
    if (human) {
      const from = mouse;
      const steps = Math.max(12, Math.min(40, Math.round(Math.hypot(t.x - from.x, t.y - from.y) / 30)));
      for (let i = 1; i <= steps; i++) {
        const k = i / steps;
        const e = k < 0.5 ? 4 * k * k * k : 1 - Math.pow(-2 * k + 2, 3) / 2;
        await platform.move(Math.round(from.x + (t.x - from.x) * e), Math.round(from.y + (t.y - from.y) * e));
        await sleep(10);
      }
    }
    await platform.move(t.x, t.y);
    mouse = { x: t.x, y: t.y };
  };
  const need = (): Target => {
    if (!target) throw new HttpError(400, `${a.kind} needs element_id, selector or x/y`);
    return target;
  };
  switch (a.kind) {
    case "click":
    case "double_click": {
      await moveTo(need());
      const before = mode === "computer" ? await computer.windowsBefore() : "";
      timing.click_ms = since();
      await platform.click("left", a.kind === "click" ? 1 : 2);
      if (mode === "computer") await computer.settleAfterClick(before);
      break;
    }
    case "type":
      if (target) {
        await moveTo(target);
        timing.click_ms = since();
        await platform.click("left", 1);
      }
      await platform.type(a.text ?? "", human ? 60 : 8);
      break;
    case "key":
      await platform.key(a.text ?? "");
      break;
    case "scroll": {
      if (target) await moveTo(target);
      const clicks = Math.max(1, Math.round(Math.abs(a.scroll_y || 400) / 100));
      await platform.scroll(clicks, (a.scroll_y ?? 400) < 0, human ? 60 : 10);
      break;
    }
    case "wait":
      // With text: wait until it appears on screen (slow downloads and
      // installs); otherwise a fixed pause.
      if (a.text) await computer.waitForText(a.text, untilTimeout(a));
      else await sleep(Math.min(a.wait_ms || 1000, 30_000));
      break;
    case "drag": {
      await moveTo(need());
      await platform.down();
      await moveTo({ x: a.to_x ?? need().x, y: a.to_y ?? need().y });
      await platform.up();
      break;
    }
    case "navigate":
      throw new HttpError(422, "navigate only works for web apps; in computer mode, type the address into the browser");
    case "done":
      break;
    default:
      throw new HttpError(400, `unknown action kind ${JSON.stringify(a.kind)}`);
  }
  timing.end_ms = since();
  await sleep(500); // let the app redraw
  return target;
}

let recorder: { proc: ChildProcess; file: string; started: number } | undefined;

function startRecording(): string {
  if (recorder) throw new HttpError(409, "already recording");
  mkdirSync(recordingsDir, { recursive: true });
  const file = `recording-${new Date().toISOString().replace(/[:.]/g, "-")}.mp4`;
  const proc = spawn(
    "ffmpeg",
    ["-hide_banner", "-loglevel", "warning", "-y",
     ...platform.captureArgs(screenSize),
     "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
     join(recordingsDir, file)],
    { stdio: ["pipe", "inherit", "inherit"] },
  );
  proc.on("exit", () => {
    if (recorder?.proc === proc) recorder = undefined;
  });
  recorder = { proc, file, started: Date.now() };
  return file;
}

async function stopRecording(): Promise<string> {
  const r = recorder;
  if (!r) throw new HttpError(409, "not recording");
  // "q" asks FFmpeg to finish the file cleanly.
  r.proc.stdin?.write("q");
  r.proc.stdin?.end();
  const exited = new Promise<void>((resolve) => r.proc.once("exit", () => resolve()));
  const timeout = new Promise<"timeout">((resolve) => setTimeout(() => resolve("timeout"), 15_000));
  if ((await Promise.race([exited, timeout])) === "timeout") r.proc.kill("SIGKILL");
  recorder = undefined;
  return r.file;
}

async function readBody<T>(req: IncomingMessage): Promise<T> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    size += chunk.length;
    if (size > 1 << 20) throw new HttpError(413, "request too large");
    chunks.push(chunk);
  }
  if (size === 0) return {} as T;
  try {
    return JSON.parse(Buffer.concat(chunks).toString("utf8")) as T;
  } catch {
    throw new HttpError(400, "invalid JSON");
  }
}

function send(res: ServerResponse, status: number, body: unknown): void {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(body));
}

// Browser calls are serialised: one rehearsal or replay at a time.
let queue: Promise<unknown> = Promise.resolve();
function serial<T>(fn: () => Promise<T>): Promise<T> {
  const run = queue.then(fn, fn);
  queue = run.catch(() => {});
  return run;
}

async function route(req: IncomingMessage): Promise<[number, unknown]> {
  const key = `${req.method} ${new URL(req.url ?? "/", "http://x").pathname}`;
  switch (key) {
    case "GET /health":
      return [200, { ok: true, session: mode ?? "", recording: !!recorder, screen: screenSize, kinds: process.platform === "linux" ? ["web", "desktop", "computer"] : ["web", "desktop"] }];
    case "POST /session/open": {
      const { kind, url, launch } = await readBody<{ kind?: string; url?: string; launch?: string }>(req);
      if (url && !/^https?:\/\//.test(url)) throw new HttpError(400, "url must be an http(s) URL");
      if ((kind ?? "web") === "web") {
        if (!url) throw new HttpError(400, "url is required");
        return [200, await serial(async () => {
          await closeAll();
          await openBrowser(url);
          mode = "web";
          return observe();
        })];
      }
      if (kind === "computer") {
        return [200, await serial(async () => {
          await closeAll();
          try {
            await computer.openComputer(url);
          } catch (e) {
            await computer.closeComputer().catch(() => {});
            throw new HttpError(422, `couldn't start the computer: ${(e as Error).message}`);
          }
          mode = "computer";
          return observe();
        })];
      }
      if (kind !== "desktop") throw new HttpError(400, `unknown app kind ${JSON.stringify(kind)}`);
      return [200, await serial(async () => {
        await closeAll();
        try {
          await desktop.openDesktop({ url, launch }, screenW, screenH);
        } catch (e) {
          throw new HttpError(422, `couldn't start the app: ${(e as Error).message}`);
        }
        mode = "desktop";
        return observe();
      })];
    }
    case "GET /session/observe":
      if (!mode) throw new HttpError(409, "no app open: call /session/open first");
      return [200, await serial(observe)];
    case "POST /session/act": {
      const { action, human } = await readBody<{ action?: Action; human?: boolean }>(req);
      if (!action?.kind) throw new HttpError(400, "action.kind is required");
      if (!mode) throw new HttpError(409, "no app open: call /session/open first");
      const timing: Timing = {};
      const target = await serial(() => (mode === "web" ? act(action, !!human, timing) : actDesktop(action, !!human, timing)));
      return [200, { target, ...timing }];
    }
    case "POST /session/close":
      await serial(closeAll);
      return [200, { ok: true }];
    case "POST /record/start":
      return [200, { file: startRecording() }];
    case "POST /record/stop":
      return [200, { file: await stopRecording() }];
  }
  throw new HttpError(404, "no such endpoint");
}

// sendRecording streams a finished recording, for apps that can't read the
// recordings folder directly (the Windows sandbox runs in a VM).
function sendRecording(req: IncomingMessage, res: ServerResponse): boolean {
  const u = new URL(req.url ?? "/", "http://x");
  if (req.method !== "GET" || u.pathname !== "/record/file") return false;
  const name = u.searchParams.get("name") ?? "";
  if (!/^recording-[\w-]+\.mp4$/.test(name)) {
    send(res, 400, { error: "bad recording name" });
    return true;
  }
  const file = join(recordingsDir, name);
  if (!existsSync(file) || recorder?.file === name) {
    send(res, 404, { error: "no such recording" });
    return true;
  }
  res.writeHead(200, { "Content-Type": "video/mp4", "Content-Length": statSync(file).size });
  createReadStream(file).pipe(res);
  return true;
}

createServer(async (req, res) => {
  try {
    if (sendRecording(req, res)) return;
    const [status, body] = await route(req);
    send(res, status, body);
  } catch (err) {
    if (err instanceof HttpError) {
      send(res, err.status, { error: err.message });
    } else {
      // Playwright errors (timeouts, detached elements) are reported to the
      // agent as a failed step, not a crash.
      const message = err instanceof Error ? err.message.split("\n")[0] : String(err);
      send(res, 422, { error: message });
    }
  }
}).listen(port, "0.0.0.0", () => {
  console.log(`rehearse sandbox agent listening on :${port} (${platform.name}, ${screenSize})`);
});

async function closeAll(): Promise<void> {
  await closeBrowser();
  await desktop.closeDesktop();
  await computer.closeComputer();
  mode = undefined;
}

for (const sig of ["SIGINT", "SIGTERM"] as const) {
  process.on(sig, async () => {
    if (recorder) await stopRecording().catch(() => {});
    await closeAll();
    process.exit(0);
  });
}
