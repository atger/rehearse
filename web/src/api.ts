// Typed helpers for the rehearse API (see internal/server).

export type Component = { ok: boolean; detail?: string };

export type BackendKind = "none" | "openai_compatible" | "anthropic" | "gemini";

export type Backend = {
  kind: BackendKind;
  base_url?: string;
  model?: string;
  source: string;
  reason: string;
};

export type Status = {
  version: string;
  planner: Backend;
  speech: boolean;
  speech_provider?: SpeechProvider;
  sandbox: Component;
  windows_sandbox?: Component;
  store: Component;
  live_view_url: string;
};

export type App = {
  id: number;
  name: string;
  kind: AppKind;
  url: string;
  setup_notes: string;
  launch: string;
  created_at: string;
};

export type AppKind = "web" | "desktop" | "computer" | "windows";
type AppInput = Pick<App, "name" | "kind" | "url" | "setup_notes" | "launch">;

export type DemoStatus =
  | "queued"
  | "exploring"
  | "needs_review"
  | "record_queued"
  | "recording"
  | "render_queued"
  | "rendering"
  | "ready"
  | "failed";

export type Demo = {
  id: number;
  app_id: number;
  goal: string;
  status: DemoStatus;
  storyboard_path: string;
  video_path: string;
  progress: string;
  model_used: string;
  error: string;
  created_at: string;
  updated_at: string;
};

export type ActionKind =
  | "click"
  | "double_click"
  | "type"
  | "key"
  | "scroll"
  | "navigate"
  | "wait"
  | "drag"
  | "done";

export type Step = {
  kind: ActionKind;
  element_id?: string;
  selector?: string;
  label?: string;
  x?: number;
  y?: number;
  to_x?: number;
  to_y?: number;
  text?: string;
  scroll_y?: number;
  wait_ms?: number;
  narration?: string;
  blur?: string[];
  pause_ms?: number;
};

export type Storyboard = {
  version: number;
  title: string;
  goal: string;
  app: { name: string; url: string };
  options?: {
    aspect?: "16:9" | "9:16" | "1:1" | "";
    language?: string;
    voice?: string;
    captions?: boolean;
    pace_ms?: number;
    zoom?: number;
  };
  steps: Step[];
};

export type StoryboardResponse = { storyboard: Storyboard; shots: boolean[] };

export type Connection = {
  kind?: BackendKind;
  base_url?: string;
  model?: string;
  voice?: string;
  has_api_key: boolean;
};

export type SpeechProvider = "gemini" | "openai";
// The speech kinds the Settings page can save.
export type SpeechKind = "gemini" | "openai_compatible" | "off";

export type Voice = { id: string; label: string };

export type Settings = {
  planner: Connection | null;
  speech: (Omit<Connection, "kind"> & { kind?: SpeechKind }) | null;
  effective: Backend;
  speech_source: "settings" | "env" | "";
  speech_url?: string;
  // The narration in use right now; "" when it is off.
  speech_provider: SpeechProvider | "";
  speech_model?: string;
  speech_voice?: string;
  gemini_key_available: boolean;
};

export type ConnectionUpdate = {
  kind: BackendKind | SpeechKind;
  base_url: string;
  model: string;
  voice: string;
  // null keeps the saved key, "" clears it.
  api_key: string | null;
};

export type BriefNote = {
  app: string;
  app_id: number;
  new_app: boolean;
  kind: AppKind;
  url?: string;
  story: string;
  notes?: string;
};

export type EditNote = { changes?: string[]; rehearse?: boolean };

export type Message = {
  id: number;
  demo_id: number;
  role: "user" | "assistant";
  text: string;
  data?: BriefNote | EditNote;
  created_at: string;
};

export type ModelTest = { models: string[]; model: string; model_found: boolean; latency_ms: number };

async function request<T>(method: string, path: string, body?: unknown, raw = false): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body !== undefined ? { "Content-Type": raw ? "application/yaml" : "application/json" } : undefined,
    body: body === undefined ? undefined : raw ? (body as string) : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error((data as { error?: string }).error ?? res.statusText);
  }
  return data as T;
}

