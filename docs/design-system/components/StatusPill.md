# StatusPill

A state shown as a dot and a word, with no capsule around it. Source: `web/src/components/StatusPill.tsx`.

## When to use

Use it wherever a machine, session or agent reports a state: Online, Working, Waiting, Failed, Offline. The word carries the meaning, so the state never relies on colour alone.

## What you provide

- `tone`: `success | warning | danger | info | accent | muted`.
- `children`: one or two words in sentence case.
- `className`: the app passes `font-medium` for the `muted` tone so resting states sit back.

## Do and don't

- In a grouped list, repeat the state on a row only where the group heading does not already say it.
- Don't wrap it in a pill, badge or border.
