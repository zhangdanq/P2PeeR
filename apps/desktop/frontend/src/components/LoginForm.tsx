import { FormEvent, useState } from "react";

type LoginFormProps = {
  onSubmit: (username: string, password: string) => Promise<void>;
  submitting: boolean;
};

export function LoginForm({ onSubmit, submitting }: LoginFormProps) {
  const [username, setUsername] = useState("alice");
  const [password, setPassword] = useState("passw0rd");

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    await onSubmit(username, password);
  }

  return (
    <form className="form" onSubmit={handleSubmit}>
      <label className="field">
        <span>用户名</span>
        <input value={username} onChange={(event) => setUsername(event.target.value)} />
      </label>
      <label className="field">
        <span>密码</span>
        <input
          type="password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
        />
      </label>
      <button className="primary-button" type="submit" disabled={submitting}>
        {submitting ? "登录中..." : "登录"}
      </button>
    </form>
  );
}
