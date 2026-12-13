import { useEffect, useState } from "react";
import { api, type Status } from "./api";
import Home from "./Home";
import AppsPage from "./AppsPage";
import Studio from "./DemoPage";
import SettingsPage from "./SettingsPage";

// useRoute follows the URL hash: #/ , #/demos/3 , #/apps , #/settings
function useRoute(): string {
  const [hash, setHash] = useState(location.hash.slice(1) || "/");
  useEffect(() => {
    const on = () => setHash(location.hash.slice(1) || "/");
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return hash;
}

export function Logo() {
  return (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
      <circle cx="12" cy="12" r="9" stroke="var(--accent)" />
      <path d="M10 8.5v7l6-3.5z" fill="var(--accent)" stroke="var(--accent)" strokeLinejoin="round" />
    </svg>
  );
}

export default function App() {
  const route = useRoute();
  const [status, setStatus] = useState<Status | null>(null);

  useEffect(() => {
    let live = true;
    const load = () =>
      api
        .status()
        .then((s) => live && setStatus(s))
        .catch(() => {});
    load();
    const t = setInterval(load, 15000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [route]);

  // Making a video happens in the Studio, which has its own full-screen layout.
  const demo = route.match(/^\/demos\/(\d+)/);
  if (demo) return <Studio id={Number(demo[1])} status={status} />;

  let page;
  if (route.startsWith("/settings")) page = <SettingsPage onSaved={() => api.status().then(setStatus)} />;
  else if (route.startsWith("/apps")) page = <AppsPage />;
  else page = <Home status={status} />;

  const at = (p: string) => (p === "/" ? !route.startsWith("/settings") && !route.startsWith("/apps") : route.startsWith(p));
  return (
    <div className="workspace">
      <aside className="sidebar">
        <a href="#/" className="brand">
          <Logo />
          rehearse
        </a>
        <nav aria-label="Main">
          <a href="#/" className={at("/") ? "active" : ""}>
            Videos
          </a>
          <a href="#/apps" className={at("/apps") ? "active" : ""}>
            Apps
          </a>
          <a href="#/settings" className={at("/settings") ? "active" : ""}>
            Settings
          </a>
        </nav>
        {status && (
          <div className="health">
            <div title={status.planner.reason}>
              <span className={status.planner.kind === "none" ? "dot bad" : "dot ok"} />
              Model: {status.planner.kind === "none" ? "not set" : status.planner.model || status.planner.kind}
            </div>
            <div>
              <span className={status.speech ? "dot ok" : "dot bad"} />
              Voice: {status.speech ? status.speech_provider : "off"}
            </div>
            <div>
              <span className={status.sandbox.ok ? "dot ok" : "dot bad"} />
              Sandbox: {status.sandbox.ok ? "ready" : "not running"}
            </div>
            <div className="small">
              rehearse {status.version} · <a href="https://github.com/atger/rehearse">GitHub</a>
            </div>
          </div>
        )}
      </aside>
      <main>{page}</main>
    </div>
  );
}
