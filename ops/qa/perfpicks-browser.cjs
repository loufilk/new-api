#!/usr/bin/env node
// Recovered loopback acceptance harness. Build web/dist first.
// PLAYWRIGHT_MODULE can point to the installed playwright-core package.
// Only a local static server and explicit synthetic API responses are used.
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { createHash } = require('node:crypto')
const fs = require('node:fs')
const http = require('node:http')
const path = require('node:path')
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright-core')

const root = path.resolve(__dirname, '../..')
const dist = path.join(root, 'web/dist')
const evidence = path.resolve(process.env.EVIDENCE_DIR || '/tmp/newapi-perfpicks-browser')
const sourceSha = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim()
const webSourceTree = execFileSync('git', ['rev-parse', 'HEAD:web'], { cwd: root, encoding: 'utf8' }).trim()
const hash = file => createHash('sha256').update(fs.readFileSync(file)).digest('hex')
const builtIndexSha256 = hash(path.join(dist, 'index.html'))
const harnessSha256 = hash(__filename)
const now = Math.floor(Date.now() / 1000)
const user = { id: 51, username: 'fixture', display_name: 'Fixture', role: 1, group: 'group-a', quota: 1000000, used_quota: 0, settings: '{}' }
const bundle = {
  access_token: 'synthetic-test-token', token_type: 'Bearer', access_expires_at: now + 3600, user,
  session: { sid: 'synthetic-login-one', current: true, login_method: 'fixture', ip: '', user_agent: '', created_at: now, last_active_at: now, expires_at: now + 3600 },
}
const key = { id: 9, name: 'Personal', key: 'masked-synthetic', status: 1, remain_quota: 100000, used_quota: 0, unlimited_quota: false, expired_time: -1, created_time: now, accessed_time: now, group: 'group-a', model_limits_enabled: false, model_limits: '', allow_ips: '' }
const base = '/api/user/key-diagnostics'
const options = {
  keys: [
    { id: 9, name: 'Personal', group: 'group-a' },
    { id: 10, name: 'Flexible', group: 'auto', smart_routing: true, routing_strategy: 'price', auto_groups: [] },
  ],
  questions: [
    { id: 'pelican-svg-v2', prompt: 'Draw a cycling pelican in SVG.', max_output_tokens: 32000 },
    { id: 'candy-logic-v2', prompt: 'Draw the candies.', max_output_tokens: 8192 },
  ],
}
let state
const unknown = new Set()
const results = []
const types = { '.html': 'text/html', '.js': 'application/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2' }
const fixtures = new Map([
  ['GET /api/setup', { status: true, root_init: true, database_type: 'postgres' }],
  ['GET /api/status', { setup: true, version: 'isolated-acceptance', system_name: 'Wanchuan acceptance', quota_per_unit: 500000 }],
  ['GET /api/notice', ''],
  ['POST /api/user/auth/refresh', bundle],
  ['GET /api/user/self', user],
  ['GET /api/user/self/groups', { 'group-a': { ratio: 1 } }],
  ['GET /api/token/', { items: [key], total: 1, page: 1, page_size: 20 }],
  ['GET /api/user/new-user-benefit', { enabled: false, eligible: false, status: 'ineligible', pay_amount_cny: '0', credit_amount_cny: '0', paid_quota: 0, bonus_quota: 0, config_version: 1, pay_methods: [], turnstile_required: false, turnstile_site_key: '' }],
])

