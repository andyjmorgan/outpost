# Sidebar navigation

The web sidebar stays one width and keeps named agents together above Activity. The phone drawer
uses the same layout.

- The "Agents" heading comes first and opens the Agents page.
- Show every favorite below the heading, centered in rows of three; center an incomplete last
  row too. An agent shown here never repeats below.
- Active agents follow: working, starting, waiting, a pending request, background work or a
  failure. Selecting an idle agent never promotes it into this list or the favorites.
- The disclosure comes after the active agents. Expanding adds the remaining idle agents below
  it; collapsing leaves favorites and active agents visible. Start collapsed and remember the
  choice across reloads.
- Opening an idle non-favorite agent expands the idle list to reveal it in its normal position.
  The person can collapse the list again while that chat is open. An agent that finishes work
  moves back to the idle list even when its chat is selected.
- The disclosure is only a chevron centered between two `border` hairlines, with
  no visible "All agents" label. The whole divider row is a button, with the usual hover fill and
  focus outline. Use "Show all agents" and "Show active agents" as its tooltip and accessible
  name, and expose its expanded state and controlled list.
- The chevron points down when collapsed and up when expanded. When collapsed its hairlines
  also divide agents from Activity; add the separate Activity hairline only beneath an expanded
  idle list.
- Bound the whole agents section to half the navigation area so Activity remains reachable
  below a hairline. Keep the heading visible; favorites and lists scroll together when long.

Read/unread results are not tracked by the current client unless the Inbox Labs switch is on.

## Inbox (Labs)

- With Inbox on in Labs, Inbox is an icon in the footer row (Lucide `inbox`), between Triggers
  and Machines, the same 44px control with a tooltip as its neighbours. It replaces the Notes
  bell, so the footer is Usage, Triggers, Inbox, Machines and Preferences. What is waiting puts
  one [CountBadge](components/CountBadge.md) on the icon's corner: open questions plus unread
  notes, `99+` above 99, growing away from the icon. The count is `warning` while a question is
  open, the colour of a question's Open status, and `info` when only unread notes are waiting.
  The tooltip and accessible name say how many of each. There is no Inbox heading at the top of
  the sidebar.
- Inbox holds durable agent notifications, review notes and fired reminders (read messages stay
  for 7 days unless dismissed). Urgent approvals, questions and plans stay in the global Needs you
  banner, never in Inbox. Settled worker sessions are not listed in Inbox.
- Idle worker sessions with unseen output (never named agents or completed sessions) show a 6px
  `info` spot beside their title on Activity rows, cards and the sidebar, and keep their harness
  mark un-dimmed. Folded groups roll up unread counts in `info` beside waiting counts.
- A question a named agent filed is a card in Inbox. The queue is All, Questions and Unread;
  under All, open questions come first under a "Questions" heading with its count, then
  "Notes". A question's row is its asker's icon and name, the title, and "3 options" or
  "2 questions" in `muted-foreground`; a closed one says Answered, Dropped, Withdrawn or
  Replaced in place of the count.
- The question card's header is the asker, the title, a status pill and when it was asked, with
  Open and Drop. Under the writing, the options are radios with their key (1 to 4) in mono at
  the row's end, the recommended one marked "Recommended" in `muted-foreground`, then a note
  field and Answer (the primary outline). Nothing is sent on a pick: Answer sends, and so does
  Enter once something is chosen or typed. Several questions are tabs, each with its options
  and "Other", ending in a review before Answer. A closed question shows who decided, what
  they chose, their words and its history, and no controls.
- Snooze sits between Open and Drop on an open question, an outline button with the
  `alarm-clock` icon and a menu of the times a session's reminder offers (In an hour,
  Tomorrow, Custom…). A snoozed question leaves All and the count on the icon, and stays under
  Questions after the open ones with a neutral "Snoozed" and, in its header, "until Tomorrow
  9:00" in mono. Its menu adds "Bring back now". Where the agent asked to be reminded, the
  foot of the options says "Asks again on 20 Dec" in 12px `muted-foreground`, left of Answer.
