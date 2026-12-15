import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { toast } from "sonner";
import {
  ChevronRight,
  Command,
  CornerDownLeft,
  ImagePlus,
  Loader2,
  LoaderCircle,
  Pencil,
  Plus,
  Shield,
  X,
} from "lucide-react";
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
import { AgentPick } from "../components/AgentPick";
import { FolderPanel } from "./FolderPanel";
import { fileActions } from "./FileActions";
import { ComposerTools, ComposerWorkspace } from "./SessionComposer";
import { lastMachine, readWorkspace, rememberWorkspace, type Workspace } from "./sessionWorkspace";
import { setGroupMember, useGroups } from "../session/groups";
import { GitHubSignInButton } from "./GitHubConnect";
import { GitHubSource, type GitHubChoice } from "./GitHubSource";
import { GITHUB_CAPABILITY, githubFolder, githubStatus, type GitHubStatus } from "../outpost/github";
import { useFeature } from "../features";
import type { Harness as HarnessID } from "../components/HarnessIcon";
import { RpcError, type HostConnection } from "../outpost/connection";
import { useAwaitingSignIn } from "../auth";
import { command, refusal, type CommandArgs } from "../outpost/sessions";
import { imagesIn, upload, type Attachment } from "../session/attachments";
import { useActivity } from "../session/activity";
import { listModels, lowestUsageHarness, profileChoices, readHarnessUsage, type HarnessChoice, type HeadroomChoice, type Model } from "../outpost/catalog";
import { resetsIn } from "../session/Limits";
import {
  connect,
  explain,
  listRelayHosts,
  reasonOf,
  whenBack,
  type HostInfo,
  type RelayHost,
  machineLabel,
  supportsGemini,
  supportsGrok,
} from "../outpost/hosts";
import { pinnedHosts } from "../outpost/keystore";
import { cn, DESKTOP, tilde, trackKeyboardViewport } from "../lib";
import { FilterPick, Pick, plain, Row, Switch } from "../components/SettingsList";
import { modesForHarness, resolveMode, type Mode } from "../session/modes";
import { getPreferences, loadPreferences, savePreferences, usePreferences } from "../preferences";
import { thisMachine } from "../desktop";
import { isAbsolutePath, joinPath } from "../fabric/host";

// Starting a session: which machine, which agent, how much it may do on its own, and where it
// works. Everything below the machine comes from that machine over the encrypted channel.

interface Harness {
  id: HarnessID;
  name: string;
  version?: string;
  installed: boolean;
  /** Outpost can drive it today. */
  supported: boolean;
  modes: Mode[];
}

/** The agents the picker lists for a machine. Grok, OpenCode and Pi each require their server switch. */
export function harnessesOf(info: HostInfo | null, grok: boolean, openCodeOn = false, piOn = false): Harness[] {
  const clean = (v?: string) => v?.replace(/ \(.*\)$/, "");
  const agents: Harness[] = [
    {
      id: "claude",
      name: "Claude Code",
      version: clean(info?.host.claude?.version),
      installed: !!info?.host.claude?.version,
      supported: true,
      modes: modesForHarness("claude", info?.host.claude?.permissionModes),
    },
    {
      id: "codex",
      name: "Codex",
      version: clean(info?.host.codex?.version),
      installed: !!info?.host.codex?.version,
      supported: true,
      // Codex has no separate planning mode.
      modes: modesForHarness("codex", info?.host.codex?.permissionModes),
    },
  ];
  const google = info?.host.antigravity;
  if (supportsGemini(info?.host)) {
    agents.push({
      id: "antigravity", name: "Gemini", version: clean(google?.version),
      installed: true, supported: true, modes: modesForHarness("antigravity", google?.permissionModes),
    });
  }
  const openCode = info?.host.opencode;
  if (openCodeOn && openCode?.version && openCode.permissionModes?.length) {
    agents.push({
      id: "opencode", name: "OpenCode", version: clean(openCode.version),
      installed: true, supported: true, modes: modesForHarness("opencode", openCode.permissionModes),
    });
  }
  const pi = info?.host.pi;
  if (piOn && pi?.version && pi.permissionModes?.length) {
    agents.push({
      id: "pi", name: "Pi", version: clean(pi.version),
      installed: true, supported: true, modes: modesForHarness("pi", pi.permissionModes),
    });
  }
  const xai = info?.host.grok;
  if (grok && supportsGrok(info?.host)) {
    agents.push({
      id: "grok", name: "Grok", version: clean(xai?.version),
      installed: true, supported: true, modes: modesForHarness("grok", xai?.permissionModes),
    });
  }
  return agents;
}

/**
 * The agent a new session starts with on a machine offering these agents: the one picked in the
 * dialog, else the account's default, else Claude Code. One the machine does not offer gives
 * way to the next, and when neither is offered the dialog takes the most headroom among those it
 * does, as a lowest-usage default would.
 */
export function agentFor(
  picked: HarnessID | undefined,
  preferred: HarnessID | "lowest-usage" | undefined,
  offered: readonly HarnessID[],
): HarnessID | "lowest-usage" {
  if (picked && offered.includes(picked)) return picked;
  const wanted = preferred ?? "claude";
  return wanted === "lowest-usage" || offered.includes(wanted) ? wanted : "lowest-usage";
}

const WORKTREES_DIR = ".claude/worktrees";

const RECENT_FOLDERS = 5;

/** The folders sessions worked in on the machine, newest first. The machine keeps the list
 *  (sessions.folders); a machine from before it has only its legacy list to go by. */
async function recentFolders(conn: HostConnection, info: HostInfo): Promise<string[]> {
  if (info.host.capabilities?.includes("sessions.folders")) {
    const { folders } = await conn.call(
      "sessions.folders",
      { limit: RECENT_FOLDERS },
    );
    return folders.map((f) => f.path);
  }
  const { sessions } = await conn.call("claude.sessions.list");
  const seen = new Set<string>();
  return [...sessions]
    .sort((a, b) => (b.updatedAt ?? "").localeCompare(a.updatedAt ?? ""))
    .map((s) => s.cwd)
    .filter(
      (c): c is string =>
        !!c && !c.includes(`/${WORKTREES_DIR}/`) && !seen.has(c) && !!seen.add(c),
    )
    .slice(0, RECENT_FOLDERS);
}
export const defaultSessionBranch = (short: string) => `outpost/session-${short}`;
export const worktreePath = (repo: string, branch: string) =>
  joinPath(joinPath(repo, WORKTREES_DIR), branch.replace(/\/+$/, "").split("/").pop() || branch);
