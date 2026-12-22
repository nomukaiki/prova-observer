import { useEffect, useRef, useState, type ReactNode } from "react";
import { access, date, errorMessage } from "../api";
import { CopyField, DoneMark, SecretField, openModal } from "./ui";
import { ClientIcon } from "./ClientIcon";
import { roleChoices, type Permission } from "../roles";
import { copyText } from "../clipboard";

/**
 * "Add MCP client": one dialog in two panes. On the left the client (Claude, ChatGPT, the
 * coding agents and any other MCP client); on the right three numbered steps: add Prova to
 * the client, sign in (OAuth, so there is no token to copy; a named token for CI and
 * headless use instead), and check that it works while the dialog listens for the client's
 * first request.
 */

type Kind = "app" | "agent";

type Client = {
  id: string;
  name: string;
  /** One line under the name in the list. */
  hint: string;
  kind: Kind;
  /** The setup prompt's client ("" for any MCP client). */
  setup: string;
};

const clients: Client[] = [
  { id: "claude", name: "Claude", hint: "Add in one click", kind: "app", setup: "" },
  { id: "chatgpt", name: "ChatGPT", hint: "Paste one URL", kind: "app", setup: "" },
  { id: "claude-code", name: "Claude Code", hint: "Add with one command", kind: "agent", setup: "claude-code" },
  { id: "codex", name: "Codex", hint: "Add with one command", kind: "agent", setup: "codex" },
  { id: "cursor", name: "Cursor", hint: "Add in one click", kind: "agent", setup: "cursor" },
  { id: "copilot", name: "GitHub Copilot", hint: "Add to VS Code in one click", kind: "agent", setup: "copilot" },
  { id: "gemini", name: "Gemini CLI", hint: "Add with one command", kind: "agent", setup: "gemini-cli" },
  { id: "other", name: "Other agent", hint: "Any client with remote MCP", kind: "agent", setup: "" },
];

/** The MCP URL the Claude Code plugin uses unless its option is changed (pkg/setup). */
const pluginMcpUrl = "https://app.prova.observer/mcp";

const scopes = ["Read proofs", "Publish proofs", "Upload evidence"];

/** Links that open a client with Prova filled in. Each format is documented by the client:
 * claude.com/docs/connectors/building/directory-vs-custom (custom connector install link),
 * cursor.com/docs/context/mcp/install-links, code.visualstudio.com/api/extension-guides/ai/mcp. */
function claudeLink(mcpUrl: string) {
  return `https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=Prova&connectorUrl=${encodeURIComponent(mcpUrl)}`;
}
function cursorConfig(mcpUrl: string, token: boolean) {
  return token ? { url: mcpUrl, headers: { Authorization: "Bearer ${env:PROVA_TOKEN}" } } : { url: mcpUrl };
}
function cursorLink(mcpUrl: string, token: boolean) {
  return `cursor://anysphere.cursor-deeplink/mcp/install?name=prova&config=${encodeURIComponent(btoa(JSON.stringify(cursorConfig(mcpUrl, token))))}`;
}
function vscodeLink(mcpUrl: string) {
  return `vscode:mcp/install?${encodeURIComponent(JSON.stringify({ name: "prova", type: "http", url: mcpUrl }))}`;
}

/** Shell commands that add Prova to a coding agent, or "" when there are none to show. */
function commands(c: Client, mcpUrl: string, token: boolean): string {
  switch (c.id) {
    case "claude-code":
      if (token) return `claude mcp add --transport http --scope project prova ${mcpUrl} \\\n  --header 'Authorization: Bearer \${PROVA_TOKEN}'`;
      if (mcpUrl === pluginMcpUrl)
        return "claude plugin marketplace add nomukaiki/prova-observer\nclaude plugin install prova@prova\nclaude mcp login plugin:prova:prova";
      return `claude mcp add --transport http prova ${mcpUrl}\nclaude mcp login prova`;
    case "codex":
      return token ? `codex mcp add prova --url ${mcpUrl} --bearer-token-env-var PROVA_TOKEN` : `codex mcp add prova --url ${mcpUrl}\ncodex mcp login prova`;
    case "gemini":
      return token ? "" : `gemini mcp add --transport http prova ${mcpUrl}`;
    case "copilot":
      return token ? "" : `code --add-mcp '{"name":"prova","type":"http","url":"${mcpUrl}"}'`;
  }
  return "";
}

