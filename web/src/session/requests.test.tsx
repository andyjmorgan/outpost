import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import type { Request } from '../outpost/sessions'
import { RequestControl } from './controls'

// Requests as the Grok adapter opens them. Nothing in a card depends on the harness, so these
// are the shapes that have to keep working: three ways to answer a plan, a question that can
// also be answered in the person's own words, and a tool server's form.
const base: Pick<Request, 'id' | 'status' | 'answer' | 'resolution' | 'questions' | 'detail'> = { id: 'req', status: 'pending', answer: 'live', resolution: null, questions: [], detail: {} }
const plan: Request = {
  ...base, kind: 'plan', title: 'Approve the plan', detail: { plan: '# Add multiply\n\nAdd `multiply(a, b)`.' },
  options: [{ decision: 'accept', label: 'Approve' }, { decision: 'decline', label: 'Keep planning' }, { decision: 'cancel', label: 'Abandon the plan' }],
}
const question: Request = {
  ...base, kind: 'question', title: 'Grok has a question',
  options: [{ decision: 'accept', label: 'Answer' }, { decision: 'decline', label: 'Skip' }],
  questions: [
    { id: 'q0', text: 'Which fruits do you like?', multi: true, freeText: true, options: [{ label: 'Apple', description: 'Crisp' }, { label: 'Banana' }] },
    { id: 'q1', text: 'Which colour?', multi: false, freeText: true, options: [{ label: 'Red' }, { label: 'Blue' }] },
  ],
}
const form: Request = {
  ...base, kind: 'elicitation', title: 'probe needs something', detail: { message: 'How old are you?', server: 'probe' },
  options: [{ decision: 'accept', label: 'Submit' }, { decision: 'decline', label: 'Decline' }, { decision: 'cancel', label: 'Cancel' }],
  questions: [
    { id: 'age', text: 'Age', multi: false, freeText: true, input: 'integer', options: [] },
    { id: 'colour', text: 'Colour', multi: false, freeText: false, options: [{ label: 'red' }, { label: 'green' }] },
  ],
}
const render = (request: Request) => renderToStaticMarkup(<RequestControl request={request} canSteer onAnswer={() => {}} />)
const resolved = (request: Request, decision: string): Request => ({
  ...request, status: 'resolved', resolution: { decision, by: 'user', at: '2026-12-08T20:00:00Z' } as Request['resolution'],
})

it('offers each way a plan can be answered, and says which was taken', () => {
  const html = render(plan)
  expect(html).toContain('data-kind="plan"')
  expect(html).toContain('Add multiply')
  for (const label of ['Approve', 'Keep planning', 'Abandon the plan']) expect(html).toContain(`>${label}</button>`)
  expect(render(resolved(plan, 'accept'))).toContain('Plan approved')
  expect(render(resolved(plan, 'decline'))).toContain('Kept planning')
  expect(render(resolved(plan, 'cancel'))).toContain('Plan abandoned')
})

it('asks several questions one at a time, each with room for an answer in the person’s own words', () => {
  const html = render(question)
  expect(html).toContain('data-kind="question"')
  expect(html).toContain('Which fruits do you like?')
  expect(html).toContain('Crisp')
  expect(html).toContain('Other: type your own answer')
  expect(html).toContain('>Skip</button>')
})

it('draws a tool server’s form with its message and every way to answer it', () => {
  const html = render(form)
  expect(html).toContain('data-kind="elicitation"')
  expect(html).toContain('How old are you?')
  expect(html).toContain('Type a number')
  for (const label of ['Submit', 'Decline', 'Cancel']) expect(html).toContain(`>${label}</button>`)
  expect(render(resolved(form, 'cancel'))).toContain('Cancelled')
})
