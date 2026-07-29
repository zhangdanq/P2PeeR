import { FormEvent, useEffect, useState } from "react";

import { Icon } from "./Icon";

type LoginFormProps = {
  onSubmit: (username: string, password: string, remember: boolean) => Promise<void>;
  submitting: boolean;
  username: string;
  password: string;
  remember: boolean;
};

export function LoginForm({ onSubmit, submitting, username: initialUsername, password: initialPassword, remember: initialRemember }: LoginFormProps) {
  const [username, setUsername] = useState(initialUsername);
  const [password, setPassword] = useState(initialPassword);
  const [remember, setRemember] = useState(initialRemember);

  useEffect(() => setUsername(initialUsername), [initialUsername]);
  useEffect(() => setPassword(initialPassword), [initialPassword]);
  useEffect(() => setRemember(initialRemember), [initialRemember]);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    await onSubmit(username, password, remember);
  }

  return (
    <form className="login-form" onSubmit={handleSubmit}>
      <div className="login-form-heading">
        <span className="section-kicker">Private access</span>
        <h2>连接你的私有网络</h2>
        <p>登录控制面后，设备之间的数据仍通过端到端 P2P 通道传输。</p>
      </div>
      <label className="field">
        <span>账号</span>
        <input autoComplete="username" value={username} onChange={(event) => setUsername(event.target.value)} />
      </label>
      <label className="field">
        <span>密码</span>
        <input
          autoComplete="current-password"
          type="password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
        />
      </label>
      <label className="remember-login">
        <input type="checkbox" checked={remember} onChange={(event) => setRemember(event.target.checked)} />
        <span>记住密码（保存在此 Mac 的钥匙串中）</span>
      </label>
      <button className="primary-button login-submit" type="submit" disabled={submitting}>
        <span>{submitting ? "正在建立安全会话" : "进入 P2PeeR"}</span>
        <Icon name="arrow" />
      </button>
      <p className="login-footnote"><Icon name="shield" size={15} /> 凭据仅用于控制面认证</p>
    </form>
  );
}
