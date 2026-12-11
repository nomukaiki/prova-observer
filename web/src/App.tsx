import { access } from "./api";
import { useAsync } from "./useAsync";
import { useLocation } from "./router";
import { ErrorBox, Link, Loading } from "./components/ui";
import { Proofs } from "./pages/Proofs";
import { ProofDetail } from "./pages/ProofDetail";
import { PullRequestDetail, PullRequests } from "./pages/PullRequests";
import { Settings } from "./pages/Settings";
import { ApplicationDetail, Applications } from "./pages/Applications";
import { Usage } from "./pages/Usage";

function csrf(): string {
  const m = document.cookie.match(/(?:^|; )(?:__Host-)?prova_csrf=([^;]*)/);
  return m ? decodeURIComponent(m[1]) : "";
}

async function signOut(url: string) {
  await fetch(url, { method: "POST", headers: { "X-Prova-CSRF": csrf() } });
  window.location.assign("/");
}

export function App() {
  const { parts } = useLocation();
  const me = useAsync(() => access.getMe({}), []);
  const section = parts[0] ?? "";

  let page;
  if (me.error) page = <ErrorBox error={me.error} retry={me.reload} />;
  else if (!me.data) page = <Loading />;
  else if (section === "proofs" && parts[1]) page = <ProofDetail id={parts[1]} me={me.data} />;
  else if (section === "pulls" && parts.length === 4) page = <PullRequestDetail owner={parts[1]} name={parts[2]} number={Number(parts[3])} />;
  else if (section === "pulls") page = <PullRequests />;
  else if (section === "apps" && parts[1]) page = <ApplicationDetail id={parts[1]} me={me.data} />;
  else if (section === "apps") page = <Applications me={me.data} />;
  else if (section === "usage") page = <Usage me={me.data} />;
  else if (section === "settings") page = <Settings me={me.data} />;
  else page = <Proofs me={me.data} />;

  const nav = [
    ["", "Proofs"],
    ["pulls", "Pull requests"],
    ["apps", "Applications"],
    ["usage", "Usage"],
    ["settings", "Settings"],
  ];
  return (
    <div className="shell">
      <header className="topbar">
        <Link to="/" className="brand">
          <img src="/logo.svg" alt="" width={24} height={24} />
          Prova
        </Link>
        {me.data?.teamName &&
          (me.data.accountUrl ? (
            <a className="team" href={me.data.accountUrl} title="Switch team">
              {me.data.teamName}
            </a>
          ) : (
            <span className="team">{me.data.teamName}</span>
          ))}
        <nav>
          {nav.map(([path, label]) => (
            <Link key={path} to={`/${path}`} className={section === path || (path === "" && section === "proofs") ? "active" : ""}>
              {label}
            </Link>
          ))}
        </nav>
        <div className="spacer" />
        {me.data?.accountUrl && me.data.kind === "user" && me.data.role === "owner" && (
          <a className="small invite" href={`${me.data.accountUrl}/invite`}>
            Invite people
          </a>
        )}
        {me.data && <span className="muted small who">{me.data.email || me.data.displayName}</span>}
        {me.data?.signOutUrl && (
          <button className="link nowrap" onClick={() => signOut(me.data!.signOutUrl)}>
            Sign out
          </button>
        )}
      </header>
      <main className={`content ${section === "" || section === "proofs" ? "wide" : ""}`}>{page}</main>
      {me.data?.version && (
        <footer className="version">{me.data.version}</footer>
      )}
    </div>
  );
}
