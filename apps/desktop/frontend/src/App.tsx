import { useEffect, useMemo, useRef, useState } from "react";

import { LoginForm } from "./components/LoginForm";
import { Icon } from "./components/Icon";
import { MediaList } from "./components/MediaList";
import { NodeList } from "./components/NodeList";
import { PlayerPane } from "./components/PlayerPane";
import { SSHTunnelPane } from "./components/SSHTunnelPane";
import { TransferPane } from "./components/TransferPane";
import {
  cancelTransfer,
  connectNode,
  downloadFile,
  isTransferTerminal,
  login,
  savedCredentials,
  mergeTransferUpdate,
  nodes,
  onSSHTunnelUpdate,
  onSSHTerminalState,
  onTransferUpdate,
  refreshCatalog,
  resizeSSHTerminal,
  startSSHTerminal,
  uploadFile,
  startSSHTunnel,
  stopSSHTerminal,
  stopSSHTunnel,
  writeSSHTerminal,
  type CatalogItem,
  type ConnectResult,
  type ConnectionState,
  type Node,
  type SSHTunnelInfo,
  type SSHTerminalState,
  type SavedCredentials,
  type TransferUpdate,
} from "./lib/api";

function formatError(error: unknown): string {
	if (error instanceof Error) {
		return error.message;
	}
	if (typeof error === "string" && error.trim()) {
		return error;
	}
	if (error && typeof error === "object" && "message" in error) {
		const message = String((error as { message: unknown }).message ?? "").trim();
		if (message) {
			return message;
		}
	}
	return "发生未知错误";
}

function formatConnectionState(state: ConnectionState): string {
  const labels: Record<ConnectionState, string> = {
    idle: "空闲",
    signaling: "信令连接中",
    offering: "正在发送 Offer",
    awaiting_answer: "等待 Answer",
    connecting: "P2P 连接建立中",
    connected: "基础会话已连接",
    catalog_loading: "目录加载中",
    catalog_ready: "目录已就绪",
    failed: "连接失败",
  };
  return labels[state];
}

function isDialogCancelled(error: unknown): boolean {
  const message = formatError(error).toLowerCase();
  return (
    message.includes("dialog cancelled") ||
    message.includes("dialog canceled") ||
    (message.includes("dialog") && (message.includes("cancelled") || message.includes("canceled")))
  );
}

