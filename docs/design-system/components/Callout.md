# Callout

An inline notice with an icon. Source: `web/src/components/Callout.tsx`.

## When to use

Use it for a message that belongs to the content around it: a load error, a session that has moved, a note on a setting. The icon carries the state so colour is not the only cue.

## What you provide

- `tone`: `info` (default), `warning` or `danger`. The icon is fixed per tone: Info, AlertTriangle, ShieldAlert.
- `children`: one or two plain sentences. A mono second line can carry a technical reason.
- `className` for layout.

## Do and don't

- Say what happened and what happens next: "Your machines could not be loaded. Trying again."
- Don't use it for success; a finished action needs no notice.
- Don't stack several callouts.
