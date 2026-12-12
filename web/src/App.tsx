import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type App as AppT, type Demo, type Status } from "./api";

const backendNames: Record<string, string> = {
  none: "Not configured",
  openai_compatible: "OpenAI-compatible server",
  anthropic: "Claude",
  gemini: "Gemini",
};

export default function App() {
  const [status, setStatus] = useState<Status | null>(null);
  const [apps, setApps] = useState<AppT[]>([]);
  const [demos, setDemos] = useState<Demo[]>([]);
  const [error, setError] = useState("");

  const refresh = useCallback(async () => {
    try {
      const [s, a, d] = await Promise.all([api.status(), api.apps(), api.demos()]);
      setStatus(s);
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

  return (
    <main>
      <header>
        <h1>rehearse</h1>
        <p className="muted">An AI agent rehearses your app, then records a polished demo video.</p>
      </header>

      {error && <p className="error">{error}</p>}
      {status && <Setup status={status} />}

      <section>
        <h2>Apps</h2>
        <AddApp onAdded={refresh} />
        {apps.length === 0 ? (
          <p className="muted">No apps yet. Add the web app you want to make a demo of.</p>
        ) : (
          <ul className="list">
            {apps.map((a) => (
              <li key={a.id}>
                <strong>{a.name}</strong> <span className="muted">{a.url}</span>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section>
        <h2>Demos</h2>
        {apps.length > 0 && <NewDemo apps={apps} onCreated={refresh} />}
        {demos.length === 0 ? (
          <p className="muted">No demos yet.</p>
        ) : (
          <table>
            <thead>
              <tr>
                <th>Goal</th>
                <th>App</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {demos.map((d) => (
                <tr key={d.id}>
                  <td>{d.goal}</td>
                  <td>{apps.find((a) => a.id === d.app_id)?.name ?? d.app_id}</td>
                  <td>
                    <span className={`badge ${d.status}`}>{d.status}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <footer className="muted">rehearse {status?.version ?? ""} · early development</footer>
    </main>
  );
}

function Setup({ status }: { status: Status }) {
  const [test, setTest] = useState("");
  const p = status.planner;

  async function runTest() {
    setTest("Testing…");
    try {
      const r = await api.testModel();
      setTest(
        `Connected in ${r.latency_ms} ms. ${r.models.length} model(s) available` +
          (r.model_found ? "." : `; "${p.model}" was not found on the server.`),
      );
    } catch (e) {
      setTest(`Failed: ${(e as Error).message}`);
    }
  }

  return (
    <section className="setup">
      <h2>Setup</h2>
      <dl>
        <dt>Model</dt>
        <dd>
          <span className={p.kind === "none" ? "dot bad" : "dot ok"} />
          {backendNames[p.kind]}
          {p.model && <code>{p.model}</code>}
          <div className="muted">{p.reason}</div>
          {p.kind !== "none" && (
            <button type="button" onClick={runTest}>
              Test connection
            </button>
          )}
          {test && <div className="muted">{test}</div>}
        </dd>
        <dt>Sandbox</dt>
        <dd>
          <span className={status.sandbox.ok ? "dot ok" : "dot bad"} />
          {status.sandbox.ok ? "Running" : status.sandbox.detail}
        </dd>
      </dl>
      {p.kind === "none" && (
        <p>
          Add <code>ANTHROPIC_API_KEY</code> to <code>.env</code>, or start a local model with{" "}
          <code>docker compose --profile ollama up -d</code> and set <code>MODEL_BASE_URL</code>.
        </p>
      )}
    </section>
  );
}

function AddApp({ onAdded }: { onAdded: () => void }) {
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [err, setErr] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api.createApp(name, url);
      setName("");
      setUrl("");
      setErr("");
      onAdded();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  return (
    <form onSubmit={submit} className="row">
      <input placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} required />
      <input
        placeholder="https://app.example.com"
        type="url"
        value={url}
        onChange={(e) => setUrl(e.target.value)}
        required
      />
      <button type="submit">Add app</button>
      {err && <span className="error">{err}</span>}
    </form>
  );
}

function NewDemo({ apps, onCreated }: { apps: AppT[]; onCreated: () => void }) {
  const [appId, setAppId] = useState(apps[0].id);
  const [goal, setGoal] = useState("");
  const [err, setErr] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api.createDemo(appId, goal);
      setGoal("");
      setErr("");
      onCreated();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  return (
    <form onSubmit={submit} className="row">
      <select value={appId} onChange={(e) => setAppId(Number(e.target.value))}>
        {apps.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name}
          </option>
        ))}
      </select>
      <input
        className="grow"
        placeholder="What should the demo show? e.g. Create an invoice and send it"
        value={goal}
        onChange={(e) => setGoal(e.target.value)}
        required
      />
      <button type="submit">New demo</button>
      {err && <span className="error">{err}</span>}
    </form>
  );
}
