// Session commands for browser fixtures: recorded on the page instead of sent to a machine.
export * from '../src/outpost/sessions'

declare global {
  interface Window { commands: unknown[][] }
}

export const command = (...args: unknown[]) => {
  ;(window.commands ??= []).push(args)
  return Promise.resolve({})
}
