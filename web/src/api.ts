// Typed helpers for the rehearse API (see internal/server).

export type Component = { ok: boolean; detail?: string };

export type Backend = {
  kind: "none" | "openai_compatible" | "anthropic" | "gemini";
  base_url?: string;
  model?: string;
  source: string;
  reason: string;
};

export type Status = {
  version: string;
  planner: Backend;
  sandbox: Component;
  store: Component;
};

export type App = {
  id: number;
  name: string;
  kind: string;
  url: string;
  setup_notes: string;
  created_at: string;
};

export type Demo = {
  id: number;
  app_id: number;
  goal: string;
  status: string;
  error: string;
  created_at: string;
};

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error((data as { error?: string }).error ?? res.statusText);
  }
  return data as T;
}

export const api = {
  status: () => request<Status>("GET", "/api/status"),
  testModel: () =>
    request<{ models: string[]; model_found: boolean; latency_ms: number }>("POST", "/api/models/test"),
  apps: () => request<App[]>("GET", "/api/apps"),
  createApp: (name: string, url: string) => request<App>("POST", "/api/apps", { name, url }),
  demos: () => request<Demo[]>("GET", "/api/demos"),
  createDemo: (app_id: number, goal: string) => request<Demo>("POST", "/api/demos", { app_id, goal }),
};
