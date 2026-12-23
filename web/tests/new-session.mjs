import { randomUUID } from 'node:crypto'

// Use the same host, subscriptions and Git repository as the ordinary dialog tests.
export async function checkNewSession({ page, base, home, ok, chooseAgent }) {
  const dialog = page.getByRole('dialog', { name: 'New session' })
  const button = name => dialog.getByRole('button', { name, exact: true })
  const field = name => dialog.getByLabel(name, { exact: true })
  const open = async () => {
    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await button('Agent').waitFor()
  }
  await page.setViewportSize({ width: 1100, height: 680 })
  const group = await (await page.request.post(base + '/api/v1/groups', {
    data: { name: 'Mobile ' + randomUUID().slice(0, 6), requestKey: randomUUID() },
  })).json()
  await open()
  ok('New session is the wide layout', await dialog.evaluate(el => el.offsetWidth === 800))
  if (await button('Expand').isVisible()) await button('Expand').click()
  await button('Collapse').waitFor()
  await field('Group').selectOption(group.id)
  await button('Folder').click()
  await page.getByLabel('Folder path').fill(home)
  await page.getByRole('treeitem', { name: 'repo', exact: true }).click()
  await page.getByRole('button', { name: 'Use this folder' }).click()
  await field('Work in a new worktree').click()
  await field('Start from').selectOption('main')
  await field('New branch').fill('bad branch')
  await field('First prompt').fill('Check the keyboard')
  ok('an invalid branch stays visible and prevents creation', await field('New branch').isVisible() && await button('Create').isDisabled())
  const branch = 'test/' + randomUUID()
  await field('New branch').fill(branch)
  await field('First prompt').focus()
  await button('Edit new branch').click()
  ok('the summary reopens the branch without losing the prompt', await field('New branch').inputValue() === branch &&
    await field('First prompt').inputValue() === 'Check the keyboard')
  // New group… in the Group picker opens over New session: Escape and Enter there stay there.
  // Under the name dialog New session is hidden from the accessibility tree: found by element.
  const picker = page.locator('select[aria-label="Group"]')
  const groupName = page.getByRole('textbox', { name: 'Group name' })
  const promptKept = async () => await page.locator('textarea[aria-label="First prompt"]').inputValue() === 'Check the keyboard'
  await picker.focus()
  await picker.selectOption({ label: 'New group…' })
  await groupName.fill('Never made')
  await page.keyboard.press('Escape')
  await groupName.waitFor({ state: 'detached' })
  ok('cancelling New group… keeps the dialog, the prompt and the chosen group',
    await button('Create').isVisible() && await promptKept() && await picker.inputValue() === group.id)
  const made = 'Keyboard ' + randomUUID().slice(0, 6)
  await picker.selectOption({ label: 'New group…' })
  await groupName.fill(made)
  await groupName.press('Enter')
  await groupName.waitFor({ state: 'detached' })
  await page.waitForFunction(name => document.querySelector('select[aria-label="Group"]').selectedOptions[0]?.textContent === name, made)
  ok('Enter names the new group and picks it without starting the session',
    new URL(page.url()).pathname === '/activity' && await button('Create').isVisible() && await promptKept())
  await picker.selectOption(group.id)
  await chooseAgent(page, 'Codex')
  await field('Subscription').selectOption('Work')
  await field('Permissions').selectOption('ask')
  await field('Name').fill('Keyboard checks')
  await field('First prompt').focus()
  await page.setViewportSize({ width: 320, height: 640 })
  await dialog.evaluate(el => {
    const vv = window.visualViewport
    Object.defineProperties(vv, {
      height: { configurable: true, value: 448 },
      offsetTop: { configurable: true, value: 50 },
    })
    vv.dispatchEvent(new Event('resize'))
  })
  ok('the phone dialog keeps the controls and actions above the keyboard', await dialog.evaluate(el => {
    const bounds = el.getBoundingClientRect()
    const fits = node => node.getBoundingClientRect().bottom <= bounds.bottom + 1 && node.scrollWidth <= node.clientWidth + 1
    return Math.abs(bounds.top - 50) < 2 && Math.abs(bounds.bottom - 498) < 2 && fits(el) &&
      fits(el.querySelector('button[type="submit"]')) && el.querySelector('textarea').offsetHeight >= 64
  }) && await field('Subscription').inputValue() === 'Work' && await button('Attach an image').isVisible())
  const member = page.waitForResponse(r => r.url().includes('/groups/members/') && r.request().method() === 'PUT')
  await button('Create').click()
  await page.waitForURL(/\/sessions\//)
  const response = await member
  ok('the created session joins the chosen group', response.ok() && response.request().postDataJSON().groupId === group.id &&
    response.url().endsWith(new URL(page.url()).pathname.split('/').pop()))

  await page.setViewportSize({ width: 1100, height: 680 })
  await open()
  await button('Edit new branch').waitFor()
  ok('the next prompt starts empty and focused with the workspace collapsed',
    await field('First prompt').evaluate(el => el.value === '' && document.activeElement === el) &&
    await field('Name').inputValue() === '' && await field('Group').inputValue() === group.id)
  await button('Expand').click()
  ok('the worktree starts from the same base with a fresh branch',
    await field('Start from').inputValue() === 'main' && /^outpost\/session-[a-f0-9]{6}$/.test(await field('New branch').inputValue()))
  await button('Cancel').click()

  // A connected GitHub account, then a branch deleted while looking at the local folder.
  const repo = { fullName: 'example/project', defaultBranch: 'main' }
  let branches = ['main', 'release']
  await page.route('**/api/v1/features', async route => {
    const response = await route.fetch()
    await route.fulfill({ response, json: { ...await response.json(), github: true } })
  })
  await page.route('**/api/v1/github', route => route.fulfill({ json: { available: true, connected: true } }))
  await page.route('**/api/v1/github/repos*', route => route.fulfill({ json: { repos: [repo] } }))
  await page.route('**/api/v1/github/branches*', route => route.fulfill({ json: { repo, branches } }))
  await open()
  await button('GitHub').click()
  await dialog.getByRole('option', { name: repo.fullName }).click()
  await field('Start from').selectOption('release')
  await field('First prompt').fill('Review the release')
  await button('Folder').click()
  await field('Work in a new worktree').waitFor()
  branches = ['main']
  await button('GitHub').click()
  await dialog.getByText(/previous branch is unavailable/).waitFor()
  ok('changing source keeps the draft and requires a replacement for a missing GitHub branch',
    await button('Create').isDisabled() && await field('First prompt').inputValue() === 'Review the release')
  await field('Start from').selectOption('main')
  ok('a valid GitHub base enables Create', await button('Create').isEnabled())
  await button('Cancel').click()
  // Preferences verifies the real connection. End the simulated account before leaving Activity.
  for (const path of ['features', 'github', 'github/repos*', 'github/branches*']) {
    await page.unroute('**/api/v1/' + path)
  }
}
