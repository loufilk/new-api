const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { spawn, execFileSync } = require('node:child_process');
const { chromium } = require('/opt/codex/runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright');

const evidence = __dirname;
const origin = 'http://127.0.0.1:44173';
const panelPath = '/system-settings/billing/speed';
const executablePath = '/workspace/scratch/c59f0c8a99ab/runtime/browser-deps/usr/lib/chromium/chromium-headless-shell';
const repo = path.resolve(evidence, '../../new-api');
const results = [];
const pageErrors = [];
const blockedExternalRequests = [];
const screenshots = [];
const requests = [];
let server;
let browser;

async function state() {
  return (await fetch(origin + '/__qa/state')).json();
}
function passed(name, details) {
  results.push({name, passed: true, details});
  console.log('PASS ' + name);
}
async function screenshot(page, name) {
  const destination = path.join(evidence, name + '.png');
  await page.screenshot({path: destination, fullPage: true});
  screenshots.push(destination);
}
async function pageInContext(viewport, mobile = false, locale = 'zh-CN') {
  const context = await browser.newContext({viewport, isMobile: mobile, hasTouch: mobile, deviceScaleFactor: 1, locale, timezoneId: 'Asia/Shanghai', reducedMotion: 'reduce'});
  await context.route('**/*', async route => {
    const url = new URL(route.request().url());
    if (url.hostname === '127.0.0.1' || url.hostname === 'localhost' || url.protocol === 'data:') return route.continue();
    if (url.hostname === 'api.github.com' && url.pathname === '/repos/QuantumNous/new-api/releases') {
      return route.fulfill({status: 200, contentType: 'application/json', body: '[]'});
    }
    blockedExternalRequests.push(url.href);
    return route.abort();
  });
  const page = await context.newPage();
  page.on('pageerror', error => pageErrors.push({url: page.url(), error: String(error)}));
  page.on('request', request => { if (request.url().startsWith(origin + '/api/')) requests.push({method: request.method(), url: request.url()}); });
  return {context, page};
}
async function openPanel(page, scenario = 'normal') {
  await page.goto(origin + panelPath + '?qa_scenario=' + scenario, {waitUntil: 'networkidle', timeout: 30000});
}
async function assertViewportFits(page, name) {
  const bounds = await page.evaluate(() => ({viewport: innerWidth, document: document.documentElement.scrollWidth, body: document.body.scrollWidth}));
  assert.ok(bounds.document <= bounds.viewport + 1, `${name}: document horizontally overflows ${JSON.stringify(bounds)}`);
  assert.ok(bounds.body <= bounds.viewport + 1, `${name}: body horizontally overflows ${JSON.stringify(bounds)}`);
  passed(name, bounds);
}
async function waitStatus(page, action) {
  const reply = page.waitForResponse(response => response.url().startsWith(origin + '/api/billing/speed/status') && response.request().method() === 'GET');
  await action();
  await reply;
}

