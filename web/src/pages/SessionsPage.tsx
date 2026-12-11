import { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Funnel, MessageSquare, Pencil, Plus, Server, Trash2 } from "lucide-react";
import { PageHeader } from "../components/PageHeader";
import { ListCard, ListEmpty, PageRows, RowGroup, RowMenu } from "../components/ListCard";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { DropdownMenuItem } from "../ui/components/dropdown-menu";
import { Callout } from "../components/Callout";
import { Button } from "../ui/components/button";
import { toast } from "sonner";
import { chatPath, command, refusal } from "../outpost/sessions";
import { NewSessionButton } from "./NewSessionDialog";
import { SessionRow, short } from "../session/SessionRow";
import { SessionCard, SessionCards } from "../session/SessionCard";
import { useActivity, type ActivityRow } from "../session/activity";
import { ActivityFilters } from './ActivityFilters';
import { emptyActivityFilter, filterActivity, hasActivityFilter } from '../session/activityFilters';
import { rankFirst, setSessionMark, useSessionMarks } from '../session/sessionMarks';
import { rowKey } from '../session/rowKey';
import { FlagMark, PinnedMark, ReminderMark, SessionRowMenu } from '../session/SessionRowMenu';
import { ReminderDialog } from '../session/ReminderDialog';
import { ForkDialog } from '../session/ForkDialog';
import { useFeature } from '../features';
import { createGroup, deleteGroup, renameGroup, setGroupMember, useGroups, type Group } from '../session/groups';
import { groupRollup, groupSections, statusSections, type ActivitySection } from '../session/activityGroups';
import { setActivityFolded, useActivityFolded, useActivityGroupBy, useActivityView } from '../session/activityLayout';
import { ActivityView } from './ActivityView';
import { useRowDrag } from '../session/useRowDrag';
import { cn } from '../lib';
import { GroupNameDialog } from '../session/GroupDialogs';
import { ActivityGroupBy } from './ActivityGroupBy';
import { DESKTOP, relativeTime, useMedia } from '../lib';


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
  // Which sections are folded, and how they are grouped, on this device. Complete and groups
  // with nothing open start folded; the rest start open.
  const groupsOn = useFeature("activity_groups");
  // Kept on this device with groups on; otherwise for this visit only, as before.
  const savedFolded = useActivityFolded();
  const [visitFolded, setVisitFolded] = useState<Record<string, boolean>>({});
  const folded = groupsOn ? savedFolded : visitFolded;
  const setFolded = (id: string, fold: boolean, byDefault: boolean) =>
    groupsOn ? setActivityFolded(id, fold, byDefault) : setVisitFolded((f) => ({ ...f, [id]: fold }));
  const chosenGroupBy = useActivityGroupBy();
  const groupBy = groupsOn ? chosenGroupBy : "status";
  // Cards from a tablet up; a phone always shows rows.
  const chosenView = useActivityView();
  const wide = useMedia(DESKTOP);
  const cards = groupsOn && wide && chosenView === "cards";
  const { groups: groupList, members, loaded: groupsLoaded } = useGroups(groupsOn);
  const byName = useMemo(() => [...groupList].sort((a, b) => a.name.localeCompare(b.name)), [groupList]);
  // New group… from a row's menu, which then moves that row into it.
  // A new group's request key is minted once per dialog, so a second Create after a lost answer
  // can't make it twice.
  const [naming, setNaming] = useState<{ row?: Row; group?: Group; key?: string } | null>(null);
  const [deleting, setDeleting] = useState<Group | null>(null);
  const [deleteError, setDeleteError] = useState<string>();
  const [deleteBusy, setDeleteBusy] = useState(false);
  const move = (r: Row, groupId: string | null) =>
    setGroupMember(r.hostId, r.session.id, groupId).catch((e: Error) => toast.error(e.message));
  const navigate = useNavigate();

  // By status: what is going on now, what is at rest, and what is finished with (complete;
  // stored as archived). By group: the sessions in no group, each group, then Complete. Pinned
  // sessions lead their section, then any whose reminder has gone off.
  const groups = useMemo((): ActivitySection[] | null => {
    if (!loaded || (groupBy === "groups" && !groupsLoaded)) return null;
    // Named agents have their own page; Activity is for plain sessions only (filterActivity).
    const rank = (r: Row) => (marks[rowKey(r)]?.pinned ? 2 : r.session.reminder?.firedAt ? 1 : 0);
    return groupBy === "groups"
      ? groupSections(filteredRows, groupList, members, rank)
      : statusSections(filteredRows, rank);
  }, [filteredRows, loaded, marks, groupBy, groupsLoaded, groupList, members]);
  // In Groups, a row can be dragged onto a group, or onto the sessions in no group.
  const drag = useRowDrag<Row>({
    enabled: groupBy === "groups" && groupsLoaded,
    title: (r) => r.title,
    onDrop: (r, target) => {
      const to = target === "ungrouped" ? null : target;
      if ((members[rowKey(r)] ?? null) !== to) void move(r, to);
    },
  });
  const renderRow = (r: Row) => {
    const s = r.session;
    const mark = markOf(r);
    // Not while it is reconnecting or setting up its worktree.
    const settled = !r.stale && !(s.preparation && s.status === "starting");
    const common = {
      session: s,
      title: r.title,
      machine: r.machine,
      stale: r.stale,
      folder: r.folder,
      marks: (mark.pinned || s.reminder) && (
        <>
          {mark.pinned && <PinnedMark />}
          {/* A card always has room for when the reminder is due. */}
          {s.reminder && <ReminderMark reminder={s.reminder} withTime={cards} />}
        </>
      ),
      onOpen: () => navigate(chatPath(r.hostId, s, s.pendingRequest?.id)),
      action: (
          <SessionRowMenu
            title={r.title}
            mark={mark}
            complete={!!s.archivedAt}
            reminder={s.reminder}
            groups={groupsOn && groupsLoaded ? {
              list: byName,
              current: members[rowKey(r)],
              onMove: (id) => void move(r, id),
              onNew: () => setNaming({ row: r, key: crypto.randomUUID() }),
            } : undefined}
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
      ),
    };
    return (
      <div key={r.hostId + s.id} {...drag.handle(r)}>
        {/* A row leads with the flag; a card keeps it on the right, beside its menu. */}
        {cards ? <SessionCard {...common} flagged={mark.flagged} /> : <SessionRow {...common} lead={mark.flagged && <FlagMark />} />}
      </div>
    );
  };
  const total = groups?.reduce((n, g) => n + g.rows.length, 0) ?? 0;
  const noMachines = machines?.total === 0;
  return (
    <>
      <PageHeader
        title="Activity"
        actions={
          <>
            {groupsOn && <ActivityView value={chosenView} />}
            {groupsOn && <ActivityGroupBy value={groupBy} />}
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
        // A group with nothing open stays, unless a filter is narrowing the list.
        ?.filter((g) => g.rows.length > 0 || (g.group && !hasActivityFilter(filters)))
        .map((g) => {
          const items = g.rows.map(renderRow);
          const rows = cards ? <SessionCards>{items}</SessionCards> : items;
          if (g.bare) {
            const over = drag.over === g.id;
            return (
              <div key={g.id} data-drop={g.id} aria-label={g.label} className={cn("rounded-xl", over && "bg-elevated")}>
                {cards ? rows : <PageRows container="activity">{rows}</PageRows>}
              </div>
            );
          }
          const open = !(folded[g.id] ?? !!g.foldedByDefault);
          const rollup = g.group ? groupRollup(g.rows) : undefined;
          const aside = rollup && (g.rows.length === 0 ? "No open sessions" : [
            rollup.openPRs ? `${rollup.openPRs} open PR${rollup.openPRs === 1 ? "" : "s"}` : "",
            rollup.lastActive ? `active ${short(relativeTime(rollup.lastActive))}` : "",
          ].filter(Boolean).join(" · "));
          return (
            <RowGroup
              key={g.id}
              id={g.id}
              label={g.label}
              count={g.rows.length}
              container="activity"
              plain={cards}
              drop={g.group ? g.id : undefined}
              dropping={!!g.group && drag.over === g.id}
              open={open}
              onToggle={() => setFolded(g.id, open, !!g.foldedByDefault)}
              aside={aside || undefined}
              waiting={rollup?.waiting}
              menu={g.group && (
                <RowMenu title={g.label}>
                  <DropdownMenuItem onSelect={() => setNaming({ group: g.group })}><Pencil /> Rename…</DropdownMenuItem>
                  <DropdownMenuItem danger onSelect={() => { setDeleteError(undefined); setDeleting(g.group!); }}><Trash2 /> Delete…</DropdownMenuItem>
                </RowMenu>
              )}
            >
              {open && rows}
            </RowGroup>
          );
        })}
      {drag.ghost}
      {naming && (
        <GroupNameDialog
          title={naming.group ? "Rename group" : "New group"}
          initial={naming.group?.name}
          confirmLabel={naming.group ? "Rename" : "Create"}
          onClose={() => setNaming(null)}
          onSave={async (name) => {
            if (naming.group) return renameGroup(naming.group, name);
            const group = await createGroup(name, naming.key!);
            if (naming.row) await move(naming.row, group.id);
          }}
        />
      )}
      <ConfirmDialog
        open={!!deleting}
        title="Delete group?"
        description={deleting && <>The sessions in <span className="font-medium text-foreground">{deleting.name}</span> stay where they are, in no group.</>}
        busy={deleteBusy}
        error={deleteError}
        onCancel={() => setDeleting(null)}
        onConfirm={() => {
          if (!deleting) return;
          setDeleteBusy(true);
          deleteGroup(deleting).then(
            () => { setDeleteBusy(false); setDeleting(null); },
            (e: Error) => { setDeleteBusy(false); setDeleteError(e.message); },
          );
        }}
      />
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
