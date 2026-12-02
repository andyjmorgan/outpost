import type { Item } from '../outpost/sessions'

/** Older Codex cards kept the model in agentType. Claude uses that field for the agent's role. */
export function subagentModel(item?: Item): string {
  const body = item?.body
  const model = body?.model || (body?.childSessionId && body.agentType)
  if (typeof model !== 'string' || !model) return ''

  const claude = /^(?:claude-)?(opus|sonnet|haiku|fable)(?:-(\d+)(?:-(\d{1,2}))?)?(?:-\d{8})?$/i.exec(model)
  if (!claude) return model
  const [, family, major, minor] = claude
  const name = family[0].toUpperCase() + family.slice(1).toLowerCase()
  return [name, [major, minor].filter(Boolean).join('.')].filter(Boolean).join(' ')
}
