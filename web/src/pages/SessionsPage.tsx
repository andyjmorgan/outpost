import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ChevronRight, MessageSquare, Plus, Server } from "lucide-react";
import { PageHeader } from "../components/PageHeader";
import {
  Cell,
  ListBar,
  ListCard,
  ListEmpty,
  ListHead,
  ListRow,
  ListRows,
  Primary,
} from "../components/ListCard";
import { IconTile } from "../components/IconTile";
import { HarnessIcon } from "../components/HarnessIcon";
import { StatusPill, type Tone } from "../components/StatusPill";
import { Callout } from "../components/Callout";
import { Button } from "../ui/components/button";
import { connect, listRelayHosts, type HostInfo } from "../outpost/hosts";
import { absoluteTime, cn, relativeTime } from "../lib";
import { toast } from "sonner";
import {
  command,
  refusal,
  watchSessions,
  type Session,
} from "../outpost/sessions";
import { NewSessionDialog } from "./NewSessionDialog";
import { sessionTitle } from "./SessionPage";
import { SessionRow } from "../session/SessionRow";


// Sessions are what you come here for; machines are where they happen to run. This page asks
// every online machine for its sessions and shows them as one list, live ones first.

const COLS = "minmax(0,1.5fr) minmax(0,1.2fr) 120px 140px";

interface Row {
  hostId: string;
  machine: string;
  session: Session;
  title: string;
  folder: string;
}

const tilde = (path: string, home?: string) =>
  home && (path === home || path.startsWith(home + "/"))
    ? "~" + path.slice(home.length)
    : path;

// What needs you comes first, then what is working, then the rest by when it last moved.
const RANK: Record<string, number> = { waiting: 0, running: 1, starting: 1, failed: 2, idle: 3 };

