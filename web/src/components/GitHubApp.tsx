import { repos } from "../api";
import { useAsync } from "../useAsync";
import { ErrorBox, Link, Loading } from "./ui";
import { useLocation, navigate } from "../router";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

export const githubAppDocsURL =
  "https://github.com/nomukaiki/prova-observer/blob/main/docs/github-app.md";

export const githubSettingsPath = "/settings/github";

function isTeamAdmin(me: GetMeResponse) {
  return me.kind === "operator" || (me.kind === "user" && me.role === "owner");
}

/**
 * The GitHub App install button. When the server links installations itself
 * (/github/install), GitHub sends the person back to Settings > GitHub.
 */
function InstallButton({
  url,
  me,
  label,
}: {
  url: string;
  me: GetMeResponse;
  label: string;
}) {
  if (!url.endsWith("/github/install")) {
    return (
      <a className="button primary" href={url} target="_blank" rel="noreferrer">
        {label}
      </a>
    );
  }
  if (!isTeamAdmin(me))
    return (
      <p className="muted small">
        Ask a team admin to install Prova's GitHub App.
      </p>
    );
  return (
    <a
      className="button primary"
      href={`${url}?return=${encodeURIComponent(githubSettingsPath)}`}
    >
      {label}
    </a>
  );
}

/** Shown once GitHub sends the person back after installing the App. */
export function GitHubConnectedBanner() {
  const { parts, query } = useLocation();
  if (query.get("github") !== "connected") return null;
  return (
    <div className="banner ok" role="status">
      <strong>GitHub is connected.</strong> The repositories you picked now show
      as Connected, and their proofs move to Archived when their pull requests
      merge.{" "}
      <button className="link" onClick={() => navigate("/" + parts.join("/"))}>
        Dismiss
      </button>
    </div>
  );
}

/** Settings > GitHub: the team's connection to Prova's GitHub App. */
export function GitHubAppSettings({ me }: { me: GetMeResponse }) {
  const app = useAsync(() => repos.getGitHubApp({}), [], ["apps"]);
  if (app.error) return <ErrorBox error={app.error} retry={app.reload} />;
  if (!app.data) return <Loading />;
  const { installUrl, installations } = app.data;
  return (
    <section>
      <GitHubConnectedBanner />
      <h2>GitHub App</h2>
      <p className="muted">
        Prova's GitHub App lets Prova follow pull requests in private
        repositories, comment on them with their proofs and run the proof check.
        It covers every application of the team.
      </p>
      {!installUrl ? (
        <p className="muted">
          This server has no GitHub App yet.{" "}
          <a href={githubAppDocsURL}>How to set one up</a>.
        </p>
      ) : (
        <>
          {installations.length > 0 && (
            <div className="card flush">
              <table className="table stack">
                <thead>
                  <tr>
                    <th>Installed on</th>
                    <th className="num">Repositories</th>
                  </tr>
                </thead>
                <tbody>
                  {installations.map((i) => (
                    <tr key={i.accountLogin}>
                      <td className="strong primary">{i.accountLogin}</td>
                      <td className="num" data-label="Repositories">
                        {i.repositoryCount}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p className="muted small">
            {installations.length === 0
              ? "Not installed yet. Install it on your GitHub account or organization and pick the repositories."
              : "To add or remove repositories, or connect another GitHub account or organization, install again."}
          </p>
          <p>
            <InstallButton
              url={installUrl}
              me={me}
              label={
                installations.length === 0
                  ? "Install on GitHub"
                  : "Install or change repositories"
              }
            />
          </p>
        </>
      )}
    </section>
  );
}

/** Where application pages send people to connect GitHub. */
export function GitHubSettingsLink({
  children,
}: {
  children?: React.ReactNode;
}) {
  return (
    <Link to={githubSettingsPath}>
      {children ?? "Connect GitHub in Settings"}
    </Link>
  );
}
