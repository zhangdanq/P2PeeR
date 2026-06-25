import { useEffect, useMemo, useState } from "react";

import { LoginForm } from "./components/LoginForm";
import { NodeList } from "./components/NodeList";
import { connectNode, login, nodes, type ConnectResult, type Node } from "./lib/api";

function formatError(error: unknown): string {
  if (error instanceof Error) {
    return error.message;
  }
  return "发生未知错误";
}

export default function App() {
  const [token, setToken] = useState("");
  const [items, setItems] = useState<Node[]>([]);
  const [loadingNodes, setLoadingNodes] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [connectResult, setConnectResult] = useState<ConnectResult | null>(null);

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

  async function handleLogin(username: string, password: string) {
    setSubmitting(true);
    setError("");
    setConnectResult(null);
    try {
      const result = await login(username, password);
      setToken(result.token);
    } catch (err) {
      setError(formatError(err));
      setToken("");
      setItems([]);
    } finally {
      setSubmitting(false);
    }
  }

  async function handleConnect(nodeId: string) {
    setError("");
    try {
      const result = await connectNode(nodeId);
      setConnectResult(result);
    } catch (err) {
      setError(formatError(err));
    }
  }

  return (
    <main className="shell">
      <section className="panel">
        <header className="panel-header">
          <div>
            <p className="eyebrow">Desktop MVP</p>
            <h1>P2PeeR</h1>
          </div>
          <p className="subtitle">登录控制面，查看节点列表，并在选中节点时触发基础建链占位调用。</p>
        </header>

        {!token ? (
          <LoginForm onSubmit={handleLogin} submitting={submitting} />
        ) : (
          <div className="content">
            <div className="summary">
              <span className="tag">已登录</span>
              <code>{token}</code>
            </div>
            <NodeList nodes={items} loading={loadingNodes} onConnect={handleConnect} />
            <div className="status-box">
              <strong>连接状态</strong>
              <p>{statusText}</p>
            </div>
          </div>
        )}

        {error ? <p className="error">{error}</p> : null}
      </section>
    </main>
  );
}
