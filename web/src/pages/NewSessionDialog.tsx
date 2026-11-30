import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { ChevronRight, ChevronsUpDown, Loader2 } from "lucide-react";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../ui/components/dialog";
import { Button } from "../ui/components/button";
import { Callout } from "../components/Callout";
import { FolderPanel } from "./FolderPanel";
import { HarnessIcon } from "../components/HarnessIcon";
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

// The form is a settings list: a label, its value, a hairline. A field only gets a box of its
// own when it is somewhere to write at length (the prompt).
const plain =
  "w-full min-w-0 bg-transparent text-right text-[13px] outline-none placeholder:text-faint-foreground";

function Row({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="px-4 py-2">
      <div className="flex min-h-6 items-center gap-4 text-[13px]">
        <span className="shrink-0 text-muted-foreground">{label}</span>
        <div className="flex min-w-0 flex-1 justify-end">{children}</div>
      </div>
      {hint && (
        <p className="mt-0.5 break-all text-right text-[11.5px] leading-4 text-faint-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/** A native select with no box: the value, and a chevron to say it can be changed. */
function Pick({
  label,
  value,
  onChange,
  options,
  disabled,
  danger,
  mono,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: [string, string][];
  disabled?: boolean;
  danger?: boolean;
  mono?: boolean;
}) {
  return (
    <span className="relative flex min-w-0 max-w-full items-center">
      <select
        aria-label={label}
        value={value}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
        className={cn(
          "min-w-0 max-w-full cursor-pointer appearance-none truncate bg-transparent py-0.5 pl-1 pr-5 text-right text-[13px] font-medium outline-none [text-align-last:right] disabled:cursor-not-allowed disabled:opacity-50",
          danger && "text-danger",
          mono && "font-mono text-xs font-normal",
        )}
      >
        {options.map(([id, text]) => (
          <option key={id} value={id}>
            {text}
          </option>
        ))}
      </select>
      <ChevronsUpDown className="pointer-events-none absolute right-0 size-3.5 text-faint-foreground" />
    </span>
  );
}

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
        className="sm:max-w-md"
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
          <DialogBody className="space-y-3 p-0">
            {machines?.length === 0 && (
              <div className="px-4 pt-3">
                <Callout tone="info">
                  You have no machines yet. Add one from the Machines page.
                </Callout>
              </div>
            )}
            <div className="divide-y divide-border border-b border-border">
              <Row label="Machine">
                {machines === null ? (
                  <span className="text-muted-foreground">Finding…</span>
                ) : (machines.filter((m) => m.online).length ?? 0) > 1 ? (
                  <Pick
                    label="Machine"
                    value={hostId ?? ""}
                    onChange={setHostId}
                    options={machines
                      .filter((m) => m.online)
                      .map((m) => [m.hostId, m.label])}
                  />
                ) : (
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate font-medium">
                      {machines.find((m) => m.hostId === hostId)?.label ?? "—"}
                    </span>
                    {hostId && (
                      <span className="size-1.5 shrink-0 rounded-full bg-success" />
                    )}
                  </span>
                )}
              </Row>
              <Row label="Agent">
                <div
                  className="flex min-w-0 rounded-lg border border-border p-0.5"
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
                      title={!info ? undefined : h.installed ? h.version : "Not installed on this machine"}
                      onClick={() => {
                        setHarnessId(h.id);
                        // Keep the chosen mode where the other agent has it.
                        if (!h.modes.some((m) => m.id === modeId))
                          setModeId(getPreferences().defaultMode);
                      }}
                      className={cn(
                        "flex min-w-0 cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-xs transition-colors disabled:cursor-not-allowed disabled:opacity-40",
                        h.id === harness.id && info
                          ? "bg-elevated font-medium text-foreground"
                          : "text-muted-foreground hover:text-foreground",
                      )}
                    >
                      <HarnessIcon
                        harness={h.id}
                        size="xs"
                        className="size-4 rounded-none bg-transparent"
                      />
                      <span className="truncate">{h.name}</span>
                      <span className="hidden font-mono text-[10.5px] text-faint-foreground sm:inline">
                        {info && h.installed ? h.version : ""}
                      </span>
                    </button>
                  ))}
                </div>
              </Row>
              <Row label="Permissions" hint={mode?.hint}>
                <Pick
                  label="Permissions"
                  value={mode?.id ?? ""}
                  onChange={setModeId}
                  danger={mode?.yolo}
                  disabled={harness.modes.length === 0}
                  options={harness.modes.map((m) => [m.id, m.label])}
                />
              </Row>
              <Row label="Folder">
                <button
                  type="button"
                  disabled={!conn}
                  onClick={() => setBrowsing(true)}
                  aria-label="Folder"
                  className="flex min-w-0 cursor-pointer items-center gap-1 text-right disabled:cursor-not-allowed disabled:opacity-50"
                >
                  <span className="min-w-0 truncate font-mono text-xs">
                    {conn
                      ? tilde(folder, home) || "Choose"
                      : hostId
                        ? "Connecting…"
                        : "—"}
                  </span>
                  <ChevronRight className="size-3.5 shrink-0 text-faint-foreground" />
                </button>
              </Row>
              {repoHere && (
                <Row
                  label="New worktree"
                  hint={
                    useWorktree
                      ? `Starts in ${cwd ? tilde(cwd, home) : "—"}`
                      : repoHere.current
                        ? `On ${repoHere.current}`
                        : undefined
                  }
                >
                  <button
                    type="button"
                    role="switch"
                    aria-label="Work in a new worktree"
                    aria-checked={useWorktree}
                    onClick={() => setUseWorktree((v) => !v)}
                    className={cn(
                      "relative h-[18px] w-8 shrink-0 cursor-pointer rounded-full transition-colors",
                      useWorktree ? "bg-accent" : "bg-border-strong",
                    )}
                  >
                    <span
                      className={cn(
                        "absolute top-0.5 size-3.5 rounded-full bg-card transition-all",
                        useWorktree ? "left-4" : "left-0.5",
                      )}
                    />
                  </button>
                </Row>
              )}
              {repoHere && useWorktree && (
                <>
                  <Row
                    label="New branch"
                    hint={
                      branchError ? (
                        <span className="text-danger">
                          That is not a branch name git would take.
                        </span>
                      ) : undefined
                    }
                  >
                    <input
                      aria-label="New branch"
                      className={plain + " font-mono text-xs"}
                      spellCheck={false}
                      autoCapitalize="off"
                      value={branch}
                      onChange={(e) => setWorktreeName(e.target.value)}
                    />
                  </Row>
                  <Row label="From branch">
                    <Pick
                      label="From branch"
                      mono
                      value={sourceBranch}
                      onChange={setSource}
                      options={(repoHere.branches.length
                        ? repoHere.branches
                        : [sourceBranch]
                      )
                        .filter(Boolean)
                        .map((b) => [b, b])}
                    />
                  </Row>
                </>
              )}
              <Row label="Model">
                {modelList === "failed" ? (
                  <input
                    aria-label="Model"
                    placeholder="Default"
                    className={plain + " font-mono text-xs"}
                    autoCapitalize="off"
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                  />
                ) : (
                  <Pick
                    label="Model"
                    value={model}
                    onChange={setModel}
                    disabled={!modelList}
                    options={[
                      ["", "Default"],
                      ...(modelList ?? []).map(
                        (m) => [m.id, m.label] as [string, string],
                      ),
                    ]}
                  />
                )}
              </Row>
              <Row label="Name">
                <input
                  aria-label="Name"
                  placeholder="Optional"
                  className={plain}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </Row>
            </div>
            <div className="px-4 pb-3">
              {here?.error && (
                <Callout tone="danger" className="mb-3">
                  {here.error}
                </Callout>
              )}
              <textarea
                aria-label="First prompt"
                placeholder="First prompt"
                rows={3}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                className="w-full resize-y rounded-lg border border-border bg-elevated px-2.5 py-2 text-[13px] leading-5 outline-none transition-[border-color,box-shadow] placeholder:text-faint-foreground focus:border-accent focus:ring-[3px] focus:ring-accent/15"
              />
              {error && (
                <Callout tone="danger" className="mt-3">
                  {error}
                </Callout>
              )}
            </div>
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