/** Where the first sign-in happens, per client. */
function signInText(c: Client): string {
  switch (c.id) {
    case "claude":
      return "Select Add, then Connect, and approve access in the window that opens.";
    case "chatgpt":
      return "ChatGPT opens Prova in a new window. Approve access there.";
    case "claude-code":
      return "The last command opens your browser to approve access. In a session, /mcp does the same.";
    case "codex":
      return "codex mcp login opens your browser to approve access.";
    case "cursor":
      return "Cursor opens your browser the first time it calls Prova.";
    case "copilot":
      return "VS Code asks you to sign in the first time Copilot calls Prova.";
    case "gemini":
      return "Run /mcp auth prova in Gemini CLI to approve access in your browser.";
  }
  return "Your client opens a browser to approve access the first time it connects.";
}

function isLocal(url: string) {
  try {
    const h = new URL(url).hostname;
    return h === "localhost" || h.endsWith(".localhost") || h.startsWith("127.") || h === "[::1]";
  } catch {
    return false;
  }
}

/** Polls the team's MCP clients and reports the first one that makes a request after the
 * dialog opened (or the agent named by `only`). Agents record their last request at most
 * once a minute. */
function useFirstRequest(only?: string) {
  const baseline = useRef<Map<string, number> | undefined>(undefined);
  const [seen, setSeen] = useState<{ id: string; name: string; source: string }>();
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        const res = await access.listAgents({});
        const now = new Map(res.agents.filter((a) => !a.revokeTime).map((a) => [a.id, date(a.lastSeenTime)?.getTime() ?? 0]));
        if (!baseline.current) {
          baseline.current = now;
        } else {
          const hit = res.agents.find((a) => !a.revokeTime && (!only || a.id === only) && (now.get(a.id) ?? 0) > (baseline.current!.get(a.id) ?? 0));
          if (hit && !stopped) {
            setSeen({ id: hit.id, name: hit.name, source: hit.source });
            return;
          }
        }
      } catch {
        // Keep listening: a failed poll is retried.
      }
      if (!stopped) timer = setTimeout(tick, 3000);
    };
    setSeen(undefined);
    tick();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [only]);
  return seen;
}

/** A one-click button in the client's colours, like "Add to Claude": the client's mark in a
 * small tile, then the action. A link when it opens the client, a copy button otherwise. */
function BrandButton({ icon, children, href, copy, newTab }: { icon: string; children: ReactNode; href?: string; copy?: string; newTab?: boolean }) {
  const [copied, setCopied] = useState(false);
  const inner = (
    <>
      <span className="brand-button-mark">
        <ClientIcon id={icon} size={14} />
      </span>
      {copied ? "Copied" : children}
    </>
  );
  if (href)
    return (
      <a className="brand-button" href={href} {...(newTab ? { target: "_blank", rel: "noreferrer" } : {})}>
        {inner}
      </a>
    );
  return (
    <button
      type="button"
      className="brand-button"
      disabled={!copy}
      onClick={async () => {
        if (!(await copyText(copy ?? ""))) return;
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      }}
    >
      {inner}
    </button>
  );
}

function Step({ n, title, children, done }: { n: number; title: string; children: ReactNode; done?: boolean }) {
  return (
    <li className={`connect-step ${done ? "done" : ""}`}>
      <span className="connect-num" aria-hidden>
        {done ? "✓" : n}
      </span>
      <div className="connect-step-body">
        <h3>{title}</h3>
        {children}
      </div>
    </li>
  );
}

function Toggle<T extends string>({ value, options, onChange, label }: { value: T; options: [T, string][]; onChange: (v: T) => void; label: string }) {
  return (
    <div className="seg" role="tablist" aria-label={label}>
      {options.map(([v, text]) => (
        <button key={v} type="button" role="tab" aria-selected={value === v} className={value === v ? "on" : ""} onClick={() => onChange(v)}>
          {text}
        </button>
      ))}
    </div>
  );
}

/** Step 1 for coding agents: a one-click link where the client has one, the setup prompt,
 * or the commands. */
