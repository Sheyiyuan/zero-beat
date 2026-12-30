import { initViews } from './views.js'

const $ = id => document.getElementById(id)
const paths = {
  pulse: 'M2 12h5l3-9 4 18 3-9h5',
  menu: 'M3 5h18M3 12h18M3 19h18',
  panels: 'M5 3h14q2 0 2 2v14q0 2-2 2H5q-2 0-2-2V5q0-2 2-2ZM9 3v18',
  sliders: 'M3 7h4m4 0h10M3 17h10m4 0h4M7 5h4v4H7zM13 15h4v4h-4z',
  images: 'M8 3h12q1 0 1 1v12q0 1-1 1H8q-1 0-1-1V4q0-1 1-1ZM7 14l4-4 3 3 3-4 4 5M3 7v13q0 1 1 1h13M11 7h.1',
  music: 'M9 18V5l12-2v13M9 9l12-2M9 18a3 3 0 1 1-6 0a3 3 0 1 1 6 0M21 16a3 3 0 1 1-6 0a3 3 0 1 1 6 0',
  history: 'M3 4v6h6M3 10a9 9 0 1 1 2 8M12 7v5l3 2',
  terminal: 'M4 5l7 7-7 7M13 19h7',
  device: 'M7 2h10q2 0 2 2v16q0 2-2 2H7q-2 0-2-2V4q0-2 2-2ZM11 18h2',
  sun: 'M16 12a4 4 0 1 1-8 0a4 4 0 1 1 8 0M12 2v2M12 20v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
  moon: 'M20.8 13.4A9 9 0 0 1 10.6 3.2a9 9 0 1 0 10.2 10.2Z',
  camera: 'M4 6h3l2-3h6l2 3h3q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V8q0-2 2-2ZM16 13a4 4 0 1 1-8 0a4 4 0 1 1 8 0',
  refresh: 'M3 4v6h6M3 10a9 9 0 0 1 16-4M21 20v-6h-6M21 14a9 9 0 0 1-16 4',
  filter: 'M3 4h18l-7 9v6l-4 2v-8Z',
  search: 'M18 10a7.5 7.5 0 1 1-15 0a7.5 7.5 0 1 1 15 0M16 16l5 5',
  send: 'M21 3 3 10l8 3 3 8 7-18ZM11 13 21 3',
  trash: 'M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
  play: 'M6 4a1 1 0 0 1 1.5-.9l13 8a1 1 0 0 1 0 1.8l-13 8A1 1 0 0 1 6 20Z',
  stop: 'M5 5h14v14H5Z',
  braces: 'M9 3H7q-2 0-2 2v5l-2 2 2 2v5q0 2 2 2h2M15 3h2q2 0 2 2v5l2 2-2 2v5q0 2-2 2h-2',
  link: 'M9 15l6-6M10 7l2-2a5 5 0 0 1 7 7l-2 2M14 17l-2 2a5 5 0 0 1-7-7l2-2',
  copy: 'M9 9h12v12H9zM15 6V3H3v12h3',
  inspect: 'M8 3H5q-2 0-2 2v3M16 3h3q2 0 2 2v3M3 16v3q0 2 2 2h3M21 16v3q0 2-2 2h-3M9 8l8 5-4 1-2 4Z',
  lyrics: 'M4 5h16M4 10h12M4 15h16M4 20h9',
  plus: 'M12 4v16M4 12h16',
  bolt: 'M13 2 3 14h8l-1 8 11-13h-9Z',
  layers: 'm2 7 10-5 10 5-10 5ZM2 12l10 5 10-5M2 17l10 5 10-5',
  network: 'M9 2h6v5H9zM2 16h6v5H2zM16 16h6v5h-6zM12 7v5M5 16v-4h14v4',
  close: 'M5 5l14 14M19 5 5 19',
  alert: 'M12 3 2 21h20ZM12 10v4m0 3v.1'
}

function icon(name) {
  const ns = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(ns, 'svg')
  const path = document.createElementNS(ns, 'path')
  svg.setAttribute('viewBox', '0 0 24 24')
  svg.setAttribute('aria-hidden', 'true')
  path.setAttribute('d', paths[name])
  svg.append(path)
  return svg
}

for (const el of document.querySelectorAll('[data-icon]')) {
  el.prepend(icon(el.dataset.icon))
  if (el.matches('button') && el.textContent) el.title = el.textContent.trim()
}

