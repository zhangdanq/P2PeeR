import { type Node } from "../lib/api";

type NodeListProps = {
  nodes: Node[];
  loading: boolean;
  onConnect: (nodeId: string) => Promise<void>;
};

export function NodeList({ nodes, loading, onConnect }: NodeListProps) {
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
          </div>
          <button className="secondary-button" onClick={() => void onConnect(node.id)}>
            连接节点
          </button>
        </article>
      ))}
    </div>
  );
}