const server = http.createServer(async (req, res) => {
  try {
    const pathname = new URL(req.url, 'http://127.0.0.1').pathname
    if (pathname.startsWith('/api/')) {
      const send = (data, status = 200) => {
        res.writeHead(status, { 'content-type': 'application/json', 'cache-control': 'no-store' })
        res.end(JSON.stringify(status === 200 ? { success: true, data } : { success: false, message: 'Synthetic unavailable' }))
      }
      const route = req.method + ' ' + pathname
      if (fixtures.has(route)) return send(fixtures.get(route))
      if (route === 'GET ' + base + '/options') return state.failOptions ? send(null, 500) : send(options)
      if (route === 'GET ' + base + '/keys/9/models') return state.failModels ? send(null, 503) : send(['chat-model', 'another'])
      if (route === 'GET ' + base + '/keys/10/models') return send(['group-b-model'])
      if (route === 'GET ' + base + '/runs') return send([...state.runs.values()])
      if (route === 'POST ' + base + '/runs') {
        let raw = ''
        for await (const chunk of req) raw += chunk
        const body = JSON.parse(raw)
        assert.equal(body.confirmed, true)
        state.submits++
        const run = { id: body.client_request_id, token_id: body.token_id, model: body.model, question: body.question, status: 'running', request_id: 'mock-request-1', billing: { scope: 'generation', status: 'unconfirmed' } }
        assert(!state.runs.has(run.id), 'duplicate paid POST')
        state.runs.set(run.id, run)
        return send(run)
      }
      if (route.startsWith('GET ' + base + '/runs/')) {
        const run = state.runs.get(pathname.split('/').at(-1))
        return run ? send(run) : send(null, 404)
      }
      unknown.add(route)
      return send(null, 404)
    }
    const requested = path.resolve(dist, '.' + pathname)
    if (requested !== dist && !requested.startsWith(dist + path.sep)) {
      res.writeHead(403)
      return res.end()
    }
    const file = fs.existsSync(requested) && fs.statSync(requested).isFile() ? requested : path.join(dist, 'index.html')
    res.writeHead(200, { 'content-type': types[path.extname(file)] || 'application/octet-stream' })
    fs.createReadStream(file).pipe(res)
  } catch (err) {
    res.writeHead(500)
    res.end('harness failure')
    console.error(err)
    process.exitCode = 1
  }
})