function AddAgent({ c, mcpUrl, token }: { c: Client; mcpUrl: string; token: boolean }) {
  const oneClick = (c.id === "cursor" || (c.id === "copilot" && !token)) as boolean;
  const cmds = commands(c, mcpUrl, token);
  type Tab = "click" | "prompt" | "manual";
  const [tab, setTab] = useState<Tab>(oneClick ? "click" : "prompt");
  const [prompt, setPrompt] = useState("");
  const [error, setError] = useState("");
  useEffect(() => setTab(oneClick ? "click" : "prompt"), [c.id, oneClick]);
  useEffect(() => {
    let live = true;
    setPrompt("");
    setError("");
    access
      .getSetupPrompt({ client: c.setup, token })
      .then((r) => live && setPrompt(r.setupPrompt))
      .catch((e) => live && setError(errorMessage(e)));
    return () => {
      live = false;
    };
  }, [c.setup, token]);

  const tabs: [Tab, string][] = oneClick ? [["click", "One click"], ["prompt", "Prompt"]] : [["prompt", "Prompt"]];
  if (!oneClick) tabs.push(["manual", cmds ? "Manual" : "Server URL"]);
  return (
    <>
      <Toggle value={tab} options={tabs} onChange={setTab} label={`How to add Prova to ${c.name}`} />
      {tab === "click" && c.id === "cursor" && (
        <>
          <p className="muted">Opens Cursor with Prova filled in. Or add it to ~/.cursor/mcp.json yourself.</p>
          <BrandButton icon="cursor" href={cursorLink(mcpUrl, token)}>
            Add to Cursor
          </BrandButton>
          <CopyField label="~/.cursor/mcp.json" value={JSON.stringify({ mcpServers: { prova: cursorConfig(mcpUrl, token) } }, null, 2)} multiline />
        </>
      )}
      {tab === "click" && c.id === "copilot" && (
        <>
          <p className="muted">Opens VS Code with Prova filled in, ready for Copilot's agent mode. Or run the command yourself.</p>
          <BrandButton icon="vscode" href={vscodeLink(mcpUrl)}>
            Add to VS Code
          </BrandButton>
          <CopyField label="Command" value={cmds} />
        </>
      )}
      {tab === "prompt" && (
        <>
          <p className="muted">
            Paste this into {c.id === "other" ? "your coding agent" : c.name}. It adds the server, the Prova skill and the rule that makes it publish proofs.
            {token && " It reads the token from PROVA_TOKEN and never contains it."}
          </p>
          {error ? (
            <p className="error-text">{error}</p>
          ) : (
            <>
              <BrandButton icon={c.id} copy={prompt}>
                Copy prompt for {c.id === "other" ? "your agent" : c.name}
              </BrandButton>
              <CopyField label="Prompt" value={prompt || "Loading…"} multiline />
            </>
          )}
        </>
      )}
      {tab === "manual" &&
        (cmds ? (
          <CopyField label="Commands" value={cmds} multiline />
        ) : (
          <>
            <p className="muted">
              Any client that supports remote MCP over HTTP works. Point it at this URL
              {token ? " and send the header Authorization: Bearer with the token, using your client's syntax for environment variables." : "."}
            </p>
            <CopyField label="MCP server" value={mcpUrl} />
          </>
        ))}
    </>
  );
}

/** Step 1 for Claude and ChatGPT: they connect with OAuth only. */
function AddApp({ c, mcpUrl }: { c: Client; mcpUrl: string }) {
  const local = isLocal(mcpUrl);
  if (c.id === "claude") {
    return (
      <>
        <p className="muted">Opens Claude's connector settings with Prova filled in.</p>
        <BrandButton icon="claude" href={claudeLink(mcpUrl)} newTab>
          Add to Claude
        </BrandButton>
        <p className="muted small">Adding a custom connector by hand? Paste this server URL and leave the OAuth client ID and secret empty: Claude identifies itself to Prova.</p>
        <CopyField label="MCP server" value={mcpUrl} />
        {local && <p className="muted small">Claude connects from the internet, so this needs Prova on a public HTTPS address.</p>}
        <p className="muted small">
          On Claude Team or Enterprise? A Claude owner can connect everyone at once, with no sign-in for each person: <a href="/settings/mcp#claude-auto-connect">Claude auto-connect</a>.
        </p>
      </>
    );
  }
  return (
    <>
      <p className="muted">
        Opens ChatGPT. It has no link that fills Prova in, so open <strong>Plugins</strong>, select <strong>+</strong>, then <strong>Add custom MCP server</strong>.
        Name it Prova, paste this URL and choose OAuth.
      </p>
      <BrandButton icon="chatgpt" href="https://chatgpt.com/" newTab>
        Open ChatGPT
      </BrandButton>
      <CopyField label="MCP server" value={mcpUrl} />
      <p className="muted small">
        Custom MCP servers are on ChatGPT Business, Enterprise and Edu, on the web. An admin may need to allow them.
        {local && " ChatGPT connects from the internet, so this needs Prova on a public HTTPS address."}
      </p>
    </>
  );
}

