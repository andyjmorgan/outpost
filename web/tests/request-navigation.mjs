// Real host requests: a Claude child, then a nested child beyond the initial history window.
export async function checkRequestNavigation({ page, browser, base, sessionURL, ok, shot }) {
  const trigger = await (await browser.newContext()).newPage()
  let previousRequest
  try {
    for (const [prompt, title, size] of [
      ['child-ask', 'Review browser tests', { width: 1440, height: 1000 }],
      ['child-ask-nested-history', 'Check nested tests', { width: 390, height: 844 }],
    ]) {
      await page.setViewportSize(size)
      await page.goto(prompt === 'child-ask' ? sessionURL : base + '/activity')
      await trigger.goto(sessionURL)
      await trigger.getByPlaceholder('Message Claude…').fill(prompt)
      await trigger.keyboard.press('Enter')
      const strip = page.locator('[data-needs-you]')
      await strip.waitFor()
      const href = await strip.getAttribute('href')
      const id = new URL(href, base).searchParams.get('request')
      ok('attention names the exact child request: ' + prompt, /^req_[0-9a-f]{32}$/.test(id ?? ''))
      if (prompt === 'child-ask') {
        ok('a child waiting inside the open parent still has a navigation link',
          new URL(page.url()).pathname === new URL(sessionURL).pathname && !(await page.getByTestId('subagent-canvas').count()))
      }
      if (previousRequest) {
        await page.goto(previousRequest)
        await page.getByText('This request is no longer waiting.', { exact: true }).waitFor()
        ok('an ended link does not open a different pending child', !(await page.getByTestId('subagent-canvas').count()))
        await strip.waitFor()
        ok('the new question remains available through its own link', (await strip.getAttribute('href')) === href)
      }
      await strip.click()
      const child = page.getByTestId('subagent-canvas')
      await child.getByText('Which browser should I test?').waitFor({ timeout: 10000 })
      ok('attention opens the requesting agent: ' + prompt, (await child.getAttribute('aria-label')) === title)
      const request = child.locator(`[data-request-id="${id}"]`)
      await request.getByRole('radio', { name: /Chromium/ }).click({ trial: true })
      await page.getByText('This request is no longer waiting.', { exact: true }).waitFor({ state: 'detached' })
      for (const theme of ['light', 'dark']) {
        await page.evaluate(theme => { document.documentElement.dataset.theme = theme; document.documentElement.classList.toggle('dark', theme === 'dark') }, theme)
        await shot(`request-${prompt}-${theme}`, { animations: 'disabled' })
      }
      // Reloading the deep link also loads the older agent; no selected-panel memory is needed.
      await page.reload()
      await child.getByText('Which browser should I test?').waitFor()
      await request.getByRole('radio', { name: /Chromium/ }).click()
      await request.waitFor({ state: 'detached' })
      await page.locator('[data-session-status="idle"]').waitFor()
      await page.waitForURL(url => !url.searchParams.has('request'))
      await child.waitFor({ state: 'visible' })
      ok('the answer clears the exact request and keeps the child open', await child.isVisible())
      await page.goto(new URL(href, base).href)
      await page.getByText('This request is no longer waiting.', { exact: true }).waitFor()
      ok('an old attention link never substitutes another question', !(await page.getByTestId('subagent-canvas').count()))
      previousRequest = new URL(href, base).href
    }
  } catch (error) {
    await shot('request-failure')
    throw new Error(error.message + '\nRequest page: ' + page.url() + '\n' + (await page.locator('body').innerText()).slice(-3000))
  } finally {
    await trigger.context().close()
    await page.setViewportSize({ width: 1440, height: 1000 })
    await page.goto(sessionURL)
  }
}
