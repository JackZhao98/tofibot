// Bot Settings document sections and guarded draft behavior against synthetic data.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> BOT_SETTINGS_SHOTS=/tmp/bot-settings-shots node ui/scripts/test-bot-settings-docs-browser.mjs
import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { launch, startUi } from './computer-window-fixture.mjs';
import { BOT, BOT2, newState, openWorkspace } from './widgets-fixture.mjs';

const shots = process.env.BOT_SETTINGS_SHOTS;
if (shots) mkdirSync(shots, { recursive: true });
const { server, origin } = await startUi();
const browser = await launch();
const settled = async page => {
  await page.locator('.bs-section[data-state=in]').waitFor();
  await page.locator('.bs-section[data-state=in]').evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished.catch(() => {}))));
};
try {
  for (const width of [1440, 390]) {
    const state = newState();
    const { context, page, errors } = await openWorkspace(browser, origin, state, { width, height: width < 700 ? 844 : 900, scale: 1 });
    page.setDefaultTimeout(5000);
    const writes = [];
    let currentBot = { ...BOT };
    await page.route('**/api/bots**', async route => {
      const req = route.request();
      if (req.method() === 'PATCH' || req.method() === 'PUT') {
        const data = JSON.parse(req.postData() || '{}'); writes.push(data); currentBot = { ...currentBot, ...data };
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(currentBot) });
      } else if (req.method() === 'GET' && new URL(req.url()).pathname === '/api/bots') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ bots: [currentBot, BOT2] }) });
      } else await route.fallback();
    });
    if (width >= 700) await page.locator('.chat-identity').click();
    else await page.locator('.chat-header .tb-chathead-cat').click();
    if (width >= 700) await page.locator('.bot-card-advanced').click();
    await page.locator('.cover-window .bot-settings').waitFor();
    await settled(page);
    for (const tab of ['role', 'memory', 'model']) {
      const nav = page.locator(`.bs-nav-item[data-tab='${tab}']`);
      await nav.waitFor();
    }
    if (width < 700) {
      const visible = await page.locator('.bs-nav-item').evaluateAll(items => items.slice(0, 3).every(el => { const r = el.getBoundingClientRect(); return r.width > 0 && r.left >= 0 && r.right <= innerWidth; }));
      assert.ok(visible, 'phone horizontal nav shows the first three destinations');
      for (const [tab, filename] of [['role', 'SOUL.md'], ['memory', 'MEMORY.md']]) {
        const label = page.locator(`.bs-nav-item[data-tab='${tab}'] .bs-document`);
        assert.ok(await label.isVisible(), `${filename} visible before opening the tab`);
        assert.equal(await label.innerText(), filename);
      }
      const ys = await page.locator('.bs-section[data-section=identity] .tb-swatch').evaluateAll(items => items.slice(0, 5).map(el => el.getBoundingClientRect().y));
      assert.equal(ys.length, 5, 'phone identity exposes five palette swatches');
      assert.ok(ys.every(y => Math.abs(y - ys[0]) < 1), `phone palette swatches share one row: ${ys.join(', ')}`);
      if (shots) await page.screenshot({ path: resolve(shots, 'bot-settings-390-home.png'), scale: 'css' });
    }
    await page.locator(".bs-nav-item[data-tab='role']").click();
    await settled(page);
    assert.equal(await page.locator(".bs-section[data-section='role']").isVisible(), true);
    assert.match(await page.locator('.bs-frame').innerText(), /SOUL\.md/);
    if (shots) await page.screenshot({ path: resolve(shots, `bot-settings-${width}-personality.png`), scale: 'css' });
    const role = page.locator(".bs-section[data-section='role'] textarea").first();
    await role.fill('Synthetic SOUL draft');
    await page.locator('.cover-dirty-save').click();
    await page.locator('.cover-dirty-bar[data-open]').waitFor({ state: 'detached' });
    assert.ok(writes.some(item => item.instructions === 'Synthetic SOUL draft'), 'role draft is saved to Bot settings');
    await page.getByText('Earlier versions since opening settings').click();
    await page.getByRole('button', { name: 'Restore as draft' }).click();
    assert.equal(await role.inputValue(), BOT.instructions, 'restoring an earlier version creates an editable draft');
    await role.fill('Discard this restored draft');
    await page.locator('.cover-dirty-discard').click();
    assert.equal(await role.inputValue(), 'Synthetic SOUL draft', 'discard restores the saved instructions');
    await page.locator(".bs-nav-item[data-tab='memory']").click();
    await settled(page);
    assert.equal(await page.locator(".bs-section[data-section='memory']").isVisible(), true);
    assert.match(await page.locator('.bs-frame').innerText(), /MEMORY\.md/);
    await page.locator('.bs-section[data-section=memory] .memory-panel').waitFor();
    if (shots) await page.screenshot({ path: resolve(shots, `bot-settings-${width}-memory.png`), scale: 'css' });
    await page.locator(".bs-nav-item[data-tab='role']").click();
    await settled(page);
    await role.fill('Unsaved protected draft');
    await page.locator(".bs-nav-item[data-tab='memory']").click();
    await settled(page);
    assert.equal(await page.locator('.cover-dirty-bar[data-open]').count(), 0, 'memory actions never save another tab’s draft');
    await page.locator(".bs-nav-item[data-tab='role']").click();
    await settled(page);
    assert.equal(await role.inputValue(), 'Unsaved protected draft');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: /Keep editing|Stay/ }).waitFor();
    assert.equal(writes.some(item => item.instructions === 'Unsaved protected draft'), false, 'leaving asks before saving a draft');
    await page.getByRole('button', { name: /Keep editing|Stay/ }).click();
    assert.equal(await role.inputValue(), 'Unsaved protected draft');
    assert.deepEqual(errors, []);
    await context.close();
  }
  console.log('PASS Bot Settings SOUL.md/MEMORY.md navigation, save guard, memory scope, phone nav');
} finally { await browser.close(); await server.close(); }
