import { useEffect, useState, type FormEvent } from "react";
import { api, type BackendKind, type Connection, type Settings } from "./api";

const kindNames: Record<Exclude<BackendKind, "none">, string> = {
  openai_compatible: "Self-hosted or OpenAI-compatible (vLLM, Ollama, LM Studio…)",
  anthropic: "Claude (Anthropic API)",
  gemini: "Gemini (Google AI Studio)",
};

const presets: { label: string; url: string }[] = [
  { label: "Ollama (compose profile)", url: "http://ollama:11434/v1" },
  { label: "vLLM (compose profile)", url: "http://vllm:8000/v1" },
  { label: "Ollama on this Mac/PC", url: "http://host.docker.internal:11434/v1" },
];

export default function SettingsPage({ onSaved }: { onSaved: () => void }) {
  const [settings, setSettings] = useState<Settings | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.settings().then(setSettings, (e) => setError(e.message));
  }, []);

  if (!settings) return <p className="muted">{error || "Loading…"}</p>;
  const eff = settings.effective;

  return (
    <>
      <h1>Settings</h1>
      <p className="muted">
        Settings saved here override <code>.env</code>. API keys are encrypted in the data folder and never shown again.
      </p>

      <section className="panel">
        <h2>Model in use</h2>
        <p>
          <span className={eff.kind === "none" ? "dot bad" : "dot ok"} />
          {eff.kind === "none" ? "None" : eff.kind === "openai_compatible" ? "OpenAI-compatible server" : eff.kind}
          {eff.model && <code>{eff.model}</code>}
          {eff.base_url && <span className="muted"> at {eff.base_url}</span>}
        </p>
        <p className="muted small">{eff.source === "settings" ? "Saved below." : eff.reason}</p>
      </section>

      <PlannerForm
        saved={settings.planner}
        onSaved={(s) => {
          setSettings(s);
          onSaved();
        }}
      />
      <SpeechForm settings={settings} onSaved={setSettings} />
    </>
  );
}

