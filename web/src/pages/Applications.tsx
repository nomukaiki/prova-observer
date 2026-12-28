import { Code, ConnectError } from "@connectrpc/connect";
import { NotFound } from "../components/Quantum";
import { useEffect, useState } from "react";
import { access, applications, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { navigate } from "../router";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import type {
  Application,
  ApplicationAutomation,
  ApplicationMember,
  ApplicationSetup,
} from "../gen/prova/v1/application_pb";
import type {
  PullRequestWorkflow as Workflow,
  Repository,
} from "../gen/prova/v1/repository_pb";
import {
  CopyField,
  Dialog,
  DoneMark,
  Empty,
  ErrorBox,
  Link,
  Loading,
} from "../components/ui";
import { usePage } from "../analytics";
import { Welcome } from "../components/Welcome";
import {
  canManage,
  CreateDialog,
  noRepository,
  RepositoryChoice,
} from "../components/CreateApplication";
import { matchesRepo } from "../components/RepoPicker";
import {
  FolderNav,
  ProofFilters,
  ProofsPane,
  SideLayout,
  useProofList,
  useProofQuery,
} from "./Proofs";
import { SlackSettings } from "../components/Slack";
import { AppPeople } from "../components/People";
import { ReviewLanes } from "../components/ReviewLanes";
import {
  GitHubConnectedBanner,
  GitHubMark,
  GitHubSettingsLink,
} from "../components/GitHubApp";

const connections: Record<
  string,
  { label: string; cls: string; title: string }
> = {
  github_app: {
    label: "Connected",
    cls: "conn-ok",
    title:
      "Prova's GitHub App is installed: pull request states, the comment and the proof check.",
  },
  public: {
    label: "Public, states only",
    cls: "conn-public",
    title:
      "Prova reads pull request states through GitHub's public API. Install the GitHub App for the comment and the proof check.",
  },
  unreachable: {
    label: "Not connected",
    cls: "conn-off",
    title:
      "Prova cannot see this repository's pull requests (private, without the GitHub App), so its proofs never leave Ready.",
  },
  unknown: {
    label: "Not checked yet",
    cls: "conn-unknown",
    title: "No pull request of this repository has been synced yet.",
  },
};

export function ConnectionBadge({ connection }: { connection: string }) {
  const c = connections[connection] ?? connections.unknown;
  return (
    <span className={`conn ${c.cls}`} title={c.title}>
      <span className="conn-dot" aria-hidden />
      {c.label}
    </span>
  );
}

/** A banner when some repositories cannot report pull request states. */
function ConnectBanner({
  repos,
  installUrl,
}: {
  repos: Repository[];
  installUrl: string;
}) {
  const off = repos.filter((r) => r.connection === "unreachable");
  if (off.length === 0) return null;
  const names = off.map((r) => r.fullName).join(", ");
  return (
    <div className="banner warn" role="status">
      <strong>
        {off.length === 1
          ? "1 repository is"
          : `${off.length} repositories are`}{" "}
        not connected: {names}.
      </strong>{" "}
      Prova can't see their pull requests, so their proofs stay in Ready after
      merging. {installUrl && <GitHubSettingsLink />}
    </div>
  );
}

/** The home page: every application, with its new and ready proofs. */
export function Applications({ me }: { me: GetMeResponse }) {
  const list = useAsync(
    () => applications.listApplications({}),
    [],
    ["apps", "proofs"],
  );
  const [creating, setCreating] = useState(false);
  const manage = canManage(me);
  // A team with no apps, no repositories and no agents is welcomed to connect its agent.
  const agents = useAsync(
    async () => (manage ? access.listAgents({}) : undefined),
    [manage],
  );
  const apps = list.data?.applications ?? [];
  const unassigned = list.data?.unassignedRepositories ?? [];
  const allRepos = [...apps.flatMap((a) => a.repositories), ...unassigned];
  const firstRun =
    manage &&
    list.data &&
    apps.length === 0 &&
    unassigned.length === 0 &&
    agents.data &&
    !agents.data.agents.some((x) => !x.revokeTime);

  const settled =
    (list.data || list.error) && (!manage || agents.data || agents.error);
  usePage(
    !settled ? undefined : firstRun ? "Connect your agent" : "Applications",
  );
  if (firstRun) return <Welcome mcpUrl={me.mcpUrl} onDone={agents.reload} />;
  return (
    <>
      <div className="page-head">
        <div>
          <h1>Applications</h1>
          <p className="muted">
            What your agents prove. Open an application for its proofs and
            settings.
          </p>
        </div>
        <div className="title-actions">
          <Link to="/proofs" className="button">
            All proofs
          </Link>
          {manage && (
            <button
              className="button primary"
              onClick={() => setCreating(true)}
            >
              New application
            </button>
          )}
        </div>
      </div>
      {list.error ? (
        <ErrorBox error={list.error} retry={list.reload} />
      ) : !list.data || (manage && !agents.data && !agents.error) ? (
        <Loading />
      ) : (
        <>
          <GitHubConnectedBanner />
          <ConnectBanner
            repos={allRepos}
            installUrl={list.data.githubAppInstallUrl}
          />
          {apps.length === 0 ? (
            <Empty title="No applications yet">
              <p className="muted">
                Create one for each product your agents prove. Proofs that name
                an app add it here too.
              </p>
            </Empty>
          ) : (
            <div className="app-grid">
              {apps.map((a) => (
                <AppCard key={a.id} a={a} />
              ))}
            </div>
          )}
          {unassigned.length > 0 && (
            <Unassigned
              repos={unassigned}
              apps={apps}
              manage={manage}
              onChange={list.reload}
            />
          )}
        </>
      )}
      {creating && (
        <CreateDialog
          repos={unassigned}
          onClose={() => setCreating(false)}
          onCreated={(a) => {
            setCreating(false);
            navigate(`/apps/${a.id}`);
          }}
        />
      )}
    </>
  );
}

function AppCard({ a }: { a: Application }) {
  const setUp = a.proofCount > 0;
  return (
    <Link to={`/apps/${a.id}`} className="card app-card">
      <div className="app-card-head">
        <span className="app-card-name">
          {a.name}
          {a.restricted && <LockBadge />}
        </span>
        {!setUp && <span className="chip on">Set up</span>}
      </div>
      {a.description && <p className="app-card-desc">{a.description}</p>}
      <div className="app-card-stats">
        {setUp ? (
          <>
            <span>
              <strong>{a.inboxCount}</strong> ready
            </span>
            {a.inboxUnviewedCount > 0 && (
              <span className="folder-new">{a.inboxUnviewedCount} new</span>
            )}
            {a.waitingForMeCount > 0 && (
              <span className="pill tiny waiting-pill">
                {a.waitingForMeCount} waiting for you
              </span>
            )}
            <span className="muted">
              {a.proofCount} {a.proofCount === 1 ? "proof" : "proofs"} · last{" "}
              {ago(date(a.lastProofTime))}
            </span>
          </>
        ) : (
          <span className="muted">No proofs yet</span>
        )}
      </div>
      <ul className="app-card-repos">
        {a.repositories.length === 0 && (
          <li className="muted">
            {a.withoutRepository ? "Without a repository" : "No repositories"}
          </li>
        )}
        {a.repositories.map((r) => (
          <li key={r.id}>
            <span className="mono-name">{r.fullName}</span>
            <ConnectionBadge connection={r.connection} />
          </li>
        ))}
      </ul>
    </Link>
  );
}

/** The select value that opens the New application dialog instead of picking an app. */
const newApp = "__new__";

function Unassigned({
  repos,
  apps,
  manage,
  onChange,
}: {
  repos: Repository[];
  apps: Application[];
  manage: boolean;
  onChange: () => void;
}) {
  const [error, setError] = useState("");
  // The repository whose "New application…" dialog is open.
  const [creatingFor, setCreatingFor] = useState("");
  const [query, setQuery] = useState("");
  const shown = query
    ? repos.filter((r) => matchesRepo(r.fullName, query))
    : repos;
  const assign = async (repository: string, applicationId: string) => {
    setError("");
    try {
      await applications.setRepositoryApplication({
        repository,
        applicationId,
      });
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Repositories without an application</h2>
          <p className="muted">
            Proofs in these repositories are not filed under an app.
          </p>
        </div>
        {repos.length >= 8 && (
          <input
            type="search"
            className="repo-search section-search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={`Search ${repos.length} repositories`}
            aria-label="Search repositories without an application"
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </div>
      {error && <p className="error-text">{error}</p>}
      <div className="card flush">
        <table className="table stack">
          <thead>
            <tr>
              <th>Repository</th>
              <th>Pull requests</th>
              <th className="num">Proofs</th>
              {manage && <th />}
            </tr>
          </thead>
          <tbody>
            {shown.length === 0 && (
              <tr>
                <td colSpan={manage ? 4 : 3} className="muted">
                  No repository matches “{query}”.
                </td>
              </tr>
            )}
            {shown.map((r) => (
              <tr key={r.id}>
                <td className="strong primary">{r.fullName}</td>
                <td data-label="Pull requests">
                  <ConnectionBadge connection={r.connection} />
                </td>
                <td className="num" data-label="Proofs">
                  {r.proofCount}
                </td>
                {manage && (
                  <td className="actions">
                    <select
                      value=""
                      onChange={(e) => {
                        const v = e.target.value;
                        if (v === newApp) setCreatingFor(r.fullName);
                        else if (v) assign(r.fullName, v);
                      }}
                      aria-label={`Add ${r.fullName} to an application`}
                    >
                      <option value="">Add to…</option>
                      {apps.map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.name}
                        </option>
                      ))}
                      {apps.length > 0 && <option disabled>──────────</option>}
                      <option value={newApp}>New application…</option>
                    </select>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {creatingFor && (
        <CreateDialog
          repos={repos}
          initial={[creatingFor]}
          onClose={() => setCreatingFor("")}
          onCreated={() => {
            setCreatingFor("");
            onChange();
          }}
        />
      )}
    </section>
  );
}

/** The settings of an application, each a page beside its proofs. Those marked pulls are
 * about pull requests, so an application without a repository leaves them out. page is the
 * fixed name for Lupa (analytics.ts): it stays when the label changes. */
const sections = [
  { key: "repositories", label: "Repositories", page: "Application: Repositories" },
  { key: "automation", label: "Automation", page: "Application: Automation", pulls: true },
  { key: "workflow", label: "PR workflow", page: "Application: PR workflow", pulls: true },
  { key: "lanes", label: "Review lanes", page: "Application: Review lanes" },
  { key: "people", label: "People", page: "Application: People" },
  { key: "access", label: "Access", page: "Application: Access" },
  { key: "slack", label: "Slack", page: "Application: Slack" },
  { key: "setup", label: "Agent setup", page: "Application: Agent setup" },
  { key: "manage", label: "Manage", page: "Application: Manage", manage: true },
];

export function ApplicationDetail({
  id,
  section,
  me,
}: {
  id: string;
  section: string;
  me: GetMeResponse;
}) {
  const res = useAsync(
    () => applications.getApplication({ application: id }),
    [id],
    ["apps", "proofs"],
  );
  // Until the first proof, check every 10 s so the card follows the agent's setup: the
  // repository it connects and then the first proof, which replaces the card.
  const waiting = res.data?.application?.proofCount === 0;
  const { reload } = res;
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!waiting) return;
    const t = setInterval(() => {
      if (document.visibilityState === "visible") {
        reload();
        setTick((n) => n + 1);
      }
    }, 10_000);
    return () => clearInterval(t);
  }, [waiting, reload]);
  if (res.error instanceof ConnectError && res.error.code === Code.NotFound)
    return <NotFound what="application" />;
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data?.application) return <Loading />;
  return (
    <AppPage
      key={res.data.application.id}
      a={res.data.application}
      setup={res.data.setup!}
      section={section}
      me={me}
      tick={tick}
      reload={res.reload}
    />
  );
}

/** An application: its proofs (New, Ready, Archived, Deleted) with a sidebar that also
 * holds its settings. */
function AppPage({
  a,
  setup,
  section,
  me,
  tick,
  reload,
}: {
  a: Application;
  setup: ApplicationSetup;
  section: string;
  me: GetMeResponse;
  tick: number;
  reload: () => void;
}) {
  // Viewers of a restricted app read it; editors (and anyone on an open app) change it.
  const manage = canManage(me) && a.myRole === "editor";
  const pq = useProofQuery(me);
  const data = useProofList(pq, a.name);
  const path = `/apps/${a.id}`;
  const current = sections.find(
    (s) =>
      s.key === section &&
      (!s.manage || manage) &&
      !(s.pulls && noRepository(a)),
  );
  usePage(current?.page ?? "Application: Proofs");
  const filtered = !!(pq.repo || pq.status || pq.sensitivity || pq.review);
  const onboarding = (
    <Onboarding
      a={a}
      setup={setup}
      manage={manage}
      tick={tick}
      onChange={reload}
    />
  );

  let main;
  if (current?.key === "repositories")
    main = (
      <Repositories a={a} setup={setup} manage={manage} onChange={reload} />
    );
  else if (current?.key === "automation")
    main = <Automation a={a} manage={manage} onChange={reload} />;
  else if (current?.key === "workflow")
    main = (
      <PRWorkflow
        a={a}
        me={me}
        setup={setup}
        manage={manage}
        onChange={reload}
      />
    );
  else if (current?.key === "lanes")
    main = <ReviewLanes a={a} manage={manage} />;
  else if (current?.key === "people")
    main = <AppPeople a={a} meId={me.id} manage={manage} onChange={reload} />;
  else if (current?.key === "access")
    main = <Access a={a} me={me} manage={manage} onChange={reload} />;
  else if (current?.key === "slack")
    main = <SlackSettings appId={a.id} appName={a.name} back="/settings" />;
  else if (current?.key === "setup")
    main =
      a.proofCount === 0 ? (
        onboarding
      ) : (
        <AgentSetupSection a={a} setup={setup} />
      );
  else if (current?.key === "manage") main = <Manage a={a} onChange={reload} />;
  else
    main = (
      <ProofsPane
        pq={pq}
        data={data}
        showApp={false}
        withoutRepository={noRepository(a)}
        gainedRepository={a.withoutRepository && !noRepository(a)}
        filtered={filtered}
        onChange={reload}
        empty={onboarding}
      />
    );

  return (
    <>
      <div className="crumbs muted small">
        <Link to="/">Applications</Link> /
      </div>
      <div className="title-row app-title">
        <div>
          <h1>
            {a.name}
            {a.restricted && <LockBadge />}
          </h1>
          {a.description && <p className="muted">{a.description}</p>}
          {a.myRole === "viewer" && (
            <p className="muted small">
              You can view this application. Its editors change its settings.
            </p>
          )}
        </div>
      </div>
      <SideLayout
        side={
          <>
            <FolderNav
              path={path}
              pq={pq}
              counts={data.list.data?.counts}
              active={!current}
            />
            {!current && (
              <ProofFilters path={path} pq={pq} repositories={a.repositories} />
            )}
            <nav className="side-group" aria-label="Settings">
              <h3>Settings</h3>
              {sections
                .filter(
                  (s) => (!s.manage || manage) && !(s.pulls && noRepository(a)),
                )
                .map((s) => (
                  <Link
                    key={s.key}
                    to={`${path}/${s.key}`}
                    className={`side-link ${current?.key === s.key ? "on" : ""}`}
                  >
                    {s.label}
                    {s.key === "repositories" &&
                      a.repositories.some(
                        (r) => r.connection === "unreachable",
                      ) && (
                        <span
                          className="side-warn"
                          title="A repository is not connected"
                        >
                          !
                        </span>
                      )}
                  </Link>
                ))}
            </nav>
          </>
        }
      >
        <GitHubConnectedBanner />
        <ConnectBanner
          repos={a.repositories}
          installUrl={setup.githubAppInstallUrl}
        />
        {main}
      </SideLayout>
    </>
  );
}

function AgentSetupSection({
  a,
  setup,
}: {
  a: Application;
  setup: ApplicationSetup;
}) {
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Agent setup</h2>
          <p className="muted">
            {noRepository(a)
              ? `Set up another agent or conversation for ${a.name}.`
              : `Set up another repository or agent for ${a.name}.`}
          </p>
        </div>
      </div>
      <div className="card">
        <SetupText setup={setup} without={noRepository(a)} />
      </div>
    </section>
  );
}

/** What an app shows until its first proof: the repository, the coding agent (connected
 * once, in Settings; the step is left out once an agent has used Prova) and a prompt that
 * tells the agent about this app, so it connects the repository and names the app on its
 * proofs (ADR 0020). */
function Onboarding({
  a,
  setup,
  manage,
  tick,
  onChange,
}: {
  a: Application;
  setup: ApplicationSetup;
  manage: boolean;
  tick: number;
  onChange: () => void;
}) {
  const agents = useAsync(
    async () => (manage ? access.listAgents({}) : undefined),
    [manage, tick],
    ["agents"],
  );
  const active = agents.data?.agents.filter((x) => !x.revokeTime) ?? [];
  const names = agentNames(active.map((x) => x.name));
  // An agent that has called Prova means proofs can already come in: no step for it.
  const agentStep = !active.some((x) => x.lastSeenTime);
  const [addingRepo, setAddingRepo] = useState(false);
  const repoDone =
    a.repositories.length > 0 &&
    a.repositories.every(
      (r) => r.connection === "github_app" || r.connection === "public",
    );
  const without = noRepository(a);
  const promptStep = 1 + (without ? 0 : 1) + (agentStep ? 1 : 0);
  const [switching, setSwitching] = useState(false);
  const [error, setError] = useState("");
  const choose = async (withoutRepository: boolean) => {
    setSwitching(true);
    setError("");
    try {
      await applications.updateApplication({ id: a.id, withoutRepository });
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    }
    setSwitching(false);
  };
  return (
    <section className="card onboarding" aria-label={`Set up ${a.name}`}>
      <h2 className="welcome-title">Set up {a.name}</h2>
      <p className="muted">
        {without
          ? "No proofs yet. Your agent shows you each change here, and you approve it or ask for changes."
          : `No proofs yet. ${agentStep ? "Three" : "Two"} steps and your agents publish a proof with every pull request of ${a.name}.`}
      </p>
      {manage && a.repositories.length === 0 && (
        <div className="setup-choice">
          <RepositoryChoice
            without={without}
            onChange={choose}
            disabled={switching}
          />
          {error && <p className="error-text">{error}</p>}
        </div>
      )}
      <ol className="setup-steps">
        {!without && (
          <li className={repoDone ? "done" : ""}>
            <StepHead n={1} done={repoDone} title="Connect the repository" />
            {a.repositories.length > 0 ? (
              <ul className="plain-list">
                {a.repositories.map((r) => (
                  <li key={r.id}>
                    <span className="mono-name">{r.fullName}</span>{" "}
                    <ConnectionBadge connection={r.connection} />
                  </li>
                ))}
              </ul>
            ) : (
              <p className="muted">
                Your agent connects it when you paste the prompt in step{" "}
                {promptStep}.{" "}
                {manage && !addingRepo && (
                  <button className="link" onClick={() => setAddingRepo(true)}>
                    Add it yourself
                  </button>
                )}
              </p>
            )}
            {addingRepo && a.repositories.length === 0 && (
              <AddRepo a={a} onChange={onChange} />
            )}
            {!repoDone && (
              <p className="small muted">
                Prova follows its pull requests so proofs move to Archived when
                they merge. Private repositories need Prova's GitHub App.{" "}
                {setup.githubAppInstallUrl && (
                  <GitHubSettingsLink>
                    Connect GitHub in Settings
                  </GitHubSettingsLink>
                )}
              </p>
            )}
          </li>
        )}
        {agentStep && (
          <li className={names.length ? "done" : ""}>
            <StepHead
              n={without ? 1 : 2}
              done={names.length > 0}
              title="Connect your coding agent"
            />
            {names.length > 0 ? (
              <p className="muted">
                {joinNames(names)} {names.length === 1 ? "is" : "are"}{" "}
                connected. <Link to="/settings">Manage in Settings</Link>
              </p>
            ) : manage ? (
              <>
                <p className="muted">
                  Connect it to Prova once, in Settings. Every application then
                  shares it.
                </p>
                <Link to="/settings?add=mcp" className="button small primary">
                  Connect in Settings
                </Link>
              </>
            ) : (
              <p className="muted">
                Skip this if your agent already has Prova's MCP server. If not,
                a team admin connects it in Settings.
              </p>
            )}
          </li>
        )}
        <li>
          <StepHead n={promptStep} title={`Tell your agent about ${a.name}`} />
          {without ? (
            <>
              <p className="muted">
                Paste this prompt into the conversation where your agent builds{" "}
                {a.name}.
              </p>
              <CopyField
                label="Prompt"
                value={setup.standalonePrompt}
                multiline
                primary="Copy prompt"
              />
              <details className="setup-details">
                <summary>Keep it for every conversation</summary>
                <p className="muted small">
                  Paste this rule into the project's instructions, so new
                  conversations follow it too.
                </p>
                <CopyField
                  label="Project instructions"
                  value={setup.standaloneRule}
                  multiline
                />
              </details>
            </>
          ) : (
            <>
              <p className="muted">
                Paste this prompt into your coding agent in the repository. It
                connects the repository to {a.name}, adds the Proofs rule to
                CLAUDE.md or AGENTS.md and commits it. From then on, every pull
                request that changes what people see gets a proof here, with a
                Proof section in its description.
              </p>
              <CopyField
                label="Prompt"
                value={setup.agentPrompt}
                multiline
                primary="Copy prompt"
              />
              <details className="setup-details">
                <summary>Add the rule yourself instead</summary>
                <p className="muted small">
                  Commit it at the root of each repository so every agent
                  session follows it. <code>prova init</code> writes the rule
                  block; the last line sends the proofs to {a.name}.
                </p>
                <CopyField
                  label="CLAUDE.md / AGENTS.md"
                  value={ruleWithApp(setup)}
                  multiline
                />
              </details>
            </>
          )}
        </li>
        {without && (
          <li>
            <StepHead n={promptStep + 1} title="Review what it sends" />
            <p className="muted">
              Proofs arrive in Ready with screenshots and a link to open.
              Approve one and it moves to Archived. Ask for changes and your
              agent answers with a new version.
            </p>
          </li>
        )}
      </ol>
    </section>
  );
}

/** Agent names without repeats: three agents named "Claude Code", "Claude Code" and "Claude"
 * read "Claude Code and Claude". */
function agentNames(names: string[]): string[] {
  return [...new Set(names.map((n) => n.trim()).filter(Boolean))];
}

function joinNames(names: string[]): string {
  if (names.length <= 2) return names.join(" and ");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

/** The rule block, followed by the line that names the app by id, so proofs reach it from
 * any repository and after a rename (ADR 0020). */
function ruleWithApp(setup: ApplicationSetup): string {
  return `${setup.agentRule}\n${setup.appHint}\n`;
}

function SetupText({
  setup,
  without,
}: {
  setup: ApplicationSetup;
  without: boolean;
}) {
  if (without)
    return (
      <>
        <CopyField
          label="Prompt for your agent"
          value={setup.standalonePrompt}
          multiline
          primary="Copy prompt"
        />
        <CopyField
          label="Or the rule for the project's instructions"
          value={setup.standaloneRule}
          multiline
        />
      </>
    );
  return (
    <>
      <CopyField
        label="Prompt for your coding agent"
        value={setup.agentPrompt}
        multiline
        primary="Copy prompt"
      />
      <CopyField
        label="Or the rule for CLAUDE.md / AGENTS.md"
        value={ruleWithApp(setup)}
        multiline
      />
    </>
  );
}

function StepHead({
  n,
  title,
  done,
}: {
  n: number;
  title: string;
  done?: boolean;
}) {
  return (
    <div className="setup-step-head">
      {done ? <DoneMark /> : <span className="step-n static">{n}</span>}
      <strong>{title}</strong>
    </div>
  );
}

function AddRepo({ a, onChange }: { a: Application; onChange: () => void }) {
  const [repo, setRepo] = useState("");
  // Repositories without an app, suggested as the person types (the browser filters them).
  const list = useAsync(() => applications.listApplications({}), [], ["apps"]);
  const known = list.data?.unassignedRepositories ?? [];
  const listId = `repos-${a.id}`;
  const [error, setError] = useState("");
  const add = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    try {
      await applications.setRepositoryApplication({
        repository: repo.trim(),
        applicationId: a.id,
      });
      setRepo("");
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <form className="inline-form" onSubmit={add}>
      <input
        value={repo}
        onChange={(e) => setRepo(e.target.value)}
        placeholder={
          known.length
            ? `Search ${known.length} repositories or owner/name`
            : "owner/name"
        }
        aria-label="Repository"
        list={known.length ? listId : undefined}
        autoComplete="off"
        spellCheck={false}
        required
      />
      {known.length > 0 && (
        <datalist id={listId}>
          {known.map((r) => (
            <option key={r.id} value={r.fullName} />
          ))}
        </datalist>
      )}
      <button className="button">Add repository</button>
      {error && <p className="error-text">{error}</p>}
    </form>
  );
}

function Repositories({
  a,
  setup,
  manage,
  onChange,
}: {
  a: Application;
  setup: ApplicationSetup;
  manage: boolean;
  onChange: () => void;
}) {
  const installUrl = setup.githubAppInstallUrl;
  const without = noRepository(a);
  const [error, setError] = useState("");
  const choose = async (withoutRepository: boolean) => {
    setError("");
    try {
      await applications.updateApplication({ id: a.id, withoutRepository });
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  const remove = async (r: Repository) => {
    if (
      !confirm(
        `Remove ${r.fullName} from ${a.name}? Its proofs keep their app.`,
      )
    )
      return;
    await applications.setRepositoryApplication({
      repository: r.fullName,
      applicationId: "",
    });
    onChange();
  };
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Repositories</h2>
          <p className="muted">
            {without
              ? `${a.name} has no repository. An approval finishes a proof and moves it to Archived.`
              : `Proofs on these repositories are filed under ${a.name} when the agent names no app.`}
          </p>
        </div>
      </div>
      {manage && a.repositories.length === 0 && (
        <div className="setup-choice">
          <RepositoryChoice without={without} onChange={choose} />
          {error && <p className="error-text">{error}</p>}
        </div>
      )}
      {a.repositories.length > 0 && (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Repository</th>
                <th>Pull requests</th>
                <th className="num">Proofs</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {a.repositories.map((r) => (
                <tr key={r.id}>
                  <td className="strong primary">{r.fullName}</td>
                  <td data-label="Pull requests">
                    <ConnectionBadge connection={r.connection} />
                  </td>
                  <td className="num" data-label="Proofs">
                    {r.proofCount}
                  </td>
                  <td className="actions">
                    {r.connection !== "github_app" && installUrl && (
                      <GitHubSettingsLink>Connect GitHub</GitHubSettingsLink>
                    )}
                    {manage && (
                      <button className="link danger" onClick={() => remove(r)}>
                        Remove
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {manage && (
        <div className="add-repo">
          {without && (
            <p className="muted">
              With a repository, proofs follow its pull requests: a merge
              archives them instead of your approval.
            </p>
          )}
          <AddRepo a={a} onChange={onChange} />
        </div>
      )}
    </section>
  );
}

const checkModes = [
  { value: "remind", label: "Remind", hint: "the check is neutral" },
  { value: "block", label: "Block", hint: "the check fails" },
  { value: "off", label: "Off", hint: "no check" },
];

function Automation({
  a,
  manage,
  onChange,
}: {
  a: Application;
  manage: boolean;
  onChange: () => void;
}) {
  const initial = a.automation!;
  const [v, setV] = useState<ApplicationAutomation>(initial);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const dirty =
    v.archiveOnMerge !== initial.archiveOnMerge ||
    v.archiveOnClose !== initial.archiveOnClose ||
    v.prComment !== initial.prComment ||
    v.prHandoff !== initial.prHandoff ||
    (v.proofCheck || "remind") !== (initial.proofCheck || "remind");
  const set = (patch: Partial<ApplicationAutomation>) => {
    setSaved(false);
    setV({ ...v, ...patch });
  };
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      await applications.updateApplication({
        id: a.id,
        automation: {
          ...v,
          proofCheck: v.proofCheck === "remind" ? "" : v.proofCheck,
        },
      });
      setSaved(true);
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Automation</h2>
          <p className="muted">
            What Prova does on its own for {a.name}'s proofs and pull requests.
          </p>
        </div>
      </div>
      <div className="card automation">
        <Toggle
          checked={v.archiveOnMerge}
          disabled={!manage}
          onChange={(c) => set({ archiveOnMerge: c })}
          title="Archive proofs when the pull request merges"
          hint="They move from Ready to Archived. Off keeps them in Ready."
        />
        <Toggle
          checked={v.archiveOnClose}
          disabled={!manage}
          onChange={(c) => set({ archiveOnClose: c })}
          title="Archive proofs when the pull request is closed without merging"
          hint="They move from Ready to Archived."
        />
        <Toggle
          checked={v.prComment}
          disabled={!manage}
          onChange={(c) => set({ prComment: c })}
          title="Comment on pull requests"
          hint="One Prova comment per pull request with its proofs, kept up to date. Needs the GitHub App."
        />
        <Toggle
          checked={v.prHandoff}
          disabled={!manage}
          onChange={(c) => set({ prHandoff: c })}
          title="Post the review on pull requests"
          hint="When someone approves a proof, requests changes or rejects it, a new comment on its open pull requests tells the coding agent watching them. Needs the GitHub App."
        />
        <div className="toggle-row">
          <div>
            <div className="strong">
              Proof check on pull requests that change UI
            </div>
            <div className="muted small">
              The <em>Prova proofs</em> check when a UI change has no proof. A{" "}
              <code>.prova.yml</code> in the repository wins. Needs the GitHub
              App.
            </div>
          </div>
          <select
            value={v.proofCheck || "remind"}
            disabled={!manage}
            onChange={(e) => set({ proofCheck: e.target.value })}
            aria-label="Proof check"
          >
            {checkModes.map((m) => (
              <option key={m.value} value={m.value}>
                {m.label}: {m.hint}
              </option>
            ))}
          </select>
        </div>
        {error && <p className="error-text">{error}</p>}
        {manage && (
          <div className="dialog-actions">
            {saved && !dirty && (
              <span className="muted small saved">Saved</span>
            )}
            <button
              className="button primary"
              disabled={!dirty || busy}
              onClick={save}
            >
              {busy ? "Saving…" : "Save"}
            </button>
          </div>
        )}
      </div>
    </section>
  );
}

/** The built-in workflows, until the team's list loads. */
const builtinWorkflows: Workflow[] = [
  {
    id: "ready",
    name: "Ready for review",
    builtin: true,
    openAs: "ready",
    readyBy: "",
    mergeBy: "user",
    variable: "ready",
  },
  {
    id: "draft",
    name: "Draft",
    builtin: true,
    openAs: "draft",
    readyBy: "user",
    mergeBy: "user",
    variable: "draft",
  },
  {
    id: "draft-automerge",
    name: "Draft + auto-merge",
    builtin: true,
    openAs: "draft",
    readyBy: "user",
    mergeBy: "auto",
    variable: "draft-automerge",
  },
] as Workflow[];
const builtinHints: Record<string, string> = {
  ready: "CI on every push",
  draft: "CI once marked ready",
  "draft-automerge": "merges when green",
};

type Choices = Pick<Workflow, "openAs" | "readyBy" | "mergeBy">;

/** A workflow's step choices in a few words. */
function describeWorkflow(w: Choices) {
  return [
    w.openAs === "draft" ? "draft" : "ready for review",
    w.openAs === "draft" &&
      (w.readyBy === "agent" ? "agent marks ready" : "user marks ready"),
    w.mergeBy === "auto" ? "auto-merge" : "user merges",
  ]
    .filter(Boolean)
    .join(", ");
}

function workflowOption(w: Workflow) {
  return `${w.name}: ${w.builtin ? builtinHints[w.id] : describeWorkflow(w)}`;
}

function workflowVariable(w: Choices) {
  return w.openAs + (w.mergeBy === "auto" ? "-automerge" : "");
}

type Actor = "User" | "Agent" | "Prova" | "GitHub";
type FlowStep = {
  who: Actor[];
  what: string;
  ci?: "run" | "skip";
  loop?: boolean;
  // A step the workflow builder lets people choose.
  choice?: "open" | "ready" | "merge";
};

/** The steps a change goes through under a workflow's choices. */
function flowSteps(w: Choices): FlowStep[] {
  const draft = w.openAs === "draft";
  const steps: FlowStep[] = [
    { who: ["User", "Agent"], what: "Change the code and check it locally" },
    { who: ["Prova"], what: "Receives the agent's proof" },
    { who: ["Agent"], what: "Commits and pushes the branch" },
    draft
      ? {
          who: ["Agent"],
          what: "Opens the pull request as a draft",
          ci: "skip",
          choice: "open",
        }
      : {
          who: ["Agent"],
          what: "Opens the pull request, ready for review",
          ci: "run",
          choice: "open",
        },
    { who: ["User"], what: "Reviews the proof in Prova" },
    {
      who: ["Agent"],
      what: "Pushes fixes and a new proof until it is approved",
      ci: draft ? "skip" : "run",
      loop: true,
    },
  ];
  if (draft)
    steps.push(
      w.readyBy === "agent"
        ? {
            who: ["Agent"],
            what: "Marks the pull request ready once the proof is approved",
            ci: "run",
            choice: "ready",
          }
        : {
            who: ["User"],
            what: "Marks the pull request ready for review",
            ci: "run",
            choice: "ready",
          },
    );
  steps.push(
    w.mergeBy === "auto"
      ? {
          who: ["GitHub"],
          what: "Merges it once every check has passed",
          choice: "merge",
        }
      : { who: ["User"], what: "Merges the pull request", choice: "merge" },
  );
  return steps;
}

/** What people can choose at the builder's steps. */
const stepChoices: Record<
  NonNullable<FlowStep["choice"]>,
  { field: keyof Choices; options: { value: string; label: string }[] }
> = {
  open: {
    field: "openAs",
    options: [
      { value: "draft", label: "Opens the pull request as a draft" },
      { value: "ready", label: "Opens the pull request, ready for review" },
    ],
  },
  ready: {
    field: "readyBy",
    options: [
      { value: "user", label: "User marks it ready for review" },
      {
        value: "agent",
        label: "Agent marks it ready once the proof is approved",
      },
    ],
  },
  merge: {
    field: "mergeBy",
    options: [
      { value: "user", label: "User merges the pull request" },
      { value: "auto", label: "GitHub merges it once every check has passed" },
    ],
  },
};

/** The icon for who acts in a flow step. */
function ActorIcon({ who }: { who: Actor }) {
  const svg = {
    width: 16,
    height: 16,
    viewBox: "0 0 16 16",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.5,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    "aria-hidden": true,
  };
  switch (who) {
    case "GitHub":
      return <GitHubMark size={15} />;
    case "Prova":
      return <img src="/logo.svg" alt="" width={16} height={16} />;
    case "Agent":
      return (
        <svg {...svg}>
          <rect x="2.5" y="5" width="11" height="8.5" rx="2" />
          <path d="M8 5V2.5M6 9h.01M10 9h.01M6.5 11.5h3" />
        </svg>
      );
    default:
      return (
        <svg {...svg}>
          <circle cx="8" cy="5.2" r="2.7" />
          <path d="M2.8 14c.6-2.7 2.7-4.3 5.2-4.3s4.6 1.6 5.2 4.3" />
        </svg>
      );
  }
}

/** The steps of a workflow; with onChoose, its choosable steps become selects. */
function FlowSteps({
  w,
  onChoose,
  label,
}: {
  w: Choices;
  onChoose?: (c: Partial<Choices>) => void;
  label: string;
}) {
  return (
    <ol className="flow" aria-label={label}>
      {flowSteps(w).map((s, i) => {
        const choice = onChoose && s.choice ? stepChoices[s.choice] : undefined;
        return (
          <li key={i} className={s.loop ? "loop" : undefined}>
            <span className="flow-who">
              {s.who.map((a) => (
                <span
                  key={a}
                  className={`flow-actor who-${a.toLowerCase()}`}
                  title={a}
                >
                  <ActorIcon who={a} />
                  {a}
                </span>
              ))}
            </span>
            {choice ? (
              <select
                className="flow-choice"
                value={w[choice.field]}
                aria-label={`Step ${i + 1}`}
                onChange={(e) => {
                  const c: Partial<Choices> = {
                    [choice.field]: e.target.value,
                  };
                  if (choice.field === "openAs")
                    c.readyBy =
                      e.target.value === "draft" ? w.readyBy || "user" : "";
                  onChoose!(c);
                }}
              >
                {choice.options.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </select>
            ) : (
              <span className="flow-what">
                {s.loop && <span aria-label="repeats">↻ </span>}
                {s.what}
              </span>
            )}
            {s.ci && (
              <span
                className={s.ci === "run" ? "pill tiny warn" : "pill tiny good"}
              >
                {s.ci === "run" ? "Actions run" : "No Actions"}
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** A diagram of how a change flows under each workflow in use. */
function WorkflowFlow({
  mode,
  repos,
  workflows,
}: {
  mode: string;
  repos: { fullName: string; mode: string }[];
  workflows: Workflow[];
}) {
  const byId = (id: string) =>
    workflows.find((w) => w.id === id) ?? workflows[0];
  const groups = new Map<string, string[]>();
  for (const r of repos)
    groups.set(r.mode, [...(groups.get(r.mode) ?? []), r.fullName]);
  if (groups.size === 0) groups.set(mode, []);
  const modes = workflows.map((w) => w.id).filter((m) => groups.has(m));
  const [picked, setPicked] = useState(mode);
  const shown = groups.has(picked)
    ? picked
    : groups.has(mode)
      ? mode
      : modes[0];
  const w = byId(shown);
  return (
    <>
      <h3>How a change flows</h3>
      {modes.length > 1 && (
        <div className="chips" role="tablist">
          {modes.map((m) => (
            <button
              key={m}
              role="tab"
              aria-selected={m === shown}
              className={m === shown ? "chip on" : "chip"}
              onClick={() => setPicked(m)}
            >
              {byId(m).name} · {groups.get(m)!.length}{" "}
              {groups.get(m)!.length === 1 ? "repository" : "repositories"}
            </button>
          ))}
        </div>
      )}
      <FlowSteps w={w} label={`Steps under ${w.name}`} />
      {modes.length > 1 && (
        <p className="muted small">
          {w.name}: {groups.get(shown)!.join(", ")}
        </p>
      )}
      {w.openAs === "draft" && (
        <p className="muted small">
          Drafts skip Actions once your workflows follow{" "}
          <code>PR_WORKFLOW</code>.
        </p>
      )}
    </>
  );
}

/** Builds or edits one of the team's own workflows, on its flow. */
function WorkflowBuilder({
  initial,
  onSaved,
  onClose,
}: {
  initial?: Workflow;
  onSaved: (w: Workflow) => void;
  onClose: () => void;
}) {
  const [name, setName] = useState(initial?.name ?? "");
  const [c, setC] = useState<Choices>(
    initial ?? { openAs: "draft", readyBy: "user", mergeBy: "user" },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await applications.savePullRequestWorkflow({
        workflow: {
          id: initial?.id ?? "",
          name: name.trim(),
          openAs: c.openAs,
          readyBy: c.readyBy,
          mergeBy: c.mergeBy,
        },
      });
      onSaved(res.workflow!);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={initial ? `Edit ${initial.name}` : "New workflow"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="workflow-builder">
        <label className="field">
          <span>Name</span>
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Ready + auto-merge"
            maxLength={60}
            required
            autoFocus
          />
        </label>
        <p className="muted small">
          Choose what happens at the highlighted steps.
        </p>
        <FlowSteps
          w={c}
          onChoose={(x) => setC({ ...c, ...x })}
          label="Workflow steps"
        />
        {c.openAs === "ready" && c.mergeBy === "auto" && (
          <p className="warn-text small" role="note">
            Merges with no person in the loop: only the checks gate it.
          </p>
        )}
        <p className="muted small">
          <code>PR_WORKFLOW={workflowVariable(c)}</code>
        </p>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy || !name.trim()}>
            {busy ? "Saving…" : "Save workflow"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Where PR_WORKFLOW stands on a repository: written, or why not. */
function VariableStatus({
  r,
  want,
  onReplace,
}: {
  r: Repository;
  // The PR_WORKFLOW value of the repository's workflow.
  want: string;
  onReplace?: () => void;
}) {
  if (r.prWorkflowError === "kept")
    return (
      <>
        <span
          className="conn conn-public"
          title="Someone else set PR_WORKFLOW on this repository. Prova leaves it as it is."
        >
          <code>PR_WORKFLOW={r.prWorkflowFound}</code> set on GitHub, kept
        </span>
        {onReplace && (
          <button type="button" className="link small" onClick={onReplace}>
            Replace
          </button>
        )}
      </>
    );
  if (r.prWorkflowError === "no_app")
    return (
      <span
        className="conn conn-unknown"
        title="Prova's GitHub App is not installed on this repository, so it can't set PR_WORKFLOW."
      >
        No GitHub App
      </span>
    );
  if (r.prWorkflowError === "no_permission")
    return (
      <span
        className="conn conn-off"
        title="Prova's GitHub App needs the Variables: Read and write permission. Accept it on GitHub (Settings > GitHub Apps > Prova > Review request), then save again."
      >
        <span className="conn-dot" aria-hidden />
        Needs Variables permission
      </span>
    );
  if (r.prWorkflowError)
    return (
      <span className="conn conn-off" title={r.prWorkflowError}>
        <span className="conn-dot" aria-hidden />
        Not written
      </span>
    );
  if (!r.prWorkflowVariable) return null;
  const stale = r.prWorkflowVariable !== want;
  return (
    <span
      className={`conn ${stale ? "conn-unknown" : "conn-ok"}`}
      title={`The repository's Actions variable PR_WORKFLOW is ${r.prWorkflowVariable}.`}
    >
      <span className="conn-dot" aria-hidden />
      <code>PR_WORKFLOW={r.prWorkflowVariable}</code>
    </span>
  );
}

function PRWorkflow({
  a,
  me,
  setup,
  manage,
  onChange,
}: {
  a: Application;
  me: GetMeResponse;
  setup: ApplicationSetup;
  manage: boolean;
  onChange: () => void;
}) {
  const admin = me.kind === "operator" || me.role === "owner";
  const [workflows, setWorkflows] = useState<Workflow[]>(builtinWorkflows);
  const [builder, setBuilder] = useState<{
    initial?: Workflow;
    target?: string;
  } | null>(null);
  const [listError, setListError] = useState("");
  useEffect(() => {
    applications
      .listPullRequestWorkflows({})
      .then((res) => setWorkflows(res.workflows))
      .catch((err) => setListError(errorMessage(err)));
  }, []);
  const byId = (id: string) => workflows.find((w) => w.id === id);
  const nameOf = (id: string) => byId(id)?.name ?? id;
  const variableOf = (id: string) => byId(id)?.variable ?? id;
  const NEW = "__new";
  const initialOwn = Object.fromEntries(
    a.repositories.map((r) => [r.fullName, r.prWorkflowOverride]),
  );
  const [mode, setMode] = useState(a.prWorkflow || "ready");
  const [setVariable, setSetVariable] = useState(a.setPrWorkflowVariable);
  const [own, setOwn] = useState<Record<string, string>>(initialOwn);
  const [repos, setRepos] = useState(a.repositories);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const dirty =
    mode !== (a.prWorkflow || "ready") ||
    setVariable !== a.setPrWorkflowVariable ||
    a.repositories.some(
      (r) => (own[r.fullName] ?? "") !== r.prWorkflowOverride,
    );
  const save = async (replace: string[] = []) => {
    setBusy(true);
    setError("");
    try {
      const res = await applications.setPullRequestWorkflow({
        applicationId: a.id,
        mode,
        setVariable,
        replaceVariable: replace,
        repositories: a.repositories
          .filter((r) => (own[r.fullName] ?? "") !== r.prWorkflowOverride)
          .map((r) => ({
            repository: r.fullName,
            mode: own[r.fullName] ?? "",
          })),
      });
      setRepos(res.application?.repositories ?? repos);
      setSaved(true);
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  const failed = repos.filter((r) => r.prWorkflowError === "no_permission");
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>PR workflow</h2>
          <p className="muted">
            How agents open pull requests, and when CI runs.
          </p>
        </div>
      </div>
      <div className="card automation pr-workflow">
        <div className="toggle-row">
          <div className="strong">All repositories</div>
          <select
            value={mode}
            disabled={!manage}
            onChange={(e) => {
              if (e.target.value === NEW) return setBuilder({ target: "" });
              setSaved(false);
              setMode(e.target.value);
            }}
            aria-label="PR workflow for all repositories"
          >
            {workflows.map((w) => (
              <option key={w.id} value={w.id}>
                {workflowOption(w)}
              </option>
            ))}
            {admin && <option value={NEW}>New workflow…</option>}
          </select>
        </div>
        {repos.map((r) => (
          <div className="toggle-row" key={r.id}>
            <div className="repo-workflow">
              <span className="mono-name">{r.fullName}</span>
              {(setVariable || r.prWorkflowError) && (
                <VariableStatus
                  r={r}
                  want={variableOf(r.prWorkflow)}
                  onReplace={
                    manage && !dirty && !busy
                      ? () => {
                          if (
                            confirm(
                              `Replace PR_WORKFLOW=${r.prWorkflowFound} on ${r.fullName} with ${variableOf(r.prWorkflow)}?`,
                            )
                          )
                            save([r.fullName]);
                        }
                      : undefined
                  }
                />
              )}
            </div>
            <select
              value={own[r.fullName] ?? ""}
              disabled={!manage}
              onChange={(e) => {
                if (e.target.value === NEW)
                  return setBuilder({ target: r.fullName });
                setSaved(false);
                setOwn({ ...own, [r.fullName]: e.target.value });
              }}
              aria-label={`PR workflow for ${r.fullName}`}
            >
              <option value="">Same as all ({nameOf(mode)})</option>
              {workflows.map((w) => (
                <option key={w.id} value={w.id}>
                  {workflowOption(w)}
                </option>
              ))}
              {admin && <option value={NEW}>New workflow…</option>}
            </select>
          </div>
        ))}
        {repos.length === 0 && (
          <p className="muted small">No repositories yet.</p>
        )}
        <Toggle
          checked={setVariable}
          disabled={!manage}
          onChange={(c) => (setSaved(false), setSetVariable(c))}
          title="Set PR_WORKFLOW on GitHub"
          hint="Prova writes the mode to each repository's Actions variable, so CI can follow it. It never replaces a value someone else set, and never changes workflow files. Needs the GitHub App."
        />
        {failed.length > 0 && (
          <p className="error-text small" role="alert">
            Prova's GitHub App can't write <code>PR_WORKFLOW</code> on{" "}
            {failed.map((r) => r.fullName).join(", ")}: it needs the{" "}
            <strong>Variables: Read and write</strong> permission. Accept it on
            GitHub, then save again.
          </p>
        )}
        {error && <p className="error-text">{error}</p>}
        {manage && (
          <div className="dialog-actions">
            {saved && !dirty && (
              <span className="muted small saved">Saved</span>
            )}
            <button
              className="button primary"
              disabled={
                busy || (!dirty && (!setVariable || repos.length === 0))
              }
              onClick={() => save()}
            >
              {busy ? "Saving…" : dirty || !setVariable ? "Save" : "Save again"}
            </button>
          </div>
        )}
      </div>
      <WorkflowFlow
        mode={mode}
        workflows={workflows}
        repos={repos.map((r) => ({
          fullName: r.fullName,
          mode: own[r.fullName] || mode,
        }))}
      />
      <TeamWorkflows
        workflows={workflows.filter((w) => !w.builtin)}
        admin={admin}
        error={listError}
        onNew={() => setBuilder({})}
        onEdit={(w) => setBuilder({ initial: w })}
        onDeleted={(id) => setWorkflows(workflows.filter((w) => w.id !== id))}
      />
      {builder && (
        <WorkflowBuilder
          initial={builder.initial}
          onClose={() => setBuilder(null)}
          onSaved={(w) => {
            setWorkflows(
              builder.initial
                ? workflows.map((x) => (x.id === w.id ? w : x))
                : [...workflows, w],
            );
            if (builder.target === "") (setSaved(false), setMode(w.id));
            else if (builder.target) {
              setSaved(false);
              setOwn({ ...own, [builder.target]: w.id });
            }
            if (builder.initial) onChange();
            setBuilder(null);
          }}
        />
      )}
      <h3>Make CI follow it</h3>
      <p className="muted small">
        Drafts skip every job; auto-merge merges once all checks pass.{" "}
        <a href={setup.prWorkflowGuideUrl} target="_blank" rel="noreferrer">
          Template
        </a>
      </p>
      <CopyField
        label="Prompt for your coding agent"
        value={setup.ciPrompt}
        multiline
        primary="Copy prompt"
      />
    </section>
  );
}

/** The team's own workflows, for team admins to edit or delete. */
function TeamWorkflows({
  workflows,
  admin,
  error,
  onNew,
  onEdit,
  onDeleted,
}: {
  workflows: Workflow[];
  admin: boolean;
  error: string;
  onNew: () => void;
  onEdit: (w: Workflow) => void;
  onDeleted: (id: string) => void;
}) {
  const [deleteError, setDeleteError] = useState("");
  if (!admin && workflows.length === 0 && !error) return null;
  const remove = async (w: Workflow) => {
    if (!confirm(`Delete the workflow ${w.name}?`)) return;
    setDeleteError("");
    try {
      await applications.deletePullRequestWorkflow({ id: w.id });
      onDeleted(w.id);
    } catch (err) {
      setDeleteError(errorMessage(err));
    }
  };
  return (
    <>
      <h3>Team workflows</h3>
      {workflows.length > 0 && (
        <ul className="team-workflows">
          {workflows.map((w) => (
            <li key={w.id}>
              <span className="strong">{w.name}</span>
              <span className="muted small">{describeWorkflow(w)}</span>
              {admin && (
                <span className="row-actions">
                  <button
                    type="button"
                    className="link small"
                    onClick={() => onEdit(w)}
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    className="link small"
                    onClick={() => remove(w)}
                  >
                    Delete
                  </button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      {(error || deleteError) && (
        <p className="error-text small">{error || deleteError}</p>
      )}
      {admin && (
        <button type="button" className="button" onClick={onNew}>
          New workflow
        </button>
      )}
    </>
  );
}

function Toggle({
  checked,
  onChange,
  title,
  hint,
  disabled,
}: {
  checked: boolean;
  onChange: (c: boolean) => void;
  title: string;
  hint: string;
  disabled?: boolean;
}) {
  return (
    <label className="toggle-row">
      <div>
        <div className="strong">{title}</div>
        <div className="muted small">{hint}</div>
      </div>
      <input
        type="checkbox"
        role="switch"
        className="switch"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
      />
    </label>
  );
}

function Manage({ a, onChange }: { a: Application; onChange: () => void }) {
  const [dialog, setDialog] = useState<"" | "edit" | "merge">("");
  const del = async () => {
    if (
      !confirm(
        `Delete ${a.name}? Its ${a.proofCount} proofs stay, without an app, and its repositories are released.`,
      )
    )
      return;
    await applications.deleteApplication({ id: a.id });
    navigate("/");
  };
  return (
    <section>
      <h2>Manage</h2>
      <div className="card manage">
        <button className="button" onClick={() => setDialog("edit")}>
          Rename or describe…
        </button>
        <button className="button" onClick={() => setDialog("merge")}>
          Merge into another app…
        </button>
        <button className="button danger-outline" onClick={del}>
          Delete
        </button>
      </div>
      {dialog === "edit" && (
        <EditDialog
          a={a}
          onClose={() => setDialog("")}
          onDone={() => (setDialog(""), onChange())}
        />
      )}
      {dialog === "merge" && (
        <MergeDialog a={a} onClose={() => setDialog("")} />
      )}
    </section>
  );
}

function EditDialog({
  a,
  onClose,
  onDone,
}: {
  a: Application;
  onClose: () => void;
  onDone: () => void;
}) {
  const [name, setName] = useState(a.name);
  const [description, setDescription] = useState(a.description);
  const [error, setError] = useState("");
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await applications.updateApplication({
        id: a.id,
        name: name.trim(),
        description: description.trim(),
      });
      onDone();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <Dialog title={`Edit ${a.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <label className="field">
          <span>Name</span>
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            maxLength={64}
            required
            autoFocus
          />
        </label>
        <p className="muted small">
          Renaming also renames the app on its {a.proofCount} proofs. Agents
          that still send the old name create it again.
        </p>
        <label className="field">
          <span>Description</span>
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxLength={500}
          />
        </label>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary">Save</button>
        </div>
      </form>
    </Dialog>
  );
}

function MergeDialog({ a, onClose }: { a: Application; onClose: () => void }) {
  const list = useAsync(
    () => applications.listApplications({}),
    [],
    ["apps", "proofs"],
  );
  const [into, setInto] = useState("");
  const [error, setError] = useState("");
  const others = list.data?.applications.filter((x) => x.id !== a.id) ?? [];
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await applications.mergeApplication({ id: a.id, intoId: into });
      navigate(`/apps/${into}`);
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <Dialog title={`Merge ${a.name}`} onClose={onClose}>
      <form onSubmit={submit}>
        <p className="muted">
          Its {a.proofCount} proofs and {a.repositories.length} repositories
          move to the app you pick, and {a.name} is deleted. Use it when two
          names mean the same app.
        </p>
        <label className="field">
          <span>Merge into</span>
          <select
            value={into}
            onChange={(e) => setInto(e.target.value)}
            required
          >
            <option value="">Choose an application</option>
            {others.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
        </label>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={!into}>
            Merge
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function LockBadge() {
  return (
    <span
      className="lock-badge"
      title="Restricted: only its members and team admins see this application"
    >
      <svg
        width="11"
        height="11"
        viewBox="0 0 16 16"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.8"
        aria-hidden
      >
        <rect x="3" y="7" width="10" height="7" rx="1.5" />
        <path d="M5.5 7V5a2.5 2.5 0 0 1 5 0v2" />
      </svg>
      Restricted
    </span>
  );
}

type Draft = { userId: string; email: string; name: string; role: string };

/** Who can see the app: the whole team, or only its members (viewers and editors). Team
 * admins always see every app. */
function Access({
  a,
  me,
  manage,
  onChange,
}: {
  a: Application;
  me: GetMeResponse;
  manage: boolean;
  onChange: () => void;
}) {
  const team = useAsync(
    async () => (manage ? access.listMembers({}) : undefined),
    [manage],
  );
  const fromApp = (ms: ApplicationMember[]): Draft[] =>
    ms.map((m) => ({
      userId: m.userId,
      email: m.email,
      name: m.name,
      role: m.role,
    }));
  const [restricted, setRestricted] = useState(a.restricted);
  const [members, setMembers] = useState<Draft[]>(fromApp(a.members));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const key = (r: boolean, ms: Draft[]) =>
    JSON.stringify([r, ms.map((m) => [m.userId, m.role]).sort()]);
  const dirty =
    key(restricted, members) !== key(a.restricted, fromApp(a.members));
  const admins = team.data?.members.filter((m) => m.role === "owner") ?? [];
  const candidates =
    team.data?.members.filter(
      (m) => m.role !== "owner" && !members.some((x) => x.userId === m.userId),
    ) ?? [];
  const change = (f: () => void) => {
    setSaved(false);
    f();
  };
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      await applications.setApplicationAccess({
        id: a.id,
        restricted,
        members: restricted
          ? members.map((m) => ({ userId: m.userId, role: m.role }))
          : [],
      });
      setSaved(true);
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Access</h2>
          <p className="muted">
            Who can see {a.name} and its proofs. Agents see what the person who
            set them up can see. Team admins always see every app.
          </p>
        </div>
      </div>
      <div className="card access">
        <div
          className="access-modes"
          role="radiogroup"
          aria-label="Who can see this application"
        >
          <label className={`access-mode ${!restricted ? "on" : ""}`}>
            <input
              type="radio"
              name="access"
              checked={!restricted}
              disabled={!manage}
              onChange={() => change(() => setRestricted(false))}
            />
            <span>
              <strong>Everyone in the team</strong>
              <span className="muted small">
                Every member sees and edits it.
              </span>
            </span>
          </label>
          <label className={`access-mode ${restricted ? "on" : ""}`}>
            <input
              type="radio"
              name="access"
              checked={restricted}
              disabled={!manage}
              onChange={() => change(() => setRestricted(true))}
            />
            <span>
              <strong>Only people you add</strong>
              <span className="muted small">
                Viewers read its proofs; editors also change its settings and
                move its proofs.
              </span>
            </span>
          </label>
        </div>
        {restricted && (
          <table className="table stack access-table">
            <thead>
              <tr>
                <th>Person</th>
                <th>Access</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {admins.map((m) => (
                <tr key={m.userId} className="muted">
                  <td className="primary">
                    {m.displayName || m.email}{" "}
                    <span className="small">{m.email}</span>
                  </td>
                  <td data-label="Access">Team admin</td>
                  <td />
                </tr>
              ))}
              {a.providerMembers.map((m) => (
                <tr key={`provider-${m.userId}`}>
                  <td className="strong primary">
                    {m.name || m.email}{" "}
                    <span className="muted small">{m.email}</span>
                    {m.userId === me.id && (
                      <span className="muted small"> (you)</span>
                    )}
                  </td>
                  <td data-label="Access">
                    {m.role === "editor" ? "Editor" : "Viewer"}
                    <div className="muted small">
                      From your identity provider
                    </div>
                  </td>
                  <td />
                </tr>
              ))}
              {members.map((m) => (
                <tr key={m.userId}>
                  <td className="strong primary">
                    {m.name || m.email}{" "}
                    <span className="muted small">{m.email}</span>
                    {m.userId === me.id && (
                      <span className="muted small"> (you)</span>
                    )}
                  </td>
                  <td data-label="Access">
                    <select
                      value={m.role}
                      disabled={!manage}
                      onChange={(e) =>
                        change(() =>
                          setMembers(
                            members.map((x) =>
                              x.userId === m.userId
                                ? { ...x, role: e.target.value }
                                : x,
                            ),
                          ),
                        )
                      }
                      aria-label={`Access for ${m.name || m.email}`}
                    >
                      <option value="viewer">Viewer</option>
                      <option value="editor">Editor</option>
                    </select>
                  </td>
                  <td className="actions">
                    {manage && (
                      <button
                        className="link danger"
                        onClick={() =>
                          change(() =>
                            setMembers(
                              members.filter((x) => x.userId !== m.userId),
                            ),
                          )
                        }
                      >
                        Remove
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {restricted && manage && candidates.length > 0 && (
          <div className="inline-form access-add">
            <select
              value=""
              aria-label="Add a person"
              onChange={(e) => {
                const m = candidates.find((x) => x.userId === e.target.value);
                if (m)
                  change(() =>
                    setMembers([
                      ...members,
                      {
                        userId: m.userId,
                        email: m.email,
                        name: m.displayName,
                        role: "viewer",
                      },
                    ]),
                  );
              }}
            >
              <option value="">Add a person…</option>
              {candidates.map((m) => (
                <option key={m.userId} value={m.userId}>
                  {m.displayName ? `${m.displayName} (${m.email})` : m.email}
                </option>
              ))}
            </select>
          </div>
        )}
        {error && <p className="error-text">{error}</p>}
        {manage && (
          <div className="dialog-actions">
            {saved && !dirty && (
              <span className="muted small saved">Saved</span>
            )}
            <button
              className="button primary"
              disabled={!dirty || busy}
              onClick={save}
            >
              {busy ? "Saving…" : "Save access"}
            </button>
          </div>
        )}
      </div>
    </section>
  );
}
