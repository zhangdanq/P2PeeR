import { type ConnectionState, type Node } from "../lib/api";
import { Icon } from "./Icon";

type NodeListProps = {
  nodes: Node[];
  loading: boolean;
  onConnect: (nodeId: string) => Promise<void>;
  activeNodeID: string | null;
  connectionState: ConnectionState | null;
};

function connectionLabel(state: ConnectionState | null): string {
  if (state == null) {
    return "未连接";
  }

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

export function NodeList({ nodes, loading, onConnect, activeNodeID, connectionState }: NodeListProps) {
  if (loading) {
    return <p className="muted">正在加载节点列表...</p>;
  }

  if (nodes.length === 0) {
    return <p className="muted">暂无可用节点</p>;
  }

  return (
    <div className="node-list">
      {nodes.map((node) => (
        <article className={`node-card${node.id === activeNodeID ? " node-card-active" : ""}`} key={node.id}>
          <div className="node-icon"><Icon name="server" size={21} /></div>
          <div className="node-card-body">
            <div className="node-title-row">
              <h3>{node.name}</h3>
              <span className={`status-dot${node.status === "online" ? " status-dot-online" : ""}`} />
            </div>
            <code>{node.id}</code>
            <p>{node.runtime || "unknown"} · {node.status === "online" ? "在线" : "离线"}</p>
            <small>{node.id === activeNodeID ? connectionLabel(connectionState) : "等待连接"}</small>
          </div>
          <button className="icon-button" onClick={() => void onConnect(node.id)} title="连接节点">
            <Icon name={node.id === activeNodeID ? "activity" : "arrow"} />
          </button>
        </article>
      ))}
    </div>
  );
}
