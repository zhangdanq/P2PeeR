import { isTransferTerminal, type TransferUpdate } from "../lib/api";
import { Icon } from "./Icon";

type TransferPaneProps = {
  connected: boolean;
  transfer: TransferUpdate | null;
  onUpload: () => void;
  onCancel: (id: string) => void;
};

const MEBIBYTE = 1024 * 1024;

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return "0 B";
  }
  if (bytes < 1024) {
    return `${Math.round(bytes)} B`;
  }
  if (bytes < MEBIBYTE) {
    return `${(bytes / 1024).toFixed(1)} KiB`;
  }
  if (bytes < MEBIBYTE * 1024) {
    return `${(bytes / MEBIBYTE).toFixed(1)} MiB`;
  }
  return `${(bytes / (MEBIBYTE * 1024)).toFixed(1)} GiB`;
}

function formatSpeed(speedBps: number): string {
  if (!Number.isFinite(speedBps) || speedBps <= 0) {
    return "0 B/s";
  }
  if (speedBps < MEBIBYTE) {
    return `${Math.round(speedBps)} B/s`;
  }
  return `${(speedBps / MEBIBYTE).toFixed(2)} MiB/s`;
}

function formatDirection(direction: TransferUpdate["direction"]): string {
  return direction === "upload" ? "上传" : "下载";
}

function formatState(state: TransferUpdate["state"]): string {
  const labels: Record<TransferUpdate["state"], string> = {
    opening: "打开中",
    transferring: "传输中",
    verifying: "校验中",
    committing: "提交中",
    completed: "已完成",
    failed: "失败",
    cancelled: "已取消",
  };
  return labels[state];
}

function renderHint(connected: boolean, transfer: TransferUpdate | null): string {
  if (!connected) {
    return "请先完成节点连接，再发起上传或下载。";
  }
  if (!transfer) {
    return "当前没有活动传输，目录就绪后可上传文件。";
  }
  if (transfer.error) {
    return transfer.error;
  }
  if (transfer.state === "completed") {
    return "传输已完成，可以继续发起新的任务。";
  }
  if (transfer.state === "cancelled") {
    return "传输已取消，基础连接仍保持可用。";
  }
  if (transfer.state === "failed") {
    return "传输失败，请检查节点状态后重试。";
  }
  return "基础连接保持可用，任务完成后会自动释放传输槽位。";
}

export function TransferPane({ connected, transfer, onUpload, onCancel }: TransferPaneProps) {
  const active = transfer != null && !isTransferTerminal(transfer.state);
  const progressValue = transfer ? Math.max(0, Math.min(transfer.progress, 100)) : 0;
  const bytesTotal = transfer?.bytes_total ?? 0;
  const bytesDone = transfer?.bytes_done ?? 0;

  return (
    <section className="transfer-pane">
      <div className="transfer-header">
        <div>
          <span className="section-kicker">Transfer</span>
          <strong>文件传输</strong>
          <p className="muted">
            {transfer ? `${formatDirection(transfer.direction)} · ${formatState(transfer.state)}` : "等待任务"}
          </p>
        </div>
        <button className="primary-button" disabled={!connected || active} onClick={onUpload} type="button">
          <Icon name="upload" /> {active ? "传输进行中" : "上传文件"}
        </button>
      </div>

      <div className="transfer-progress">
        <div className="transfer-meta">
          <strong>{transfer?.name ?? "暂无文件"}</strong>
          <span>{transfer ? `${progressValue.toFixed(1)}%` : "0.0%"}</span>
        </div>
        <progress max={100} value={progressValue} />
      </div>

      <div className="transfer-stats">
        <span>{`${formatBytes(bytesDone)} / ${formatBytes(bytesTotal)}`}</span>
        <span>{transfer ? formatSpeed(transfer.speed_bps) : "0 B/s"}</span>
      </div>

      <p className={transfer?.state === "failed" ? "error transfer-message" : "muted transfer-message"}>
        {renderHint(connected, transfer)}
      </p>

      {transfer?.state === "completed" && transfer.direction === "upload" && transfer.saved_path ? (
        <p className="transfer-saved-path">家庭节点保存路径：<code>{transfer.saved_path}</code></p>
      ) : null}

      {active && transfer ? (
        <button className="secondary-button" onClick={() => onCancel(transfer.id)} type="button">
          取消传输
        </button>
      ) : null}
    </section>
  );
}
