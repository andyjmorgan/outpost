# Sidebar navigation

The web sidebar and its icon rail keep named agents together above Activity. The phone drawer
uses the full sidebar layout.

- The "Agents" heading comes first and opens the Agents page. Omit the heading and destination
  icon in the icon rail.
- Show every favorite below the heading, centered in rows of three; center an incomplete last
  row too. The icon rail stacks them in one column. An agent shown here never repeats below.
- Active agents follow: working, starting, waiting, a pending request, background work or a
  failure. Keep the open agent here even after it becomes idle, until the person leaves its chat.
- The disclosure comes after the active agents. Expanding adds the remaining idle agents below
  it; collapsing leaves favorites and active agents visible. Start collapsed and remember the
  choice across reloads and sidebar widths.
- In both widths the disclosure is only a chevron centered between two `border` hairlines, with
  no visible "All agents" label. The whole divider row is a button, with the usual hover fill and
  focus outline. Use "Show all agents" and "Show active agents" as its tooltip and accessible
  name, and expose its expanded state and controlled list.
- The chevron points right when collapsed and down when expanded. It expands the agent list
  without widening the rail. When collapsed its hairlines also divide agents from Activity;
  add the separate Activity hairline only beneath an expanded idle list.
- Bound the whole agents section to half the navigation area so Activity remains reachable
  below a hairline. Keep the heading visible; favorites and lists scroll together when long.

Read/unread results are not tracked by the current client.

Sources: `web/src/components/AppLayout.tsx`, `web/src/components/SidebarDisclosure.tsx` and
`web/src/session/activity.ts`.
