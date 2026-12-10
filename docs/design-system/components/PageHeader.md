# PageHeader

The title row of a page, with its actions. Source: `web/src/components/PageHeader.tsx`.

## When to use

Once, at the top of every page.

## What you provide

- `title`: one or two words in sentence case: "Machines", "Activity", "Preferences".
- `description`: optional. Most pages have none.
- `actions`: buttons. On phones each collapses to a 32px icon button, so wrap every label in a `span` to keep it readable by screen readers.
- `PageAddButton`: the standard Add action, drawn as a small button (24px, 12px text, 12px plus). Give it a full `label` ("Add a machine"); it shows a plus and "Add".
- `MobileMenuContext`: supplies the drawer opener that sits before the title on phones.

## Do and don't

- Title uses `page-title` from 768px up and `page-title-compact` below.
- Don't add a subtitle to explain the page. An empty state does that.