- Once an agent is chosen in Preferences (Inbox, "Agent that may decide for you", a menu that
  starts with Nobody), an open question has one more outline button between Snooze and Drop:
  the `corner-up-right` icon and that agent's name, labelled "Let Navi decide". It is absent
  with nobody chosen, and on that agent's own questions. Handed over, the question stays in
  the queue with a neutral "With Navi" for its status. Its card loses the options, Snooze and
  Drop, and shows one line, "Navi is deciding. Its answer will be marked as Navi's, not
  yours.", over its history; the header keeps Open and gains Take back (outline,
  `rotate-ccw`). Taking it back puts the options back.
- On desktop, Inbox is a split-pane queue (All, Questions, Unread) beside the note. The header is the
  session (its mark, name and state) with Open, Mark read and Dismiss. A note that has its own
  title keeps that as the heading and puts the session on the line under it. The card is only
  the writing (inline machine images and diagrams). A reply quotes the note, then what was
  typed. On phones it is a list that opens the note view, and those actions keep their icons.
- On iOS, Inbox is a tray icon in the drawer foot's glass capsule, between Usage and the
  settings menu, in place of the Notes bell, with the web's count: `warning` while a question
  is open, `info` for unread notes alone. The queue is a plain native list under an
  All/Questions/Unread segmented picker (Questions only while a machine keeps one), with Read all
  in the toolbar; a leading swipe marks a note read or unread and a trailing swipe dismisses it,
  both neutral. Under All, open questions sit in their own section above the notes. The note
  page puts Open, Mark read and Dismiss in the glass toolbar and the reply in a bar at the
  bottom. A question page stacks its options as outline rows, sage outline and text when
  picked, then a note and an outline Answer; a card of several questions stacks them, each with
  its own Other field. Snooze, Let … decide and Drop are in the toolbar's More menu, Take back
  replaces it while another agent decides, and a closed question shows the outcome and history
  under a hairline.

## Activity groups

- With Activity groups on in Labs and Activity grouped by Groups, the sidebar's Activity list
  follows the page: sessions in no group first, then each group with something open, in the
  page's order. A group with nothing open, and Complete, stay on the page only.
- A group heading is a 28px row (44px on a phone) in 11px sentence case, medium weight and
  `muted-foreground`: the name, its count in mono `faint-foreground`, and a chevron at the end
  of the row that points down to expand and up to collapse, as Agents does.
- Folding is shared with the page. A folded group with sessions waiting shows a `warning` dot
  and the count before the chevron.
- Group by Status keeps the flat list.

## Terminals

- The desktop Terminals heading is pinned above the footer and the list grows upward. Its
  chevron points up when collapsed and down when expanded. Agents stays the other way. Keep the
  chevron at the end of the heading row.
- Hide the entire section, including its heading and divider, when there are no open terminals
  or discoverable tmux sessions.

## Footer

- Use one horizontal row of icons in the sidebar and phone drawer: Usage (gauge), Triggers,
  Machines, Preferences and Notes (bell).
- Controls have 44px targets, 16px icons and 28px hover fills. They rest without a fill or outline.
  The active destination keeps its neutral `elevated` fill.
- Every control has an accessible name and a tooltip on hover and keyboard focus. Tooltips appear
  above the footer, and Escape dismisses them.
- Usage opens the existing modal with all accounts, limit windows and reset times. It remains
  available while loading and when no readings are available; the modal explains either state.
  There is no separate Usage heading, disclosure, provider strip or inline meter.
- A small warning icon on Usage marks any limit at 75% used, becoming red at 90%; its tooltip
  and accessible description explain the warning. Keep the existing offline-machine count.
- Closing Usage returns focus to its icon. In the phone drawer it leaves the drawer open.
- Notes opens upward into a menu of notes an agent sent, newest first, until each is opened or
  cleared. A count sits on the bell. A note that needs you shows "Needs you". Opening one goes
  to its session and drops it. Clear drops them all. An empty menu says "No notes".
- On iOS the foot is one liquid glass capsule of three: Usage, Notes, and Settings, a native
  menu of Triggers, Machines and Preferences. The offline-machine dot sits on Settings and the
  menu names it. The phone adds a round glass new session button on the right. The iPad sidebar
  has no collapsed rail.

Sources: `web/src/components/SidebarControl.tsx`, `web/src/components/SidebarUsage.tsx`, `web/src/components/SidebarNotes.tsx`, `web/src/components/AppLayout.tsx`, `web/src/components/SidebarDisclosure.tsx`,
`web/src/session/notes.ts`, `web/src/session/activity.ts` and `web/src/pages/InboxPage.tsx`.
