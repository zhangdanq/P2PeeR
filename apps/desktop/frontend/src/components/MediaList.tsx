import { type MediaItem } from "../lib/api";

type MediaListProps = {
  items: MediaItem[];
  selectedID: string;
  onPlay: (id: string) => void;
};

function deliveryLabel(delivery: MediaItem["delivery"]): string {
  return delivery === "relay" ? "受限 Relay" : "直连优先";
}

export function MediaList({ items, selectedID, onPlay }: MediaListProps) {
  if (items.length === 0) {
    return <p className="muted">已连接节点，但还没有可展示的媒体目录。</p>;
  }

  return (
    <div className="media-list">
      {items.map((item) => {
        const selected = item.id === selectedID;

        return (
          <article className={`media-card${selected ? " media-card-active" : ""}`} key={item.id}>
            <div>
              <div className="summary">
                <span className="tag">{item.kind === "audio" ? "音频" : "视频"}</span>
                <span className="tag">{deliveryLabel(item.delivery)}</span>
              </div>
              <h3>{item.name}</h3>
              <p>
                {item.durationLabel} / {item.bitrateKbps} kbps
              </p>
            </div>
            <button className="secondary-button" onClick={() => onPlay(item.id)} type="button">
              {selected ? "重新加载" : "播放"}
            </button>
          </article>
        );
      })}
    </div>
  );
}