export default function App() {
  const [token, setToken] = useState("");
  const [accountName, setAccountName] = useState("");
  const [savedLogin, setSavedLogin] = useState<SavedCredentials>({ username: "", password: "", remember: false });
  const [items, setItems] = useState<Node[]>([]);
  const [loadingNodes, setLoadingNodes] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [connectResult, setConnectResult] = useState<ConnectResult | null>(null);
  const [activeNode, setActiveNode] = useState<Node | null>(null);
  const [mediaItems, setMediaItems] = useState<CatalogItem[]>([]);
  const [selectedMediaID, setSelectedMediaID] = useState("");
  const [playbackStatus, setPlaybackStatus] = useState("请先选择节点并建立基础连接。");
  const [transfer, setTransfer] = useState<TransferUpdate | null>(null);
  const [sshTunnel, setSSHTunnel] = useState<SSHTunnelInfo | null>(null);
  const [sshTerminal, setSSHTerminal] = useState<SSHTerminalState | null>(null);
  const lastSyncedUploadID = useRef("");
  const syncingUploadID = useRef("");

  useEffect(() => {
    if (!token) {
      return;
    }

    setLoadingNodes(true);
    setError("");
    nodes()
      .then(setItems)
      .catch((err) => setError(formatError(err)))
      .finally(() => setLoadingNodes(false));
  }, [token]);

  useEffect(() => onTransferUpdate((update) => setTransfer((current) => mergeTransferUpdate(current, update))), []);
  useEffect(() => onSSHTunnelUpdate(setSSHTunnel), []);
  useEffect(() => onSSHTerminalState(setSSHTerminal), []);
  useEffect(() => {
    savedCredentials().then(setSavedLogin).catch((err) => setError(formatError(err)));
  }, []);

  useEffect(() => {
    if (transfer == null || transfer.direction !== "upload" || transfer.state !== "completed") {
      return;
    }
    if (
      connectResult == null ||
      lastSyncedUploadID.current === transfer.id ||
      syncingUploadID.current === transfer.id
    ) {
      return;
    }

    let cancelled = false;
    const completedUpload = transfer;
    syncingUploadID.current = completedUpload.id;

    async function syncUploadedCatalog() {
      try {
        const catalog = await refreshCatalogWithRetry();
        if (cancelled) {
          return;
        }
        lastSyncedUploadID.current = completedUpload.id;
        setMediaItems(catalog);
        setSelectedMediaID((current) => (catalog.some((item) => item.media_id === current) ? current : ""));
        setPlaybackStatus(
          catalog.length === 0 ? "上传完成，但当前节点目录仍为空。" : "上传完成，目录已刷新，可继续选择或下载媒体。",
        );
      } catch (err) {
        if (!cancelled) {
          setError(formatError(err));
        }
      } finally {
        if (!cancelled && syncingUploadID.current === completedUpload.id) {
          syncingUploadID.current = "";
        }
      }
    }

    syncUploadedCatalog();
    return () => {
      cancelled = true;
      if (syncingUploadID.current === completedUpload.id) {
        syncingUploadID.current = "";
      }
    };
  }, [connectResult, transfer]);

  const statusText = useMemo(() => {
    if (connectResult == null) {
      return "尚未发起节点连接";
    }
    return `${connectResult.node_id}：${formatConnectionState(connectResult.status)}；${connectResult.message}`;
  }, [connectResult]);

  const selectedMedia = useMemo(
    () => mediaItems.find((item) => item.media_id === selectedMediaID) ?? null,
    [mediaItems, selectedMediaID],
  );
  const transferActive = transfer != null && !isTransferTerminal(transfer.state);

  async function handleLogin(username: string, password: string, remember: boolean) {
    setSubmitting(true);
    setError("");
    setConnectResult(null);
    setActiveNode(null);
    setMediaItems([]);
    setSelectedMediaID("");
    setPlaybackStatus("请先选择节点并建立基础连接。");
    setTransfer(null);
    setSSHTunnel(null);
    setSSHTerminal(null);
    lastSyncedUploadID.current = "";
    syncingUploadID.current = "";
    try {
      const result = await login(username, password, remember);
      setToken(result.token);
      setAccountName(username);
      setSavedLogin(remember ? { username, password, remember: true } : { username: "", password: "", remember: false });
    } catch (err) {
      setError(formatError(err));
      setToken("");
      setAccountName("");
      setItems([]);
      setActiveNode(null);
      setMediaItems([]);
    } finally {
      setSubmitting(false);
    }
  }

  async function handleConnect(nodeId: string) {
    setError("");
    setConnectResult(null);
    setMediaItems([]);
    setSelectedMediaID("");
    setPlaybackStatus("正在建立真实基础连接并拉取目录...");
    setTransfer(null);
    setSSHTunnel(null);
    setSSHTerminal(null);
    lastSyncedUploadID.current = "";
    syncingUploadID.current = "";
    try {
      const result = await connectNode(nodeId);
      const nextNode = items.find((item) => item.id === nodeId) ?? null;
      const nextMediaItems = result.catalog_items;
      setConnectResult(result);
      setActiveNode(nextNode);
      setMediaItems(nextMediaItems);
      setSelectedMediaID("");
      setPlaybackStatus(
        nextMediaItems.length === 0
          ? "真实目录已返回，但当前节点没有可播放媒体。"
          : "真实目录已就绪，请选择媒体进入下一步播放链路。",
      );
    } catch (err) {
      setError(formatError(err));
    }
  }

  function handlePlay(mediaID: string) {
    const item = mediaItems.find((entry) => entry.media_id === mediaID);
    if (!item) {
      return;
    }

    setSelectedMediaID(mediaID);
    setPlaybackStatus(
      item.playable
        ? `已选择 ${item.name}，真实目录已就绪，可进入下一步播放链路。`
        : `${item.name} 当前不可播放，请检查节点端转码或传输能力。`,
    );
  }

  async function handleUpload() {
    if (connectResult == null || transferActive) {
      return;
    }

    setError("");
    try {
      const result = await uploadFile();
      setTransfer((current) => mergeTransferUpdate(current, result));
    } catch (err) {
      if (!isDialogCancelled(err)) {
        setError(formatError(err));
      }
    }
  }

  async function handleDownload(item: CatalogItem) {
    if (transferActive) {
      return;
    }

    setError("");
    try {
      const result = await downloadFile(item.path, item.name);
      setTransfer((current) => mergeTransferUpdate(current, result));
    } catch (err) {
      if (!isDialogCancelled(err)) {
        setError(formatError(err));
      }
    }
  }

  async function handleCancelTransfer(id: string) {
    if (!id) {
      return;
    }

    setError("");
    try {
      await cancelTransfer(id);
    } catch (err) {
      setError(formatError(err));
    }
  }

  async function handleStartSSHTunnel(username: string) {
    setError("");
    try {
      setSSHTunnel(await startSSHTunnel(username));
    } catch (err) {
      setError(formatError(err));
    }
  }

  async function handleStopSSHTunnel() {
    setError("");
    try {
      await stopSSHTunnel();
    } catch (err) {
      setError(formatError(err));
    }
  }

  async function handleStartSSHTerminal(username: string, cols: number, rows: number) {
    setError("");
    try {
      setSSHTerminal(await startSSHTerminal(username, cols, rows));
    } catch (err) {
      setError(formatError(err));
    }
  }

  async function handleStopSSHTerminal() {
    setError("");
    try {
      await stopSSHTerminal();
    } catch (err) {
      setError(formatError(err));
    }
  }

  function handleSSHTerminalInput(data: string) {
    if (sshTerminal?.state !== "running") {
      return;
    }
    void writeSSHTerminal(data).catch((err) => setError(formatError(err)));
  }

  function handleSSHTerminalResize(cols: number, rows: number) {
    if (sshTerminal?.state !== "running") {
      return;
    }
    void resizeSSHTerminal(cols, rows).catch((err) => setError(formatError(err)));
  }

  if (!token) {
    return (
      <main className="login-shell">
        <section className="login-brand-panel">
          <div className="brand-lockup">
            <span className="brand-mark"><span /><span /><span /></span>
            <strong>P2PeeR</strong>
          </div>
          <div className="login-promise">
            <span className="section-kicker">Your network. Your rules.</span>
            <h1>让每一台设备，<br />都像在身边。</h1>
            <p>不开放家庭端口，不把文件交给第三方。通过端到端 P2P 通道访问你的设备、文件和终端。</p>
          </div>
          <div className="promise-grid">
            <div><Icon name="shield" /><strong>私有</strong><span>端到端数据通道</span></div>
            <div><Icon name="activity" /><strong>直接</strong><span>优先建立点对点连接</span></div>
            <div><Icon name="terminal" /><strong>完整</strong><span>文件与 SSH 工作流</span></div>
          </div>
          <small className="build-label">P2PeeR Desktop · secure preview</small>
        </section>
        <section className="login-form-panel">
          <LoginForm onSubmit={handleLogin} submitting={submitting} {...savedLogin} />
          {error ? <p className="error error-card">{error}</p> : null}
        </section>
      </main>
    );
  }

  const connected = connectResult?.status === "catalog_ready";
  const onlineNodes = items.filter((node) => node.status === "online").length;

  return (
    <main className="app-shell">
      <aside className="sidebar">
        <div className="brand-lockup brand-lockup-compact">
          <span className="brand-mark"><span /><span /><span /></span>
          <strong>P2PeeR</strong>
        </div>
        <nav className="side-nav">
          <a className="active" href="#overview"><Icon name="grid" /><span>概览</span></a>
          <a href="#nodes"><Icon name="server" /><span>设备</span></a>
          <a href="#terminal"><Icon name="terminal" /><span>终端</span></a>
          <a href="#files"><Icon name="files" /><span>文件</span></a>
        </nav>
        <div className="sidebar-spacer" />
        <div className="security-note">
          <Icon name="shield" />
          <div><strong>端到端通道</strong><span>家庭端口未公开</span></div>
        </div>
        <div className="account-chip">
          <span>{accountName.slice(0, 1).toUpperCase() || "P"}</span>
          <div><strong>{accountName || "P2PeeR 用户"}</strong><small>安全会话已建立</small></div>
        </div>
      </aside>

      <section className="dashboard">
        <header className="topbar">
          <div>
            <span className="section-kicker">Control center</span>
            <h1>设备控制中心</h1>
          </div>
          <div className={`connection-pill${connected ? " connection-pill-online" : ""}`}>
            <span />{connected ? "P2P 已连接" : "等待节点连接"}
          </div>
        </header>

        <div className="dashboard-scroll">
          {error ? <p className="error error-card">{error}</p> : null}

          <section className="overview-grid" id="overview">
            <article className="hero-card">
              <div>
                <span className="section-kicker">Private mesh</span>
                <h2>{activeNode ? `已连接 ${activeNode.name}` : "连接你的家庭节点"}</h2>
                <p>{statusText}</p>
              </div>
              <div className="mesh-visual" aria-hidden="true">
                <span className="mesh-node mesh-node-local" />
                <span className="mesh-line" />
                <span className={`mesh-pulse${connected ? " is-online" : ""}`} />
                <span className="mesh-line" />
                <span className="mesh-node mesh-node-remote" />
              </div>
            </article>
            <article className="metric-card"><Icon name="server" /><div><strong>{onlineNodes}</strong><span>在线设备</span></div></article>
            <article className="metric-card"><Icon name="files" /><div><strong>{mediaItems.length}</strong><span>共享文件</span></div></article>
            <article className="metric-card"><Icon name="activity" /><div><strong>{connected ? "Direct" : "Idle"}</strong><span>传输路径</span></div></article>
          </section>

          <div className="dashboard-grid">
            <div className="dashboard-column">
              <section className="surface-card" id="nodes">
                <div className="section-heading">
                  <div><span className="section-kicker">Devices</span><h2>可用设备</h2></div>
                  <span className="quiet-badge">{items.length} 台</span>
                </div>
                <NodeList
                  nodes={items}
                  loading={loadingNodes}
                  onConnect={handleConnect}
                  activeNodeID={activeNode?.id ?? null}
                  connectionState={connectResult?.status ?? null}
                />
              </section>
              <TransferPane
                connected={connected}
                onCancel={handleCancelTransfer}
                onUpload={handleUpload}
                transfer={transfer}
              />
            </div>

            <div id="terminal">
              <SSHTunnelPane
                connected={connected}
                onStart={handleStartSSHTunnel}
                onStartTerminal={handleStartSSHTerminal}
                onStop={handleStopSSHTunnel}
                onStopTerminal={handleStopSSHTerminal}
                onTerminalInput={handleSSHTerminalInput}
                onTerminalResize={handleSSHTerminalResize}
                terminalState={sshTerminal}
                tunnel={sshTunnel}
              />
            </div>
          </div>

          <section className="surface-card files-section" id="files">
            <div className="section-heading">
              <div><span className="section-kicker">Shared folder</span><h2>共享目录</h2></div>
              <span className="quiet-badge">{activeNode?.name ?? "未选择设备"}</span>
            </div>
            <div className="media-grid">
              <MediaList
                items={mediaItems}
                onDownload={handleDownload}
                onPlay={handlePlay}
                selectedID={selectedMediaID}
                transferActive={transferActive}
              />
              <PlayerPane
                item={selectedMedia}
                node={activeNode}
                statusText={playbackStatus}
                connectionState={connectResult?.status ?? null}
              />
            </div>
          </section>
        </div>
      </section>
    </main>
  );
}

async function refreshCatalogWithRetry(): Promise<CatalogItem[]> {
  const maxAttempts = 3;
  let lastError: unknown;
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    try {
      return await refreshCatalog();
    } catch (err) {
      lastError = err;
      if (attempt < maxAttempts) {
        await delay(500 * attempt);
      }
    }
  }
  throw lastError;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}
