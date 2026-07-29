export type LoginResult = {
  token: string;
};

export type SavedCredentials = {
  username: string;
  password: string;
  remember: boolean;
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
  kind: "video" | "audio" | "file";
  path: string;
  size_bytes: number;
  container: string;
  duration_sec: number;
  playable: boolean;
  playback_profile: PlaybackProfile;
};

export type TransferState =
  | "opening"
  | "transferring"
  | "verifying"
  | "committing"
  | "completed"
  | "failed"
  | "cancelled";

export type TransferDirection = "upload" | "download";

export type TransferUpdate = {
  id: string;
  direction: TransferDirection;
  name: string;
  state: TransferState;
  bytes_total: number;
  bytes_done: number;
  progress: number;
  speed_bps: number;
  saved_path?: string;
  error?: string;
};

export type SSHTunnelState = "listening" | "connecting" | "connected" | "stopped" | "failed";

export type SSHTunnelInfo = {
  state: SSHTunnelState;
  host: string;
  port: number;
  username: string;
  host_alias: string;
  command: string;
  error?: string;
};

export type SSHTerminalStateValue = "starting" | "running" | "stopping" | "stopped" | "failed";

export type SSHTerminalState = {
  state: SSHTerminalStateValue;
  error?: string;
};

type WailsApp = {
  Login?: (username: string, password: string) => Promise<LoginResult>;
  LoginWithOptions?: (username: string, password: string, remember: boolean) => Promise<LoginResult>;
  SavedCredentials?: () => Promise<SavedCredentials>;
  Nodes?: () => Promise<Node[]>;
  ConnectNode?: (nodeId: string) => Promise<ConnectResult>;
  UploadFile?: () => Promise<TransferUpdate>;
  DownloadFile?: (remotePath: string, suggestedName: string) => Promise<TransferUpdate>;
  CancelTransfer?: (id: string) => Promise<void>;
  RefreshCatalog?: () => Promise<CatalogItem[]>;
  StartSSHTunnel?: (username: string) => Promise<SSHTunnelInfo>;
  StopSSHTunnel?: () => Promise<void>;
  StartSSHTerminal?: (username: string, cols: number, rows: number) => Promise<SSHTerminalState>;
  WriteSSHTerminal?: (data: string) => Promise<void>;
  ResizeSSHTerminal?: (cols: number, rows: number) => Promise<void>;
  StopSSHTerminal?: () => Promise<void>;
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
    runtime?: {
      EventsOn?: (name: string, callback: (...values: unknown[]) => void) => (() => void) | void;
      EventsOff?: (name: string) => void;
    };
  }
}

function resolveApp(): WailsApp {
  return window.go?.app?.App ?? window.go?.main?.App ?? {};
}

export function login(username: string, password: string, remember: boolean): Promise<LoginResult> {
  const fn = resolveApp().LoginWithOptions;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 LoginWithOptions 不可用"));
  }
  return fn(username, password, remember);
}

export function savedCredentials(): Promise<SavedCredentials> {
  const fn = resolveApp().SavedCredentials;
  if (typeof fn !== "function") {
    return Promise.resolve({ username: "", password: "", remember: false });
  }
  return fn();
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

export function uploadFile(): Promise<TransferUpdate> {
  const fn = resolveApp().UploadFile;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 UploadFile 不可用"));
  }
  return fn();
}

export function downloadFile(remotePath: string, suggestedName: string): Promise<TransferUpdate> {
  const fn = resolveApp().DownloadFile;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 DownloadFile 不可用"));
  }
  return fn(remotePath, suggestedName);
}

export function cancelTransfer(id: string): Promise<void> {
  const fn = resolveApp().CancelTransfer;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 CancelTransfer 不可用"));
  }
  return fn(id);
}

export function refreshCatalog(): Promise<CatalogItem[]> {
  const fn = resolveApp().RefreshCatalog;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 RefreshCatalog 不可用"));
  }
  return fn();
}

export function startSSHTunnel(username: string): Promise<SSHTunnelInfo> {
  const fn = resolveApp().StartSSHTunnel;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 StartSSHTunnel 不可用"));
  }
  return fn(username);
}

