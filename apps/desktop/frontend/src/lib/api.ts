export type LoginResult = {
  token: string;
};

export type Node = {
  id: string;
  name: string;
  runtime: string;
  status: string;
};

export type ConnectResult = {
  node_id: string;
  status: ConnectionState;
  message: string;
  catalog_items: CatalogItem[];
};

export type ConnectionState =
  | "idle"
  | "signaling"
  | "offering"
  | "awaiting_answer"
  | "connecting"
  | "connected"
  | "catalog_loading"
  | "catalog_ready"
  | "failed";

export type PlaybackProfile = {
  requires_transcode: boolean;
  preferred_delivery: string;
  estimated_bitrate_kbps: number;
};

export type CatalogItem = {
  media_id: string;
  name: string;
  kind: "video" | "audio";
  path: string;
  size_bytes: number;
  container: string;
  duration_sec: number;
  playable: boolean;
  playback_profile: PlaybackProfile;
};

type WailsApp = {
  Login?: (username: string, password: string) => Promise<LoginResult>;
  Nodes?: () => Promise<Node[]>;
  ConnectNode?: (nodeId: string) => Promise<ConnectResult>;
};

declare global {
  interface Window {
    go?: {
      app?: {
        App?: WailsApp;
      };
      main?: {
        App?: WailsApp;
      };
    };
  }
}

function resolveApp(): WailsApp {
  return window.go?.app?.App ?? window.go?.main?.App ?? {};
}

export function login(username: string, password: string): Promise<LoginResult> {
  const fn = resolveApp().Login;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 Login 不可用"));
  }
  return fn(username, password);
}

export function nodes(): Promise<Node[]> {
  const fn = resolveApp().Nodes;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 Nodes 不可用"));
  }
  return fn();
}

export function connectNode(nodeId: string): Promise<ConnectResult> {
  const fn = resolveApp().ConnectNode;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 ConnectNode 不可用"));
  }
  return fn(nodeId);
}
