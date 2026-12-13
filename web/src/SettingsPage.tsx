import { useEffect, useState, type FormEvent } from "react";
import { api, type BackendKind, type Connection, type ConnectionUpdate, type Settings, type SpeechKind, type Voice } from "./api";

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

const speechKinds: Record<SpeechKind, string> = {
  gemini: "Gemini voices (uses your Gemini API key)",
  openai_compatible: "Self-hosted or OpenAI-compatible (Kokoro…)",
  off: "Off (captions only)",
};

const sampleText = "Hi! Let's create a new project, add a few files, and start chatting.";

function SpeechForm({ settings, onSaved }: { settings: Settings; onSaved: (s: Settings) => void }) {
  const saved = settings.speech;
  // Start from what is in use, so the form matches what demos will sound like.
  const current: SpeechKind =
    saved?.kind ??
    (settings.speech_provider === "gemini"
      ? "gemini"
      : settings.speech_provider === "openai"
        ? "openai_compatible"
        : settings.gemini_key_available
          ? "gemini"
          : "off");
  const [kind, setKind] = useState<SpeechKind>(current);
  const [baseURL, setBaseURL] = useState(saved?.base_url ?? settings.speech_url ?? "");
  const [model, setModel] = useState(saved?.model ?? "");
  const [voice, setVoice] = useState(saved?.voice ?? settings.speech_voice ?? "");
  const [key, setKey] = useState("");
  const [voices, setVoices] = useState<Voice[]>([]);
  const [msg, setMsg] = useState("");
  const [busy, setBusy] = useState(false);
  const [audio, setAudio] = useState("");

  useEffect(() => {
    if (kind === "off") return setVoices([]);
    api.voices(kind === "gemini" ? "gemini" : "openai").then((r) => {
      setVoices(r.voices);
      // Keep the voice only if this provider has it (or it's a custom one).
      setVoice((v) => (kind === "gemini" && !r.voices.some((x) => x.id === v) ? r.voices[0].id : v));
    });
  }, [kind]);

  function update(): ConnectionUpdate {
    return {
      kind,
      base_url: kind === "openai_compatible" ? baseURL : "",
      model: kind === "off" ? "" : model,
      voice: kind === "off" ? "" : voice,
      api_key: key === "" ? null : key,
    };
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onSaved(await api.saveSpeech(update()));
      setKey("");
      setMsg(kind === "off" ? "Saved. New videos will have captions only." : "Saved. New recordings will use this voice.");
    } catch (e) {
      setMsg(`Not saved: ${(e as Error).message}`);
    }
  }

  async function listen() {
    setBusy(true);
    setMsg("Generating a sample…");
    try {
      const blob = await api.testSpeech(sampleText, voice, update());
      setAudio(URL.createObjectURL(blob));
      setMsg("");
    } catch (e) {
      setMsg(`Failed: ${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  }

  const inUse =
    settings.speech_provider === ""
      ? "Narration is off: videos get captions but no voice."
      : `In use: ${settings.speech_provider === "gemini" ? "Gemini" : "OpenAI-compatible server"}${
          settings.speech_model ? ` (${settings.speech_model})` : ""
        }, voice ${settings.speech_voice}${settings.speech_source === "env" ? ", from .env" : ""}.`;

  return (
    <section>
      <h2>Narration voice</h2>
      <p className="muted small">{inUse}</p>
      <form onSubmit={submit} className="stack">
        <select value={kind} onChange={(e) => setKind(e.target.value as SpeechKind)}>
          {(Object.keys(speechKinds) as SpeechKind[]).map((k) => (
            <option key={k} value={k}>
              {speechKinds[k]}
            </option>
          ))}
        </select>

        {kind === "gemini" && (
          <p className="muted small">
            Narration text is sent to Google to make the audio.{" "}
            {settings.gemini_key_available ? "Uses the Gemini key you already set." : "Paste a Gemini API key below."}
          </p>
        )}
        {kind === "openai_compatible" && (
          <p className="muted small">
            The bundled server is Kokoro: <code>docker compose --profile tts up -d</code>, URL{" "}
            <code>http://tts:8880/v1</code>. It needs about 2 GB of free memory.
          </p>
        )}

        {kind !== "off" && (
          <div className="row">
            {kind === "openai_compatible" && (
              <input
                className="grow"
                type="url"
                placeholder="http://tts:8880/v1"
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
                required
              />
            )}
            <label className="grow">
              Voice
              <select value={voices.some((v) => v.id === voice) ? voice : voice ? "__custom" : ""} onChange={(e) => setVoice(e.target.value === "__custom" ? "" : e.target.value)}>
                {kind === "openai_compatible" && <option value="">Default (af_heart)</option>}
                {voices.map((v) => (
                  <option key={v.id} value={v.id}>
                    {v.label}
                  </option>
                ))}
                {kind === "openai_compatible" && voice && !voices.some((v) => v.id === voice) && (
                  <option value="__custom">{voice}</option>
                )}
              </select>
            </label>
            <input
              placeholder={kind === "gemini" ? "Model (gemini-3.8-flash-tts)" : "Model (optional)"}
              value={model}
              onChange={(e) => setModel(e.target.value)}
            />
            <input
              type="password"
              placeholder={
                saved?.has_api_key ? "API key (saved)" : kind === "gemini" && settings.gemini_key_available ? "API key (from .env)" : "API key (optional)"
              }
              value={key}
              onChange={(e) => setKey(e.target.value)}
            />
          </div>
        )}
        <div className="row">
          <button type="submit">Save</button>
          {kind !== "off" && (
            <button type="button" className="secondary" onClick={listen} disabled={busy}>
              {busy ? "Generating…" : "▶ Preview voice"}
            </button>
          )}
          {saved && (
            <button
              type="button"
              className="danger"
              onClick={async () => {
                onSaved(await api.resetSpeech());
                setMsg("Removed. Using .env again.");
              }}
            >
              Reset to .env
            </button>
          )}
          {audio && <audio src={audio} controls autoPlay />}
        </div>
        {msg && <p className={msg.startsWith("Failed") || msg.startsWith("Not") ? "error" : "muted"}>{msg}</p>}
      </form>
    </section>
  );
}
