import { type CatalogItem } from "../lib/api";

type MediaListProps = {
  items: CatalogItem[];
  selectedID: string;
  onPlay: (id: string) => void;
};

function deliveryLabel(item: CatalogItem): string {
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

export function MediaList({ items, selectedID, onPlay }: MediaListProps) {
  if (items.length === 0) {
    return <p className="muted">已连接节点，但还没有可展示的媒体目录。</p>;
  }

  return (
    <div className="media-list">
      {items.map((item) => {
        const selected = item.media_id === selectedID;

        return (
          <article className={`media-card${selected ? " media-card-active" : ""}`} key={item.media_id}>
            <div>
              <div className="summary">
                <span className="tag">{item.kind === "audio" ? "音频" : "视频"}</span>
                <span className="tag">{deliveryLabel(item)}</span>
                <span className="tag">{item.container || "unknown"}</span>
              </div>
              <h3>{item.name}</h3>
              <p>
                {formatDuration(item.duration_sec)} / {item.playback_profile.estimated_bitrate_kbps} kbps
              </p>
            </div>
            <button
              className="secondary-button"
              disabled={!item.playable}
              onClick={() => onPlay(item.media_id)}
              type="button"
            >
              {!item.playable ? "当前不可播放" : selected ? "重新选择" : "选择媒体"}
            </button>
          </article>
        );
      })}
    </div>
  );
}
