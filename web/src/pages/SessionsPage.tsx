import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { MessageSquare, MessageSquarePlus, Server } from "lucide-react";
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
import { watchSessions, type Session } from "../outpost/sessions";
import { NewSessionDialog } from "./NewSessionDialog";
import { SESSION_STATUS, sessionTitle } from "./SessionPage";

const TEXT_TONE: Record<Tone, string> = {
  success: "text-success",
  warning: "text-warning",
  danger: "text-danger",
  info: "text-info",
  accent: "text-accent",
  muted: "text-muted-foreground",
};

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
            [hostId]: sessions
              .filter((s) => !s.archivedAt)
              .map((s) => ({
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

  const rows = useMemo(
    () =>
      loaded
        ? Object.values(byHost)
            .flat()
            .sort(
              (a, b) =>
                (RANK[a.session.status] ?? 9) - (RANK[b.session.status] ?? 9) ||
                b.session.updatedAt.localeCompare(a.session.updatedAt),
            )
        : null,
    [byHost, loaded],
  );
  const running =
    rows?.filter((r) => r.session.status !== "idle" && r.session.status !== "failed").length ?? 0;
  const waiting = rows?.filter((r) => r.session.status === "waiting").length ?? 0;
  const noMachines = machines?.total === 0;
  return (
    <>
      <PageHeader
        title="Sessions"
        description="Everything running on your machines, in one place. Open one to pick it up, or start something new."
        actions={
          <Button
            variant="primary"
            disabled={!machines?.online}
            onClick={() => setCreating(true)}
          >
            <MessageSquarePlus /> New session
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
      <ListCard>
        <ListBar>
          <span>
            {rows
              ? rows.length === 0
                ? "No sessions"
                : `${waiting ? `${waiting} need${waiting === 1 ? "s" : ""} you · ` : ""}${running} running · ${rows.length} in all`
              : "Loading…"}
          </span>
        </ListBar>
        <ListHead cols={COLS}>
          <span>Session</span>
          <span>Where</span>
          <span>Status</span>
          <span>Last active</span>
        </ListHead>
        <ListRows>
          {rows?.length === 0 &&
            (noMachines ? (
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
            ))}
          {rows?.map((r) => {
            const s = r.session;
            const st = SESSION_STATUS[s.status];
            const quiet = s.status === "idle";
            const open = () =>
              navigate(
                `/machines/${encodeURIComponent(r.hostId)}/sessions/${s.id}`,
              );
            return [
              // Phone: one compact line per session, the way a messages list reads.
              <button
                key={r.hostId + s.id + "m"}
                type="button"
                onClick={open}
                className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left active:bg-elevated md:hidden"
              >
                <HarnessIcon harness={s.harness} dim={quiet} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-semibold">
                    {r.title}
                  </span>
                  <span className="block truncate text-xs text-muted-foreground">
                    {r.machine}
                    {r.folder ? ` · ${r.folder}` : ""}
                  </span>
                </span>
                <span className="flex shrink-0 flex-col items-end gap-1">
                  <span
                    className={cn(
                      "inline-flex items-center gap-1.5 text-xs font-semibold",
                      TEXT_TONE[st.tone],
                    )}
                  >
                    <span className="size-1.5 rounded-full bg-current" />
                    {st.label}
                  </span>
                  <span className="font-mono text-[11px] text-faint-foreground">
                    {relativeTime(s.updatedAt)
                      .replace(" ago", "")
                      .replace(/ seconds?/, "s")
                      .replace(/ minutes?/, "m")
                      .replace(/ hours?/, "h")
                      .replace(/ days?/, "d")}
                  </span>
                </span>
              </button>,
              <div key={r.hostId + s.id} className="hidden md:block">
                <ListRow cols={COLS} onClick={open}>
                  <div className="flex min-w-0 items-center gap-3">
                    <HarnessIcon harness={s.harness} dim={quiet} />
                    <Primary title={r.title} subtitle={r.machine} />
                  </div>
                  <Cell label="Where">
                    <span
                      className="block truncate font-mono text-xs text-muted-foreground"
                      title={r.folder}
                    >
                      {r.folder || "—"}
                    </span>
                  </Cell>
                  <Cell label="Status">
                    <StatusPill tone={st.tone}>{st.label}</StatusPill>
                  </Cell>
                  <Cell label="Last active">
                    <span
                      className="font-mono text-xs text-muted-foreground"
                      title={absoluteTime(s.updatedAt)}
                    >
                      {relativeTime(s.updatedAt)}
                    </span>
                  </Cell>
                </ListRow>
              </div>,
            ];
          })}
        </ListRows>
      </ListCard>
      {creating && <NewSessionDialog onClose={() => setCreating(false)} />}
    </>
  );
}
