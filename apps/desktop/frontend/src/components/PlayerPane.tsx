import { type CatalogItem, type ConnectionState, type Node } from "../lib/api";

type PlayerPaneProps = {
  node: Node | null;
  item: CatalogItem | null;
  statusText: string;
  connectionState: ConnectionState | null;
};

function deliveryLabel(item: CatalogItem): string {
  return item.playback_profile.preferred_delivery === "relay" ? "受限 Relay" : "直连";
}

export function PlayerPane({ node, item, statusText, connectionState }: PlayerPaneProps) {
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
        <div className="player-placeholder">
          {connectionState === "catalog_ready" ? "真实目录已就绪，可进入下一步播放链路。" : "请选择媒体开始播放。"}
        </div>
      </div>
    );
  }

  return (
    <div className="player-pane">
      <div>
        <p className="eyebrow">Player</p>
        <h2>{item.name}</h2>
        <p className="muted">
          {node.name} / {deliveryLabel(item)} / {item.playback_profile.estimated_bitrate_kbps} kbps
        </p>
      </div>

      <div className="player-placeholder">真实目录已就绪，可进入下一步播放链路。</div>

      <div className="status-box">
        <strong>播放状态</strong>
        <p>{statusText}</p>
      </div>
    </div>
  );
}