export const validBranch = (n: string) =>
  /^[A-Za-z0-9._/-]+$/.test(n) &&
  !n.startsWith("-") &&
  !n.startsWith("/") &&
  !n.endsWith("/") &&
  !n.endsWith(".lock") &&
  !n.includes("..") &&
  !n.includes("//");

/** Whether the dialog should offer starting from GitHub: feature on, server set up,
 *  account connected (or awaiting reconnect), and the chosen machine able to clone. */
export function canOfferGitHub(
  feature: boolean,
  status: GitHubStatus | null,
  capabilities?: readonly string[],
): boolean {
  return (
    feature &&
    !!status?.available &&
    !!(status.connected || status.needsReconnect) &&
    !!capabilities?.includes(GITHUB_CAPABILITY)
  );
}

// The folder last chosen on each machine, kept in this browser only so the server never learns
// a machine's paths. It is the folder picked, never the worktree made inside it.
const LAST_FOLDER_KEY = "outpost-last-folder";
function lastFolder(hostId: string): string | undefined {
  try {
    const all = JSON.parse(localStorage.getItem(LAST_FOLDER_KEY) ?? "{}");
    const p = all?.[hostId];
    return typeof p === "string" && isAbsolutePath(p) ? p : undefined;
  } catch {
    return undefined;
  }
}
function rememberFolder(hostId: string, path: string) {
  try {
    const all = JSON.parse(localStorage.getItem(LAST_FOLDER_KEY) ?? "{}") ?? {};
    localStorage.setItem(
      LAST_FOLDER_KEY,
      JSON.stringify({ ...all, [hostId]: path }),
    );
  } catch {
    // A private window or a full store: not worth stopping for.
  }
}

// Where the last session started: a folder, or a GitHub repository (by name). Kept in this
// browser like the folder above.
const LAST_ORIGIN_KEY = "outpost-last-origin";
interface LastOrigin {
  origin: "folder" | "github";
  repo?: string;
}
function lastOrigin(): LastOrigin {
  try {
    const v = JSON.parse(localStorage.getItem(LAST_ORIGIN_KEY) ?? "{}");
    if (v?.origin === "github")
      return { origin: "github", repo: typeof v.repo === "string" ? v.repo : undefined };
  } catch {
    // Unreadable: start from a folder.
  }
  return { origin: "folder" };
}
function rememberOrigin(v: LastOrigin) {
  try {
    localStorage.setItem(LAST_ORIGIN_KEY, JSON.stringify(v));
  } catch {
    // As above.
  }
}

/** A session start as sent, kept to send again unchanged if its answer was lost. */
interface Start {
  hostId: string;
  id: string;
  args: CommandArgs;
  folder: string;
  /** The GitHub repository it starts from, if it does. */
  github?: string;
  workspace?: Workspace;
  harness: Harness["id"];
  model: string;
}

interface MachineRow extends RelayHost {
  label: string;
}

function Remaining({ usedPercent, resetsAt, now }: { usedPercent: number; resetsAt?: string; now: number }) {
  const reset = resetsIn(resetsAt, now);
  return <><span className="font-medium text-foreground">{Math.round(100 - usedPercent)}%</span> remaining{reset && ` · ${reset}`}</>;
}

export function NewSessionButton({ onClick, iconOnly = false }: { onClick: () => void; iconOnly?: boolean }) {
  const { machines } = useActivity();
  const hint = machines?.total === 0 ? "Add a machine to start a session" : undefined;
  const button = (
    <Button
      variant="outline"
      size={iconOnly ? "iconSm" : "default"}
      aria-label="New session"
      aria-description={hint}
      title={hint ?? (iconOnly ? "Activity" : undefined)}
      disabled={!machines?.online}
      onClick={onClick}
    >
      <Plus /> {!iconOnly && <span>New</span>}
    </Button>
  );
  // A disabled button ignores the pointer, so the reason sits on a wrapper where hover can read it.
  return hint ? <span title={hint} className="inline-flex cursor-not-allowed self-center">{button}</span> : button;
}

