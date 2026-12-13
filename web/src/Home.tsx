import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { api, busyStatuses, kindLabels, statusLabels, type App as AppT, type Demo, type Status } from "./api";

const example =
  "e.g. Show how to download Axon from https://exaflux.io/download, install it on a fresh Ubuntu computer and open it for the first time. Skip the model download.";

const examples = [
  "Add two todos on https://demo.playwright.dev/todomvc/ and mark one as done",
  "Show how to install Axon from https://exaflux.io/download on a fresh Ubuntu computer",
];

export default function Home({ status }: { status: Status | null }) {
  const [apps, setApps] = useState<AppT[]>([]);
  const [demos, setDemos] = useState<Demo[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");

  const refresh = useCallback(async () => {
    try {
      const [a, d] = await Promise.all([api.apps(), api.demos()]);
      setApps(a);
      setDemos(d);
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    refresh();
  }, [refresh]);

  // Poll while something is running, so progress updates appear.
  const busy = demos.some((d) => busyStatuses.includes(d.status));
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(refresh, 2500);
    return () => clearInterval(t);
  }, [busy, refresh]);

  const appOf = (d: Demo) => apps.find((a) => a.id === d.app_id);
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return demos;
    return demos.filter((d) => (d.goal + " " + (appOf(d)?.name ?? "")).toLowerCase().includes(q));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [demos, apps, query]);

  return (
    <>
      {error && <p className="error">{error}</p>}
      {status && <Setup status={status} />}
      <Composer disabled={status?.planner.kind === "none"} />

      <div className="toolbar">
        <h1 className="grow">Videos</h1>
        {demos.length > 0 && (
          <label className="search">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
              <circle cx="11" cy="11" r="7" />
              <path d="M20 20l-3.5-3.5" />
            </svg>
            <span className="sr-only">Search videos</span>
            <input placeholder="Search videos" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
        )}
      </div>

      {demos.length === 0 ? (
        <div className="empty">Your videos will appear here. Describe one above to start.</div>
      ) : (
        <div className="grid">
          {shown.map((d) => (
            <DemoCard key={d.id} demo={d} app={appOf(d)} />
          ))}
        </div>
      )}
      <ImportStoryboard onImported={(d) => (location.hash = `/demos/${d.id}`)} />
    </>
  );
}

// Composer is the one chat box that starts a video: the link, the app and
// the story all go in plain words.
function Composer({ disabled }: { disabled: boolean }) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [reply, setReply] = useState("");
  const box = useRef<HTMLTextAreaElement>(null);

  async function send(e?: FormEvent) {
    e?.preventDefault();
    if (!text.trim() || sending) return;
    setSending(true);
    setReply("");
    try {
      const r = await api.start(text);
      if (r.demo) location.hash = `/demos/${r.demo.id}`;
      else if (r.question) setReply(r.question);
    } catch (x) {
      setReply((x as Error).message);
    } finally {
      setSending(false);
    }
  }

  return (
    <section className="composer" aria-label="New video">
      <h2>What video should rehearse make?</h2>
      <form onSubmit={send}>
        <label htmlFor="ask" className="sr-only">
          Describe the video
        </label>
        <textarea
          id="ask"
          ref={box}
          rows={3}
          placeholder={example}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              send();
            }
          }}
        />
        <div className="bar">
          <span className="hint">
            {sending
              ? "Reading your request…"
              : disabled
                ? "Choose a model in Settings first."
                : "Include the link, the app and the story. rehearse works out the rest."}
          </span>
          {sending && <span className="spinner" />}
          <button type="submit" className="send" aria-label="Start" disabled={disabled || sending || !text.trim()}>
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true">
              <path d="M12 19V5M6 11l6-6 6 6" />
            </svg>
          </button>
        </div>
      </form>
      {reply && <div className="reply">{reply}</div>}
      <div className="examples">
        {examples.map((x) => (
          <button
            key={x}
            type="button"
            className="chip"
            onClick={() => {
              setText(x);
              box.current?.focus();
            }}
          >
            {x}
          </button>
        ))}
      </div>
    </section>
  );
}

function DemoCard({ demo: d, app }: { demo: Demo; app?: AppT }) {
  const [thumb, setThumb] = useState(true);
  const running = busyStatuses.includes(d.status);
  const pill = running ? "busy" : d.status;
  return (
    <a className="card" href={`#/demos/${d.id}`}>
      <div className="thumb">
        {thumb && d.storyboard_path && (
          <img src={`/api/demos/${d.id}/shots/0`} alt="" loading="lazy" onError={() => setThumb(false)} />
        )}
        {app && <span className="kind">{kindLabels[app.kind]}</span>}
      </div>
      <div className="body">
        <div className="title">{d.goal}</div>
        <div className="meta">
          <span className={`pill ${pill}`}>
            {running && <span className="spinner" />}
            {statusLabels[d.status]}
          </span>
          {app && <span>{app.name}</span>}
          <span>· {ago(d.updated_at)}</span>
        </div>
        {running && d.progress && <div className="muted small">{d.progress}</div>}
      </div>
    </a>
  );
}

// ago says how long ago a time was, in rough words.
function ago(iso: string): string {
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (!(s >= 0)) return "";
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 172800) return "yesterday";
  return `${Math.floor(s / 86400)} days ago`;
}

function Setup({ status }: { status: Status }) {
  const p = status.planner;
  const ready = p.kind !== "none" && status.sandbox.ok;
  if (ready) return null;
  return (
    <section className="panel">
      <h2>Finish setting up</h2>
      {p.kind === "none" && (
        <p>
          <span className="dot bad" />
          No model yet. Choose one in <a href="#/settings">Settings</a>, or add <code>GEMINI_API_KEY</code> or{" "}
          <code>ANTHROPIC_API_KEY</code> to <code>.env</code>.
        </p>
      )}
      {!status.sandbox.ok && (
        <p>
          <span className="dot bad" />
          The sandbox isn't running ({status.sandbox.detail}). Start it with <code>docker compose up -d</code>.
        </p>
      )}
    </section>
  );
}

function ImportStoryboard({ onImported }: { onImported: (d: Demo) => void }) {
  const [err, setErr] = useState("");
  return (
    <p className="muted small">
      Have a storyboard file?{" "}
      <label className="link">
        Import YAML
        <input
          type="file"
          accept=".yaml,.yml"
          hidden
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (!f) return;
            try {
              onImported(await api.importDemo(await f.text()));
            } catch (x) {
              setErr((x as Error).message);
            }
            e.target.value = "";
          }}
        />
      </label>
      {err && <span className="error"> {err}</span>}
    </p>
  );
}