function node(tag, text = '', className = '') {
  const el = document.createElement(tag)
  el.className = className
  el.textContent = text
  return el
}

function toast(text, tone = 'sage') {
  const item = node('div', text, 'toast ' + tone)
  $('toasts').append(item)
  setTimeout(() => item.remove(), 3000)
}

function report(error) {
  toast(error instanceof TypeError ? '连接失败，请刷新重试' : error.message, 'crimson')
}

async function api(path, body, method = body === undefined ? 'GET' : 'POST') {
  const res = await fetch('/api/' + path, {
    method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
  })
  const data = await res.json()
  if (res.ok) return data
  const errors = {
    400: '参数无效，请检查输入', 403: '仅限本地访问', 404: '资源不存在',
    500: '执行失败，请检查运行环境', 502: '上游请求失败', 503: '服务未启动'
  }
  let message = errors[res.status] || '请求失败'
  if (path === 'proxy/probe' && res.status === 503) message = '代理未启动'
  if (path === 'daemon/rpc' && res.status === 503) {
    message = data.error?.startsWith('Missing') ? '缺少 bin/zero，请先构建' : 'Daemon 离线'
  }
  if (path.startsWith('emulator/') && res.status === 500) message = '模拟器操作失败，请检查设备'
  throw new Error(message + ' · HTTP ' + res.status)
}

function action(target, work) {
  const el = typeof target === 'string' ? $(target) : target
  const form = el.tagName === 'FORM'
  const button = form ? el.querySelector('button:not([type=button])') : el
  el.addEventListener(form ? 'submit' : 'click', async event => {
    event.preventDefault()
    if (button.ariaBusy === 'true') return
    button.ariaBusy = 'true'
    try { await work(button) } catch (error) { report(error) }
    finally { button.ariaBusy = 'false' }
  })
}

function segment(id, value) {
  for (const button of $(id).children) button.setAttribute('aria-pressed', button.dataset.value === value)
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text)
    toast('复制成功')
  } catch {
    toast('复制失败，请检查权限', 'crimson')
  }
}

function parseJSON(id) {
  try { return JSON.parse($(id).value) }
  catch {
    $(id).focus()
    throw new Error('JSON 格式错误')
  }
}

const tabs = [...document.querySelectorAll('[role=tab]')]
const drawers = document.querySelectorAll('.drawer-toggle')
function drawer(name) {
  document.body.dataset.open = name
  $('shade').hidden = !name
  for (const button of drawers) button.setAttribute('aria-expanded', button.dataset.drawer === name)
}
for (const button of drawers) {
  button.onclick = () => drawer(document.body.dataset.open === button.dataset.drawer ? '' : button.dataset.drawer)
}
$('shade').onclick = () => drawer('')
matchMedia('(width < 960px)').onchange = () => drawer('')
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && !document.querySelector(':modal, :popover-open')) drawer('')
})
function switchView(tab) {
  for (const item of tabs) {
    item.setAttribute('aria-selected', item === tab)
    item.tabIndex = item === tab ? 0 : -1
    $(item.getAttribute('aria-controls')).hidden = item !== tab
  }
  drawer('')
}
tabs.forEach((tab, i) => {
  tab.onclick = () => switchView(tab)
  tab.onkeydown = event => {
    const next = { ArrowUp: i - 1, ArrowDown: i + 1, Home: 0, End: tabs.length - 1 }[event.key]
    if (next === undefined) return
    event.preventDefault()
    const target = tabs[(next + tabs.length) % tabs.length]
    switchView(target)
    target.focus()
  }
})
switchView(tabs[0])

for (const button of document.querySelectorAll('[popovertarget]')) {
  const pane = $(button.getAttribute('popovertarget'))
  function position() {
    const rect = button.getBoundingClientRect()
    pane.style.left = Math.max(6, Math.min(rect.left, innerWidth - pane.offsetWidth - 6)) + 'px'
    pane.style.top = (button.id === 'ports' ? rect.top - pane.offsetHeight - 7 : rect.bottom + 6) + 'px'
  }
  pane.ontoggle = () => { if (pane.matches(':popover-open')) position() }
  window.addEventListener('resize', () => { if (pane.matches(':popover-open')) position() })
}

