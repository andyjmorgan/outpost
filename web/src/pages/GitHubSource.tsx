import { useEffect, useState } from "react";
import { ChevronRight, Lock } from "lucide-react";
import { FilterPick, Row } from "../components/SettingsList";
import { GitHubIcon } from "../components/GitHubIcon";
import { GitHubConnectionError, githubBranches, githubRepos, type GitHubRepo } from "../outpost/github";

// A GitHub repository and branch to start a session from, for the New session dialog. The
// lists come from this server, which keeps the account's GitHub sign-in; the machine clones the
// repository itself when the session starts.

export interface GitHubChoice {
  repo: string;
  base: string;
}

export function GitHubSource({
  value,
  onChange,
  onConnectionLost,
}: {
  value: GitHubChoice;
  onChange: (v: GitHubChoice) => void;
  onConnectionLost: () => void;
}) {
  const [picking, setPicking] = useState(!value.repo);
  const [query, setQuery] = useState("");
  const [repos, setRepos] = useState<GitHubRepo[] | null>(null);
  const [listError, setListError] = useState("");
  const [branches, setBranches] = useState<{ repo: string; list: string[] } | null>(null);
  const [branchError, setBranchError] = useState("");

  // Recently pushed repositories, or those matching what is typed.
  useEffect(() => {
    if (!picking) return;
    let live = true;
    const timer = setTimeout(
      () => {
        githubRepos(query.trim()).then(
          (list) => {
            if (!live) return;
            setRepos(list);
            setListError("");
          },
          (e: Error) => {
            if (!live) return;
            if (e instanceof GitHubConnectionError) onConnectionLost();
            else setListError(e.message);
          },
        );
      },
      query ? 300 : 0,
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [picking, query]);

  // The chosen repository's branches, its default first; the default is chosen unless the
  // person already picked one of them.
  useEffect(() => {
    if (!value.repo) return;
    let live = true;
    setBranchError("");
    githubBranches(value.repo).then(
      (res) => {
        if (!live) return;
        setBranches({ repo: value.repo, list: res.branches });
        if (!res.branches.includes(value.base)) onChange({ repo: value.repo, base: res.branches[0] ?? "" });
      },
      (e: Error) => {
        if (!live) return;
        if (e instanceof GitHubConnectionError) onConnectionLost();
        else setBranchError(e.message);
      },
    );
    return () => {
      live = false;
    };
  }, [value.repo]);

  const list = branches?.repo === value.repo ? branches.list : null;

  return (
    <>
      <Row label={<><GitHubIcon className="size-3.5 text-foreground" />Repository</>}>
        <button
          type="button"
          aria-label="Repository"
          aria-expanded={picking}
          onClick={() => setPicking((p) => !p)}
          className="flex min-w-0 cursor-pointer items-center gap-1 text-right"
        >
          <span className="min-w-0 truncate font-mono text-xs">{value.repo || "Choose"}</span>
          <ChevronRight className={"size-3.5 shrink-0 text-faint-foreground transition-transform " + (picking ? "rotate-90" : "")} />
        </button>
      </Row>
      {picking && (
        <div className="space-y-1.5 px-4 py-2">
          <input
            aria-label="Search repositories"
            placeholder="Search"
            className="w-full min-w-0 rounded-md border border-border bg-background px-2 py-1 font-mono text-xs outline-none placeholder:text-faint-foreground"
            spellCheck={false}
            autoCapitalize="off"
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            // Enter searches here; it must not submit the New session form.
            onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
          />
          {listError ? (
            <p className="text-xs text-danger">{listError}</p>
          ) : repos === null ? (
            <p className="text-xs text-muted-foreground">Loading…</p>
          ) : repos.length === 0 ? (
            <p className="text-xs text-muted-foreground">None found</p>
          ) : (
            <ul role="listbox" aria-label="Repositories" className="max-h-56 overflow-y-auto rounded-md border border-border">
              {repos.map((r) => (
                <li key={r.fullName}>
                  <button
                    type="button"
                    role="option"
                    aria-selected={r.fullName === value.repo}
                    onClick={() => {
                      if (r.fullName !== value.repo) onChange({ repo: r.fullName, base: r.defaultBranch });
                      setPicking(false);
                    }}
                    className={
                      "flex w-full cursor-pointer items-center gap-1.5 px-2 py-1.5 text-left text-xs hover:bg-elevated " +
                      (r.fullName === value.repo ? "bg-accent-subtle" : "")
                    }
                  >
                    <span className="min-w-0 flex-1 truncate font-mono">{r.fullName}</span>
                    {r.private && <Lock aria-label="Private" className="size-3 shrink-0 text-faint-foreground" />}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {value.repo && (
        <Row
          label="Branch"
          hint={branchError ? <span className="text-danger">{branchError}</span> : undefined}
        >
          {list ? (
            <FilterPick
              label="Branch"
              mono
              value={value.base}
              onChange={(base) => onChange({ repo: value.repo, base })}
              options={list.map((b, i): [string, string] => [b, i === 0 ? `${b} (default)` : b])}
            />
          ) : (
            <span className="text-xs text-muted-foreground">{branchError ? "—" : "Loading…"}</span>
          )}
        </Row>
      )}
    </>
  );
}