/** A named agent token for CI and headless runs. */
function CreateToken({ c, permissions, created, onCreated }: { c: Client; permissions?: string[]; created?: { id: string; name: string; token: string }; onCreated: (a: { id: string; name: string; token: string }) => void }) {
  const [name, setName] = useState(c.id === "other" ? "" : c.name);
  // A client never does more than the person who adds it (ADR 0052): offer the roles that
  // have an effect. A viewer's client only reads and comments, so there is nothing to pick.
  const may = (p: Permission) => !permissions || permissions.includes(p);
  const choices = roleChoices.filter((r) => (may("publish") || !r.roles.includes("builder")) && (may("review") || !r.roles.includes("reviewer")));
  const [role, setRole] = useState(choices[0]?.value ?? "builder");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (created) {
    return (
      <>
        <p className="muted">
          Set it as <code>PROVA_TOKEN</code> where {c.id === "other" ? "the agent" : c.name} runs, such as your CI secrets. It is shown only once; never paste it into a chat.
        </p>
        <SecretField label={`PROVA_TOKEN for ${created.name}`} value={created.token} />
      </>
    );
  }
  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const roles = roleChoices.find((r) => r.value === role)?.roles ?? ["builder"];
      const res = await access.createAgent({ name: name.trim(), client: c.setup, roles });
      onCreated({ id: res.agent?.id ?? "", name: res.agent?.name ?? name, token: res.token });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={create}>
      <p className="muted">For CI and other runs where nobody can sign in in a browser. Name it so you know where it is used.</p>
      <div className="connect-token-row">
        <label className="field">
          <span>Token name</span>
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} placeholder={c.id === "other" ? "e.g. Aider, Windsurf, review bot" : `e.g. ${c.name} in CI`} required />
        </label>
        {choices.length > 0 && <label className="field">
          <span>Role</span>
          <select value={role} onChange={(e) => setRole(e.target.value)}>
            {choices.map((r) => (
              <option key={r.value} value={r.value} title={r.hint}>
                {r.label}
              </option>
            ))}
          </select>
        </label>}
        <button className="button primary" disabled={busy || !name.trim()}>
          {busy ? "Creating…" : "Create token"}
        </button>
      </div>
      {error && <p className="error-text">{error}</p>}
    </form>
  );
}

function Listening({ c, seen, onDone }: { c: Client; seen?: { name: string; source: string }; onDone?: () => void }) {
  if (seen) {
    return (
      <div className="listening ok" role="status">
        <DoneMark />
        <span>
          <strong>{seen.name}</strong> is connected{seen.source === "oauth" ? " with OAuth sign-in" : " with its token"}.
        </span>
        {onDone && (
          <button type="button" className="button primary small" onClick={onDone}>
            Done
          </button>
        )}
      </div>
    );
  }
  return (
    <div className="listening" role="status">
      <span className="pulse" aria-hidden />
      Listening for a request from {c.id === "other" ? "your agent" : c.name}
    </div>
  );
}

/** The two panes. `onConnected` runs once when a client makes its first request or a token
 * is created, so lists can reload. */
