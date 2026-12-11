import { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Funnel, MessageSquare, Plus, Server } from "lucide-react";
import { PageHeader } from "../components/PageHeader";
import { ListCard, ListEmpty, RowGroup } from "../components/ListCard";
import { Callout } from "../components/Callout";
import { Button } from "../ui/components/button";
import { toast } from "sonner";
import { chatPath, command, refusal } from "../outpost/sessions";
import { NewSessionButton } from "./NewSessionDialog";
import { SessionRow } from "../session/SessionRow";
import { useActivity, type ActivityRow } from "../session/activity";
import { ActivityFilters } from './ActivityFilters';
import { emptyActivityFilter, filterActivity, hasActivityFilter } from '../session/activityFilters';
import { rankFirst, setSessionMark, useSessionMarks } from '../session/sessionMarks';
import { rowKey } from '../session/rowKey';
import { FlagMark, PinnedMark, ReminderMark, SessionRowMenu } from '../session/SessionRowMenu';
import { ReminderDialog } from '../session/ReminderDialog';
import { ForkDialog } from '../session/ForkDialog';


// Sessions are what you come here for; machines are where they happen to run. This page asks
// every online machine for its sessions and shows them as one list, live ones first.

type Row = ActivityRow;

export function SessionsPage({ onNewSession }: { onNewSession: () => void }) {
  const { rows, machines, hosts, loaded } = useActivity();
  const [filters, setFilters] = useState(emptyActivityFilter);
  // Pins and flags are kept on this device.
  const marks = useSessionMarks();
  const markOf = (r: Row) => marks[rowKey(r)] ?? {};
  const isFlagged = useMemo(() => (r: Row) => !!marks[rowKey(r)]?.flagged, [marks]);
  const filteredRows = useMemo(() => filterActivity(rows, filters, isFlagged), [rows, filters, isFlagged]);
  const [forking, setForking] = useState<Row | null>(null);
  const [reminding, setReminding] = useState<Row | null>(null);
  const remind = (r: Row, at: Date | null) =>
    void command(r.hostId, "session.remind", r.session.id, at ? { at: at.toISOString() } : {})
      .then(() => at && toast.success(`Reminder set for ${at.toLocaleString(undefined, { weekday: "short", hour: "numeric", minute: "2-digit" })}`))
      .catch((e) => toast.error(refusal(e)));
  const canRemind = new Set(hosts.filter((h) => h.remind).map((h) => h.hostId));
  // Which groups are folded. Complete starts folded; the rest start open.
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const navigate = useNavigate();

  // Three groups, each a section that folds: what is going on now, what is at rest, and what
  // is finished with (complete; stored as archived). Each row says what its agent is doing.
  // Pinned sessions lead their group, then any whose reminder has gone off.
  const groups = useMemo(() => {
    if (!loaded) return null;
    // Named agents have their own page; Activity is for plain sessions only.
    const all = filteredRows;
    const live = (r: Row) => !r.session.archivedAt;
    const active = (r: Row) =>
      r.session.status === "running" ||
      r.session.status === "starting" ||
      r.session.status === "waiting";
    const rank = (r: Row) => (marks[rowKey(r)]?.pinned ? 2 : r.session.reminder?.firedAt ? 1 : 0);
    return [
      { id: "active", label: "Active", rows: rankFirst(all.filter((r) => live(r) && active(r)), rank) },
      { id: "idle", label: "Idle", rows: rankFirst(all.filter((r) => live(r) && !active(r)), rank) },
      { id: "complete", label: "Complete", rows: rankFirst(all.filter((r) => !live(r)), rank) },
    ];
  }, [filteredRows, loaded, marks]);
  const total = groups?.reduce((n, g) => n + g.rows.length, 0) ?? 0;
  const noMachines = machines?.total === 0;
  return (
    <>
      <PageHeader
        title="Activity"
        actions={
          <>
            <ActivityFilters rows={rows} hosts={hosts} value={filters} onApply={setFilters} matches={filteredRows.length} isFlagged={isFlagged} disabled={!loaded} />
            <NewSessionButton onClick={onNewSession} />
          </>
        }
      />
      {machines && machines.total > 0 && machines.online === 0 && (
        <Callout tone="warning">
          Your machines are offline.{" "}
          <Link aria-label="See machines"
            to="/machines"
            className="underline decoration-accent/60 underline-offset-[3px] hover:text-accent"
          >
            Machines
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
              action={<Button variant="outline" size="sm" aria-label="Clear filters" onClick={() => setFilters(emptyActivityFilter())}>Clear</Button>}
            />
          ) : noMachines ? (
            <ListEmpty
              icon={Server}
              title="Add a machine to get started"
              hint="Sessions run on your own computers. Add one and it shows up here."
              action={
                <Button aria-label="Add a machine"
                  variant="outline"
                  size="sm"
                  onClick={() => navigate("/machines")}
                >
                  <Plus />Add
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
            <RowGroup
              key={g.id}
              id={g.id}
              label={g.label}
              count={g.rows.length}
              container="activity"
              open={open}
              onToggle={() => setFolded((f) => ({ ...f, [g.id]: open }))}
            >
              {open &&
                g.rows.map((r) => {
                  const s = r.session;
                  const mark = markOf(r);
                  // Not while it is reconnecting or setting up its worktree.
                  const settled = !r.stale && !(s.preparation && s.status === "starting");
                  return (
                    <SessionRow
                      key={r.hostId + s.id}
                      session={s}
                      title={r.title}
                      machine={r.machine}
                      stale={r.stale}
                      folder={r.folder}
                      lead={mark.flagged && <FlagMark />}
                      marks={(mark.pinned || s.reminder) && (
                        <>
                          {mark.pinned && <PinnedMark />}
                          {s.reminder && <ReminderMark reminder={s.reminder} />}
                        </>
                      )}
                      action={
                        <SessionRowMenu
                          title={r.title}
                          mark={mark}
                          complete={!!s.archivedAt}
                          reminder={s.reminder}
                          onMark={(change) => setSessionMark(rowKey(r), change)}
                          onRemind={!r.stale && canRemind.has(r.hostId) ? (at) => remind(r, at) : undefined}
                          onCustomReminder={() => setReminding(r)}
                          onFork={settled && !s.preparation && !s.archivedAt ? () => setForking(r) : undefined}
                          onArchive={
                            settled
                              ? () =>
                                  void command(r.hostId, "session.archive", s.id, {
                                    archived: !s.archivedAt,
                                  }).catch((e) => toast.error(refusal(e)))
                              : undefined
                          }
                        />
                      }
                      onOpen={() => navigate(chatPath(r.hostId, s, s.pendingRequest?.id))}
                    />
                  );
                })}
            </RowGroup>
          );
        })}
      {reminding && (
        <ReminderDialog
          title={reminding.title}
          initial={reminding.session.reminder && !reminding.session.reminder.firedAt ? new Date(reminding.session.reminder.at) : undefined}
          onClose={() => setReminding(null)}
          onSet={(at) => {
            remind(reminding, at);
            setReminding(null);
          }}
        />
      )}
      {forking && (
        <ForkDialog
          hostId={forking.hostId}
          sessionId={forking.session.id}
          title={forking.title}
          machine={forking.machine}
          onClose={() => setForking(null)}
          onForked={(id) => {
            const from = forking;
            setForking(null);
            navigate(chatPath(from.hostId, { id }));
          }}
        />
      )}
    </>
  );
}
