import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, busyStatuses, statusLabels, type App as AppT, type AppKind, type Demo, type Status } from "./api";

const backendNames: Record<string, string> = {
  none: "Not configured",
  openai_compatible: "OpenAI-compatible server",
  anthropic: "Claude",
  gemini: "Gemini",
};

export default function Home({ status }: { status: Status | null }) {
  const [apps, setApps] = useState<AppT[]>([]);
  const [demos, setDemos] = useState<Demo[]>([]);
  const [error, setError] = useState("");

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
    const t = setInterval(refresh, 2000);
    return () => clearInterval(t);
  }, [busy, refresh]);

  return (
    <>
      {error && <p className="error">{error}</p>}
      {status && <Setup status={status} />}

      <section>
        <h2>Demos</h2>
        {apps.length > 0 ? (
          <NewDemo apps={apps} onCreated={refresh} disabled={status?.planner.kind === "none"} />
        ) : (
          <p className="muted">Add an app below, then describe the demo you want.</p>
        )}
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
                <tr key={d.id} className="clickable" onClick={() => (location.hash = `/demos/${d.id}`)}>
                  <td>
                    <a href={`#/demos/${d.id}`}>{d.goal}</a>
                    {d.progress && <div className="muted small">{d.progress}</div>}
                  </td>
                  <td>{apps.find((a) => a.id === d.app_id)?.name ?? d.app_id}</td>
                  <td>
                    <span className={`badge ${d.status}`}>{statusLabels[d.status] ?? d.status}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <ImportStoryboard onImported={(d) => (location.hash = `/demos/${d.id}`)} />
      </section>

      <section>
        <h2>Apps</h2>
        <AppForm onSaved={refresh} />
        {apps.length === 0 ? (
          <p className="muted">No apps yet. Add the web app you want to make a demo of.</p>
        ) : (
          <ul className="list">
            {apps.map((a) => (
              <AppRow key={a.id} app={a} onChanged={refresh} />
            ))}
          </ul>
        )}
      </section>
    </>
  );
}

function Setup({ status }: { status: Status }) {
  const p = status.planner;
  const ready = p.kind !== "none" && status.sandbox.ok;
  if (ready) return null;
  return (
    <section className="panel">
      <h2>Setup</h2>
      <dl>
        <dt>Model</dt>
        <dd>
          <span className={p.kind === "none" ? "dot bad" : "dot ok"} />
          {backendNames[p.kind]}
          {p.model && <code>{p.model}</code>}
          <div className="muted">{p.reason}</div>
        </dd>
        <dt>Sandbox</dt>
        <dd>
          <span className={status.sandbox.ok ? "dot ok" : "dot bad"} />
          {status.sandbox.ok ? "Running" : status.sandbox.detail}
        </dd>
        {status.windows_sandbox && (
          <>
            <dt>Windows sandbox</dt>
            <dd>
              <span className={status.windows_sandbox.ok ? "dot ok" : "dot bad"} />
              {status.windows_sandbox.ok ? "Running" : status.windows_sandbox.detail}
            </dd>
          </>
        )}
      </dl>
      {p.kind === "none" && (
        <p>
          Choose a model in <a href="#/settings">Settings</a>, or add <code>ANTHROPIC_API_KEY</code> to{" "}
          <code>.env</code>, or start a local model with <code>docker compose --profile ollama up -d</code>.
        </p>
      )}
      {!status.sandbox.ok && (
        <p>
          Start the sandbox with <code>docker compose up -d</code>.
        </p>
      )}
    </section>
  );
}

function AppForm({ app, onSaved, onCancel }: { app?: AppT; onSaved: () => void; onCancel?: () => void }) {
  const [name, setName] = useState(app?.name ?? "");
  const [kind, setKind] = useState<AppKind>(app?.kind ?? "web");
  const [url, setUrl] = useState(app?.url ?? "");
  const [launch, setLaunch] = useState(app?.launch ?? "");
  const [notes, setNotes] = useState(app?.setup_notes ?? "");
  const [err, setErr] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const body = { name, kind, url, setup_notes: notes, launch: kind === "web" ? "" : launch };
      if (app) await api.updateApp(app.id, body);
      else await api.createApp(body);
      if (!app) {
        setName("");
        setUrl("");
        setLaunch("");
        setNotes("");
      }
      setErr("");
      onSaved();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  return (
    <form onSubmit={submit} className="stack">
      <div className="row">
        <input placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} required />
        <select value={kind} onChange={(e) => setKind(e.target.value as AppKind)} aria-label="App type">
          <option value="web">Web app</option>
          <option value="desktop">Linux desktop app</option>
          <option value="windows">Windows app</option>
        </select>
        <input
          className="grow"
          placeholder={
            kind === "web"
              ? "https://app.example.com"
              : kind === "desktop"
                ? "Download URL: an .AppImage, .deb, .tar.gz or .zip (optional with a launch command)"
                : "Download URL: an .exe, .msi or .zip (optional with a launch command)"
          }
          type="url"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          required={kind === "web"}
        />
      </div>
      {kind !== "web" && (
        <input
          placeholder={
            kind === "windows"
              ? "Program to run: e.g. C:\\Program Files\\MyApp\\myapp.exe (needed for .msi installers)"
              : "Program to run (optional): e.g. bin/myapp; rehearse finds it in most downloads"
          }
          value={launch}
          onChange={(e) => setLaunch(e.target.value)}
        />
      )}
      <input
        placeholder="Notes for the agent (optional): e.g. log in with demo@example.com / demo1234; close the welcome popup"
        value={notes}
        onChange={(e) => setNotes(e.target.value)}
      />
      <div className="row">
        <button type="submit">{app ? "Save" : "Add app"}</button>
        {onCancel && (
          <button type="button" className="secondary" onClick={onCancel}>
            Cancel
          </button>
        )}
        {err && <span className="error">{err}</span>}
      </div>
    </form>
  );
}

function AppRow({ app, onChanged }: { app: AppT; onChanged: () => void }) {
  const [editing, setEditing] = useState(false);
  if (editing)
    return (
      <li>
        <AppForm
          app={app}
          onSaved={() => {
            setEditing(false);
            onChanged();
          }}
          onCancel={() => setEditing(false)}
        />
      </li>
    );
  return (
    <li className="row">
      <div className="grow">
        <strong>{app.name}</strong> {app.kind !== "web" && <span className="badge">{app.kind === "windows" ? "Windows" : "Linux desktop"}</span>}{" "}
        <span className="muted">{app.url || app.launch}</span>
        {app.setup_notes && <div className="muted small">{app.setup_notes}</div>}
      </div>
      <button type="button" className="secondary" onClick={() => setEditing(true)}>
        Edit
      </button>
      <button
        type="button"
        className="danger"
        onClick={async () => {
          if (confirm(`Delete ${app.name} and all its demos?`)) {
            await api.deleteApp(app.id);
            onChanged();
          }
        }}
      >
        Delete
      </button>
    </li>
  );
}

function NewDemo({ apps, onCreated, disabled }: { apps: AppT[]; onCreated: () => void; disabled: boolean }) {
  const [appId, setAppId] = useState(apps[0].id);
  const [goal, setGoal] = useState("");
  const [err, setErr] = useState("");

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const d = await api.createDemo(appId, goal);
      setGoal("");
      setErr("");
      onCreated();
      location.hash = `/demos/${d.id}`;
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
      <button type="submit" disabled={disabled} title={disabled ? "Choose a model in Settings first" : ""}>
        Rehearse
      </button>
      {err && <span className="error">{err}</span>}
    </form>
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