async function exercise(browser, origin, label, width, height) {
  state = { failOptions: true, failModels: true, submits: 0, runs: new Map() }
  const context = await browser.newContext({ viewport: { width, height }, locale: 'en-US' })
  await context.addInitScript(() => localStorage.setItem('i18nextLng', 'en'))
  await context.route('**/*', request => new URL(request.request().url()).origin === origin ? request.continue() : request.abort())
  const page = await context.newPage()
  const errors = []
  page.on('pageerror', err => errors.push(err.message))
  page.setDefaultTimeout(20000)
  const shot = name => page.screenshot({ path: path.join(evidence, label + '-' + name + '.png'), fullPage: true })
  const byButton = name => page.getByRole('button', { name, exact: true })
  const diagnostic = byButton('Key diagnostic').filter({ visible: true, hasText: 'Key diagnostic' }).first()
  const dialog = page.getByRole('dialog')
  const keySelector = dialog.getByRole('combobox', { name: 'API Key', exact: true })
  const model = dialog.getByRole('combobox', { name: 'Model', exact: true })
  const pickModel = async () => {
    await model.fill('chat-model')
    await page.getByRole('option', { name: 'chat-model', exact: true }).click()
  }
  const check = name => results.push({ viewport: label, check: name, pass: true })
  try {
    await page.goto(origin + '/keys')
    await diagnostic.click()
    await dialog.getByText('Could not load test options.', { exact: true }).waitFor()
    assert.equal(new URL(page.url()).pathname, '/keys')
    assert(await dialog.getByRole('button', { name: 'Start test', exact: true }).isDisabled())
    await shot('diagnostic-options-error')
    state.failOptions = false
    await byButton('Retry').click()
    await keySelector.selectOption('9')
    await dialog.getByText('Could not load models for this key.', { exact: true }).waitFor()
    assert.equal(new URL(page.url()).pathname, '/keys')
    state.failModels = false
    await byButton('Retry').click()
    await pickModel()
    await keySelector.selectOption('10')
    await dialog.getByText('Price first', { exact: false }).waitFor()
    assert.equal(await model.inputValue(), '')
    await keySelector.selectOption('9')
    await pickModel()
    await dialog.getByRole('radio', { name: 'Drawing candies (logic puzzle)', exact: true }).click()
    await dialog.getByText('Draw the candies.', { exact: true }).waitFor()
    await dialog.getByText('Output limit: 8,192 tokens', { exact: true }).waitFor()
    await dialog.getByRole('radio', { name: 'Cycling pelican (SVG animation)', exact: true }).click()
    await dialog.getByRole('checkbox').check()
    await shot('diagnostic-ready')
    await byButton('Start test').click()
    await dialog.getByText('The test is running in the background.', { exact: false }).waitFor()
    assert.equal(state.submits, 1)
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
    await page.reload()
    await diagnostic.click()
    await dialog.getByText('Recent tests', { exact: true }).click()
    await dialog.getByRole('button', { name: /chat-model.*Running/ }).click()
    await dialog.getByRole('region', { name: 'Test result' }).waitFor()
    assert.equal(state.submits, 1)
    await shot('diagnostic-recovery')
    check('diagnostic options/model failure and retry, Key/model/question changes, one paid mock POST, refresh/history recovery')
    await page.keyboard.press('Escape')
    await byButton('Key diagnostic').filter({ visible: true, hasNotText: 'Key diagnostic' }).first().click()
    assert.equal(await keySelector.inputValue(), '9')
    assert(await keySelector.isDisabled())
    await page.keyboard.press('Escape')
    assert.equal(state.submits, 1)
    check('row entry preselects original Key and close does not submit')
    await page.goto(origin + '/help')
    const search = byButton('Search documentation')
    const query = dialog.getByRole('combobox')
    await search.click()
    await query.fill('状态码速查')
    await dialog.getByRole('option').first().click()
    await page.waitForURL(/help\/guides\/troubleshooting#section-/)
    assert(decodeURIComponent(page.url()).includes('section-状态码速查'))
    await search.click()
    await query.fill('POST /v1/responses')
    await dialog.getByRole('option').first().click()
    await page.waitForURL(/help\/api\?endpoint=responses/)
    await search.click()
    await query.fill('not-found-acceptance-unique')
    await dialog.getByText('No results found.', { exact: true }).waitFor()
    await shot('docs-empty')
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await dialog.waitFor({ state: 'hidden' })
    await page.keyboard.press('Control+k')
    await dialog.waitFor()
    assert.equal(await query.inputValue(), '')
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
    await shot('docs-api')
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false)
    assert.deepEqual(errors, [], 'uncaught browser errors')
    check('doc section and endpoint links, empty state, close/reset, keyboard reopen, viewport width')
  } catch (err) {
    await shot('failure')
    fs.writeFileSync(path.join(evidence, label + '-failure.txt'), await page.locator('body').innerText())
    throw err
  } finally {
    await context.close()
  }
}

async function main() {
  fs.mkdirSync(evidence, { recursive: true })
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  let browser
  try {
    const origin = 'http://127.0.0.1:' + server.address().port
    browser = await chromium.launch({ executablePath: process.env.CHROMIUM_BIN || '/usr/bin/chromium', headless: true, args: ['--disable-dev-shm-usage', '--no-proxy-server'] })
    await exercise(browser, origin, 'desktop', 1440, 1000)
    await exercise(browser, origin, 'mobile', 390, 844)
    assert.deepEqual([...unknown], [], 'all API boundaries must be explicitly simulated')
    const result = { sourceSha, webSourceTree, builtIndexSha256, chromiumVersion: browser.version(), harnessSha256, mockApi: true, results }
    fs.writeFileSync(path.join(evidence, 'result.json'), JSON.stringify(result, null, 2))
    console.log(JSON.stringify(result, null, 2))
  } finally {
    if (browser) await browser.close()
    server.close()
  }
}

main().catch(err => {
  console.error(err)
  process.exitCode = 1
})
