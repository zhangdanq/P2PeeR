import { type ConnectionState, type Node } from "../lib/api";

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
        <article className="node-card" key={node.id}>
          <div>
            <h2>{node.name}</h2>
            <p>{node.id}</p>
            <p>
              {node.runtime || "unknown"} / {node.status || "unknown"}
            </p>
            <p>{node.id === activeNodeID ? `当前会话：${connectionLabel(connectionState)}` : "当前会话：未连接"}</p>
          </div>
          <button className="secondary-button" onClick={() => void onConnect(node.id)}>
            {node.id === activeNodeID ? "重新连接" : "连接节点"}
          </button>
        </article>
      ))}
    </div>
  );
}