(async () => {
  try {
    try { await state(); } catch {
      server = spawn('python3', [path.join(evidence, 'qa-server.py')], {stdio: 'ignore'});
      for (let attempt = 0; attempt < 30; attempt++) {
        try { await state(); break; } catch { await new Promise(resolve => setTimeout(resolve, 100)); }
      }
    }
    browser = await chromium.launch({executablePath, headless: true, args: ['--no-sandbox']});
    const browserVersion = await browser.version();
    let {context, page} = await pageInContext({width: 1440, height: 1000});
    await openPanel(page);
    await page.getByText('本节点账务', {exact: true}).waitFor();
    await page.getByRole('table', {name: '失败计费事件'}).waitFor();
    assert.ok((await page.locator('body').innerText()).includes('131,072 Token'));
    await page.getByText('已配置 ClickHouse 日志存储', {exact: true}).waitFor();
    passed('desktop Chinese production page renders active settings and shared/node scopes', {browserVersion, viewport: '1440x1000'});
    await screenshot(page, 'desktop-overview-zh');
    await assertViewportFits(page, 'desktop page has no horizontal overflow');

    const beforeManual = await state();
    await waitStatus(page, () => page.getByRole('button', {name: '刷新状态', exact: true}).click());
    assert.ok((await state()).counters.status_reads > beforeManual.counters.status_reads);
    passed('manual refresh reloads status');
    const refreshToggle = page.getByRole('switch', {name: '每 5 秒刷新', exact: true});
    assert.equal(await refreshToggle.isChecked(), false);
    const automaticReply = page.waitForResponse(response => response.url().startsWith(origin + '/api/billing/speed/status'), {timeout: 8000});
    await refreshToggle.check();
    await automaticReply;
    await refreshToggle.uncheck();
    passed('optional five-second refresh polls and can be disabled');
    await page.reload({waitUntil: 'networkidle'});
    await page.getByText('本节点账务', {exact: true}).waitFor();
    assert.equal(await page.getByRole('switch', {name: '每 5 秒刷新', exact: true}).isChecked(), false);
    passed('browser refresh restores the protected panel from synthetic session');
    await page.getByRole('table', {name: '失败计费事件'}).scrollIntoViewIfNeeded();
    await screenshot(page, 'desktop-configuration-deadletters-zh');
    await context.close();

    ({context, page} = await pageInContext({width: 390, height: 844}, true));
    await openPanel(page);
    await page.getByText('本节点账务', {exact: true}).waitFor();
    await screenshot(page, 'mobile-overview-zh');
    await assertViewportFits(page, '390px mobile page has no horizontal overflow');
    await page.getByText('当前生效配置', {exact: true}).scrollIntoViewIfNeeded();
    await screenshot(page, 'mobile-configuration-zh');
    const table = page.getByRole('table', {name: '失败计费事件'});
    await table.scrollIntoViewIfNeeded();
    const scrollBox = table.locator('..');
    const beforeScroll = await scrollBox.evaluate(element => ({width: element.clientWidth, scrollWidth: element.scrollWidth, left: element.scrollLeft}));
    assert.ok(beforeScroll.scrollWidth > beforeScroll.width);
    await scrollBox.hover();
    await page.mouse.wheel(850, 0);
    await page.waitForFunction(() => document.querySelector('table[aria-label="失败计费事件"]').parentElement.scrollLeft > 0);
    const afterScroll = await scrollBox.evaluate(element => ({width: element.clientWidth, scrollWidth: element.scrollWidth, left: element.scrollLeft}));
    passed('mobile dead-letter table scrolls inside its container', {beforeScroll, afterScroll});
    await screenshot(page, 'mobile-deadletters-scrolled-zh');

    const beforeCancel = await state();
    await page.getByRole('button', {name: '重放计费事件 1796687999000-1', exact: true}).click();
    let dialog = page.getByRole('alertdialog', {name: '重放此计费事件？'});
    await dialog.waitFor();
    assert.ok((await dialog.innerText()).includes('-$1'));
    const dialogBox = await dialog.boundingBox();
    assert.ok(dialogBox.x >= 0 && dialogBox.x + dialogBox.width <= 391 && dialogBox.y >= 0 && dialogBox.y + dialogBox.height <= 845);
    await screenshot(page, 'mobile-replay-confirmation-zh');
    await dialog.getByRole('button', {name: '取消', exact: true}).click();
    await dialog.waitFor({state: 'hidden'});
    assert.equal((await state()).counters.replay_requests, beforeCancel.counters.replay_requests);
    passed('mobile refund confirmation fits viewport and cancellation makes no POST', {dialogBox});

    await page.getByRole('button', {name: '重放计费事件 1796687999000-1', exact: true}).click();
    dialog = page.getByRole('alertdialog', {name: '重放此计费事件？'});
    const confirm = dialog.getByRole('button', {name: '加入重放队列', exact: true});
    const response = page.waitForResponse(reply => reply.request().method() === 'POST' && reply.url().endsWith('/1796687999000-1/replay'));
    await confirm.click();
    assert.equal(await confirm.isDisabled(), true);
    await response;
    await page.getByText('计费事件已加入重放队列', {exact: true}).waitFor();
    await dialog.waitFor({state: 'hidden'});
    await page.getByRole('button', {name: '重放计费事件 1796687999000-1', exact: true}).waitFor({state: 'hidden'});
    const afterReplay = await state();
    assert.equal(afterReplay.counters.replay_requests, beforeCancel.counters.replay_requests + 1);
    assert.equal(afterReplay.remaining_events, 1);
    passed('confirmed replay sends one request, disables pending action and refreshes dead letters', afterReplay);
    await screenshot(page, 'mobile-replay-complete-zh');

    await openPanel(page, 'queue_unavailable');
    await page.getByText('共享队列指标暂不可用，积压状态未知。', {exact: true}).waitFor();
    await page.getByText('Redis 队列采样失败。', {exact: true}).waitFor();
    await screenshot(page, 'mobile-redis-unavailable-zh');
    passed('Redis failure displays unknown global metrics and an explicit reason');

    await openPanel(page, 'status_error');
    await page.getByText('加载速度计费状态失败', {exact: true}).waitFor();
    await page.getByRole('button', {name: '重试', exact: true}).waitFor();
    await screenshot(page, 'mobile-status-error-zh');
    passed('status business failure displays retry UI rather than zero counters');

    await openPanel(page, 'empty');
    await page.getByText('暂无计费死信', {exact: true}).scrollIntoViewIfNeeded();
    assert.equal(await page.getByRole('table', {name: '失败计费事件'}).count(), 0);
    await screenshot(page, 'mobile-empty-deadletters-zh');
    await assertViewportFits(page, 'mobile empty state has no wide placeholder table');

    await page.setViewportSize({width: 320, height: 720});
    await openPanel(page, 'normal');
    await page.getByText('本节点账务', {exact: true}).waitFor();
    await screenshot(page, 'small-mobile-overview-zh');
    await assertViewportFits(page, '320px viewport remains within page width');

    const beforeUser = await state();
    await openPanel(page, 'user');
    await page.waitForURL('**/403');
    assert.equal((await state()).counters.status_reads, beforeUser.counters.status_reads);
    passed('ordinary-user route guard redirects before operational queries');
    await screenshot(page, 'ordinary-user-forbidden-zh');
    await context.close();

    assert.deepEqual(pageErrors, []);
    passed('all rendered scenarios have zero unhandled JavaScript errors');
    const report = {source_commit: execFileSync('git', ['rev-parse','HEAD'], {cwd: repo, encoding: 'utf8'}).trim(), browserVersion, executablePath, api_mode: 'synthetic isolated QA fixtures; not real backend authorization or settlement verification', pageErrors, blockedExternalRequests, stubbed_external_urls: ['https://api.github.com/repos/QuantumNous/new-api/releases?per_page=100'], results, screenshots, requests};
    fs.writeFileSync(path.join(evidence, 'browser-report.json'), JSON.stringify(report, null, 2) + '\n');
    console.log(JSON.stringify({passed: results.length, screenshots: screenshots.length, pageErrors}, null, 2));
  } catch (error) {
    fs.writeFileSync(path.join(evidence, 'browser-failure.json'), JSON.stringify({error: String(error), stack: error.stack, results, pageErrors, screenshots, requests}, null, 2) + '\n');
    console.error(error);
    process.exitCode = 1;
  } finally {
    if (browser) await browser.close();
    if (server) server.kill();
  }
})();
