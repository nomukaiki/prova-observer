import { useMemo, useState } from "react";
import type { Repository } from "../gen/prova/v1/repository_pb";

/** Whether a repository's full name holds every word of a search, ignoring case. */
export function matchesRepo(fullName: string, query: string): boolean {
  const name = fullName.toLowerCase();
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => name.includes(w));
}

/** Lists past this length get a search box. */
const searchFrom = 8;

/** Ticks repositories from a list that can run to hundreds (an install on a whole GitHub
 * organisation). A search box narrows the list; the ticked ones stay listed above it, so
 * a search never hides what is selected. Ticked repositories open at the top of the
 * list, which keeps its order while the person works. */
export function RepoPicker({
  repos,
  picked,
  onChange,
  label = "Repositories",
}: {
  repos: Repository[];
  picked: Set<string>;
  onChange: (picked: Set<string>) => void;
  label?: string;
}) {
  const [query, setQuery] = useState("");
  // Fixed when the picker opens: ticking a box must not move rows under the pointer.
  const [first] = useState(() => new Set(picked));
  const ordered = useMemo(
    () => [
      ...repos.filter((r) => first.has(r.fullName)),
      ...repos.filter((r) => !first.has(r.fullName)),
    ],
    [repos, first],
  );
  const shown = query
    ? ordered.filter((r) => matchesRepo(r.fullName, query))
    : ordered;
  const toggle = (name: string, on: boolean) => {
    const n = new Set(picked);
    if (on) n.add(name);
    else n.delete(name);
    onChange(n);
  };
  const selected = repos.filter((r) => picked.has(r.fullName));
  return (
    <fieldset className="field plain repo-picker">
      <div className="repo-picker-head">
        <span>{label}</span>
        <span className="muted" aria-live="polite">
          {picked.size === 0
            ? `${repos.length} available`
            : `${picked.size} of ${repos.length} selected`}
        </span>
        {picked.size > 0 && (
          <button
            type="button"
            className="link"
            onClick={() => onChange(new Set())}
          >
            Clear
          </button>
        )}
      </div>
      {selected.length > 0 && repos.length >= searchFrom && (
        <ul className="repo-picked" aria-label="Selected repositories">
          {selected.map((r) => (
            <li key={r.id}>
              <span>{r.fullName}</span>
              <button
                type="button"
                className="link"
                aria-label={`Remove ${r.fullName}`}
                onClick={() => toggle(r.fullName, false)}
              >
                ✕
              </button>
            </li>
          ))}
        </ul>
      )}
      {repos.length >= searchFrom && (
        <input
          type="search"
          className="repo-search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            // Enter never submits the form from here; with one match it ticks it.
            e.preventDefault();
            if (shown.length === 1) {
              toggle(shown[0].fullName, !picked.has(shown[0].fullName));
              setQuery("");
            }
          }}
          placeholder={`Search ${repos.length} repositories`}
          aria-label="Search repositories"
          autoComplete="off"
          spellCheck={false}
        />
      )}
      <div
        className={`repo-pick-list ${repos.length >= searchFrom ? "scroll" : ""}`}
      >
        {shown.map((r) => (
          <label key={r.id} className="check">
            <input
              type="checkbox"
              checked={picked.has(r.fullName)}
              onChange={(e) => toggle(r.fullName, e.target.checked)}
            />
            <span>{r.fullName}</span>
          </label>
        ))}
        {shown.length === 0 && (
          <p className="muted repo-none">No repository matches “{query}”.</p>
        )}
      </div>
    </fieldset>
  );
}
