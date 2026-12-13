import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import {
  api,
  busyStatuses,
  kindLabels,
  statusLabels,
  type ActionKind,
  type App as AppT,
  type BriefNote,
  type Demo,
  type EditNote,
  type Message,
  type Status,
  type Step,
  type Storyboard,
  type Voice,
} from "./api";
import { Logo } from "./App";

const kinds: ActionKind[] = ["click", "double_click", "type", "key", "scroll", "navigate", "wait", "drag", "done"];

const suggestions = ["Make the narration shorter and friendlier", "Turn captions off", "Slow the pace down a little"];

// An editable step remembers which original step its screenshot came from.
type EditStep = Step & { _shot: number };

// Studio is where a video is made: the storyboard on the left, the screen
// and timeline in the middle, and the chat on the right.
export default function Studio({ id, status }: { id: number; status: Status | null }) {
  const [demo, setDemo] = useState<Demo | null>(null);
  const [app, setApp] = useState<AppT | null>(null);
  const [board, setBoard] = useState<Storyboard | null>(null);
  const [steps, setSteps] = useState<EditStep[]>([]);
  const [shots, setShots] = useState<boolean[]>([]);
  const [messages, setMessages] = useState<Message[]>([]);
  const [selected, setSelected] = useState(0);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [videoKey, setVideoKey] = useState(0);
  const [view, setView] = useState<"video" | "step">("video");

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

  const loadMessages = useCallback(() => {
    api.messages(id).then(setMessages, () => {});
  }, [id]);

  const loadDemo = useCallback(async () => {
    try {
      const d = await api.demo(id);
      setDemo((old) => {
        // A finished stage brings a new storyboard or video, and a chat line.
        if (old && old.status !== d.status) {
          if (d.status === "needs_review") loadBoard();
          if (d.status === "ready") setVideoKey((k) => k + 1);
          loadMessages();
        }
        return d;
      });
    } catch (e) {
      setError((e as Error).message);
    }
  }, [id, loadBoard, loadMessages]);

  useEffect(() => {
    loadDemo();
    loadBoard();
    loadMessages();
  }, [loadDemo, loadBoard, loadMessages]);

  useEffect(() => {
    if (demo) api.apps().then((a) => setApp(a.find((x) => x.id === demo.app_id) ?? null), () => {});
  }, [demo?.app_id]); // eslint-disable-line react-hooks/exhaustive-deps

  const busy = demo ? busyStatuses.includes(demo.status) : false;
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(loadDemo, 1500);
    return () => clearInterval(t);
  }, [busy, loadDemo]);

  if (!demo)
    return (
      <div className="studio">
        <p className="muted" style={{ padding: "2rem" }}>
          {error || "Loading…"}
        </p>
      </div>
    );

  const editable = !busy && !!board;
  const live = demo.status === "exploring" || demo.status === "recording";
  const hasVideo = demo.status === "ready" && !!demo.video_path;
  const sel = Math.min(selected, Math.max(steps.length - 1, 0));
  const step = steps[sel];

  function update(i: number, patch: Partial<EditStep>) {
    setSteps((s) => s.map((st, j) => (j === i ? { ...st, ...patch } : st)));
    setDirty(true);
  }
  function move(i: number, d: number) {
    const j = i + d;
    if (j < 0 || j >= steps.length) return;
    setSteps((s) => {
      const n = [...s];
      [n[i], n[j]] = [n[j], n[i]];
      return n;
    });
    setSelected(j);
    setDirty(true);
  }
  function remove(i: number) {
    setSteps((s) => s.filter((_, j) => j !== i));
    setSelected(Math.max(0, i - 1));
    setDirty(true);
  }
  function insert(i: number) {
    setSteps((s) => [...s.slice(0, i), { kind: "click", label: "", narration: "", _shot: -1 }, ...s.slice(i)]);
    setSelected(i);
    setView("step");
    setDirty(true);
  }
  function setOption(patch: Partial<NonNullable<Storyboard["options"]>>) {
    setBoard((b) => (b ? { ...b, options: { ...b.options, ...patch } } : b));
    setDirty(true);
  }
  function pick(i: number) {
    setSelected(i);
    setView("step");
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

  async function send(text: string): Promise<boolean> {
    if (dirty && !(await save())) return false;
    try {
      const r = await api.sendMessage(id, text);
      setMessages((m) => [...m, ...r.messages]);
      setDemo(r.demo);
      await loadBoard();
      setError("");
      return true;
    } catch (e) {
      setError((e as Error).message);
      return false;
    }
  }

  const title = board?.title || demo.goal;
  return (
    <div className="studio">
      <header className="studio-head">
        <a href="#/" className="brand" title="Back to videos">
          <Logo />
          rehearse
        </a>
        <nav aria-label="Breadcrumb" className="crumbs grow">
          <a href="#/">{app?.name ?? "Videos"}</a>
          <span>/</span>
          <span title={title}>{title}</span>
        </nav>
        <span className={`pill ${busy ? "busy" : demo.status}`}>
          {busy && <span className="spinner" />}
          {statusLabels[demo.status]}
        </span>
        {editable && dirty && (
          <button type="button" className="secondary" onClick={save} disabled={saving}>
            {saving ? "Saving…" : "Save changes"}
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
        {hasVideo && (
          <>
            <button
              type="button"
              className="secondary"
              onClick={() => act(() => api.rerender(id))}
              title="Apply text, voice, caption and zoom changes without recording again"
            >
              Re-render
            </button>
            <a className="button" href={`/api/demos/${id}/video?download=1`}>
              Download MP4
            </a>
          </>
        )}
        {board && (demo.status === "needs_review" || demo.status === "failed" || demo.status === "ready") && (
          <button type="button" className={hasVideo ? "secondary" : ""} onClick={() => act(() => api.approve(id))}>
            {hasVideo ? "Record again" : "Approve and record"}
          </button>
        )}
      </header>

      <div className="studio-body">
        <aside className="steps-pane" aria-label="Storyboard">
          <div className="pane-title">{board ? `Storyboard · ${steps.length} steps` : "Storyboard"}</div>
          {!board && (
            <p className="muted small" style={{ padding: "0 0.5rem" }}>
              {busy ? "Steps appear when the rehearsal finishes." : "No storyboard yet."}
            </p>
          )}
          {steps.map((s, i) => (
            <button
              key={i}
              type="button"
              className={`step-item ${i === sel && view === "step" ? "selected" : ""}`}
              onClick={() => pick(i)}
            >
              <span className="n">{i + 1}</span>
              <span className="txt">
                <span>{describe(s)}</span>
                <span>{s.narration ? s.narration : s.kind.replace("_", " ")}</span>
              </span>
            </button>
          ))}
          {editable && (
            <button
              type="button"
              className="secondary small"
              style={{ marginTop: "0.5rem" }}
              onClick={() => insert(steps.length ? sel + 1 : 0)}
            >
              Add a step
            </button>
          )}
        </aside>

        <section className="stage" aria-label="Preview">
          {hasVideo && board && (
            <div className="row" role="tablist">
              <button
                type="button"
                role="tab"
                aria-selected={view === "video"}
                className={view === "video" ? "" : "secondary"}
                onClick={() => setView("video")}
              >
                Video
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={view === "step"}
                className={view === "step" ? "" : "secondary"}
                onClick={() => setView("step")}
              >
                Step {sel + 1}
              </button>
            </div>
          )}
          <div className="screen">
            {live && status ? (
              <iframe
                title="Sandbox live view"
                src={`${status.live_view_url}?autoconnect=1&view_only=1&resize=scale&reconnect=1`}
              />
            ) : busy ? (
              <div className="placeholder">
                <span className="spinner" />
                {demo.progress || statusLabels[demo.status]}…
              </div>
            ) : hasVideo && (view === "video" || !step) ? (
              <video key={videoKey} src={`/api/demos/${id}/video?v=${videoKey}`} controls />
            ) : step && step._shot >= 0 && shots[step._shot] ? (
              <div className="frame">
                <img src={`/api/demos/${id}/shots/${step._shot}`} alt={`Screen before step ${sel + 1}`} />
                {step.x !== undefined && step.y !== undefined && (step.x || step.y) ? (
                  <span className="marker" style={{ left: `${(step.x / 1920) * 100}%`, top: `${(step.y / 1080) * 100}%` }} />
                ) : null}
                {step.narration && <span className="caption">{step.narration}</span>}
              </div>
            ) : (
              <div className="placeholder">
                {step ? (step.kind === "done" ? "The end" : "No screenshot for this step") : "Nothing to show yet"}
              </div>
            )}
          </div>
          {live && (
            <p className="muted small">
              {demo.progress || statusLabels[demo.status]} · The agent's mistakes stay out of the video.
            </p>
          )}
          {demo.error && <p className={demo.status === "failed" ? "error" : "warning"}>{demo.error}</p>}
          {error && <p className="error">{error}</p>}

          {board && steps.length > 0 && (
            <div className="timeline" aria-label="Timeline">
              <div className="track">
                {steps.map((s, i) => (
                  <button
                    key={i}
                    type="button"
                    aria-label={`Step ${i + 1}: ${describe(s)}`}
                    className={`clip ${s.kind === "wait" ? "wait" : ""} ${i === sel && view === "step" ? "selected" : ""}`}
                    style={{ flexGrow: weight(s) }}
                    onClick={() => pick(i)}
                  />
                ))}
              </div>
              <div className="voice" aria-hidden="true">
                {steps.map((s, i) => (
                  <span key={i} className={s.narration ? "on" : ""} style={{ flexGrow: weight(s) }} />
                ))}
              </div>
            </div>
          )}

          {board && (
            <fieldset disabled={!editable} className="options">
              <label className="grow">
                Title
                <input value={board.title} onChange={(e) => (setBoard({ ...board, title: e.target.value }), setDirty(true))} />
              </label>
              <label>
                Aspect
                <select value={board.options?.aspect || "16:9"} onChange={(e) => setOption({ aspect: e.target.value as "16:9" })}>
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
                <select value={String(board.options?.pace_ms || 800)} onChange={(e) => setOption({ pace_ms: Number(e.target.value) })}>
                  <option value="400">Fast</option>
                  <option value="800">Normal</option>
                  <option value="1500">Relaxed</option>
                </select>
              </label>
              <VoicePicker
                status={status}
                value={board.options?.voice ?? ""}
                sample={steps.find((s) => s.narration)?.narration ?? ""}
                onChange={(voice) => setOption({ voice })}
              />
              <label className="check">
                <input type="checkbox" checked={!!board.options?.captions} onChange={(e) => setOption({ captions: e.target.checked })} />
                Captions
              </label>
            </fieldset>
          )}
          {board && !status?.speech && (
            <p className="muted small">
              Narration audio is off, so the video will have no voice. Choose a voice in <a href="#/settings">Settings</a>.
            </p>
          )}

          {board && step && view === "step" && (
            <StepEditor
              step={step}
              index={sel}
              count={steps.length}
              disabled={!editable}
              onChange={(p) => update(sel, p)}
              onMove={(d) => move(sel, d)}
              onInsert={() => insert(sel + 1)}
              onRemove={() => remove(sel)}
            />
          )}

          {!busy && (
            <p className="small">
              {board && (
                <>
                  <a href={`/api/demos/${id}/storyboard.yaml`}>Download storyboard YAML</a> ·{" "}
                </>
              )}
              <button
                type="button"
                className="link-button"
                onClick={async () => {
                  if (confirm("Delete this video?")) {
                    await api.deleteDemo(id);
                    location.hash = "/";
                  }
                }}
              >
                Delete video
              </button>
            </p>
          )}
        </section>

        <Chat messages={messages} demo={demo} canEdit={editable} onSend={send} />
      </div>
    </div>
  );
}

function StepEditor({
  step: s,
  index,
  count,
  disabled,
  onChange,
  onMove,
  onInsert,
  onRemove,
}: {
  step: EditStep;
  index: number;
  count: number;
  disabled: boolean;
  onChange: (p: Partial<EditStep>) => void;
  onMove: (d: number) => void;
  onInsert: () => void;
  onRemove: () => void;
}) {
  return (
    <fieldset disabled={disabled} className="step-editor" aria-label={`Step ${index + 1}`}>
      <div className="row">
        <strong>Step {index + 1}</strong>
        <select value={s.kind} onChange={(e) => onChange({ kind: e.target.value as ActionKind })} aria-label="Action">
          {kinds.map((k) => (
            <option key={k} value={k}>
              {k.replace("_", " ")}
            </option>
          ))}
        </select>
        {s.kind !== "done" && (
          <input
            className="grow"
            aria-label="Target"
            placeholder="What it targets, e.g. Save button"
            value={s.label ?? ""}
            onChange={(e) => onChange({ label: e.target.value })}
          />
        )}
      </div>
      {(s.kind === "type" || s.kind === "key" || s.kind === "navigate" || s.kind === "wait") && (
        <input
          aria-label="Text"
          placeholder={
            s.kind === "type"
              ? "Text to type"
              : s.kind === "key"
                ? "Key, e.g. Enter"
                : s.kind === "wait"
                  ? "Wait until this text is on screen (optional)"
                  : "URL"
          }
          value={s.text ?? ""}
          onChange={(e) => onChange({ text: e.target.value })}
        />
      )}
      {s.kind !== "done" && (
        <>
          <textarea
            rows={2}
            aria-label="Narration"
            placeholder="Narration for this step"
            value={s.narration ?? ""}
            onChange={(e) => onChange({ narration: e.target.value })}
          />
          <details>
            <summary className="muted small">Target and timing</summary>
            <div className="row" style={{ marginTop: "0.5rem" }}>
              <input
                className="grow mono"
                aria-label="Selector"
                placeholder="Selector"
                value={s.selector ?? ""}
                onChange={(e) => onChange({ selector: e.target.value })}
              />
              <input type="number" className="num" aria-label="x" placeholder="x" value={s.x ?? ""} onChange={(e) => onChange({ x: num(e.target.value) })} />
              <input type="number" className="num" aria-label="y" placeholder="y" value={s.y ?? ""} onChange={(e) => onChange({ y: num(e.target.value) })} />
              <input
                type="number"
                className="num"
                aria-label="Pause in ms"
                placeholder="pause ms"
                value={s.pause_ms ?? ""}
                onChange={(e) => onChange({ pause_ms: num(e.target.value) })}
              />
            </div>
          </details>
        </>
      )}
      <div className="row">
        <button type="button" className="secondary" onClick={() => onMove(-1)} disabled={index === 0} aria-label="Move up">
          ↑
        </button>
        <button type="button" className="secondary" onClick={() => onMove(1)} disabled={index === count - 1} aria-label="Move down">
          ↓
        </button>
        <button type="button" className="secondary" onClick={onInsert}>
          Add step below
        </button>
        <button type="button" className="danger" onClick={onRemove}>
          Cut step
        </button>
      </div>
    </fieldset>
  );
}

// Chat is the conversation about this video: the request that started it,
// what the agent understood, progress, and edits asked for in words.
function Chat({
  messages,
  demo,
  canEdit,
  onSend,
}: {
  messages: Message[];
  demo: Demo;
  canEdit: boolean;
  onSend: (text: string) => Promise<boolean>;
}) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const end = useRef<HTMLDivElement>(null);
  const busy = busyStatuses.includes(demo.status);

  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [messages.length, sending, busy]);

  async function submit(e?: FormEvent, value = text) {
    e?.preventDefault();
    if (!value.trim() || sending) return;
    setSending(true);
    if (await onSend(value)) setText("");
    setSending(false);
  }

  return (
    <aside className="chat" aria-label="Chat">
      <div className="thread" aria-live="polite">
        {messages.length === 0 && <p className="muted small">Goal: {demo.goal}</p>}
        {messages.map((m) =>
          m.role === "user" ? (
            <div key={m.id} className="msg user">
              {m.text}
            </div>
          ) : (
            <Assistant key={m.id} m={m} />
          ),
        )}
        {sending && (
          <div className="msg assistant muted">
            <span>
              <span className="spinner" /> Working on it…
            </span>
          </div>
        )}
        {busy && !sending && (
          <div className="msg assistant muted">
            <span>
              <span className="spinner" /> {demo.progress || statusLabels[demo.status]}
            </span>
          </div>
        )}
        <div ref={end} />
      </div>
      {canEdit && !sending && (
        <div className="suggest">
          {suggestions.map((x) => (
            <button key={x} type="button" className="chip" onClick={() => submit(undefined, x)}>
              {x}
            </button>
          ))}
        </div>
      )}
      <form onSubmit={submit}>
        <label htmlFor="chat-input" className="sr-only">
          Ask for a change
        </label>
        <textarea
          id="chat-input"
          rows={2}
          placeholder={
            canEdit
              ? "Ask for a change…"
              : busy
                ? "You can ask for changes when this step finishes"
                : "Ask for a change"
          }
          value={text}
          disabled={!canEdit || sending}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              submit();
            }
          }}
        />
        <button type="submit" className="send" aria-label="Send" disabled={!canEdit || sending || !text.trim()}>
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true">
            <path d="M5 12h14M13 6l6 6-6 6" />
          </svg>
        </button>
      </form>
    </aside>
  );
}

