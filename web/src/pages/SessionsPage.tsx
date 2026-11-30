import { useEffect, useRef, useState } from "react";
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
import { StatusPill } from "../components/StatusPill";
import { Callout } from "../components/Callout";
import { Button } from "../ui/components/button";
import { connect, listRelayHosts, type HostInfo } from "../outpost/hosts";
import { absoluteTime, cn, relativeTime } from "../lib";
import { NewSessionDialog } from "./NewSessionDialog";

// Sessions are what you come here for; machines are where they happen to run. This page asks
// every online machine for its sessions and shows them as one list, live ones first.

const COLS = "minmax(0,1.5fr) minmax(0,1.2fr) 120px 140px";

interface Row {
  hostId: string;
  machine: string;
  sessionId: string;
  title: string;
  folder: string;
  running: boolean;
  updatedAt?: string;
}

const tilde = (path: string, home?: string) =>
  home && (path === home || path.startsWith(home + "/"))
    ? "~" + path.slice(home.length)
    : path;
const leaf = (path?: string) =>
  path?.replace(/\/+$/, "").split("/").pop() || "";

export function SessionsPage() {
  const [rows, setRows] = useState<Row[] | null>(null);
  const [machines, setMachines] = useState<{
    total: number;
    online: number;
    unreachable: number;
  } | null>(null);
  const [creating, setCreating] = useState(false);
  const homes = useRef(new Map<string, { home?: string; name?: string }>());
  const navigate = useNavigate();

  useEffect(() => {
    let live = true;
    const load = async () => {
      try {
        const hosts = await listRelayHosts();
        const online = hosts.filter((h) => h.online);
        let unreachable = 0;
        const lists = await Promise.all(
          online.map(async (h) => {
            try {
              const conn = await connect(h.hostId);
              let facts = homes.current.get(h.hostId);
              if (!facts) {
                const info = await conn.call<HostInfo>("host.info");
                facts = { home: info.host.home, name: info.host.hostname };
                homes.current.set(h.hostId, facts);
              }
              const { sessions } = await conn.call<{
                sessions: {
                  sessionId: string;
                  name?: string;
                  cwd?: string;
                  status: string;
                  updatedAt?: string;
                }[];
              }>("claude.sessions.list");
              const machine = facts.name || h.name || "Unnamed machine";
              return sessions.map((s): Row => ({
                hostId: h.hostId,
                machine,
                sessionId: s.sessionId,
                title: s.name || leaf(s.cwd) || "Untitled session",
                folder: s.cwd ? tilde(s.cwd, facts!.home) : "",
                running: s.status === "busy",
                updatedAt: s.updatedAt,
              }));
            } catch {
              unreachable++;
              return [];
            }
          }),
        );
        if (!live) return;
        setMachines({
          total: hosts.length,
          online: online.length,
          unreachable,
        });
        setRows(
          lists
            .flat()
            .sort(
              (a, b) =>
                Number(b.running) - Number(a.running) ||
                (b.updatedAt ?? "").localeCompare(a.updatedAt ?? ""),
            ),
        );
      } catch {
        if (live) setRows((r) => r ?? []);
      }
    };
    void load();
    const timer = setInterval(load, 5000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, []);

  const running = rows?.filter((r) => r.running).length ?? 0;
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
                : `${running} running · ${rows.length} in all`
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
            const open = () =>
              navigate(
                `/machines/${encodeURIComponent(r.hostId)}/sessions/${r.sessionId}`,
              );
            return [
              // Phone: one compact line per session, the way a messages list reads.
              <button
                key={r.hostId + r.sessionId + "m"}
                type="button"
                onClick={open}
                className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left active:bg-elevated md:hidden"
              >
                <HarnessIcon harness="claude" dim={!r.running} />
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
                      r.running ? "text-success" : "text-muted-foreground",
                    )}
                  >
                    <span className="size-1.5 rounded-full bg-current" />
                    {r.running ? "Running" : "Idle"}
                  </span>
                  <span className="font-mono text-[11px] text-faint-foreground">
                    {relativeTime(r.updatedAt)
                      .replace(" ago", "")
                      .replace(/ seconds?/, "s")
                      .replace(/ minutes?/, "m")
                      .replace(/ hours?/, "h")
                      .replace(/ days?/, "d")}
                  </span>
                </span>
              </button>,
              <div key={r.hostId + r.sessionId} className="hidden md:block">
                <ListRow cols={COLS} onClick={open}>
                  <div className="flex min-w-0 items-center gap-3">
                    <HarnessIcon harness="claude" dim={!r.running} />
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
                    <StatusPill tone={r.running ? "success" : "muted"}>
                      {r.running ? "Running" : "Idle"}
                    </StatusPill>
                  </Cell>
                  <Cell label="Last active">
                    <span
                      className="font-mono text-xs text-muted-foreground"
                      title={absoluteTime(r.updatedAt)}
                    >
                      {relativeTime(r.updatedAt)}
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
