import { useEffect, useState } from "react";
import { api, type Status } from "./api";
import Home from "./Home";
import DemoPage from "./DemoPage";
import SettingsPage from "./SettingsPage";

// useRoute follows the URL hash: #/ , #/demos/3 , #/settings
function useRoute(): string {
  const [hash, setHash] = useState(location.hash.slice(1) || "/");
  useEffect(() => {
    const on = () => setHash(location.hash.slice(1) || "/");
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);
  return hash;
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

  const demo = route.match(/^\/demos\/(\d+)/);
  let page;
  if (demo) page = <DemoPage id={Number(demo[1])} status={status} />;
  else if (route.startsWith("/settings")) page = <SettingsPage onSaved={() => api.status().then(setStatus)} />;
  else page = <Home status={status} />;

  return (
    <>
      <nav>
        <a href="#/" className="brand">
          rehearse
        </a>
        <a href="#/" className={!demo && !route.startsWith("/settings") ? "active" : ""}>
          Demos
        </a>
        <a href="#/settings" className={route.startsWith("/settings") ? "active" : ""}>
          Settings
        </a>
        <span className="grow" />
        {status && (
          <span className="muted small" title={status.planner.reason}>
            <span className={status.planner.kind === "none" ? "dot bad" : "dot ok"} />
            {status.planner.kind === "none" ? "No model" : status.planner.model || status.planner.kind}
          </span>
        )}
      </nav>
      <main>{page}</main>
      <footer className="muted small">
        rehearse {status?.version ?? ""} · <a href="https://github.com/atger/rehearse">GitHub</a>
      </footer>
    </>
  );
}
