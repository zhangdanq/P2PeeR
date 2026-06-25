import { useEffect, useMemo, useState } from "react";

import { LoginForm } from "./components/LoginForm";
import { MediaList } from "./components/MediaList";
import { NodeList } from "./components/NodeList";
import { PlayerPane } from "./components/PlayerPane";
import { connectNode, login, nodes, type ConnectResult, type MediaItem, type Node } from "./lib/api";

function formatError(error: unknown): string {
  if (error instanceof Error) {
    return error.message;
  }
  return "发生未知错误";
}

function buildMediaItems(node: Node): MediaItem[] {
  return [
    {
      id: `${node.id}-intro`,
      name: `${node.name} 节点介绍片`,
      kind: "video",
      durationLabel: "02:14",
      delivery: "direct",
      bitrateKbps: 768,
      streamUrl: null,
    },
    {
      id: `${node.id}-preview`,
      name: `${node.name} 低码率预览`,
      kind: "video",
      durationLabel: "00:45",
      delivery: "relay",
      bitrateKbps: 384,
      streamUrl: null,
    },
    {
      id: `${node.id}-audio`,
      name: `${node.name} 背景音乐采样`,
      kind: "audio",
      durationLabel: "03:08",
      delivery: "direct",
      bitrateKbps: 256,
      streamUrl: null,
    },
  ];
}

export default function App() {
  const [token, setToken] = useState("");
  const [items, setItems] = useState<Node[]>([]);
  const [loadingNodes, setLoadingNodes] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [connectResult, setConnectResult] = useState<ConnectResult | null>(null);
  const [activeNode, setActiveNode] = useState<Node | null>(null);
  const [mediaItems, setMediaItems] = useState<MediaItem[]>([]);
  const [selectedMediaID, setSelectedMediaID] = useState("");
  const [streamUrl, setStreamUrl] = useState<string | null>(null);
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
    return `${connectResult.node_id}：${connectResult.message}`;
  }, [connectResult]);

  const selectedMedia = useMemo(
    () => mediaItems.find((item) => item.id === selectedMediaID) ?? null,
    [mediaItems, selectedMediaID],
  );

  async function handleLogin(username: string, password: string) {
    setSubmitting(true);
    setError("");
    setConnectResult(null);
    setActiveNode(null);
    setMediaItems([]);
    setSelectedMediaID("");
    setStreamUrl(null);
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
    try {
      const result = await connectNode(nodeId);
      const nextNode = items.find((item) => item.id === nodeId) ?? null;
      const nextMediaItems = nextNode ? buildMediaItems(nextNode) : [];
      setConnectResult(result);
      setActiveNode(nextNode);
      setMediaItems(nextMediaItems);
      setSelectedMediaID("");
      setStreamUrl(null);
      setPlaybackStatus(
        nextMediaItems.length === 0
          ? "基础连接已建立，但当前节点没有可展示的媒体目录。"
          : "基础连接已建立，请选择媒体创建播放子会话。",
      );
    } catch (err) {
      setError(formatError(err));
    }
  }

  function handlePlay(mediaID: string) {
    const item = mediaItems.find((entry) => entry.id === mediaID);
    if (!item) {
      return;
    }

    setSelectedMediaID(mediaID);
    setStreamUrl(item.streamUrl);
    setPlaybackStatus(
      item.delivery === "relay"
        ? `已为 ${item.name} 创建播放子会话，当前按受限 Relay 策略等待回源。`
        : `已为 ${item.name} 创建播放子会话，优先等待直连流地址。`,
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
                <NodeList nodes={items} loading={loadingNodes} onConnect={handleConnect} />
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
                  streamUrl={streamUrl}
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