let daemonInfo
async function status() {
  const { control, proxy, media, daemon, target } = await api('status')
  for (const [id, label, service] of [['proxyStatus', '代理', proxy], ['mediaStatus', '媒体', media]]) {
    $(id).textContent = label + ' :' + service.port
    $(id).classList.toggle('sage', service.running)
    $(id).title = service.running ? '运行中' : '未启动'
  }
  $('controlPort').textContent = ':' + control.port
  $('proxyPort').textContent = ':' + proxy.port
  $('mediaPort').textContent = ':' + media.port
  $('directory').textContent = $('target').title = $('target').textContent = target
  $('mediaBase').textContent = $('mediaBase').title = media.url
  $('daemon').classList.toggle('sage', daemon.running)
  if (!daemon.running) daemonInfo = null
  $('daemon').textContent = daemon.running ? 'Daemon: 在线' : 'Daemon: 离线'
  if (daemon.running && daemon.available && !daemon.pid) {
    // Query only on the transition to online, without filling the timeline on each poll.
    daemonInfo ??= api('daemon/rpc', { method: 'core.info' }).catch(() => null)
    const info = await daemonInfo
    daemon.pid = info?.result?.pid ?? info?.pid
  }
  if (daemon.running && daemon.pid) $('daemon').textContent = 'Daemon: PID ' + daemon.pid
}
action('copyMcp', () => copy(location.origin + '/mcp'))

let activeDevice
let deviceRequest
function devices() {
  if (deviceRequest) return deviceRequest
  deviceRequest = api('emulator/status').then(({ avds, emulators, physical_devices }) => {
    const avd = $('avd')
    if (avd.options.length !== avds.length || avds.some((name, i) => avd.options[i].value !== name)) {
      const previous = avd.value
      avd.replaceChildren(...avds.map(name => new Option(name, name)))
      if (!avds.length) avd.add(new Option('暂无 AVD', ''))
      if (avds.includes(previous)) avd.value = previous
    }
    avd.disabled = $('start').disabled = $('startHeadless').disabled = !avds.length
    const online = emulators.filter(item => item.serial.startsWith('emulator-'))
    $('stop').disabled = !online.some(item => item.managed_by_zb)
    $('physical').hidden = !physical_devices.length
    $('physical').textContent = '真机只读 · ' + physical_devices.length
    avd.onchange = () => {
      activeDevice = online.find(item => item.avd === avd.value) || online[0]
      const device = activeDevice
      $('deviceState').textContent = device ? '在线' : '未启动'
      $('deviceState').classList.toggle('sage', !!device)
      $('deviceName').title = $('deviceName').textContent = device
        ? [device.serial, device.abi].filter(Boolean).join(' · ') : avd.value || '暂无设备'
      $('capture').disabled = !device
      for (const button of $('deviceTheme').children) button.disabled = !device
      segment('deviceTheme', { yes: 'dark', no: 'light' }[device?.night_mode])
    }
    avd.onchange()
  }).finally(() => { deviceRequest = null })
  return deviceRequest
}

action('refreshDevice', () => Promise.all([devices(), status()]))
for (const id of ['start', 'startHeadless', 'stop']) {
  action(id, async () => {
    if (id === 'stop') {
      const { stopped } = await api('emulator/stop', {})
      toast(stopped.length ? '托管已停止' : '未找到托管设备', 'sky')
    } else {
      await api('emulator/start', { avd: $('avd').value, headless: id === 'startHeadless' })
      toast('模拟器已启动')
    }
    await devices()
  })
}
for (const button of $('deviceTheme').children) {
  action(button, async () => {
    const theme = button.dataset.value
    await api('emulator/theme', { theme, serial: activeDevice.serial })
    segment('deviceTheme', theme)
    toast('主题已切换')
  })
}

const presets = {
  'bili-risk-412': ['412', 'linen'],
  'netease-rate-limit': ['429', 'linen'],
  'audio-cdn-403-once': ['403', 'crimson'],
  'audio-slow-buffer': ['慢速', 'sky'],
  'audio-mid-abort': ['断流', 'crimson'],
  'video-parts-fail': ['500', 'crimson']
}
const presetRows = new Map()
const hitCount = rule => rule.hits + ' / ' + (rule.times ?? '∞')
const effective = rule => rule.enabled && (rule.times === null || rule.hits < rule.times)
function statusTone(code) {
  if ([412, 429].includes(code)) return 'linen'
  return code >= 400 ? 'crimson' : code >= 300 ? 'sky' : 'sage'
}
async function change(path, body, method) {
  await api('faults/' + path, body, method)
  await faults()
}
const removeRule = name => change('rules/' + encodeURIComponent(name), undefined, 'DELETE')

