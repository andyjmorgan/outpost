# Button

The standard action control, 28px tall with 13px medium text. Every variant shares one quiet shape: a `border` hairline and a very subtle `elevated` fill. Variants differ by text colour only.

Source: `web/src/ui/components/button-variants.ts` and `button.tsx`.

## When to use

- `primary`: the one confirming action in a view or dialog. Text in `accent`.
- `secondary` (default): a neutral action. Text in `muted-foreground`.
- `outline`: cancel and page-level actions such as Add (Add uses `sm`). Text in `foreground`. This is the base style.
- `ghost`: toolbar and icon-only actions. No border or fill until hover.
- `danger`: destructive actions. Text in `danger`. In a dialog footer, park it left of the others.

## What you provide

- `children`: one Lucide icon alone where the icon is clear (use `icon` or `iconSm`), else one short word, optionally with an icon before it (drawn at 14px). Avoid two and three word labels.
- `variant`: `primary | secondary | outline | ghost | danger`.
- `size`: `default` (28px, 10px inline padding), `sm` (24px, 8px inline padding, 12px text, 12px icon, 4px gap), `icon` (28px square), `iconSm` (24px square).
- `asChild`: render the styles on your own element, for example a link.
- Any button attribute. `type` defaults to `button`.

## Do and don't

- Give an icon-only button an `aria-label` and a `title`.
- When one word stands for a longer phrase, keep the phrase as the `aria-label`: "Retry" is "Retry fetch".
- A button keeps its size on phones. The exception is an icon button alone at the end of a row, which takes a 44px square below 768px (`size-11 md:size-7`).
- Use one primary per group.
- Don't draw a coloured border or a solid colour fill. The fill is `elevated` at 60% at rest and full `elevated` on hover, with the border stepping to `border-strong`.

## Machine updates

On a machine's software list (`web/src/machine/Software.tsx`), put a small outline **Update** button beside the Outpost version, with the accessible name "Update Outpost". Use the existing confirmation dialog before restarting; its text explains that running work is interrupted and pending approvals, plans and forms are lost. Show progress in the same button. The owner approved this placement in both Boring themes on 2026-12-10.
