import { chatPath } from '../outpost/sessions'
import { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ChevronRight, Funnel, MessageSquare, Server } from "lucide-react";
import { PageHeader } from "../components/PageHeader";
import { ListCard, ListEmpty, ListRows } from "../components/ListCard";
import { Callout } from "../components/Callout";
import { Button } from "../ui/components/button";
import { cn } from "../lib";
import { toast } from "sonner";
import { command, refusal } from "../outpost/sessions";
import { NewSessionButton } from "./NewSessionDialog";
import { SessionRow } from "../session/SessionRow";
import { useActivity, type ActivityRow } from "../session/activity";
import { ActivityFilters } from './ActivityFilters';
import { emptyActivityFilter, filterActivity, hasActivityFilter } from '../session/activityFilters';


// Sessions are what you come here for; machines are where they happen to run. This page asks
// every online machine for its sessions and shows them as one list, live ones first.

type Row = ActivityRow;

export function SessionsPage({ onNewSession }: { onNewSession: () => void }) {
  const { rows, machines, hosts, loaded } = useActivity();
  const [filters, setFilters] = useState(emptyActivityFilter);
  const filteredRows = useMemo(() => filterActivity(rows, filters), [rows, filters]);
  // Which groups are folded. Complete starts folded; the rest start open.
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const navigate = useNavigate();

  // Three groups, each a section that folds: what is going on now, what is at rest, and what
  // is finished with (complete; stored as archived). Each row says what its agent is doing.
  const groups = useMemo(() => {
    if (!loaded) return null;
    // Named agents have their own page; Activity is for plain sessions only.
    const all = filteredRows;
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
  }, [filteredRows, loaded]);
  const total = groups?.reduce((n, g) => n + g.rows.length, 0) ?? 0;
  const noMachines = machines?.total === 0;
  return (
    <>
      <PageHeader
        title="Activity"
        actions={
          <>
            <ActivityFilters rows={rows} hosts={hosts} value={filters} onApply={setFilters} disabled={!loaded} />
            <NewSessionButton onClick={onNewSession} />
          </>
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
          {hasActivityFilter(filters) ? (
            <ListEmpty
              icon={Funnel}
              title="No matching sessions"
              hint="Choose another machine or repository, or clear your filters."
              action={<Button variant="outline" size="sm" onClick={() => setFilters(emptyActivityFilter())}>Clear filters</Button>}
            />
          ) : noMachines ? (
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
                className="flex w-full cursor-pointer items-center min-h-11 gap-1.5 px-1 text-left text-xs font-medium text-muted-foreground hover:text-foreground"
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
                <ListRows className="@container/activity -mx-2 divide-border/60 md:-mx-3">
                  {g.rows.map((r) => (
                    <SessionRow
                      key={r.hostId + r.session.id}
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
              )}
            </section>
          );
        })}
    </>
  );
}
