# Sidebar navigation

The web sidebar and its icon rail keep named agents together above Activity. The phone drawer
uses the full sidebar layout.

- The "Agents" heading comes first and opens the Agents page. Omit the heading and destination
  icon in the icon rail.
- Show every favorite below the heading, centered in rows of three; center an incomplete last
  row too. The icon rail stacks them in one column. An agent shown here never repeats below.
- Active agents follow: working, starting, waiting, a pending request, background work or a
  failure. Selecting an idle agent never promotes it into this list or the favorites.
- The disclosure comes after the active agents. Expanding adds the remaining idle agents below
  it; collapsing leaves favorites and active agents visible. Start collapsed and remember the
  choice across reloads and sidebar widths.
- Opening an idle non-favorite agent expands the idle list to reveal it in its normal position.
  The person can collapse the list again while that chat is open. An agent that finishes work
  moves back to the idle list even when its chat is selected.
- In both widths the disclosure is only a chevron centered between two `border` hairlines, with
  no visible "All agents" label. The whole divider row is a button, with the usual hover fill and
  focus outline. Use "Show all agents" and "Show active agents" as its tooltip and accessible
  name, and expose its expanded state and controlled list.
- The chevron points down when collapsed and up when expanded. It expands the agent list
  without widening the rail. When collapsed its hairlines also divide agents from Activity;
  add the separate Activity hairline only beneath an expanded idle list.
- Bound the whole agents section to half the navigation area so Activity remains reachable
  below a hairline. Keep the heading visible; favorites and lists scroll together when long.

Read/unread results are not tracked by the current client.

## Activity groups

- With Activity groups on in Labs and Activity grouped by Groups, the sidebar's Activity list
  follows the page: sessions in no group first, then each group with something open, in the
  page's order. A group with nothing open, and Complete, stay on the page only.
- A group heading is a 28px row (44px on a phone) in 11px sentence case, medium weight and
  `muted-foreground`: the name, its count in mono `faint-foreground`, and a chevron at the end
  of the row that points down to expand and up to collapse, as Agents does.
- Folding is shared with the page. A folded group with sessions waiting shows a `warning` dot
  and the count before the chevron.
- The icon rail and Group by Status keep the flat list.

## Terminals

- The desktop Terminals heading is pinned above the footer and the list grows upward. Its
  chevron points up when collapsed and down when expanded. Agents stays the other way. Keep the
  chevron at the end of the heading row.
- Hide the entire section, including its heading and divider, when there are no open terminals
  or discoverable tmux sessions. The icon rail has no terminal shortcut in that state either.

## Footer

- Use one horizontal row of icons in the expanded sidebar and phone drawer: Usage (gauge),
  Triggers, Machines and Preferences. The desktop collapse control follows a short vertical
  hairline. The collapsed icon rail shows only the expand control in its footer; hide Usage,
  Triggers, Machines and Preferences there. The phone drawer always keeps the horizontal row,
  even when the desktop sidebar was last left collapsed.
- Controls have 44px targets, 16px icons and 28px hover fills. They rest without a fill or outline.
  The active destination keeps its neutral `elevated` fill. Collapse is desktop-only.
- Every control has an accessible name and a tooltip on hover and keyboard focus. Tooltips appear
  above the footer, or to the right of the rail, and Escape dismisses them.
- Usage opens the existing modal with all accounts, limit windows and reset times. It remains
  available while loading and when no readings are available; the modal explains either state.
  There is no separate Usage heading, disclosure, provider strip or inline meter.
- A small warning icon on Usage marks any limit at 75% used, becoming red at 90%; its tooltip
  and accessible description explain the warning. Keep the existing offline-machine count.
- Closing Usage returns focus to its icon. In the phone drawer it leaves the drawer open.

Sources: `web/src/components/SidebarControl.tsx`, `web/src/components/SidebarUsage.tsx`, `web/src/components/AppLayout.tsx`, `web/src/components/SidebarDisclosure.tsx` and
`web/src/session/activity.ts`.