function PlannerForm({ saved, onSaved }: { saved: Connection | null; onSaved: (s: Settings) => void }) {
  const [kind, setKind] = useState<Exclude<BackendKind, "none">>((saved?.kind as "anthropic") ?? "openai_compatible");
  const [baseURL, setBaseURL] = useState(saved?.base_url ?? "");
  const [model, setModel] = useState(saved?.model ?? "");
  const [key, setKey] = useState("");
  const [msg, setMsg] = useState("");
  const [models, setModels] = useState<string[]>([]);

  async function test() {
    setMsg("Testing…");
    try {
      const r = await api.testModel({ kind, base_url: baseURL, model, api_key: key });
      setModels(r.models);
      setMsg(
        `Connected in ${r.latency_ms} ms. ${r.models.length} model(s) available.` +
          (r.model_found ? "" : model ? ` "${model}" was not found; pick one below.` : " Pick a model below."),
      );
    } catch (e) {
      setMsg(`Failed: ${(e as Error).message}`);
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const s = await api.savePlanner({ kind, base_url: baseURL, model, voice: "", api_key: key === "" ? null : key });
      setKey("");
      setMsg("Saved.");
      onSaved(s);
    } catch (e) {
      setMsg(`Not saved: ${(e as Error).message}`);
    }
  }

  return (
    <section>
      <h2>Rehearsal model</h2>
      <p className="muted small">
        The model that operates your app. It needs to read screenshots (a vision model). Local models run on your
        hardware; nothing leaves your machine.
      </p>
      <form onSubmit={submit} className="stack">
        <label>
          Provider
          <select value={kind} onChange={(e) => setKind(e.target.value as "anthropic")}>
            {Object.entries(kindNames).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </label>
        {kind === "openai_compatible" && (
          <label>
            Server URL
            <input
              type="url"
              placeholder="http://ollama:11434/v1"
              value={baseURL}
              onChange={(e) => setBaseURL(e.target.value)}
              required
            />
            <span className="row small">
              {presets.map((p) => (
                <button type="button" key={p.url} className="link-button" onClick={() => setBaseURL(p.url)}>
                  {p.label}
                </button>
              ))}
            </span>
          </label>
        )}
        <label>
          Model
          <input
            list="model-list"
            placeholder={kind === "anthropic" ? "claude-opus-5-5" : kind === "gemini" ? "gemini-3.8-flash" : "e.g. qwen3-vl:8b"}
            value={model}
            onChange={(e) => setModel(e.target.value)}
          />
          <datalist id="model-list">
            {models.map((m) => (
              <option key={m} value={m.replace(/^models\//, "")} />
            ))}
          </datalist>
        </label>
        <label>
          API key {saved?.has_api_key && saved.kind === kind && <span className="muted small">(saved; leave empty to keep)</span>}
          <input
            type="password"
            autoComplete="off"
            placeholder={kind === "openai_compatible" ? "Only if your server needs one" : "Required"}
            value={key}
            onChange={(e) => setKey(e.target.value)}
          />
        </label>
        <div className="row">
          <button type="submit">Save</button>
          <button type="button" className="secondary" onClick={test}>
            Test connection
          </button>
          {saved && (
            <button
              type="button"
              className="danger"
              onClick={async () => {
                const s = await api.resetPlanner();
                setMsg("Removed; using .env again.");
                onSaved(s);
              }}
            >
              Remove (use .env)
            </button>
          )}
        </div>
        {msg && <p className={msg.startsWith("Failed") || msg.startsWith("Not") ? "error" : "muted"}>{msg}</p>}
      </form>
    </section>
  );
}

function SpeechForm({ settings, onSaved }: { settings: Settings; onSaved: (s: Settings) => void }) {
  const saved = settings.speech;
  const [baseURL, setBaseURL] = useState(saved?.base_url ?? "");
  const [model, setModel] = useState(saved?.model ?? "");
  const [voice, setVoice] = useState(saved?.voice ?? "");
  const [key, setKey] = useState("");
  const [msg, setMsg] = useState("");
  const [audio, setAudio] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onSaved(await api.saveSpeech({ kind: "openai_compatible", base_url: baseURL, model, voice, api_key: key === "" ? null : key }));
      setKey("");
      setMsg("Saved.");
    } catch (e) {
      setMsg(`Not saved: ${(e as Error).message}`);
    }
  }

  async function listen() {
    setMsg("Generating…");
    try {
      const blob = await api.testSpeech("Hi! This is how your demo narration will sound.", voice);
      setAudio(URL.createObjectURL(blob));
      setMsg("");
    } catch (e) {
      setMsg(`Failed: ${(e as Error).message}`);
    }
  }

  return (
    <section>
      <h2>Narration</h2>
      <p className="muted small">
        An OpenAI-compatible speech endpoint. The bundled one is Kokoro: <code>docker compose --profile tts up -d</code>,
        URL <code>http://tts:8880/v1</code>.{" "}
        {settings.speech_source === "env" && <>Currently set by <code>TTS_BASE_URL</code> ({settings.speech_url}).</>}
        {settings.speech_source === "" && <>Narration is off; captions still work.</>}
      </p>
      <form onSubmit={submit} className="stack">
        <div className="row">
          <input
            className="grow"
            type="url"
            placeholder="http://tts:8880/v1"
            value={baseURL}
            onChange={(e) => setBaseURL(e.target.value)}
            required
          />
          <input placeholder="Voice (af_heart)" value={voice} onChange={(e) => setVoice(e.target.value)} />
          <input placeholder="Model (optional)" value={model} onChange={(e) => setModel(e.target.value)} />
          <input type="password" placeholder="API key (optional)" value={key} onChange={(e) => setKey(e.target.value)} />
        </div>
        <div className="row">
          <button type="submit">Save</button>
          <button type="button" className="secondary" onClick={listen} disabled={settings.speech_source === ""}>
            Play a sample
          </button>
          {saved && (
            <button
              type="button"
              className="danger"
              onClick={async () => {
                onSaved(await api.resetSpeech());
                setMsg("Removed.");
              }}
            >
              Remove
            </button>
          )}
          {audio && <audio src={audio} controls autoPlay />}
        </div>
        {msg && <p className={msg.startsWith("Failed") || msg.startsWith("Not") ? "error" : "muted"}>{msg}</p>}
      </form>
    </section>
  );
}