function Assistant({ m }: { m: Message }) {
  const brief = m.data && "story" in m.data ? (m.data as BriefNote) : null;
  const edit = m.data && !brief ? (m.data as EditNote) : null;
  return (
    <div className="msg assistant">
      <span>{m.text}</span>
      {brief && (
        <div className="note">
          <dl>
            <dt>App</dt>
            <dd>
              {brief.app}
              {brief.new_app && <span className="muted"> (new, saved in Apps)</span>}
            </dd>
            <dt>Type</dt>
            <dd>{kindLabels[brief.kind] ?? brief.kind}</dd>
            {brief.url && (
              <>
                <dt>Start at</dt>
                <dd>{brief.url}</dd>
              </>
            )}
            <dt>Story</dt>
            <dd>{brief.story}</dd>
            {brief.notes && (
              <>
                <dt>Notes</dt>
                <dd>{brief.notes}</dd>
              </>
            )}
          </dl>
        </div>
      )}
      {edit && ((edit.changes?.length ?? 0) > 0 || edit.rehearse) && (
        <div className="note">
          {edit.changes && edit.changes.length > 0 && (
            <>
              <div className="changed">Changed</div>
              <ul>
                {edit.changes.map((c, i) => (
                  <li key={i}>{c}</li>
                ))}
              </ul>
            </>
          )}
          {edit.rehearse && <div className="muted">Rehearsing again with the new goal.</div>}
        </div>
      )}
    </div>
  );
}

