import { type MediaItem, type Node } from "../lib/api";

type PlayerPaneProps = {
  node: Node | null;
  item: MediaItem | null;
  streamUrl: string | null;
  statusText: string;
};

function deliveryLabel(item: MediaItem): string {
  return item.delivery === "relay" ? "受限 Relay" : "直连";
}

export function PlayerPane({ node, item, streamUrl, statusText }: PlayerPaneProps) {
  if (!node) {
    return <div className="player-placeholder">请选择节点并建立基础连接后再播放媒体。</div>;
  }

  if (!item) {
    return (
      <div className="player-pane">
        <div>
          <p className="eyebrow">Player</p>
          <h2>等待播放子会话</h2>
          <p className="muted">当前节点：{node.name}</p>
        </div>
        <div className="player-placeholder">请选择媒体开始播放。</div>
      </div>
    );
  }

  return (
    <div className="player-pane">
      <div>
        <p className="eyebrow">Player</p>
        <h2>{item.name}</h2>
        <p className="muted">
          {node.name} / {deliveryLabel(item)} / {item.bitrateKbps} kbps
        </p>
      </div>

      {streamUrl ? (
        <video className="player-video" controls autoPlay src={streamUrl} />
      ) : (
        <div className="player-placeholder">已创建播放子会话，等待家庭节点返回可播放流地址。</div>
      )}

      <div className="status-box">
        <strong>播放状态</strong>
        <p>{statusText}</p>
      </div>
    </div>
  );
}
