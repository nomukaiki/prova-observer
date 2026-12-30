import { access, proofs } from "./api";
import { useEffect } from "react";
import { useAsync } from "./useAsync";
import { navigate, useLocation } from "./router";
import { ErrorBox, Link, Loading } from "./components/ui";
import { Proofs, legacyProofsPath } from "./pages/Proofs";
import { ProofDetail } from "./pages/ProofDetail";
import { PullRequestDetail, PullRequests } from "./pages/PullRequests";
import { Settings } from "./pages/Settings";
import { ApplicationDetail, Applications } from "./pages/Applications";
import { Usage } from "./pages/Usage";
import { NotFound } from "./components/Quantum";
import { UserMenu } from "./components/UserMenu";

function csrf(): string {
  const m = document.cookie.match(/(?:^|; )(?:__Host-)?prova_csrf=([^;]*)/);
  return m ? decodeURIComponent(m[1]) : "";
}

async function signOut(url: string) {
  await fetch(url, { method: "POST", headers: { "X-Prova-CSRF": csrf() } });
  window.location.assign("/");
}

export function App() {
  const { parts, query } = useLocation();
  const me = useAsync(() => access.getMe({}), []);
  // How many proofs wait for this person's review, on every page (ADR 0056).
  const isUser = me.data?.kind === "user";
  const waiting = useAsync(
    async () =>
      isUser
        ? (await proofs.listProofs({ waitingForMe: true, pageSize: 1 })).counts
            ?.waitingForMe
        : 0,
    [isUser],
    ["proofs", "apps"],
  );
  const section = parts[0] ?? "";
  // Links to the old home page, the proofs list (/?folder=merged), open All proofs.
  const legacy = section === "" ? legacyProofsPath(query) : undefined;
  useEffect(() => {
    if (legacy) navigate(legacy, true);
  }, [legacy]);

  let page;
  if (me.error) page = <ErrorBox error={me.error} retry={me.reload} />;
  else if (!me.data) page = <Loading />;
  else if (section === "proofs" && parts[1])
    // Keyed by proof: moving to another proof starts a new page, so nothing of the one
    // before (its video, comments or an open viewer) shows under the new address.
    page = <ProofDetail key={parts[1]} id={parts[1]} me={me.data} />;
  else if (section === "proofs") page = <Proofs me={me.data} />;
  else if (section === "pulls" && parts.length === 4)
    page = (
      <PullRequestDetail
        owner={parts[1]}
        name={parts[2]}
        number={Number(parts[3])}
      />
    );
  else if (section === "pulls") page = <PullRequests />;
  else if (section === "apps" && parts[1])
    page = (
      <ApplicationDetail id={parts[1]} section={parts[2] ?? ""} me={me.data} />
    );
  else if (section === "usage") page = <Usage me={me.data} />;
  else if (section === "settings")
    page = (
      <Settings me={me.data} reloadMe={me.reload} section={parts[1] ?? ""} />
    );
  else if (section === "") page = <Applications me={me.data} />;
  else page = <NotFound />;

  // Applications are the home page; an app's page lists its proofs. All proofs is the
  // cross-app list for searching and filtering.
  const nav = [
    ["", "Applications"],
    ["proofs", "All proofs"],
    ["pulls", "Pull requests"],
    ["usage", "Usage"],
    ["settings", "Settings"],
  ];
  const current =
    section === "apps" ? "" : section === "proofs" && parts[1] ? "" : section;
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
              {me.data.teamIconUrl && (
                <img
                  className="team-icon"
                  src={me.data.teamIconUrl}
                  alt=""
                  width={22}
                  height={22}
                />
              )}
              <span className="team-name">{me.data.teamName}</span>
            </a>
          ) : (
            <span className="team">
              {me.data.teamIconUrl && (
                <img
                  className="team-icon"
                  src={me.data.teamIconUrl}
                  alt=""
                  width={22}
                  height={22}
                />
              )}
              <span className="team-name">{me.data.teamName}</span>
            </span>
          ))}
        <nav>
          {nav.map(([path, label]) => (
            <Link
              key={path}
              to={`/${path}`}
              className={current === path ? "active" : ""}
            >
              {label}
            </Link>
          ))}
          {!!waiting.data && (
            <Link to="/proofs?folder=waiting" className="nav-waiting">
              <span className="folder-new">{waiting.data}</span> waiting for you
            </Link>
          )}
        </nav>
        <div className="spacer" />
        {me.data?.accountMenu
          ? me.data.accountMenu.topLink && (
              <a
                className="small invite"
                href={me.data.accountMenu.topLink.url}
              >
                {me.data.accountMenu.topLink.label}
              </a>
            )
          : me.data?.accountUrl &&
            me.data.kind === "user" &&
            me.data.role === "owner" && (
              <a className="small invite" href={`${me.data.accountUrl}/invite`}>
                Invite people
              </a>
            )}
        {me.data &&
          (me.data.kind === "user" ? (
            <UserMenu
              me={me.data}
              onSignOut={
                me.data.signOutUrl
                  ? () => signOut(me.data!.signOutUrl)
                  : undefined
              }
            />
          ) : (
            <span className="muted small who">
              {me.data.email || me.data.displayName}
            </span>
          ))}
      </header>
      <main
        className={`content ${section === "proofs" || section === "apps" ? "wide" : ""}`}
      >
        {page}
      </main>
      {me.data?.version && (
        <footer className="version">{me.data.version}</footer>
      )}
    </div>
  );
}