// describe says what a step does in a few words.
function describe(s: Step): string {
  const target = s.label || s.selector || "";
  switch (s.kind) {
    case "type":
      return `Type “${s.text ?? ""}”`;
    case "key":
      return `Press ${s.text ?? ""}`;
    case "navigate":
      return `Open ${s.text ?? ""}`;
    case "wait":
      return s.text ? `Wait for “${s.text}”` : "Pause";
    case "done":
      return "End";
    case "scroll":
      return "Scroll";
  }
  return `${s.kind === "double_click" ? "Double-click" : s.kind === "drag" ? "Drag" : "Click"} ${target}`.trim();
}

// weight is a step's rough share of the timeline.
function weight(s: Step): number {
  if (s.kind === "done") return 0.5;
  const words = (s.narration ?? "").split(/\s+/).filter(Boolean).length;
  return Math.max(1, words / 4) + (s.kind === "wait" ? 1.5 : 0);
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

// VoicePicker chooses this video's narration voice from the voices of the
// speech service in use, with a preview of the first narration line.
function VoicePicker({
  status,
  value,
  sample,
  onChange,
}: {
  status: Status | null;
  value: string;
  sample: string;
  onChange: (voice: string) => void;
}) {
  const provider = status?.speech_provider;
  const [voices, setVoices] = useState<Voice[]>([]);
  const [audio, setAudio] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (!provider) return setVoices([]);
    api.voices(provider).then((r) => setVoices(r.voices), () => setVoices([]));
  }, [provider]);

  if (!status?.speech) {
    return (
      <label>
        Voice
        <select disabled>
          <option>Narration off</option>
        </select>
      </label>
    );
  }

  async function preview() {
    setBusy(true);
    setErr("");
    try {
      setAudio(URL.createObjectURL(await api.testSpeech(sample, value)));
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const known = voices.some((v) => v.id === value);
  return (
    <label>
      Voice
      <span className="row">
        <select value={value} onChange={(e) => onChange(e.target.value)}>
          <option value="">Default from Settings</option>
          {voices.map((v) => (
            <option key={v.id} value={v.id}>
              {v.label}
            </option>
          ))}
          {value && !known && <option value={value}>{value}</option>}
        </select>
        <button
          type="button"
          className="secondary"
          onClick={preview}
          disabled={busy || !sample}
          title="Hear this voice"
          aria-label="Hear this voice"
        >
          {busy ? "…" : "▶"}
        </button>
        {audio && <audio src={audio} autoPlay />}
      </span>
      {err && <span className="error small">{err}</span>}
    </label>
  );
}