export function NewSessionDialog({
  initialHostId,
  onClose,
}: {
  initialHostId?: string;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  // The prompt-first layout, and a group on that layout, are on for every account.
  const composer = true;
  const groupsOn = true;
  const { groups, loaded: groupsLoaded } = useGroups(groupsOn);
  const [previousHost] = useState(() => composer ? initialHostId ?? lastMachine() : undefined);
  const [saved, setSaved] = useState(() => readWorkspace(previousHost));
  const [expanded, setExpanded] = useState(!saved);
  const [pickedGroup, setPickedGroup] = useState<string>();
  const wantedGroup = pickedGroup ?? saved?.groupId;
  const groupId = groupsOn && (!groupsLoaded || groups.some(g => g.id === wantedGroup))
    ? wantedGroup || undefined : undefined;
  const promptField = useRef<HTMLTextAreaElement>(null);
  const branchField = useRef<HTMLInputElement>(null);
  const signingIn = useAwaitingSignIn();
  const [machines, setMachines] = useState<MachineRow[] | null>(null);
  const [hostId, setHostId] = useState<string | undefined>(initialHostId);
  const [link, setLink] = useState<{
    hostId: string;
    conn?: HostConnection;
    info?: HostInfo;
    error?: string;
  }>();
  const [pickedHarness, setPickedHarness] = useState<Harness["id"]>();
  const [pickedProfile, setPickedProfile] = useState("");
  const [usage, setUsage] = useState<{ candidates: HarnessChoice[]; choice?: HeadroomChoice }>();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60000);
    return () => clearInterval(timer);
  }, []);
  const { defaultMode, defaultHarness, defaultModel } = usePreferences();
  const [preferencesReady, setPreferencesReady] = useState(false);
  useEffect(() => {
    void loadPreferences().then(() => setPreferencesReady(true));
  }, []);
  const [pickedMode, setModeId] = useState<string>();
  const modeId = pickedMode ?? defaultMode;
  const [path, setPath] = useState("");
  const [recent, setRecent] = useState<string[]>([]);
  const [repo, setRepo] = useState<{
    dir: string;
    root: string;
    current?: string;
    publishedMain?: string;
    branches: string[];
  } | null>(null);
  const [useWorktree, setUseWorktree] = useState(saved?.worktree ?? false);
  const [checkedFolder, setCheckedFolder] = useState<string>();
  // Where the session works: a folder on the machine, or a GitHub repository the machine
  // clones into its own folder (only when the server has GitHub, the account is connected,
  // and the machine can clone).
  const [last] = useState<LastOrigin>(() => composer ? { origin: "folder" } : lastOrigin());
  const [origin, setOrigin] = useState<"folder" | "github">(saved?.origin ?? last.origin);
  const [gh, setGh] = useState<GitHubStatus | null>();
  const [ghChoice, setGhChoice] = useState<GitHubChoice>({
    repo: saved?.repo ?? last.repo ?? "", base: "",
    preferredBase: saved?.origin === "github" ? saved.base : undefined,
  });
  const githubFeature = useFeature("github");
  useEffect(() => {
    if (githubFeature) githubStatus().then(setGh, () => setGh(null));
  }, [githubFeature]);
  const [short] = useState(() =>
    Math.floor(Math.random() * 0x1000000)
      .toString(16)
      .padStart(6, "0"),
  );
  const [worktreeName, setWorktreeName] = useState<string | null>(null);
  const [source, setSource] = useState<string | null>(saved?.origin === "folder" ? saved.base ?? null : null);
  const [fetchError, setFetchError] = useState<string | null>(null);
  function chooseSource(value: string | null) {
    setSource(value);
    setFetchError(null);
  }
  const [name, setName] = useState("");
  const [pickedModel, setPickedModel] = useState<{ key: string; id: string }>();
  // The models the chosen agent offers on the chosen machine; "failed" falls back to typing one.
  const [models, setModels] = useState<{
    key: string;
    list: Model[] | "failed";
  }>();
  const [prompt, setPrompt] = useState("");
  // Chosen up front: images for the first prompt are sent to the machine as they are attached,
  // into this session's folder, before the session exists.
  const [sessionId] = useState(() => "ses_" + crypto.randomUUID());
  // A start whose answer was lost may still have happened. Until the machine answers, Create
  // sends that same request again under the same command id, so the machine either runs it for
  // the first time or returns what it already did; never a second, different start.
  const unanswered = useRef<Start>(undefined);
  // While it is unanswered the form is locked: Create would not send any change made to it.
  const [unresolved, setUnresolved] = useState(false);
  const pending = (start?: Start) => {
    unanswered.current = start;
    setUnresolved(!!start);
  };
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const held = useRef(attachments);
  held.current = attachments;
  const picker = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // The machines on the account, online ones first.
  useEffect(() => {
    let live = true;
    Promise.all([listRelayHosts(), pinnedHosts(), thisMachine()]).then(
      ([relay, pinned, self]) => {
        if (!live) return;
        const local = new Map(pinned.map((p) => [p.hostId, p.name]));
        const rows = relay
          .map((r) => ({
            ...r,
            label: machineLabel(r, local.get(r.hostId)),
          }))
          .sort(
            (a, b) =>
              Number(b.online) - Number(a.online) ||
              a.label.localeCompare(b.label),
          );
        setMachines(rows);
        if (previousHost) {
          // Don't start on a different computer just because the previous one went offline.
          const online = rows.find(r => r.online && r.hostId === previousHost);
          setHostId(online?.hostId);
          if (!online) setExpanded(true);
          return;
        }
        // In the desktop app, the computer it runs on comes first when it is online.
        setHostId((cur) => cur ?? rows.find((r) => r.online && r.hostId === self)?.hostId ?? rows.find((r) => r.online)?.hostId);
      },
      () => live && setMachines([]),
    );
    return () => {
      live = false;
    };
  }, []);

  // Bumped when the machine's channel closes or comes back, so the dialog opens a fresh one: a
  // dialog left open over a server restart must not keep the dead channel.
  const [linkTry, setLinkTry] = useState(0);
  useEffect(() => {
    if (!hostId) return;
    setLink({ hostId });
    // Images already sent went to the machine that was chosen before.
    unattach(new Set(held.current.map((a) => a.id)));
    setRepo(null);
    setCheckedFolder(undefined);
    setRecent([]);
    setPath("");
    return whenBack(hostId, () => setLinkTry((n) => n + 1));
  }, [hostId]);

  // Choosing a machine opens its channel and asks what it has.
  useEffect(() => {
    if (!hostId) return;
    let live = true;
    let off: (() => void) | undefined;
    (async () => {
      try {
        const conn = await connect(hostId);
        const info = (await conn.call("host.info")) as HostInfo;
        if (!live) return;
        off = conn.onClose(() => {
          if (!live) return;
          // The folder panel reads through this channel: it closes with it rather than coming
          // back by itself on the next one.
          setBrowsing(false);
          setLinkTry((n) => n + 1);
        });
        setLink({ hostId, conn, info });
        // A start that may have happened keeps its note until it is settled.
        if (!unanswered.current) setError(null);
        setPath((p) => p || (saved?.folder ?? lastFolder(hostId) ?? info.host.home ?? "/"));
        const folders = await recentFolders(conn, info).catch(() => []);
        if (!live) return;
        setRecent(folders);
      } catch (e) {
        if (live) setLink({ hostId, error: explain(reasonOf(e)) });
      }
    })();
    return () => {
      live = false;
      off?.();
    };
  }, [hostId, linkTry]);

  const here = link && link.hostId === hostId ? link : undefined;
  const conn = here?.conn;
  const info = here?.info ?? null;
  const home = info?.host.home ?? "";
  const grokOffered = useFeature("grok");
  const openCodeOn = useFeature("opencode");
  const piOn = useFeature("pi");
  const harnesses = useMemo(() => harnessesOf(info, grokOffered, openCodeOn, piOn), [info, grokOffered, openCodeOn, piOn]);
  const offered = harnesses.filter((h) => h.installed && h.supported);
  const preferred = preferencesReady || pickedHarness
    ? agentFor(pickedHarness, defaultHarness, offered.map((h) => h.id))
    : undefined;
  const candidates = useMemo(() => harnesses
    .filter((h) => h.installed && h.supported && (preferred === "lowest-usage" || preferred === h.id))
    .flatMap((h) => preferred === "lowest-usage"
      ? profileChoices(h.id, info?.host[h.id]?.profiles)
      : [{ id: h.id, profile: pickedProfile || undefined }]), [harnesses, info, preferred, pickedProfile]);
  useEffect(() => {
    if (!hostId || !candidates.length) return;
    let live = true;
    const reading = preferred === "lowest-usage"
      ? lowestUsageHarness(hostId, candidates, defaultModel?.antigravity)
      : readHarnessUsage(hostId, candidates[0]);
    void reading.then((choice) => {
      if (live) {
        setNow(Date.now());
        setUsage({ candidates, choice });
      }
    });
    return () => {
      live = false;
    };
  }, [hostId, candidates, preferred, defaultModel?.antigravity]);

  const checked = usage?.candidates === candidates;
  const measured = checked ? usage.choice : undefined;
  const harnessId = preferred === "lowest-usage"
    ? (candidates.length === 1 && candidates[0].id !== "antigravity" ? candidates[0].id : measured?.id)
    : preferred;
  const checkingUsage = !checked && (candidates.length > 0 || !preferencesReady || (hostId && !here?.error && !info));
  const noneInstalled = !!info && !harnesses.some((h) => h.installed);
  const usageStatus = checkingUsage
    ? "Checking usage…"
    : noneInstalled
      ? "No agent installed"
      : checked && !measured ? "No native Gemini model available" : "Usage unavailable";
  const harness = harnesses.find((h) => h.id === harnessId) ?? harnesses[0];
  const profiles = info?.host[harness.id]?.profiles ?? [];
  const profile = preferred === "lowest-usage" ? measured?.profile : pickedProfile || undefined;
  const usable = harnessId === harness.id && harness.installed && harness.supported && (!profile || profiles.includes(profile));
  // Inherit the account's default permission mode (or the user's pick) whenever this harness
  // supports it, falling back safely without escalating into full access on restricted hosts.
  const mode = resolveMode(harness.modes, modeId);
  function chooseHarness(h: Harness) {
    if (pickedHarness === h.id) return;
    setPickedHarness(h.id);
    setPickedProfile("");
    setPickedModel(undefined);
    if (pickedMode !== undefined && !h.modes.some(m => m.id === pickedMode))
      setModeId(undefined); // back to the account's default, once it is read
  }
  const folder = path.trim();
  const modelsKey = JSON.stringify([hostId, harness.id, profile]);
  const autoGemini = measured?.gemini;
  const modelList = autoGemini?.models ?? (models?.key === modelsKey ? models.list : undefined);
  const lastModel = defaultModel?.[harness.id];
  const remembered = Array.isArray(modelList) ? modelList.find(m => m.id === lastModel)?.id : undefined;
  const model = pickedModel?.key === modelsKey ? pickedModel.id : autoGemini?.suggestedModel ?? remembered ?? "";
  const setModel = (id: string) => setPickedModel({ key: modelsKey, id });

  useEffect(() => {
    if (!conn || !hostId || !usable || autoGemini) return;
    let live = true;
    listModels(hostId, harness.id, profile).then(
      (res) => {
        if (!live) return;
        setModels({ key: modelsKey, list: res.models });
      },
      () => live && setModels({ key: modelsKey, list: "failed" }),
    );
    return () => {
      live = false;
    };
  }, [conn, hostId, harness.id, profile, usable, modelsKey, autoGemini]);

  // The folders inside the chosen one, and whether it is a git repository.
  useEffect(() => {
    if (!conn || !isAbsolutePath(folder)) return;
    let live = true;
    const timer = setTimeout(async () => {
      try {
        const git = await conn.call("git.info", { path: folder, allowOutsideHome: true });
        const root = git.mainWorktree ?? git.root;
        if (!git.isRepo || !root) throw new Error("not a repository");
        const br = await conn.call(
          "git.branches",
          { cwd: folder, allowOutsideHome: true },
        );
        if (live)
          setRepo({
            dir: folder,
            root,
            current: br.current,
            publishedMain: br.publishedMain,
            branches: br.branches ?? [],
          });
      } catch {
        if (live) setRepo(null);
      } finally {
        if (live) setCheckedFolder(folder);
      }
    }, 200);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [conn, folder]);

  // A preview is an object URL: let it go with the attachment, and with the dialog.
  function unattach(ids: Set<string>) {
    for (const a of held.current) if (ids.has(a.id)) URL.revokeObjectURL(a.url);
    setAttachments((list) => list.filter((x) => !ids.has(x.id)));
  }
  useEffect(
    () => () => held.current.forEach((a) => URL.revokeObjectURL(a.url)),
    [],
  );
  const attach = (files: File[]) => {
    if (!conn || !hostId || !home || busy || unresolved) return;
    for (const file of files) {
      const a: Attachment = {
        id: crypto.randomUUID(),
        name: file.name || "image",
        url: URL.createObjectURL(file),
      };
      setAttachments((list) => [...list, a]);
      // The channel open now, not the one the dialog opened with: it may have been replaced.
      connect(hostId)
        .then((c) => upload(c, home, sessionId, file))
        .then(
        (p) =>
          setAttachments((list) =>
            list.map((x) => (x.id === a.id ? { ...x, path: p } : x)),
          ),
        (e) =>
          setAttachments((list) =>
            list.map((x) => (x.id === a.id ? { ...x, error: refusal(e) } : x)),
          ),
      );
    }
  };
  const uploading = attachments.some((a) => !a.path && !a.error);
  // An image that could not be sent is taken off before starting, not quietly left behind.
  const unsent = attachments.some((a) => a.error);
  const images = attachments.filter((a) => a.path).map((a) => a.path!);

  // Behind the github feature flag, and only when the account's GitHub integration is connected.
  const githubOffered = canOfferGitHub(githubFeature, gh ?? null, info?.host.capabilities);
  const fromGitHub = githubOffered && origin === "github";
  const repoHere = !fromGitHub && repo?.dir === folder ? repo : null;
  const branch = worktreeName ?? defaultSessionBranch(short);
  const localBranch = repoHere?.current || repoHere?.branches[0] || "";
  const upstream = repoHere?.publishedMain;
  const published = upstream ? `published ${upstream}` : null;
  const sourceBranch = source ?? (localBranch === "main" && published ? published : localBranch);
  const usePublished = !!published && sourceBranch === published;
  const worktreeOn = useWorktree && !!repoHere;
  const missingSource = composer && worktreeOn && !usePublished && !repoHere.branches.includes(sourceBranch);
  const missingWorktree = composer && !fromGitHub && useWorktree && !repoHere;
  const missingGitHub = composer && origin === "github" && !githubOffered;
  const branchError = (worktreeOn || fromGitHub) && !validBranch(branch);
  const unavailableGitHub = missingGitHub && !!info && (!githubFeature || gh !== undefined);
  const unavailableMachine = !!(composer && previousHost && machines && !hostId);
  const mustExpand = composer && (
    branchError || missingSource || unavailableGitHub || unavailableMachine || !!fetchError ||
    (missingWorktree && checkedFolder === folder) ||
    (fromGitHub && (!gh?.connected || !ghChoice.repo || !!ghChoice.error))
  );
  const showWorkspace = expanded || mustExpand;
  useEffect(() => {
    if (composer && (error || here?.error || mustExpand)) setExpanded(true);
  }, [composer, error, here?.error, mustExpand]);
  const ghFolder = fromGitHub && ghChoice.repo && home ? githubFolder(home, ghChoice.repo) : "";
  const cwd = worktreeOn ? worktreePath(repoHere!.root, branch) : fromGitHub ? (ghFolder && worktreePath(ghFolder, branch)) : folder;
  const canCreate =
    !!conn &&
    !missingSource && !missingWorktree && !missingGitHub &&
    usable && !!mode &&
    // Not in the built-in default mode while the account's own is still being read.
    (preferencesReady || pickedMode !== undefined) &&
    (fromGitHub ? !!gh?.connected && !!ghFolder && !!ghChoice.base : isAbsolutePath(folder)) &&
    !busy &&
    !uploading &&
    !unsent &&
    !branchError &&
    (!worktreeOn || !!sourceBranch);

  const create = async () => {
    if (busy) return;
    if (unanswered.current) return void send(unanswered.current);
    if (!canCreate || !conn || !hostId || !mode) return;
    setBusy(true);
    setError(null);
    setFetchError(null);
    try {
      const background = worktreeOn && !!info?.host.capabilities?.includes("session.worktreeDraft");
      if (worktreeOn && !background) {
        const made = await conn.call(
          "git.worktreeCreate",
          {
            repo: repoHere!.root,
            branch,
            path: cwd,
            source: sourceBranch,
            timeoutMs: 120000,
            allowOutsideHome: true,
          },
          135000,
        );
        if (made.fetchFailed) {
          setFetchError(made.error || "The remote did not return a commit.");
          setBusy(false);
          return;
        }
        if (!made.success)
          throw new Error(made.error || "git could not create the worktree.");
      }
      // The machine starts the session; this browser only asks for it. The id is chosen here
      // so the page for it can open at once, and so asking twice cannot start two.
      const first = prompt.trim();
      const firstImages = images.length ? images : undefined;
      const args = {
        sessionId,
        harness: harness.id,
        profile,
        cwd: fromGitHub ? ghFolder : background ? folder : cwd,
        worktree: fromGitHub
          ? { branch, from: ghChoice.base, background: true, github: ghChoice.repo }
          : background ? { branch, from: sourceBranch, background: true } : undefined,
        mode: mode.mode,
        plan: !!mode.plan,
        title: name.trim() || undefined,
        model: model.trim() || undefined,
        git: worktreeOn && !background
          ? { repo: repoHere!.root, branch, worktree: cwd }
          : undefined,
        prompt: first || undefined,
        images: firstImages,
      };
      await send({
        hostId,
        id: crypto.randomUUID(),
        args: {
          ...args,
          messageId:
            first || firstImages ? "msg_" + crypto.randomUUID() : undefined,
        },
        folder: fromGitHub ? "" : folder,
        github: fromGitHub ? ghChoice.repo : undefined,
        workspace: composer ? {
          origin, folder: fromGitHub ? saved?.folder : folder,
          repo: ghChoice.repo || undefined,
          worktree: worktreeOn,
          base: fromGitHub ? ghChoice.base : worktreeOn ? sourceBranch : undefined,
          groupId,
        } : undefined,
        harness: harness.id,
        model: model.trim(),
      });
    } catch (e) {
      setError(refusal(e) || "The session could not be started.");
      setBusy(false);
    }
  };
  // Sends a start, and sends the same one again until the machine answers it.
  const send = async (start: Start) => {
    setBusy(true);
    setError(null);
    pending(start);
    try {
      await command(
        start.hostId,
        "session.start",
        undefined,
        start.args,
        start.id,
      );
    } catch (e) {
      // The machine said no: nothing was started, so the next Create may differ.
      if (e instanceof RpcError) pending();
      setError(failure(e));
      setBusy(false);
      return;
    }
    pending();
    if (start.workspace) {
      rememberWorkspace(start.hostId, start.workspace);
      // Membership is a separate write. Its failure must never retry a successful start.
      if (start.workspace.groupId) {
        void setGroupMember(start.hostId, sessionId, start.workspace.groupId)
          .catch(() => toast.error("Session started. Couldn’t add it to the group. You can move it on Activity."));
      }
    }
    if (start.folder) rememberFolder(start.hostId, start.folder);
    rememberOrigin(start.github ? { origin: "github", repo: start.github } : { origin: "folder" });
    // Remember the agent's model for next time; a failure to save is not worth stopping for.
    const remembered = getPreferences().defaultModel ?? {};
    if ((remembered[start.harness] ?? "") !== start.model)
      void savePreferences({
        defaultModel: { ...remembered, [start.harness]: start.model },
      }).catch(() => {});
    onClose();
    navigate(
      `/machines/${encodeURIComponent(start.hostId)}/sessions/${sessionId}`,
    );
  };
  const failure = (e: unknown) =>
    (refusal(e) || "The session could not be started.") +
    (unanswered.current
      ? " It may have started anyway: Create asks again with the same settings."
      : "");

  const online = machines?.filter(m => m.online) ?? [];
  function changeHost(id: string) {
    if (defaultHarness === "lowest-usage") setPickedHarness(undefined);
    setPickedModel(undefined);
    setPickedProfile("");
    setHostId(id);
    const workspace = composer ? readWorkspace(id) : undefined;
    chooseSource(workspace?.origin === "folder" ? workspace.base ?? null : null);
    setUseWorktree(workspace?.worktree ?? false);
    if (composer) {
      setPickedGroup(undefined);
      setSaved(workspace);
      setOrigin(workspace?.origin ?? "folder");
      setGhChoice({
        repo: workspace?.repo ?? "", base: "",
        preferredBase: workspace?.origin === "github" ? workspace.base : undefined,
      });
      setExpanded(true);
    }
  }

  function changeOrigin(next: "folder" | "github") {
    if (origin === "github" && next === "folder" && ghChoice.base) {
      setGhChoice({ repo: ghChoice.repo, base: "", preferredBase: ghChoice.base });
    }
    setFetchError(null);
    setOrigin(next);
    setExpanded(true);
  }

  // Both layouts use the same fields, including the machine-dependent choices and fallbacks.
  const machineField = machines === null ? (
    <span className="text-muted-foreground">Finding…</span>
  ) : online.length > 1 || (composer && !hostId && online.length > 0) ? (
    <Pick
      label="Machine"
      value={hostId ?? ""}
      onChange={changeHost}
      options={[
        ...(composer && !hostId ? [["", "Choose"] as [string, string]] : []),
        ...online.map((m): [string, string] => [m.hostId, m.label]),
      ]}
    />
  ) : (
    <span className="flex min-w-0 items-center gap-2">
      <span className="truncate font-medium">
        {machines.find((m) => m.hostId === hostId)?.label ?? "—"}
      </span>
      {!composer && hostId && <span className="size-1.5 shrink-0 rounded-full bg-success" />}
    </span>
  );
  const usageHint = (
    <span id="new-session-agent-usage" className={cn(
      "flex min-w-0 flex-wrap items-baseline gap-y-1 text-xs leading-4 text-muted-foreground tabular-nums",
      !composer && "justify-end pt-1",
    )}>
      {preferred !== "lowest-usage" && measured?.pools?.length ? measured.pools.map(pool => <span key={pool.name} className="ml-2 whitespace-nowrap">
        {pool.name} <Remaining usedPercent={pool.usedPercent} resetsAt={pool.resetsAt} now={now} />
      </span>) : <span className="whitespace-nowrap">
        {measured?.usedPercent === undefined ? usageStatus : <Remaining usedPercent={measured.usedPercent} resetsAt={measured.resetsAt} now={now} />}
      </span>}
      {measured?.fableUsedPercent !== undefined && (
        <span className="ml-2.5 whitespace-nowrap border-l border-border pl-2.5">
          Fable <Remaining usedPercent={measured.fableUsedPercent} now={now} />
        </span>
      )}
    </span>
  );
  const agentField = (
    <AgentPick
      label="Agent"
      describedBy="new-session-agent-usage"
      disabled={!info || offered.length === 0}
      value={harnessId}
      options={offered.map((h): [HarnessID, string] => [h.id, h.name])}
      onChange={(id) => {
        const agent = offered.find((h) => h.id === id);
        if (agent) chooseHarness(agent);
      }}
      shown={{ agent: usable ? harness.id : undefined, text: harnessId && info ? harness.name : "Choose" }}
      menuClassName="z-[70] min-w-52"
    />
  );
  const subscription = profiles.length > 0 && (
    <Pick label="Subscription" value={profile ?? ""} onChange={(name) => {
      setPickedHarness(harness.id);
      setPickedProfile(name);
      setPickedModel(undefined);
    }} options={[["", "Default sign-in"], ...profiles.map((name): [string, string] => [name, name])]} />
  );
  const permissions = (
    <Pick
      label="Permissions"
      value={mode?.id ?? ""}
      onChange={setModeId}
      danger={mode?.yolo}
      disabled={!harnessId || harness.modes.length === 0}
      options={[
        ...(!mode ? [["", "Choose permissions"] as [string, string]] : []),
        ...harness.modes.map((m): [string, string] => [m.id, m.label]),
      ]}
    />
  );
  const modelField = (
    modelList === "failed" ? (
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
          ...(autoGemini ? [] : [["", "Default"] as [string, string]]),
          ...(modelList ?? []).map(
            (m) => [m.id, m.label] as [string, string],
          ),
        ]}
      />
    )
  );
  const nameField = (
    <input
      aria-label="Name"
      placeholder={composer ? "Add name" : "Optional"}
      className={cn(plain, composer && "h-11 text-left text-foreground md:h-8")}
      value={name}
      onChange={(e) => setName(e.target.value)}
    />
  );
  const branchRow = (
    <Row
      label="New branch"
      hint={
        branchError ? (
          <span className="text-danger">
            {fromGitHub || composer ? "Not a valid branch name." : "That is not a branch name git would take."}
          </span>
        ) : undefined
      }
    >
      <input
        ref={branchField}
        aria-label="New branch"
        className={plain + " font-mono text-xs"}
        spellCheck={false}
        autoCapitalize="off"
        value={branch}
        onChange={(e) => setWorktreeName(e.target.value)}
      />
    </Row>
  );
  const baseRow = repoHere && (
    <Row label="Start from" hint={
      missingSource ? <span className="text-danger">That branch is unavailable. Choose a starting point.</span>
        : composer ? undefined
        : usePublished ? "Fetch the latest published commit on Create." : "Use the commit on this machine."
    }>
      <FilterPick
        label="Start from"
        mono
        value={sourceBranch}
        onChange={chooseSource}
        options={[
          ...(missingSource ? [[sourceBranch, "Choose"] as [string, string]] : []),
          ...(published && upstream ? [[published, `Latest published · ${upstream}`] as [string, string]] : []),
          ...repoHere.branches.map((b): [string, string] => [b, b === "main" ? "Local main" : b]),
        ]}
      />
    </Row>
  );
  const attachButton = (
    <Button
      variant="ghost"
      size="iconSm"
      className={composer ? "max-md:size-11" : "absolute right-1 top-1"}
      aria-label="Attach an image"
      title="Attach an image"
      disabled={!conn || !home || busy}
      onClick={() => picker.current?.click()}
    >
      <ImagePlus />
    </Button>
  );

  const workspaceFields = (
    <>
      {unavailableMachine && (
        <Callout tone="warning" className="mx-4 my-2 md:col-span-2">Your last machine is unavailable. Choose another machine.</Callout>
      )}
      {unavailableGitHub && (
        <div className="px-4 py-2 md:col-span-2">
          <Callout tone="warning">
            Your last repository is unavailable.
            <Button className="ml-2" onClick={() => changeOrigin("folder")}>Use folder</Button>
          </Callout>
        </div>
      )}
      {fromGitHub && !gh?.connected && (
        <div className="px-4 py-2 md:col-span-2">
          <Callout tone="info">
            <p className="mb-2">GitHub needs a fresh sign-in{gh?.login ? ` for @${gh.login}` : ""}.</p>
            <GitHubSignInButton reconnect />
          </Callout>
        </div>
      )}
      {fromGitHub && gh?.connected && (
        <>
          <GitHubSource
            value={ghChoice}
            onChange={setGhChoice}
            composer={composer}
            onConnectionLost={() => {
              setGh({ ...gh, connected: false, needsReconnect: true });
              setGhChoice({ repo: "", base: "" });
            }}
          />
          {ghChoice.repo && branchRow}
        </>
      )}
      {!fromGitHub && !missingGitHub && (
        <>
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
                    ? signingIn
                      ? "Waiting for sign-in…"
                      : "Connecting…"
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
                  ? composer ? undefined : `Starts in ${cwd ? tilde(cwd, home) : "—"}`
                  : repoHere.current && `On ${repoHere.current}`
              }
            >
              <Switch
                label="Work in a new worktree"
                on={useWorktree}
                onChange={(on) => {
                  setFetchError(null);
                  setUseWorktree(on);
                }}
              />
            </Row>
          )}
          {missingWorktree && checkedFolder === folder && (
            <Callout tone="warning" className="m-4 md:col-span-2">
              A worktree isn’t available in this folder.
              <Button className="ml-2" onClick={() => setUseWorktree(false)}>Use folder</Button>
            </Callout>
          )}
          {worktreeOn && (
            <>
              {composer ? baseRow : branchRow}
              {composer ? branchRow : baseRow}
              {fetchError && usePublished && (
                <div className="px-4 py-2 md:col-span-2" role="alert">
                  <Callout tone="danger">
                    <p className="font-medium break-words">Couldn’t fetch {upstream}</p>
                    <p className="text-xs text-muted-foreground">{fetchError}</p>
                  </Callout>
                </div>
              )}
            </>
          )}
        </>
      )}
      {composer && (worktreeOn || fromGitHub) && cwd && !branchError && (
        <div className="px-4 py-2 font-mono text-[11.5px] text-muted-foreground [overflow-wrap:anywhere] md:col-span-2">{tilde(cwd, home)}</div>
      )}
    </>
  );

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        ref={composer ? trackKeyboardViewport : undefined}
        aria-describedby={undefined}
        className={composer
          ? "max-w-none max-md:top-[var(--app-top,0px)] max-md:h-[var(--app-height,100dvh)] max-md:max-h-none max-md:w-full max-md:translate-y-0 max-md:rounded-none max-md:border-0 max-md:pt-[env(safe-area-inset-top)] md:h-[31rem] md:max-w-[50rem]"
          : "sm:max-w-md"}
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          if (composer && !expanded && window.matchMedia(DESKTOP).matches) promptField.current?.focus();
        }}
      >
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            void create();
          }}
        >
          <DialogHeader className={composer ? "max-md:py-0 max-md:[&>button]:size-11" : undefined}>
            <div className="flex items-center gap-3">
              <DialogTitle className="shrink-0">New session</DialogTitle>
              {composer && (
                <fieldset disabled={busy || unresolved} className="flex min-w-0 flex-1 items-center gap-2 text-muted-foreground">
                  <span className="mr-1 h-4 w-px shrink-0 bg-border" />
                  <Pencil aria-hidden className="size-3.5 shrink-0" />
                  {nameField}
                </fieldset>
              )}
            </div>
          </DialogHeader>
          <DialogBody className={composer ? "flex flex-col space-y-0 p-0" : "space-y-3 p-0"}>
            <fieldset disabled={unresolved || busy} className="contents">
              {machines?.length === 0 && (
                <div className="px-4 pt-3">
                  <Callout tone="info">
                    You have no machines yet. Add one from the Machines page.
                  </Callout>
                </div>
              )}
              {composer ? (
                <ComposerWorkspace
                  machine={machineField}
                  group={groupsOn && (
                    <FilterPick
                      label="Group"
                      disabled={!groupsLoaded}
                      value={groupId ?? ""}
                      onChange={setPickedGroup}
                      options={[
                        ["", groupsLoaded ? "Ungrouped" : "Loading…"],
                        ...[...groups].sort((a, b) => a.name.localeCompare(b.name)).map((g): [string, string] => [g.id, g.name]),
                      ]}
                    />
                  )}
                  githubOffered={githubOffered}
                  github={fromGitHub}
                  onSource={changeOrigin}
                  expanded={showWorkspace}
                  required={mustExpand}
                  onExpand={setExpanded}
                  location={origin === "github" ? ghChoice.repo : conn ? tilde(folder, home) : "Connecting…"}
                  base={fromGitHub ? ghChoice.base : worktreeOn ? usePublished ? upstream : sourceBranch : repoHere?.current}
                  branch={worktreeOn || fromGitHub ? branch : undefined}
                  onEditBranch={() => {
                    setExpanded(true);
                    requestAnimationFrame(() => { branchField.current?.focus(); branchField.current?.select(); });
                  }}
                >
                  {workspaceFields}
                </ComposerWorkspace>
              ) : (
                <div className="divide-y divide-border border-b border-border">
                  <Row label="Machine">{machineField}</Row>
                  <Row label="Agent" hint={usageHint}>{agentField}</Row>
                  {subscription && <Row label="Subscription">{subscription}</Row>}
                  <Row label="Permissions" hint={mode?.hint}>{permissions}</Row>
                  {githubOffered && (
                    <Row label="Work in">
                      <Pick
                        label="Work in"
                        value={origin}
                        onChange={(v) => setOrigin(v as "folder" | "github")}
                        options={[["folder", "Folder"], ["github", "GitHub"]]}
                      />
                    </Row>
                  )}
                  {workspaceFields}
                  <Row label="Model">{modelField}</Row>
                  <Row label="Name">{nameField}</Row>
                </div>
              )}
              <div className={cn("px-4 pb-3", composer && "flex flex-auto flex-col pt-1 md:pb-4")}>
                {here?.error && (
                  <Callout tone="danger" className="mb-3">
                    {here.error}
                  </Callout>
                )}
                {attachments.length > 0 && (
                  <ul
                    className="mb-1.5 flex flex-wrap gap-1.5 px-0.5"
                    aria-label="Attached images"
                  >
                    {attachments.map((a) => (
                      <li key={a.id} className="group relative">
                        <img
                          src={a.url}
                          alt={a.name}
                          title={a.error ?? a.name}
                          className={cn(
                            "size-11 rounded-md border border-border object-cover",
                            !a.path && !a.error && "opacity-50",
                            a.error && "border-danger opacity-40",
                          )}
                        />
                        {!a.path && !a.error && (
                          <LoaderCircle className="absolute inset-0 m-auto size-4 animate-spin" />
                        )}
                        <button
                          type="button"
                          aria-label={`Remove ${a.name}`}
                          disabled={busy}
                          onClick={() => unattach(new Set([a.id]))}
                          className="absolute -right-1 -top-1 grid size-4 cursor-pointer place-items-center rounded-md border border-border bg-card text-muted-foreground hover:text-foreground"
                        >
                          <X className="size-2.5" />
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
                <div
                  className={composer
                    ? "flex flex-auto flex-col rounded-lg border border-border bg-elevated transition-[border-color,box-shadow] focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15"
                    : "relative"}
                  onDragOver={(e) =>
                    e.dataTransfer.types.includes("Files") && e.preventDefault()
                  }
                  onDrop={(e) => {
                    const files = imagesIn(e.dataTransfer.files);
                    if (!files.length) return;
                    e.preventDefault();
                    attach(files);
                  }}
                >
                  <textarea
                    ref={promptField}
                    onFocus={() => { if (composer && !mustExpand) setExpanded(false); }}
                    aria-label="First prompt"
                    placeholder={composer ? "What would you like to work on?" : "First prompt"}
                    rows={composer ? 2 : 3}
                    value={prompt}
                    onChange={(e) => setPrompt(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key !== "Enter" || !e.metaKey || e.nativeEvent.isComposing) return;
                      e.preventDefault();
                      if (canCreate && !e.repeat) e.currentTarget.form?.requestSubmit();
                    }}
                    onPaste={(e) => {
                      const files = imagesIn(e.clipboardData.files);
                      if (!files.length) return;
                      e.preventDefault();
                      attach(files);
                    }}
                    className={composer
                      ? "block min-h-16 w-full flex-1 resize-none bg-transparent p-3 text-[13px] leading-5 outline-none placeholder:text-faint-foreground md:p-4"
                      : "block w-full resize-y rounded-lg border border-border bg-elevated py-2 pl-2.5 pr-9 text-[13px] leading-5 outline-none transition-[border-color,box-shadow] placeholder:text-faint-foreground focus:border-accent focus:ring-[3px] focus:ring-accent/15"}
                  />
                  <input
                    ref={picker}
                    type="file"
                    accept="image/*"
                    multiple
                    hidden
                    onChange={(e) => {
                      attach(imagesIn(e.target.files));
                      e.target.value = "";
                    }}
                  />
                  {composer ? (
                    <ComposerTools agent={agentField} model={modelField} subscription={subscription} usage={usageHint} attach={attachButton} />
                  ) : attachButton}
                </div>
                {unsent && (
                  <p className="mt-1.5 text-xs text-danger">
                    An image could not be sent to the machine. Remove it to
                    start.
                  </p>
                )}
                {error && (
                  <Callout tone="danger" className="mt-3">
                    {error}
                  </Callout>
                )}
              </div>
            </fieldset>
          </DialogBody>
          {browsing && conn && (
            <FolderPanel
              conn={conn}
              actions={fileActions(info?.scopes, info?.host.capabilities)}
              home={home}
              initial={folder || home || "/"}
              recent={recent}
              onClose={() => setBrowsing(false)}
              onChoose={(p) => {
                if (p !== folder) {
                  chooseSource(null);
                  if (composer) setUseWorktree(false);
                  setCheckedFolder(undefined);
                }
                setPath(p);
                setBrowsing(false);
              }}
            />
          )}
          <DialogFooter className={composer ? "max-md:px-3 max-md:py-1 max-md:pb-[max(0.25rem,env(safe-area-inset-bottom))]" : undefined}>
            {composer && (
              <fieldset disabled={busy || unresolved} className="mr-auto flex min-w-0 flex-1 items-center gap-1">
                <Shield aria-hidden className={cn("size-3.5 shrink-0", mode?.yolo ? "text-danger" : "text-muted-foreground")} />
                <div className="flex min-w-0 max-w-full items-center md:max-w-44 [&_select]:[field-sizing:content] max-md:[&_select]:h-11">{permissions}</div>
                <span className="ml-1 hidden text-xs text-muted-foreground md:inline">{mode?.hint}</span>
              </fieldset>
            )}
            {fetchError && worktreeOn && usePublished ? (
              <Button variant="outline" onClick={() => chooseSource("main")}>Use local main</Button>
            ) : (
              <Button variant="outline" onClick={onClose} disabled={busy}>Cancel</Button>
            )}
            <Button variant="primary" type="submit" disabled={!canCreate} aria-label={fetchError && worktreeOn && usePublished ? "Retry fetch" : undefined}>
              {busy && <Loader2 className="animate-spin" />}
              {fetchError && worktreeOn && usePublished ? "Retry" : "Create"}
              {composer && !busy && <span aria-hidden className="hidden items-center text-muted-foreground md:flex"><Command /><CornerDownLeft /></span>}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