for (const [name, [label, tone]] of Object.entries(presets)) {
  const row = node('div', '', 'preset')
  const toggle = node('button', '', 'toggle')
  const hits = node('span', '', 'hits mono')
  toggle.append(node('i', '', 'dot'), node('span', name, 'mono'), node('span', label, 'tag push ' + tone),
    hits, node('span', '', 'switch'))
  const times = node('select')
  times.setAttribute('aria-label', name + ' 次数')
  for (const value of ['默认', '1', '2', '∞']) times.add(new Option(value, value))
  const field = node('label', '次数')
  field.append(times)
  row.append(toggle, field)
  $('presets').append(row)
  presetRows.set(name, { row, toggle, hits, times })
  action(toggle, async () => {
    if (row.classList.contains('active')) return removeRule(name)
    const args = { name }
    if (times.value !== '默认') args.times = times.value === '∞' ? null : Number(times.value)
    await change('preset', args)
  })
}

let faultRevision = 0
async function faults() {
  const revision = ++faultRevision
  const { rules, mode, dry_run_queue: queue } = await api('faults')
  if (revision !== faultRevision) return
  segment('mode', mode)
  const paused = mode === 'dry-run'
  $('ruleCount').textContent = (paused ? '暂停 · ' : '') + rules.filter(effective).length
  $('ruleCount').classList.toggle('linen', paused)
  $('clearRules').disabled = !rules.length
  for (const [name, { row, toggle, hits, times }] of presetRows) {
    const rule = rules.find(item => item.id === name)
    row.classList.toggle('active', !!rule)
    row.classList.toggle('paused', !!rule && (paused || !effective(rule)))
    toggle.setAttribute('aria-pressed', !!rule)
    toggle.title = rule ? '移除规则' : '启用规则'
    hits.textContent = rule ? hitCount(rule) + (!effective(rule) ? ' · 已停用' : '') : ''
    times.disabled = !!rule
  }
  const custom = rules.filter(rule => !presetRows.has(rule.id))
  $('custom').hidden = !custom.length
  $('rules').replaceChildren(...custom.map(rule => {
    const row = node('div', '', 'row')
    const remove = node('button', '', 'ghost danger')
    remove.append(icon('close'))
    remove.setAttribute('aria-label', '移除 ' + rule.id)
    action(remove, () => removeRule(rule.id))
    row.append(node('span', rule.name || rule.id, 'mono truncate'), node('span', hitCount(rule), 'count push'), remove)
    return row
  }))
  $('queued').textContent = '队列 ' + queue.length
  $('clearQueue').disabled = !queue.length
  $('queue').replaceChildren(...queue.map(item => {
    const row = node('div', '', 'row')
    const body = node('span', JSON.stringify(item.body), 'mono truncate')
    body.title = body.textContent
    row.append(node('span', item.status, 'tag ' + statusTone(item.status)), body)
    return row
  }))
}
for (const button of $('mode').children) {
  action(button, () => change('mode', { mode: button.dataset.value }))
}
action('clearRules', () => change('clear', {}))
action('clearQueue', () => change('dry-run', { action: 'clear' }))
action('enqueue', async () => {
  const response = { status: Number($('statusCode').value), body: parseJSON('stub') }
  await change('dry-run', { action: 'enqueue', response })
  toast('响应已入队')
})

const { preview } = initViews({ $, api, node, icon, toast, action, copy, report, parseJSON, segment,
  statusTone, faults, devices })
action('capture', async () => {
  const shot = await api('emulator/shot', { serial: activeDevice.serial, preview: true })
  const theme = $('deviceTheme').querySelector('[aria-pressed=true]')?.dataset.value
  preview({ ...shot, name: shot.serial, theme })
})

Promise.all([status(), devices(), faults()]).catch(report)
setInterval(() => {
  if (!document.hidden) Promise.all([status(), devices(), faults()]).catch(report)
}, 15000)
