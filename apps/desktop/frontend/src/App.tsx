import { useEffect, useMemo, useState } from "react";

import { LoginForm } from "./components/LoginForm";
import { MediaList } from "./components/MediaList";
import { NodeList } from "./components/NodeList";
import { PlayerPane } from "./components/PlayerPane";
import { connectNode, login, nodes, type CatalogItem, type ConnectResult, type ConnectionState, type Node } from "./lib/api";

function formatError(error: unknown): string {
  if (error instanceof Error) {
    return error.message;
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

export default function App() {
  const [token, setToken] = useState("");
  const [items, setItems] = useState<Node[]>([]);
  const [loadingNodes, setLoadingNodes] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [connectResult, setConnectResult] = useState<ConnectResult | null>(null);
  const [activeNode, setActiveNode] = useState<Node | null>(null);
  const [mediaItems, setMediaItems] = useState<CatalogItem[]>([]);
  const [selectedMediaID, setSelectedMediaID] = useState("");
  const [playbackStatus, setPlaybackStatus] = useState("请先选择节点并建立基础连接。");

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

  async function handleLogin(username: string, password: string) {
    setSubmitting(true);
    setError("");
    setConnectResult(null);
    setActiveNode(null);
    setMediaItems([]);
    setSelectedMediaID("");
    setPlaybackStatus("请先选择节点并建立基础连接。");
    try {
      const result = await login(username, password);
      setToken(result.token);
    } catch (err) {
      setError(formatError(err));
      setToken("");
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

  return (
    <main className="shell">
      <section className="panel">
        <header className="panel-header">
          <div>
            <p className="eyebrow">Desktop MVP</p>
            <h1>P2PeeR</h1>
          </div>
          <p className="subtitle">
            登录控制面，建立节点基础连接，再在已连接节点上发起媒体浏览与播放子会话。
          </p>
        </header>

        {!token ? (
          <LoginForm onSubmit={handleLogin} submitting={submitting} />
        ) : (
          <div className="content">
            <div className="summary">
              <span className="tag">已登录</span>
              <code>{token}</code>
            </div>
            <div className="workspace">
              <div className="content">
                <NodeList
                  nodes={items}
                  loading={loadingNodes}
                  onConnect={handleConnect}
                  activeNodeID={activeNode?.id ?? null}
                  connectionState={connectResult?.status ?? null}
                />
                <div className="status-box">
                  <strong>连接状态</strong>
                  <p>{statusText}</p>
                </div>
              </div>

              <div className="media-grid">
                <section className="content">
                  <div className="status-box">
                    <strong>媒体目录</strong>
                    <p>{activeNode ? `当前节点：${activeNode.name}` : "请先连接一个家庭节点"}</p>
                  </div>
                  <MediaList items={mediaItems} onPlay={handlePlay} selectedID={selectedMediaID} />
                </section>

                <PlayerPane
                  item={selectedMedia}
                  node={activeNode}
                  statusText={playbackStatus}
                  connectionState={connectResult?.status ?? null}
                />
              </div>
            </div>
          </div>
        )}

        {error ? <p className="error">{error}</p> : null}
      </section>
    </main>
  );
}
