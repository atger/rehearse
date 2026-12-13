import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, kindLabels, type App as AppT, type AppKind } from "./api";

// AppsPage lists the apps rehearse knows. Apps are usually created from the
// chat on the Videos page; here they can be added by hand or edited.
export default function AppsPage() {
  const [apps, setApps] = useState<AppT[]>([]);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);

  const refresh = useCallback(async () => {
    try {
      setApps(await api.apps());
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    refresh();
  }, [refresh]);

  return (
    <>
      <div className="page-head">
        <h1 className="grow">Apps</h1>
        {!adding && (
          <button type="button" className="secondary" onClick={() => setAdding(true)}>
            Add an app by hand
          </button>
        )}
      </div>
      <p className="muted">
        Apps are created for you when you describe a video. Edit one here to fix its link or add notes for the agent, such
        as a test login.
      </p>
      {error && <p className="error">{error}</p>}
      {adding && (
        <div className="panel">
          <h2>New app</h2>
          <AppForm
            onSaved={() => {
              setAdding(false);
              refresh();
            }}
            onCancel={() => setAdding(false)}
          />
        </div>
      )}
      {apps.length === 0 ? (
        <div className="empty">No apps yet. Describe a video on the Videos page and its app is added here.</div>
      ) : (
        <ul className="list">
          {apps.map((a) => (
            <AppRow key={a.id} app={a} onChanged={refresh} />
          ))}
        </ul>
      )}
    </>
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
      const body = { name, kind, url, setup_notes: notes, launch: kind === "desktop" || kind === "windows" ? launch : "" };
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
          <option value="computer">Install on a fresh Linux computer</option>
          <option value="windows">Windows app</option>
        </select>
        <input
          className="grow"
          placeholder={
            kind === "web"
              ? "https://app.example.com"
              : kind === "desktop"
                ? "Download URL: an .AppImage, .deb, .tar.gz or .zip (optional with a launch command)"
                : kind === "computer"
                  ? "Start page (optional): opens in Firefox, e.g. https://example.com/download"
                  : "Download URL: an .exe, .msi or .zip (optional with a launch command)"
          }
          type="url"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          required={kind === "web"}
        />
      </div>
      {kind === "computer" && (
        <p className="muted small">
          The video starts on a fresh Linux desktop with Firefox, a file manager and a terminal. Nothing is installed:
          describe the download and install in the goal, e.g. "Download Axon for Linux, install it and open it".
        </p>
      )}
      {(kind === "desktop" || kind === "windows") && (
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
        <strong>{app.name}</strong> <span className="badge">{kindLabels[app.kind]}</span>{" "}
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
          if (confirm(`Delete ${app.name} and all its videos?`)) {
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
