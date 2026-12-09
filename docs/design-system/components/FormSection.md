# FormSection

A small, plain heading over a group of controls in a long form. Source: `web/src/components/FormField.tsx`.

## When to use

Use it to split a settings page into groups: Account, Theme, Conversations. The heading is deliberately quiet so the controls are what is read.

## What you provide

- `title`: one to four words in sentence case.
- `children`: usually one SettingsList group.
- `actions`: optional controls on the right of the heading.
- `id`: an anchor for deep links.

## Do and don't

- Don't uppercase or track the heading.
- Don't nest sections.
