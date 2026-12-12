import { randomUUID } from 'node:crypto'

// Use the same host, subscriptions and Git repository as the ordinary dialog tests.
export async function checkNewSession({ page, base, home, ok, setLab, chooseAgent }) {
  const dialog = page.getByRole('dialog', { name: 'New session' })
  const button = name => dialog.getByRole('button', { name, exact: true })
  const field = name => dialog.getByLabel(name, { exact: true })
  const open = async () => {
    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await button('Agent').waitFor()
  }
  const labs = async on => {
    await page.goto(base + '/preferences')
    await setLab('new_session_ui', 'New session layout', on)
    await setLab('activity_groups', 'Groups on Activity', on)
  }
  await page.setViewportSize({ width: 1100, height: 680 })
  await labs(true)
  const group = await (await page.request.post(base + '/api/v1/groups', {
    data: { name: 'Mobile ' + randomUUID().slice(0, 6), requestKey: randomUUID() },
  })).json()
  await open()
  await button('Collapse').waitFor()
  ok('the layout in Labs starts expanded at desktop width', await dialog.evaluate(el => el.offsetWidth === 800))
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
  await labs(false)
  await open()
  ok('turning off New session layout restores the original dialog',
    await dialog.evaluate(el => el.offsetWidth === 448) && await button('Expand').count() === 0 && await field('Group').count() === 0)
  await button('Cancel').click()
}
