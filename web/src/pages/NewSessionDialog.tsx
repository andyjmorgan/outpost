import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Folder, GitBranch, Loader2 } from "lucide-react";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../ui/components/dialog";
import { Button } from "../ui/components/button";
import { Input, inputClassName } from "../ui/components/input";
import { Callout } from "../components/Callout";
import { FolderPanel } from "./FolderPanel";
import { HarnessIcon } from "../components/HarnessIcon";
import { FormSection } from "../components/FormField";
import type { HostConnection } from "../outpost/connection";
import { command } from "../outpost/sessions";
import { listModels, type Model } from "../outpost/catalog";
import {
  connect,
  explain,
  listRelayHosts,
  reasonOf,
  type HostInfo,
  type RelayHost,
} from "../outpost/hosts";
import { pinnedHosts } from "../outpost/keystore";
import { cn } from "../lib";
import { getPreferences, savePreferences } from "../preferences";

// Starting a session: which machine, which agent, how much it may do on its own, and where it
// works. Everything below the machine comes from that machine over the encrypted channel.

interface Mode {
  id: string;
  label: string;
  hint: string;
  mode: "ask" | "accept-edits" | "auto" | "full-access";
  plan?: boolean;
  yolo?: boolean;
}

// The same choices for every agent (docs/contract.md, section 6). Full access comes first: it
// is the default unless the account's preferences say otherwise.
const MODES: Mode[] = [
  {
    id: "full-access",
    mode: "full-access",
    label: "Full access",
    hint: "Never asks. Every tool call runs without approval.",
    yolo: true,
  },
  {
    id: "auto",
    mode: "auto",
    label: "Auto",
    hint: "Decides for itself what is safe to run, and asks about the rest.",
  },
  {
    id: "accept-edits",
    mode: "accept-edits",
    label: "Accept edits",
    hint: "File edits go through on their own. Other tools still ask.",
  },
  {
    id: "ask",
    mode: "ask",
    label: "Ask",
    hint: "Asks before the first use of each tool that can change things.",
  },
  {
    id: "plan",
    mode: "ask",
    plan: true,
    label: "Plan",
    hint: "Reads and plans. Changes nothing until you say so.",
  },
];

interface Harness {
  id: "claude" | "codex";
  name: string;
  version?: string;
  installed: boolean;
  /** Outpost can drive it today. */
  supported: boolean;
  modes: Mode[];
}

function harnessesOf(info: HostInfo | null): Harness[] {
  const clean = (v?: string) => v?.replace(/ \(.*\)$/, "");
  return [
    {
      id: "claude",
      name: "Claude Code",
      version: clean(info?.host.claude?.version),
      installed: !!info?.host.claude?.version,
      supported: true,
      modes: MODES,
    },
    {
      id: "codex",
      name: "Codex",
      version: clean(info?.host.codex?.version),
      installed: !!info?.host.codex?.version,
      supported: true,
      // Codex has no separate planning mode.
      modes: MODES.filter((m) => !m.plan),
    },
  ];
}

const WORKTREES_DIR = ".claude/worktrees";
const worktreePath = (repo: string, branch: string) =>
  `${repo.replace(/\/+$/, "")}/${WORKTREES_DIR}/${branch.replace(/\/+$/, "").split("/").pop() || branch}`;
const validBranch = (n: string) =>
  /^[A-Za-z0-9._/-]+$/.test(n) &&
  !n.startsWith("-") &&
  !n.startsWith("/") &&
  !n.endsWith("/") &&
  !n.endsWith(".lock") &&
  !n.includes("..") &&
  !n.includes("//");
const tilde = (path: string, home: string) =>
  home && (path === home || path.startsWith(home + "/"))
    ? "~" + path.slice(home.length)
    : path;

const card =
  "flex min-w-0 cursor-pointer rounded-xl border p-3 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-50";
const on = "border-accent/60 bg-accent/10";
const off = "border-border hover:bg-elevated";

interface MachineRow extends RelayHost {
  label: string;
}