export function ConnectClient({ mcpUrl, permissions, onClose, onDone, onChange, initial = "claude-code" }: { mcpUrl: string; permissions?: string[]; onClose?: () => void; onDone?: () => void; onChange?: () => void; initial?: string }) {
  const [id, setId] = useState(initial);
  const c = clients.find((x) => x.id === id) ?? clients[0];
  const [token, setToken] = useState(false);
  const [created, setCreated] = useState<{ id: string; name: string; token: string }>();
  const pick = (next: string) => {
    setId(next);
    setToken(false);
    setCreated(undefined);
  };
  const tokenMode = token && c.kind === "agent";
  const seen = useFirstRequest(tokenMode ? created?.id || "none" : undefined);
  const notified = useRef(false);
  useEffect(() => {
    if (seen && !notified.current) {
      notified.current = true;
      onChange?.();
    }
  }, [seen, onChange]);
  const ask = c.kind === "app" ? `Using Prova, list my repositories.` : "Call Prova's list_repositories tool and tell me what you see.";

  const signIn = (
    <>
      <p className="muted">{signInText(c)} There's no token to copy. Prova adds it as an MCP client sponsored by you, as a builder: make it a reviewer in the list of MCP clients.</p>
      <ul className="scope-chips" aria-label="Access it gets">
        {scopes.map((s) => (
          <li key={s}>✓ {s}</li>
        ))}
      </ul>
      {c.kind === "agent" && (
        <button type="button" className="link small" onClick={() => setToken(true)}>
          Running in CI or headless? Use a token instead
        </button>
      )}
    </>
  );

  return (
    <div className="connect">
      <nav className="connect-list" aria-label="MCP client">
        <h2>Connect an MCP client</h2>
        <ul role="radiogroup" aria-label="MCP client">
          {clients.map((x) => (
            <li key={x.id}>
              <button type="button" role="radio" aria-checked={x.id === c.id} className={`connect-item ${x.id === c.id ? "on" : ""}`} onClick={() => pick(x.id)}>
                <span className="client-icon" aria-hidden>
                  <ClientIcon id={x.id} />
                </span>
                <span>
                  <span className="connect-item-name">{x.name}</span>
                  <span className="connect-item-hint">{x.hint}</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      </nav>
      <div className="connect-main">
        {onClose && (
          <button type="button" className="link connect-close" onClick={onClose} aria-label="Close">
            ✕
          </button>
        )}
        <ol className="connect-steps">
          {tokenMode ? (
            <>
              <Step n={1} title="Create a token" done={!!created}>
                <CreateToken
                  permissions={permissions}
                  c={c}
                  created={created}
                  onCreated={(a) => {
                    setCreated(a);
                    onChange?.();
                  }}
                />
                <button type="button" className="link small" onClick={() => (setToken(false), setCreated(undefined))}>
                  Sign in with OAuth instead
                </button>
              </Step>
              <Step n={2} title={`Add Prova to ${c.id === "other" ? "your agent" : c.name}`}>
                <AddAgent c={c} mcpUrl={mcpUrl} token />
              </Step>
            </>
          ) : (
            <>
              <Step n={1} title={`Add Prova to ${c.id === "other" ? "your agent" : c.name}`}>
                {c.kind === "app" ? <AddApp c={c} mcpUrl={mcpUrl} /> : <AddAgent c={c} mcpUrl={mcpUrl} token={false} />}
              </Step>
              <Step n={2} title="Sign in with your Prova account">
                {signIn}
              </Step>
            </>
          )}
          <Step n={3} title="Check it works" done={!!seen}>
            <CopyField label={`Ask ${c.id === "other" ? "your agent" : c.name}`} value={ask} />
            {tokenMode && !created ? (
              <div className="listening idle" role="status">
                Create the token first
              </div>
            ) : (
              <Listening c={c} seen={seen} onDone={onDone ?? onClose} />
            )}
          </Step>
        </ol>
      </div>
    </div>
  );
}

/** The dialog in Settings (also opened by /settings?add=mcp). */
export function AddClientDialog({ mcpUrl, permissions, onClose, onCreated }: { mcpUrl: string; permissions?: string[]; onClose: () => void; onCreated: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    openModal(d);
    return () => d?.close();
  }, []);
  return (
    <dialog ref={ref} tabIndex={-1} className="dialog connect-dialog" onClose={onClose} onCancel={onClose} aria-label="Connect an MCP client">
      <ConnectClient mcpUrl={mcpUrl} permissions={permissions} onClose={onClose} onChange={onCreated} />
    </dialog>
  );
}