export const api = {
  status: () => request<Status>("GET", "/api/status"),

  settings: () => request<Settings>("GET", "/api/settings"),
  savePlanner: (u: ConnectionUpdate) => request<Settings>("PUT", "/api/settings/planner", u),
  resetPlanner: () => request<Settings>("DELETE", "/api/settings/planner"),
  saveSpeech: (u: ConnectionUpdate) => request<Settings>("PUT", "/api/settings/speech", u),
  resetSpeech: () => request<Settings>("DELETE", "/api/settings/speech"),
  testModel: (c?: { kind: BackendKind; base_url: string; model: string; api_key: string }) =>
    request<ModelTest>("POST", "/api/models/test", c),
  voices: (provider?: SpeechProvider | "openai_compatible") =>
    request<{ provider: SpeechProvider; voices: Voice[] }>(
      "GET",
      "/api/speech/voices" + (provider ? `?provider=${provider}` : ""),
    ),
  // connection previews unsaved Settings values; without it the saved
  // narration is used.
  testSpeech: async (text: string, voice: string, connection?: ConnectionUpdate): Promise<Blob> => {
    const res = await fetch("/api/speech/test", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, voice, connection }),
    });
    if (!res.ok) throw new Error(((await res.json().catch(() => ({}))) as { error?: string }).error ?? res.statusText);
    return res.blob();
  },

  apps: () => request<App[]>("GET", "/api/apps"),
  createApp: (a: AppInput) => request<App>("POST", "/api/apps", a),
  updateApp: (id: number, a: AppInput) => request<App>("PUT", `/api/apps/${id}`, a),
  deleteApp: (id: number) => request<void>("DELETE", `/api/apps/${id}`),

  // start reads a chat request for a new video. It returns the new demo,
  // or a question when something essential is missing.
  start: (text: string) => request<{ demo?: Demo; question?: string }>("POST", "/api/start", { text }),
  messages: (id: number) => request<Message[]>("GET", `/api/demos/${id}/messages`),
  sendMessage: (id: number, text: string) =>
    request<{ messages: Message[]; demo: Demo }>("POST", `/api/demos/${id}/messages`, { text }),

  demos: () => request<Demo[]>("GET", "/api/demos"),
  demo: (id: number) => request<Demo>("GET", `/api/demos/${id}`),
  createDemo: (app_id: number, goal: string) => request<Demo>("POST", "/api/demos", { app_id, goal }),
  importDemo: (yaml: string) => request<Demo>("POST", "/api/demos/import", yaml, true),
  deleteDemo: (id: number) => request<void>("DELETE", `/api/demos/${id}`),
  storyboard: (id: number) => request<StoryboardResponse>("GET", `/api/demos/${id}/storyboard`),
  saveStoryboard: (id: number, storyboard: Storyboard, shots: number[]) =>
    request<StoryboardResponse>("PUT", `/api/demos/${id}/storyboard`, { storyboard, shots }),
  approve: (id: number) => request<Demo>("POST", `/api/demos/${id}/approve`),
  rerender: (id: number) => request<Demo>("POST", `/api/demos/${id}/render`),
  rehearse: (id: number) => request<Demo>("POST", `/api/demos/${id}/rehearse`),
};

export const statusLabels: Record<DemoStatus, string> = {
  queued: "Waiting to rehearse",
  exploring: "Rehearsing",
  needs_review: "Ready for review",
  record_queued: "Waiting to record",
  recording: "Recording",
  render_queued: "Waiting to render",
  rendering: "Rendering",
  ready: "Video ready",
  failed: "Failed",
};

export const busyStatuses: DemoStatus[] = [
  "queued",
  "exploring",
  "record_queued",
  "recording",
  "render_queued",
  "rendering",
];

export const kindLabels: Record<AppKind, string> = {
  web: "Web",
  desktop: "Linux app",
  computer: "Install · Linux",
  windows: "Windows",
};
