import { type CatalogItem } from "../lib/api";
import { Icon } from "./Icon";

type MediaListProps = {
  items: CatalogItem[];
  selectedID: string;
  onPlay: (id: string) => void;
  onDownload: (item: CatalogItem) => void;
  transferActive: boolean;
};

function deliveryLabel(item: CatalogItem): string {
  if (item.kind === "file") {
    return "DataChannel 下载";
  }
  return item.playback_profile.preferred_delivery === "relay" ? "受限 Relay" : "直连优先";
}

function formatDuration(durationSec: number): string {
  if (durationSec <= 0) {
    return "时长待探测";
  }

  const minutes = Math.floor(durationSec / 60)
    .toString()
    .padStart(2, "0");
  const seconds = (durationSec % 60).toString().padStart(2, "0");
  return `${minutes}:${seconds}`;
}

export function MediaList({ items, selectedID, onPlay, onDownload, transferActive }: MediaListProps) {
  if (items.length === 0) {
    return <p className="muted">已连接节点，但共享目录中还没有可下载文件。</p>;
  }

  return (
    <div className="media-list">
      {items.map((item) => {
        const selected = item.media_id === selectedID;

        return (
          <article className={`media-card${selected ? " media-card-active" : ""}`} key={item.media_id}>
            <div className="media-type-icon"><Icon name={item.kind === "audio" ? "activity" : item.kind === "file" ? "files" : "play"} /></div>
            <div className="media-card-body">
              <h3>{item.name}</h3>
              <p>{item.kind === "file" ? `${item.container || "file"} · ${deliveryLabel(item)}` : `${formatDuration(item.duration_sec)} · ${item.playback_profile.estimated_bitrate_kbps} kbps · ${deliveryLabel(item)}`}</p>
              <span className="file-format">{item.container || "file"}</span>
            </div>
            <div className="media-actions">
              <button
                className="icon-button"
                disabled={transferActive || !item.path}
                onClick={() => onDownload(item)}
                title="下载文件"
                type="button"
              >
                <Icon name="download" />
              </button>
              <button
                className="icon-button"
                disabled={!item.playable}
                onClick={() => onPlay(item.media_id)}
                title={selected ? "已选择" : "选择媒体"}
                type="button"
              >
                <Icon name="play" />
              </button>
            </div>
          </article>
        );
      })}
    </div>
  );
}
