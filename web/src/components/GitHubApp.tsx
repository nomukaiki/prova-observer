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
/** GitHub's mark (Octicon mark-github), for the install button. */
export function GitHubMark({ size = 18 }: { size?: number }) {
  return (
    <svg
      className="github-mark"
      viewBox="0 0 16 16"
      width={size}
      height={size}
      aria-hidden="true"
    >
      <path
        fill="currentColor"
        d="M8 0c4.42 0 8 3.58 8 8a8.013 8.013 0 0 1-5.45 7.59c-.4.08-.55-.17-.55-.38 0-.27.01-1.13.01-2.2 0-.75-.25-1.23-.54-1.48 1.78-.2 3.65-.88 3.65-3.95 0-.88-.31-1.59-.82-2.15.08-.2.36-1.02-.08-2.12 0 0-.67-.22-2.2.82-.64-.18-1.32-.27-2-.27-.68 0-1.36.09-2 .27-1.53-1.03-2.2-.82-2.2-.82-.44 1.1-.16 1.92-.08 2.12-.51.56-.82 1.28-.82 2.15 0 3.06 1.86 3.75 3.64 3.95-.23.2-.44.55-.51 1.07-.46.21-1.61.55-2.33-.66-.15-.24-.6-.83-1.23-.82-.67.01-.27.38.01.53.34.19.73.9.82 1.13.16.45.68 1.31 2.69.94 0 .67.01 1.3.01 1.49 0 .21-.15.45-.55.38A7.995 7.995 0 0 1 0 8c0-4.42 3.58-8 8-8Z"
      />
    </svg>
  );
}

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
      <a className="button github" href={url} target="_blank" rel="noreferrer">
        <GitHubMark />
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
      className="button github"
      href={`${url}?return=${encodeURIComponent(githubSettingsPath)}`}
    >
      <GitHubMark />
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
