import { chatPath } from '../outpost/sessions'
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
import { useActivity, type ActivityRow } from "../session/activity";


// Sessions are what you come here for; machines are where they happen to run. This page asks
// every online machine for its sessions and shows them as one list, live ones first.

const COLS = "minmax(0,1.5fr) minmax(0,1.2fr) 120px 140px";

type Row = ActivityRow;

export function SessionsPage() {
  const { rows, machines, loaded } = useActivity();
  const [creating, setCreating] = useState(false);
  // Which groups are folded. Complete starts folded; the rest start open.
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const navigate = useNavigate();

  // Three groups, each a section that folds: what is going on now, what is at rest, and what
  // is finished with (complete; stored as archived). Each row says what its agent is doing.
  const groups = useMemo(() => {
    if (!loaded) return null;
    // Named agents have their own page; Activity is for plain sessions only.
    const all = rows.filter((r) => !r.session.agent);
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
  }, [rows, loaded]);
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
          Your machines are offline.{" "}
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
                        stale={r.stale}
                        folder={r.folder}
                        onArchive={() =>
                          void command(r.hostId, "session.archive", r.session.id, {
                            archived: !r.session.archivedAt,
                          }).catch((e) => toast.error(refusal(e)))
                        }
                        onOpen={() =>
                          navigate(
                            chatPath(r.hostId, r.session),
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