export function stopSSHTunnel(): Promise<void> {
  const fn = resolveApp().StopSSHTunnel;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 StopSSHTunnel 不可用"));
  }
  return fn();
}

export function startSSHTerminal(username: string, cols: number, rows: number): Promise<SSHTerminalState> {
  const fn = resolveApp().StartSSHTerminal;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 StartSSHTerminal 不可用"));
  }
  return fn(username, cols, rows);
}

export function writeSSHTerminal(data: string): Promise<void> {
  const fn = resolveApp().WriteSSHTerminal;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 WriteSSHTerminal 不可用"));
  }
  return fn(data);
}

export function resizeSSHTerminal(cols: number, rows: number): Promise<void> {
  const fn = resolveApp().ResizeSSHTerminal;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 ResizeSSHTerminal 不可用"));
  }
  return fn(cols, rows);
}

export function stopSSHTerminal(): Promise<void> {
  const fn = resolveApp().StopSSHTerminal;
  if (typeof fn !== "function") {
    return Promise.reject(new Error("Wails 方法 StopSSHTerminal 不可用"));
  }
  return fn();
}

export function onTransferUpdate(callback: (update: TransferUpdate) => void): () => void {
  const runtime = window.runtime;
  if (typeof runtime?.EventsOn !== "function") {
    return () => undefined;
  }

  const dispose = runtime.EventsOn("transfer:update", (...values) => {
    const value = values.length === 1 ? values[0] : values;
    callback(unwrapTransferUpdate(value));
  });

  return () => {
    if (typeof dispose === "function") {
      dispose();
      return;
    }
    runtime.EventsOff?.("transfer:update");
  };
}

export function onSSHTunnelUpdate(callback: (update: SSHTunnelInfo) => void): () => void {
  const runtime = window.runtime;
  if (typeof runtime?.EventsOn !== "function") {
    return () => undefined;
  }
  const dispose = runtime.EventsOn("ssh:tunnel:update", (...values) => {
    const value = values.length === 1 ? values[0] : values;
    callback(unwrapSingleValue(value) as SSHTunnelInfo);
  });
  return () => {
    if (typeof dispose === "function") {
      dispose();
      return;
    }
    runtime.EventsOff?.("ssh:tunnel:update");
  };
}

export function onSSHTerminalData(callback: (data: string) => void): () => void {
  const runtime = window.runtime;
  if (typeof runtime?.EventsOn !== "function") {
    return () => undefined;
  }
  const dispose = runtime.EventsOn("ssh:terminal:data", (...values) => {
    const value = values.length === 1 ? values[0] : values;
    callback(String(unwrapSingleValue(value) ?? ""));
  });
  return () => {
    if (typeof dispose === "function") {
      dispose();
      return;
    }
    runtime.EventsOff?.("ssh:terminal:data");
  };
}

export function onSSHTerminalState(callback: (state: SSHTerminalState) => void): () => void {
  const runtime = window.runtime;
  if (typeof runtime?.EventsOn !== "function") {
    return () => undefined;
  }
  const dispose = runtime.EventsOn("ssh:terminal:state", (...values) => {
    const value = values.length === 1 ? values[0] : values;
    callback(unwrapSingleValue(value) as SSHTerminalState);
  });
  return () => {
    if (typeof dispose === "function") {
      dispose();
      return;
    }
    runtime.EventsOff?.("ssh:terminal:state");
  };
}

export function isTransferTerminal(state: TransferState): boolean {
  return state === "completed" || state === "failed" || state === "cancelled";
}

export function mergeTransferUpdate(
  previous: TransferUpdate | null,
  next: TransferUpdate,
): TransferUpdate {
  if (previous != null && previous.id !== next.id && !isTransferTerminal(previous.state)) {
    return previous;
  }
  if (
    previous != null &&
    previous.id === next.id &&
    isTransferTerminal(previous.state) &&
    !isTransferTerminal(next.state)
  ) {
    return previous;
  }
  return next;
}

function unwrapTransferUpdate(value: unknown): TransferUpdate {
  return unwrapSingleValue(value) as TransferUpdate;
}

function unwrapSingleValue(value: unknown): unknown {
  if (Array.isArray(value) && value.length === 1) {
    return value[0];
  }
  return value;
}
