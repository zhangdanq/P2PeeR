import { useEffect, useRef, useState } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";

import { onSSHTerminalData, type SSHTerminalState, type SSHTunnelInfo } from "../lib/api";

type SSHTunnelPaneProps = {
  connected: boolean;
  terminalState: SSHTerminalState | null;
  tunnel: SSHTunnelInfo | null;
  onStart: (username: string) => void;
  onStop: () => void;
  onStartTerminal: (username: string, cols: number, rows: number) => void;
  onStopTerminal: () => void;
  onTerminalInput: (data: string) => void;
  onTerminalResize: (cols: number, rows: number) => void;
};

const tunnelStateLabels: Record<SSHTunnelInfo["state"], string> = {
  listening: "等待本地 SSH 客户端",
  connecting: "正在连接家庭节点 SSH",
  connected: "SSH 已连接",
  stopped: "已停止",
  failed: "连接失败",
};

const terminalStateLabels: Record<SSHTerminalState["state"], string> = {
  starting: "终端启动中",
  running: "终端已连接",
  stopping: "终端关闭中",
  stopped: "终端已关闭",
  failed: "终端连接失败",
};

export function SSHTunnelPane({
  connected,
  terminalState,
  tunnel,
  onStart,
  onStop,
  onStartTerminal,
  onStopTerminal,
  onTerminalInput,
  onTerminalResize,
}: SSHTunnelPaneProps) {
  const [username, setUsername] = useState("z");
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const terminalContainerRef = useRef<HTMLDivElement | null>(null);
  const terminalRef = useRef<Terminal | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);
  const terminalInputRef = useRef(onTerminalInput);
  const terminalResizeRef = useRef(onTerminalResize);

  terminalInputRef.current = onTerminalInput;
  terminalResizeRef.current = onTerminalResize;

  const terminalActive =
    terminalState?.state === "starting" || terminalState?.state === "running" || terminalState?.state === "stopping";
  const tunnelActive = tunnel != null && tunnel.state !== "stopped" && tunnel.state !== "failed";
  const statusLabel = terminalState && terminalState.state !== "stopped"
    ? terminalStateLabels[terminalState.state]
    : tunnel
      ? tunnelStateLabels[tunnel.state]
      : "未启动";

  useEffect(() => {
    const container = terminalContainerRef.current;
    if (container == null) {
      return;
    }
    const terminal = new Terminal({
      allowProposedApi: false,
      cursorBlink: true,
      cursorStyle: "bar",
      fontFamily: '"SFMono-Regular", "Cascadia Code", Menlo, monospace',
      fontSize: 13,
      lineHeight: 1.25,
      scrollback: 5000,
      theme: {
        background: "#06100c",
        foreground: "#d7fbe3",
        cursor: "#4ade80",
        selectionBackground: "#16653499",
        black: "#07130e",
        brightBlack: "#587266",
        green: "#4ade80",
        brightGreen: "#86efac",
        cyan: "#2dd4bf",
        brightCyan: "#5eead4",
      },
    });
    const fitAddon = new FitAddon();
    terminal.loadAddon(fitAddon);
    terminal.open(container);
    terminal.writeln("\x1b[38;5;71mP2PeeR SSH 终端\x1b[0m");
    terminal.writeln("连接节点后点击“打开终端”。\r\n");
    terminalRef.current = terminal;
    fitAddonRef.current = fitAddon;

    const dataDisposable = terminal.onData((data) => terminalInputRef.current(data));
    const resizeObserver = new ResizeObserver(() => {
      try {
        fitAddon.fit();
        terminalResizeRef.current(terminal.cols, terminal.rows);
      } catch {
        // The webview may briefly report zero dimensions while its panel is mounting.
      }
    });
    resizeObserver.observe(container);
    fitAddon.fit();

    return () => {
      resizeObserver.disconnect();
      dataDisposable.dispose();
      terminal.dispose();
      terminalRef.current = null;
      fitAddonRef.current = null;
    };
  }, []);

  useEffect(() => onSSHTerminalData((data) => terminalRef.current?.write(data)), []);

  useEffect(() => {
    if (terminalState?.state === "failed" && terminalState.error) {
      terminalRef.current?.writeln(`\r\n\x1b[31m${terminalState.error}\x1b[0m`);
    }
  }, [terminalState]);

  function startEmbeddedTerminal() {
    const terminal = terminalRef.current;
    const fitAddon = fitAddonRef.current;
    if (terminal == null || fitAddon == null) {
      return;
    }
    fitAddon.fit();
    terminal.clear();
    terminal.writeln("\x1b[38;5;71m正在通过 P2P 通道连接 SSH...\x1b[0m\r\n");
    terminal.focus();
    onStartTerminal(username.trim(), terminal.cols, terminal.rows);
  }

  async function copyCommand() {
    if (!tunnel?.command) {
      return;
    }
    setCopyError("");
    try {
      await navigator.clipboard.writeText(tunnel.command);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      setCopied(false);
      setCopyError("复制失败，请手动选择命令。");
    }
  }

  return (
    <section className="ssh-pane">
      <div className="ssh-heading">
        <div>
          <p className="eyebrow">P2P SSH</p>
          <strong>远程终端</strong>
          <p className="muted">SSH 流量只经过已建立的 P2P 通道，不向公网暴露家庭 SSH 端口。</p>
        </div>
        <span className={`tag${terminalState?.state === "running" || tunnel?.state === "connected" ? " tag-online" : ""}`}>
          {statusLabel}
        </span>
      </div>

      <div className="ssh-controls">
        <label>
          SSH 用户名
          <input
            disabled={terminalActive || tunnelActive}
            onChange={(event) => setUsername(event.target.value)}
            placeholder="z"
            value={username}
          />
        </label>
        {terminalActive ? (
          <button className="secondary-button" disabled={terminalState?.state === "stopping"} onClick={onStopTerminal} type="button">
            关闭终端
          </button>
        ) : tunnelActive ? (
          <button className="secondary-button" onClick={onStop} type="button">
            停止外部隧道
          </button>
        ) : (
          <div className="ssh-actions">
            <button
              className="primary-button"
              disabled={!connected || username.trim() === ""}
              onClick={startEmbeddedTerminal}
              type="button"
            >
              打开终端
            </button>
            <button
              className="secondary-button"
              disabled={!connected || username.trim() === ""}
              onClick={() => onStart(username.trim())}
              type="button"
            >
              使用系统终端
            </button>
          </div>
        )}
      </div>

      <div className="ssh-terminal-shell" onClick={() => terminalRef.current?.focus()} role="presentation">
        <div className="ssh-terminal-toolbar">
          <span />
          <span />
          <span />
          <small>{tunnel?.host_alias ?? "p2peer-home"}</small>
        </div>
        <div className="ssh-terminal" ref={terminalContainerRef} />
      </div>

      {tunnelActive && !terminalActive && tunnel?.command ? (
        <div className="ssh-command">
          <code>{tunnel.command}</code>
          <button className="secondary-button" onClick={copyCommand} type="button">
            {copied ? "已复制" : "复制命令"}
          </button>
        </div>
      ) : null}

      {tunnel?.error ? <p className="error ssh-error">{tunnel.error}</p> : null}
      {terminalState?.error ? <p className="error ssh-error">{terminalState.error}</p> : null}
      {copyError ? <p className="error ssh-error">{copyError}</p> : null}
    </section>
  );
}