export function SessionsPage() {
  const [byHost, setByHost] = useState<Record<string, Row[]>>({});
  const [machines, setMachines] = useState<{
    total: number;
    online: number;
    unreachable: number;
  } | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [creating, setCreating] = useState(false);
  // Which groups are folded. Complete starts folded; the rest start open.
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const navigate = useNavigate();

  // One live watch per online machine. The server is asked which machines are online; each
  // machine then pushes its own sessions as they change.
  useEffect(() => {
    let live = true;
    const watches = new Map<string, () => void>();
    const failed = new Set<string>();
    const drop = (hostId: string) => {
      watches.get(hostId)?.();
      watches.delete(hostId);
    };
    const watch = async (hostId: string, name?: string) => {
      watches.set(hostId, () => {});
      try {
        const conn = await connect(hostId);
        const info = await conn.call<HostInfo>("host.info");
        if (!live || !watches.has(hostId)) return;
        failed.delete(hostId);
        const machine = info.host.hostname || name || "Unnamed machine";
        const off = watchSessions(conn, (sessions) => {
          if (!live) return;
          setByHost((all) => ({
            ...all,
            [hostId]: sessions.map((s) => ({
                hostId,
                machine,
                session: s,
                title: sessionTitle(s),
                folder: tilde(s.cwd, info.host.home),
            })),
          }));
        });
        const offClose = conn.onClose(() => drop(hostId));
        watches.set(hostId, () => {
          off();
          offClose();
        });
      } catch {
        failed.add(hostId);
        watches.delete(hostId);
      }
    };
    const load = async () => {
      try {
        const hosts = await listRelayHosts();
        if (!live) return;
        const online = hosts.filter((h) => h.online);
        for (const id of [...watches.keys()])
          if (!online.some((h) => h.hostId === id)) drop(id);
        await Promise.all(
          online
            .filter((h) => !watches.has(h.hostId))
            .map((h) => watch(h.hostId, h.name)),
        );
        if (!live) return;
        setByHost((all) =>
          Object.fromEntries(
            Object.entries(all).filter(([id]) => watches.has(id)),
          ),
        );
        setMachines({
          total: hosts.length,
          online: online.length,
          unreachable: failed.size,
        });
      } catch {
        // The server could not be asked; what is on screen stays.
      }
      if (live) setLoaded(true);
    };
    void load();
    const timer = setInterval(load, 5000);
    return () => {
      live = false;
      clearInterval(timer);
      watches.forEach((off) => off());
    };
  }, []);

  // Three groups, each a section that folds: what is going on now, what is at rest, and what
  // is finished with (complete; stored as archived). The group says the state, so a row only repeats it where it differs.
  const groups = useMemo(() => {
    if (!loaded) return null;
    const all = Object.values(byHost)
      .flat()
      .sort(
        (a, b) =>
          (RANK[a.session.status] ?? 9) - (RANK[b.session.status] ?? 9) ||
          b.session.updatedAt.localeCompare(a.session.updatedAt),
      );
    const live = (r: Row) => !r.session.archivedAt;
    const active = (r: Row) =>
      r.session.status === "running" ||
      r.session.status === "starting" ||
      r.session.status === "waiting";
    return [
      { id: "active", label: "Active", rows: all.filter((r) => live(r) && active(r)) },
      { id: "idle", label: "Idle", rows: all.filter((r) => live(r) && !active(r)) },
      { id: "complete", label: "Complete", rows: all.filter((r) => !live(r)) },
    ];
  }, [byHost, loaded]);
  const total = groups?.reduce((n, g) => n + g.rows.length, 0) ?? 0;
  const noMachines = machines?.total === 0;
  return (
    <>
      <PageHeader
        title="Activity"
        actions={
          <Button
            variant="primary"
            disabled={!machines?.online}
            onClick={() => setCreating(true)}
          >
            <Plus /> <span>New session</span>
          </Button>
        }
      />
      {machines && machines.total > 0 && machines.online === 0 && (
        <Callout tone="warning">
          None of your machines is online, so their sessions cannot be shown.{" "}
          <Link
            to="/machines"
            className="underline decoration-accent/60 underline-offset-[3px] hover:text-accent"
          >
            See machines
          </Link>
        </Callout>
      )}
      {!!machines?.unreachable && (
        <Callout tone="warning">
          {machines.unreachable === 1
            ? "One machine"
            : `${machines.unreachable} machines`}{" "}
          could not be reached just now.
        </Callout>
      )}
      {groups === null && (
        <p className="text-xs text-muted-foreground">Loading…</p>
      )}
      {groups !== null && total === 0 && (
        <ListCard data-sessions-empty>
          {noMachines ? (
            <ListEmpty
              icon={Server}
              title="Add a machine to get started"
              hint="Sessions run on your own computers. Add one and it shows up here."
              action={
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => navigate("/machines")}
                >
                  Add a machine
                </Button>
              }
            />
          ) : (
            <ListEmpty
              icon={MessageSquare}
              title="No sessions yet"
              hint="Start one and it appears here, on every device you sign in on."
            />
          )}
        </ListCard>
      )}
      {groups
        ?.filter((g) => g.rows.length > 0)
        .map((g) => {
          const open = !(folded[g.id] ?? g.id === "complete");
          return (
            <section key={g.id} aria-label={g.label} data-group={g.id}>
              <button
                type="button"
                aria-expanded={open}
                onClick={() => setFolded((f) => ({ ...f, [g.id]: open }))}
                className="flex w-full cursor-pointer items-center gap-1.5 px-1 py-1.5 text-left text-xs font-medium text-muted-foreground hover:text-foreground"
              >
                <ChevronRight
                  className={cn(
                    "size-3 shrink-0 transition-transform",
                    open && "rotate-90",
                  )}
                />
                {g.label}
                <span className="font-mono text-[11px] text-faint-foreground">
                  {g.rows.length}
                </span>
              </button>
              {open && (
                <ListCard>
                  <ListRows>
                    {g.rows.map((r) => (
                      <SessionRow
                        key={r.hostId + r.session.id}
                        cols={COLS}
                        session={r.session}
                        title={r.title}
                        machine={r.machine}
                        folder={r.folder}
                        showStatus={g.id === "active" || r.session.status === "failed"}
                        onArchive={() =>
                          void command(r.hostId, "session.archive", r.session.id, {
                            archived: !r.session.archivedAt,
                          }).catch((e) => toast.error(refusal(e)))
                        }
                        onOpen={() =>
                          navigate(
                            `/machines/${encodeURIComponent(r.hostId)}/sessions/${r.session.id}`,
                          )
                        }
                      />
                    ))}
                  </ListRows>
                </ListCard>
              )}
            </section>
          );
        })}
      {creating && <NewSessionDialog onClose={() => setCreating(false)} />}
    </>
  );
}
