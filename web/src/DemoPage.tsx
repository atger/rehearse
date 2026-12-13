import { useCallback, useEffect, useState } from "react";
import {
  api,
  busyStatuses,
  statusLabels,
  type ActionKind,
  type Demo,
  type Status,
  type Step,
  type Storyboard,
} from "./api";

const kinds: ActionKind[] = ["click", "double_click", "type", "key", "scroll", "navigate", "wait", "drag", "done"];

// An editable step remembers which original step its screenshot came from.
type EditStep = Step & { _shot: number };

export default function DemoPage({ id, status }: { id: number; status: Status | null }) {
  const [demo, setDemo] = useState<Demo | null>(null);
  const [board, setBoard] = useState<Storyboard | null>(null);
  const [steps, setSteps] = useState<EditStep[]>([]);
  const [shots, setShots] = useState<boolean[]>([]);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [videoKey, setVideoKey] = useState(0);

  const loadBoard = useCallback(async () => {
    try {
      const r = await api.storyboard(id);
      setBoard(r.storyboard);
      setSteps(r.storyboard.steps.map((s, i) => ({ ...s, _shot: i })));
      setShots(r.shots);
      setDirty(false);
    } catch {
      setBoard(null);
    }
  }, [id]);

  const loadDemo = useCallback(async () => {
    try {
      const d = await api.demo(id);
      setDemo((old) => {
        // A finished stage brings a new storyboard or video.
        if (old && old.status !== d.status) {
          if (d.status === "needs_review") loadBoard();
          if (d.status === "ready") setVideoKey((k) => k + 1);
        }
        return d;
      });
    } catch (e) {
      setError((e as Error).message);
    }
  }, [id, loadBoard]);

  useEffect(() => {
    loadDemo();
    loadBoard();
  }, [loadDemo, loadBoard]);

  const busy = demo ? busyStatuses.includes(demo.status) : false;
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(loadDemo, 1500);
    return () => clearInterval(t);
  }, [busy, loadDemo]);

  if (!demo) return <p className="muted">{error || "Loading…"}</p>;

  const editable = !busy && !!board;
  const live = demo.status === "exploring" || demo.status === "recording";

  function update(i: number, patch: Partial<EditStep>) {
    setSteps((s) => s.map((st, j) => (j === i ? { ...st, ...patch } : st)));
    setDirty(true);
  }
  function move(i: number, d: number) {
    setSteps((s) => {
      const n = [...s];
      const j = i + d;
      if (j < 0 || j >= n.length) return s;
      [n[i], n[j]] = [n[j], n[i]];
      return n;
    });
    setDirty(true);
  }
  function remove(i: number) {
    setSteps((s) => s.filter((_, j) => j !== i));
    setDirty(true);
  }
  function insert(i: number) {
    setSteps((s) => [...s.slice(0, i), { kind: "click", label: "", narration: "", _shot: -1 }, ...s.slice(i)]);
    setDirty(true);
  }
  function setOption(patch: Partial<NonNullable<Storyboard["options"]>>) {
    setBoard((b) => (b ? { ...b, options: { ...b.options, ...patch } } : b));
    setDirty(true);
  }

  async function save(): Promise<boolean> {
    if (!board) return false;
    setSaving(true);
    try {
      const clean = steps.map(({ _shot, ...s }) => cleanStep(s));
      const r = await api.saveStoryboard(id, { ...board, steps: clean }, steps.map((s) => s._shot));
      setBoard(r.storyboard);
      setSteps(r.storyboard.steps.map((s, i) => ({ ...s, _shot: i })));
      setShots(r.shots);
      setDirty(false);
      setError("");
      return true;
    } catch (e) {
      setError((e as Error).message);
      return false;
    } finally {
      setSaving(false);
    }
  }

  async function act(fn: () => Promise<Demo>) {
    try {
      if (dirty && !(await save())) return;
      setDemo(await fn());
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }

  return (
    <>
      <p>
        <a href="#/">← Demos</a>
      </p>
      <div className="row">
        <h1 className="grow">{board?.title || demo.goal}</h1>
        <span className={`badge ${demo.status}`}>{statusLabels[demo.status]}</span>
      </div>
      <p className="muted">
        {demo.goal}
        {demo.model_used && <> · rehearsed with <code>{demo.model_used}</code></>}
      </p>

      {busy && (
        <div className="panel">
          <span className="spinner" /> {demo.progress || statusLabels[demo.status]}…
          {demo.status === "exploring" && (
            <div className="muted small">
              The agent is trying the app. Its mistakes stay out of the video; you'll review the steps it found.
            </div>
          )}
        </div>
      )}
      {demo.error && <p className={demo.status === "failed" ? "error" : "warning"}>{demo.error}</p>}
      {error && <p className="error">{error}</p>}

      {live && status && (
        <section>
          <h2>Live view</h2>
          <iframe
            className="live"
            title="Sandbox live view"
            src={`${status.live_view_url}?autoconnect=1&view_only=1&resize=scale&reconnect=1`}
          />
        </section>
      )}

      {demo.status === "ready" && demo.video_path && (
        <section>
          <h2>Video</h2>
          <video key={videoKey} className="video" src={`/api/demos/${id}/video?v=${videoKey}`} controls />
          <div className="row">
            <a className="button" href={`/api/demos/${id}/video?download=1`}>
              Download MP4
            </a>
            <button type="button" className="secondary" onClick={() => act(() => api.rerender(id))}>
              Re-render with current options
            </button>
            <button type="button" className="secondary" onClick={() => act(() => api.approve(id))}>
              Record again
            </button>
          </div>
          <p className="muted small">
            Re-render applies changes to captions, zoom, aspect ratio and narration text without recording again.
            Record again after changing steps, or when the app has changed.
          </p>
        </section>
      )}

      {board && (
        <section>
          <div className="row">
            <h2 className="grow">Storyboard</h2>
            <a className="small" href={`/api/demos/${id}/storyboard.yaml`}>
              Download YAML
            </a>
          </div>
          {demo.status === "needs_review" && (
            <p className="muted">
              Check each step and its narration. Edit, reorder or delete steps, then approve to record the video.
            </p>
          )}

          <fieldset disabled={!editable} className="options">
            <label>
              Title
              <input value={board.title} onChange={(e) => (setBoard({ ...board, title: e.target.value }), setDirty(true))} />
            </label>
            <label>
              Aspect
              <select
                value={board.options?.aspect || "16:9"}
                onChange={(e) => setOption({ aspect: e.target.value as "16:9" })}
              >
                <option value="16:9">16:9 landscape</option>
                <option value="9:16">9:16 vertical</option>
                <option value="1:1">1:1 square</option>
              </select>
            </label>
            <label>
              Zoom
              <select value={String(board.options?.zoom || 1.5)} onChange={(e) => setOption({ zoom: Number(e.target.value) })}>
                <option value="1">Off</option>
                <option value="1.3">Subtle</option>
                <option value="1.5">Normal</option>
                <option value="1.8">Close</option>
              </select>
            </label>
            <label>
              Pace
              <select
                value={String(board.options?.pace_ms || 800)}
                onChange={(e) => setOption({ pace_ms: Number(e.target.value) })}
              >
                <option value="400">Fast</option>
                <option value="800">Normal</option>
                <option value="1500">Relaxed</option>
              </select>
            </label>
            <label>
              Voice
              <input
                placeholder={status?.speech ? "af_heart" : "narration off"}
                value={board.options?.voice ?? ""}
                onChange={(e) => setOption({ voice: e.target.value })}
              />
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={!!board.options?.captions}
                onChange={(e) => setOption({ captions: e.target.checked })}
              />
              Captions
            </label>
          </fieldset>
          {!status?.speech && (
            <p className="muted small">
              Narration audio is off: start the <code>tts</code> profile or add a speech server in{" "}
              <a href="#/settings">Settings</a>. Narration lines are still used for captions.
            </p>
          )}

          <ol className="steps">
            {steps.map((s, i) => (
              <li key={i} className={s.kind === "done" ? "done-step" : ""}>
                <div className="shot">
                  {s._shot >= 0 && shots[s._shot] ? (
                    <a href={`/api/demos/${id}/shots/${s._shot}`} target="_blank" rel="noreferrer">
                      <img src={`/api/demos/${id}/shots/${s._shot}`} alt={`Screen before step ${i + 1}`} loading="lazy" />
                      {s.x !== undefined && s.y !== undefined && (s.x || s.y) ? (
                        <span className="marker" style={{ left: `${(s.x / 1920) * 100}%`, top: `${(s.y / 1080) * 100}%` }} />
                      ) : null}
                    </a>
                  ) : (
                    <div className="noshot muted small">{s.kind === "done" ? "End" : "No screenshot"}</div>
                  )}
                </div>
                <fieldset disabled={!editable} className="step-fields">
                  <div className="row">
                    <strong>{i + 1}.</strong>
                    <select value={s.kind} onChange={(e) => update(i, { kind: e.target.value as ActionKind })}>
                      {kinds.map((k) => (
                        <option key={k}>{k}</option>
                      ))}
                    </select>
                    {s.kind !== "done" && (
                      <input
                        className="grow"
                        placeholder="What it targets, e.g. Save button"
                        value={s.label ?? ""}
                        onChange={(e) => update(i, { label: e.target.value })}
                      />
                    )}
                  </div>
                  {(s.kind === "type" || s.kind === "key" || s.kind === "navigate") && (
                    <input
                      placeholder={s.kind === "type" ? "Text to type" : s.kind === "key" ? "Key, e.g. Enter" : "URL"}
                      value={s.text ?? ""}
                      onChange={(e) => update(i, { text: e.target.value })}
                    />
                  )}
                  {s.kind !== "done" && (
                    <>
                      <textarea
                        rows={2}
                        placeholder="Narration for this step"
                        value={s.narration ?? ""}
                        onChange={(e) => update(i, { narration: e.target.value })}
                      />
                      <details>
                        <summary className="muted small">Target and timing</summary>
                        <div className="row">
                          <input
                            className="grow mono"
                            placeholder="Selector"
                            value={s.selector ?? ""}
                            onChange={(e) => update(i, { selector: e.target.value })}
                          />
                          <input
                            type="number"
                            className="num"
                            placeholder="x"
                            value={s.x ?? ""}
                            onChange={(e) => update(i, { x: num(e.target.value) })}
                          />
                          <input
                            type="number"
                            className="num"
                            placeholder="y"
                            value={s.y ?? ""}
                            onChange={(e) => update(i, { y: num(e.target.value) })}
                          />
                          <input
                            type="number"
                            className="num"
                            placeholder="pause ms"
                            value={s.pause_ms ?? ""}
                            onChange={(e) => update(i, { pause_ms: num(e.target.value) })}
                          />
                        </div>
                      </details>
                    </>
                  )}
                  <div className="row tools">
                    <button type="button" className="secondary" onClick={() => move(i, -1)} disabled={i === 0}>
                      ↑
                    </button>
                    <button type="button" className="secondary" onClick={() => move(i, 1)} disabled={i === steps.length - 1}>
                      ↓
                    </button>
                    <button type="button" className="secondary" onClick={() => insert(i + 1)}>
                      Add step below
                    </button>
                    <button type="button" className="danger" onClick={() => remove(i)}>
                      Delete
                    </button>
                  </div>
                </fieldset>
              </li>
            ))}
          </ol>
          {editable && steps.length === 0 && (
            <button type="button" className="secondary" onClick={() => insert(0)}>
              Add a step
            </button>
          )}
        </section>
      )}

      <div className="actions">
        {editable && (
          <button type="button" className="secondary" onClick={save} disabled={!dirty || saving}>
            {saving ? "Saving…" : dirty ? "Save changes" : "Saved"}
          </button>
        )}
        {board && (demo.status === "needs_review" || demo.status === "failed") && (
          <button type="button" onClick={() => act(() => api.approve(id))}>
            Approve and record
          </button>
        )}
        {!busy && (
          <button
            type="button"
            className="secondary"
            onClick={() => {
              if (!board || confirm("Rehearse again from scratch? The current storyboard will be replaced.")) act(() => api.rehearse(id));
            }}
          >
            Rehearse again
          </button>
        )}
        {!busy && (
          <button
            type="button"
            className="danger"
            onClick={async () => {
              if (confirm("Delete this demo?")) {
                await api.deleteDemo(id);
                location.hash = "/";
              }
            }}
          >
            Delete demo
          </button>
        )}
      </div>
    </>
  );
}

function num(v: string): number | undefined {
  return v === "" ? undefined : Number(v);
}

// cleanStep drops empty fields so the saved YAML stays tidy.
function cleanStep(s: Step): Step {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(s)) {
    if (v === "" || v === undefined || v === null || (typeof v === "number" && Number.isNaN(v))) continue;
    if (Array.isArray(v) && v.length === 0) continue;
    out[k] = v;
  }
  return out as Step;
}