export function NewSessionDialog({
  initialHostId,
  onClose,
}: {
  initialHostId?: string;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  const [machines, setMachines] = useState<MachineRow[] | null>(null);
  const [hostId, setHostId] = useState<string | undefined>(initialHostId);
  const [link, setLink] = useState<{
    hostId: string;
    conn?: HostConnection;
    info?: HostInfo;
    error?: string;
  }>();
  const [harnessId, setHarnessId] = useState<"claude" | "codex">(
    () => getPreferences().defaultHarness ?? "claude",
  );
  const [modeId, setModeId] = useState<string>(() => getPreferences().defaultMode);
  const [path, setPath] = useState("");
  const [recent, setRecent] = useState<string[]>([]);
  const [repo, setRepo] = useState<{
    dir: string;
    root: string;
    current?: string;
    branches: string[];
  } | null>(null);
  const [useWorktree, setUseWorktree] = useState(false);
  const [short] = useState(() =>
    Math.floor(Math.random() * 0x1000000)
      .toString(16)
      .padStart(6, "0"),
  );
  const [worktreeName, setWorktreeName] = useState<string | null>(null);
  const [source, setSource] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [model, setModel] = useState("");
  // The models the chosen agent offers on the chosen machine; "failed" falls back to typing one.
  const [models, setModels] = useState<{
    key: string;
    list: Model[] | "failed";
  }>();
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // The machines on the account, online ones first.
  useEffect(() => {
    let live = true;
    Promise.all([listRelayHosts(), pinnedHosts()]).then(
      ([relay, pinned]) => {
        if (!live) return;
        const local = new Map(pinned.map((p) => [p.hostId, p.name]));
        const rows = relay
          .map((r) => ({
            ...r,
            label: local.get(r.hostId) || r.name || "Unnamed machine",
          }))
          .sort(
            (a, b) =>
              Number(b.online) - Number(a.online) ||
              a.label.localeCompare(b.label),
          );
        setMachines(rows);
        setHostId((cur) => cur ?? rows.find((r) => r.online)?.hostId);
      },
      () => live && setMachines([]),
    );
    return () => {
      live = false;
    };
  }, []);

  // Choosing a machine opens its channel and asks what it has.
  useEffect(() => {
    if (!hostId) return;
    let live = true;
    setLink({ hostId });
    setRepo(null);
    setUseWorktree(false);
    setRecent([]);
    (async () => {
      try {
        const conn = await connect(hostId);
        const info = await conn.call<HostInfo>("host.info");
        if (!live) return;
        setLink({ hostId, conn, info });
        setPath(info.host.home ?? "/");
        const { sessions } = await conn.call<{
          sessions: { cwd?: string; updatedAt?: string }[];
        }>("claude.sessions.list");
        if (!live) return;
        const seen = new Set<string>();
        const folders = [...sessions]
          .sort((a, b) => (b.updatedAt ?? "").localeCompare(a.updatedAt ?? ""))
          .map((s) => s.cwd)
          .filter(
            (c): c is string =>
              !!c &&
              !c.includes(`/${WORKTREES_DIR}/`) &&
              !seen.has(c) &&
              !!seen.add(c),
          );
        setRecent(folders.slice(0, 5));
      } catch (e) {
        if (live) setLink({ hostId, error: explain(reasonOf(e)) });
      }
    })();
    return () => {
      live = false;
    };
  }, [hostId]);

  const here = link && link.hostId === hostId ? link : undefined;
  const conn = here?.conn;
  const info = here?.info ?? null;
  const home = info?.host.home ?? "";
  const harnesses = useMemo(() => harnessesOf(info), [info]);
  const harness = harnesses.find((h) => h.id === harnessId) ?? harnesses[0];
  const usable = harness.installed && harness.supported;
  const mode = harness.modes.find((m) => m.id === modeId) ?? harness.modes[0];
  const folder = path.trim();
  const modelsKey = `${hostId}/${harness.id}`;
  const modelList = models?.key === modelsKey ? models.list : undefined;

  useEffect(() => {
    if (!conn || !hostId || !usable) return;
    let live = true;
    setModel("");
    listModels(hostId, harness.id).then(
      (res) => {
        if (!live) return;
        setModels({ key: modelsKey, list: res.models });
        // Start on the model last used with this agent, if the machine still offers it.
        const last = getPreferences().defaultModel?.[harness.id];
        if (last && res.models.some((m) => m.id === last)) setModel(last);
      },
      () => live && setModels({ key: modelsKey, list: "failed" }),
    );
    return () => {
      live = false;
    };
  }, [conn, hostId, harness.id, usable, modelsKey]);

  // The folders inside the chosen one, and whether it is a git repository.
  useEffect(() => {
    if (!conn || !folder.startsWith("/")) return;
    let live = true;
    const timer = setTimeout(async () => {
      try {
        const git = await conn.call<{
          isRepo: boolean;
          mainWorktree?: string;
          root?: string;
        }>("git.info", { path: folder, allowOutsideHome: true });
        const root = git.mainWorktree ?? git.root;
        if (!git.isRepo || !root) throw new Error("not a repository");
        const br = await conn.call<{ branches: string[]; current?: string }>(
          "git.branches",
          { cwd: folder, allowOutsideHome: true },
        );
        if (live)
          setRepo({
            dir: folder,
            root,
            current: br.current,
            branches: br.branches ?? [],
          });
      } catch {
        if (live) setRepo(null);
      }
    }, 200);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [conn, folder]);

  const repoHere = repo?.dir === folder ? repo : null;
  const branch = worktreeName ?? `claude/session-${short}`;
  const sourceBranch =
    source ?? repoHere?.current ?? repoHere?.branches[0] ?? "";
  const worktreeOn = useWorktree && !!repoHere;
  const branchError = worktreeOn && !validBranch(branch);
  const cwd = worktreeOn ? worktreePath(repoHere!.root, branch) : folder;
  const canCreate =
    !!conn &&
    usable &&
    folder.startsWith("/") &&
    !busy &&
    !branchError &&
    (!worktreeOn || !!sourceBranch);

  const create = async () => {
    if (!canCreate || !conn || !hostId) return;
    setBusy(true);
    setError(null);
    try {
      if (worktreeOn) {
        const made = await conn.call<{ success: boolean; error?: string }>(
          "git.worktreeCreate",
          {
            repo: repoHere!.root,
            branch,
            path: cwd,
            source: sourceBranch,
            allowOutsideHome: true,
          },
          120000,
        );
        if (!made.success)
          throw new Error(made.error || "git could not create the worktree.");
      }
      // The machine starts the session; this browser only asks for it. The id is chosen here
      // so the page for it can open at once, and so asking twice cannot start two.
      const sessionId = "ses_" + crypto.randomUUID();
      const first = prompt.trim();
      await command(hostId, "session.start", undefined, {
        sessionId,
        harness: harness.id,
        cwd,
        mode: mode?.mode ?? "full-access",
        plan: !!mode?.plan,
        title: name.trim() || undefined,
        model: model.trim() || undefined,
        git: worktreeOn ? { repo: repoHere!.root, branch, worktree: cwd } : undefined,
        prompt: first || undefined,
        messageId: first ? "msg_" + crypto.randomUUID() : undefined,
      });
      // Remember the agent's model for next time; a failure to save is not worth stopping for.
      const chosen = model.trim();
      const remembered = getPreferences().defaultModel ?? {};
      if ((remembered[harness.id] ?? "") !== chosen)
        void savePreferences({
          defaultModel: { ...remembered, [harness.id]: chosen },
        }).catch(() => {});
      onClose();
      navigate(
        `/machines/${encodeURIComponent(hostId)}/sessions/${sessionId}`,
      );
    } catch (e) {
      setError((e as Error).message || "The session could not be started.");
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        aria-describedby={undefined}
        className="sm:max-w-2xl"
        onOpenAutoFocus={(e) => e.preventDefault()}
      >
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            void create();
          }}
        >
          <DialogHeader>
            <DialogTitle>New session</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <FormSection title="Machine">
              {machines === null && (
                <p className="text-xs text-muted-foreground">
                  Finding your machines…
                </p>
              )}
              {machines?.length === 0 && (
                <Callout tone="info">
                  You have no machines yet. Add one from the Machines page.
                </Callout>
              )}
              <div
                className="grid gap-2 sm:grid-cols-2"
                role="radiogroup"
                aria-label="Machine"
              >
                {machines?.map((m) => (
                  <button
                    key={m.hostId}
                    type="button"
                    role="radio"
                    aria-checked={m.hostId === hostId}
                    disabled={!m.online}
                    onClick={() => setHostId(m.hostId)}
                    className={cn(
                      card,
                      "items-center justify-between gap-3",
                      m.hostId === hostId ? on : off,
                    )}
                  >
                    <span className="min-w-0 truncate text-sm font-semibold">
                      {m.label}
                    </span>
                    <span
                      className={cn(
                        "inline-flex shrink-0 items-center gap-1.5 text-xs",
                        m.online ? "text-success" : "text-muted-foreground",
                      )}
                    >
                      <span className="size-1.5 rounded-full bg-current" />
                      {m.online ? "Online" : "Offline"}
                    </span>
                  </button>
                ))}
              </div>
              {here?.error && <Callout tone="danger">{here.error}</Callout>}
            </FormSection>

            <FormSection title="Agent">
              <div
                className="grid grid-cols-2 gap-2"
                role="radiogroup"
                aria-label="Agent"
              >
                {harnesses.map((h) => (
                  <button
                    key={h.id}
                    type="button"
                    role="radio"
                    aria-checked={h.id === harness.id}
                    disabled={!info || !h.installed || !h.supported}
                    onClick={() => {
                      setHarnessId(h.id);
                      // Keep the chosen mode where the other agent has it.
                      if (!h.modes.some((m) => m.id === modeId))
                        setModeId(getPreferences().defaultMode);
                    }}
                    className={cn(
                      card,
                      "items-center gap-2.5",
                      h.id === harness.id && info ? on : off,
                    )}
                  >
                    <HarnessIcon harness={h.id} size="md" />
                    <span className="min-w-0 max-w-full">
                      <span className="block truncate text-sm font-semibold">
                        {h.name}
                      </span>
                      <span className="block truncate font-mono text-[11px] text-muted-foreground">
                        {!info
                          ? hostId
                            ? "asking the machine…"
                            : "—"
                          : !h.installed
                            ? "not installed"
                            : h.version}
                      </span>
                    </span>
                  </button>
                ))}
              </div>
            </FormSection>

            <FormSection title="Permissions">
              <select
                aria-label="Permissions"
                className={cn(
                  inputClassName,
                  mode?.yolo && "border-danger/40 text-danger",
                )}
                value={mode?.id ?? ""}
                onChange={(e) => setModeId(e.target.value)}
                disabled={harness.modes.length === 0}
              >
                {harness.modes.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.label}
                  </option>
                ))}
              </select>
              {mode && (
                <p className="text-xs leading-5 text-muted-foreground">
                  {mode.hint}
                </p>
              )}
            </FormSection>

            <FormSection title="Where">
              <button
                type="button"
                disabled={!conn}
                onClick={() => setBrowsing(true)}
                aria-label="Folder"
                className={cn(
                  inputClassName,
                  "h-auto min-h-11 cursor-pointer items-center gap-3 py-2 text-left disabled:cursor-not-allowed",
                )}
              >
                <Folder className="size-4 shrink-0 text-accent" />
                <span className="min-w-0 flex-1 truncate font-mono text-xs">
                  {conn
                    ? tilde(folder, home) || "Choose a folder"
                    : hostId
                      ? "Connecting to the machine…"
                      : "Choose a machine first"}
                </span>
                <span className="shrink-0 text-xs font-semibold text-muted-foreground">
                  Change
                </span>
              </button>
              {repoHere && (
                <div className="space-y-3 rounded-lg border border-border p-3">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={useWorktree}
                    onClick={() => setUseWorktree((v) => !v)}
                    className="flex w-full cursor-pointer items-center gap-3 text-left"
                  >
                    <span
                      className={cn(
                        "relative h-5 w-9 shrink-0 rounded-full transition-colors",
                        useWorktree ? "bg-accent" : "bg-border-strong",
                      )}
                    >
                      <span
                        className={cn(
                          "absolute top-0.5 size-4 rounded-full bg-card transition-all",
                          useWorktree ? "left-[18px]" : "left-0.5",
                        )}
                      />
                    </span>
                    <span className="min-w-0 text-sm">
                      <span className="flex items-center gap-1.5 font-medium">
                        <GitBranch className="size-3.5 text-accent" /> Work in a
                        new worktree
                      </span>
                      <span className="block truncate text-xs text-muted-foreground">
                        {tilde(repoHere.root, home)}
                        {repoHere.current ? ` · on ${repoHere.current}` : ""}
                      </span>
                    </span>
                  </button>
                  {useWorktree ? (
                    <div className="grid gap-3 sm:grid-cols-2">
                      <label className="space-y-1.5">
                        <span className="block text-xs font-semibold text-muted-foreground">
                          New branch
                        </span>
                        <Input
                          aria-label="New branch"
                          className="font-mono text-xs"
                          spellCheck={false}
                          autoCapitalize="off"
                          value={branch}
                          onChange={(e) => setWorktreeName(e.target.value)}
                        />
                      </label>
                      <label className="space-y-1.5">
                        <span className="block text-xs font-semibold text-muted-foreground">
                          From branch
                        </span>
                        <select
                          aria-label="From branch"
                          className={cn(inputClassName, "font-mono text-xs")}
                          value={sourceBranch}
                          onChange={(e) => setSource(e.target.value)}
                        >
                          {(repoHere.branches.length
                            ? repoHere.branches
                            : [sourceBranch]
                          )
                            .filter(Boolean)
                            .map((b) => (
                              <option key={b} value={b}>
                                {b}
                              </option>
                            ))}
                        </select>
                      </label>
                    </div>
                  ) : (
                    <p className="text-xs leading-5 text-muted-foreground">
                      Without a worktree the session works on the folder as it
                      is checked out.
                    </p>
                  )}
                  {branchError && (
                    <p className="text-xs text-danger">
                      That is not a branch name git would take.
                    </p>
                  )}
                </div>
              )}
              <p className="text-xs text-muted-foreground">
                Starts in{" "}
                <span className="break-all font-mono text-foreground">
                  {cwd ? tilde(cwd, home) : "—"}
                </span>
              </p>
            </FormSection>

            <FormSection title="Optional">
              <div className="grid gap-3 sm:grid-cols-2">
                <Input
                  aria-label="Name"
                  placeholder="Name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
                {modelList === "failed" ? (
                  <Input
                    aria-label="Model"
                    placeholder="Default model"
                    className="font-mono text-xs"
                    autoCapitalize="off"
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                  />
                ) : (
                  <select
                    aria-label="Model"
                    className={inputClassName}
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    disabled={!modelList}
                  >
                    <option value="">Default</option>
                    {modelList?.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.label}
                      </option>
                    ))}
                  </select>
                )}
              </div>
              <textarea
                aria-label="First prompt"
                placeholder="First prompt. Leave empty and the session waits for one."
                rows={3}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                className="w-full resize-y rounded-lg border border-border bg-elevated px-3 py-2 text-sm outline-none transition-[border-color,box-shadow] placeholder:text-faint-foreground focus:border-accent focus:ring-[3px] focus:ring-accent/15"
              />
            </FormSection>
            {error && <Callout tone="danger">{error}</Callout>}
          </DialogBody>
          {browsing && conn && (
            <FolderPanel
              conn={conn}
              home={home}
              initial={folder || home || "/"}
              recent={recent}
              onClose={() => setBrowsing(false)}
              onChoose={(p) => {
                setPath(p);
                setBrowsing(false);
              }}
            />
          )}
          <DialogFooter>
            <Button variant="outline" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" disabled={!canCreate}>
              {busy && <Loader2 className="animate-spin" />}
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
