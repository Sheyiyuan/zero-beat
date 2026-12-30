function highlight(output, value) {
  const json = JSON.stringify(value, null, 2)
  const tokens = /"(?:\\.|[^"\\])*"|true|false|null|-?\d+(?:\.\d+)?(?:e[+-]?\d+)?/gi
  const fragment = document.createDocumentFragment()
  let offset = 0
  for (const match of json.matchAll(tokens)) {
    const token = match[0]
    fragment.append(json.slice(offset, match.index))
    offset = match.index + token.length
    const part = document.createElement('span')
    part.className = token[0] === '"' ? (json[offset] === ':' ? 'key' : 'string')
      : /^[-\d]/.test(token) ? 'number' : 'literal'
    part.textContent = token
    fragment.append(part)
  }
  output.replaceChildren(fragment)
  output.scrollTop = 0
}

function timeline(ui, reload) {
  const { $, node, api, action, copy, segment, report, statusTone, probe } = ui
  const kinds = ['proxy.request', 'proxy.response', 'proxy.fault', 'proxy.dry_run', 'proxy.probe',
    'media.request', 'snapshot.*', 'daemon.rpc', 'fault.changed', 'flutter.shot']
  const filters = new Set()
  const records = new Map()
  let selected, pinned, stream, revision = 0
  let descending = true
  let term = ''
  let trace = ''

  function tone({ kind, payload }) {
    if (payload.truncated || payload.ok === false || payload.action === 'abort') return 'crimson'
    if (payload.status) return statusTone(payload.status)
    if (kind === 'proxy.fault' || kind === 'fault.changed') return 'linen'
    if (kind === 'proxy.request') return 'sky'
    if (kind === 'media.request' || kind === 'flutter.shot') return 'cyan'
    return 'mauve'
  }

  function summary(event) {
    const { kind, payload, summary } = event
    if (kind === 'proxy.dry_run') return '模拟响应 · HTTP ' + payload.status
    if (kind === 'fault.changed') return (payload.mode === 'dry-run' ? 'Dry-Run' : '透传') + ' · ' + payload.rules.length + ' 条规则'
    if (kind === 'snapshot.rollback') return '已回滚 · ' + payload.restored_id.slice(0, 8)
    if (kind === 'daemon.rpc' && !payload.ok) return payload.method + ' · 调用失败'
    return summary
  }

  function select(event, pin = false) {
    pinned = pin ? event.seq : null
    if (selected === event) return
    records.get(selected?.seq)?.row.setAttribute('aria-pressed', false)
    selected = event
    $('noSelection').hidden = !!event
    $('payload').hidden = $('copyEvent').disabled = !event
    $('byTrace').disabled = !event?.trace_id && !trace
    $('selectedSeq').textContent = event ? '#' + event.seq : ''
    if (event) {
      records.get(event.seq).row.setAttribute('aria-pressed', true)
      highlight($('payload'), event.payload)
    } else $('payload').replaceChildren()
  }

  function record(event) {
    const { seq, ts, kind, trace_id: traceId } = event
    const row = node('button', '', 'event')
    const time = node('time', new Date(ts).toTimeString().slice(0, 8))
    time.title = ts
    const label = summary(event)
    const content = node('span', label, 'summary truncate')
    content.title = label
    row.append(node('span', '#' + seq, 'seq mono truncate'), time, node('span', kind, 'tag truncate ' + tone(event)), content)
    if (traceId) {
      const tag = node('span', traceId.slice(0, 8), 'trace mono')
      tag.title = traceId
      row.append(tag)
    }
    row.onclick = () => select(event, true)
    return { event, row, search: (JSON.stringify(event) + label).toLowerCase() }
  }

  function matches({ event, search }) {
    const kind = event.kind.startsWith('snapshot.') ? 'snapshot.*' : event.kind
    return (!filters.size || filters.has(kind)) && (!trace || event.trace_id === trace) && search.includes(term)
  }

  function render(rebuild = false) {
    const filtered = !!(filters.size || trace || term)
    $('filter').classList.toggle('filtered', filtered)
    $('byTrace').setAttribute('aria-pressed', !!trace)
    $('eventCount').textContent = records.size
    const visible = [...records.values()].filter(matches)
    if (rebuild) {
      const rows = visible.map(item => item.row)
      $('events').replaceChildren(...(descending ? rows.reverse() : rows))
    }
    $('events').hidden = !visible.length
    $('noEvents').hidden = !!visible.length
    $('waiting').textContent = filtered ? '无匹配事件' : '等待事件'
    $('emptyAction').lastChild.textContent = filtered ? '重置筛选' : '发送探针'
    const chosen = pinned && records.get(pinned)
    if (!chosen || !matches(chosen)) select(visible.at(-1)?.event)
    if (!descending && !pinned) $('events').scrollTop = $('events').scrollHeight
  }

  function insert(event) {
    if (records.has(event.seq)) return
    const item = record(event)
    records.set(event.seq, item)
    if (records.size > 2000) {
      const oldest = records.keys().next().value
      records.get(oldest).row.remove()
      records.delete(oldest)
    }
    if (matches(item)) {
      if (descending) $('events').prepend(item.row)
      else $('events').append(item.row)
    }
  }

  for (const kind of kinds) {
    const label = node('label', '', 'mono')
    const check = node('input')
    check.type = 'checkbox'
    check.onchange = () => {
      if (check.checked) filters.add(kind)
      else filters.delete(kind)
      render(true)
    }
    label.append(check, kind)
    $('kindOptions').append(label)
  }

  function reset() {
    term = trace = $('search').value = ''
    filters.clear()
    for (const check of $('kindOptions').querySelectorAll('input')) check.checked = false
    render(true)
  }
  $('resetKinds').onclick = reset
  $('search').oninput = () => {
    term = $('search').value.trim().toLowerCase()
    trace = ''
    render(true)
  }
  $('byTrace').onclick = () => {
    const id = trace ? '' : selected.trace_id
    reset()
    trace = $('search').value = id
    render(true)
  }
  for (const button of $('order').children) {
    button.onclick = () => {
      descending = button.dataset.value === 'desc'
      segment('order', button.dataset.value)
      render(true)
    }
  }
  action('copyEvent', () => copy($('payload').textContent))
  action('quickProbe', () => probe())
  action('emptyAction', () => (filters.size || term || trace) ? reset() : probe())

  const updates = new Map()
  function schedule(refresh) {
    clearTimeout(updates.get(refresh))
    updates.set(refresh, setTimeout(() => refresh().catch(report), 140))
  }
  function connection(text, open = false) {
    $('sse').textContent = 'SSE: ' + text
    $('sse').className = open ? 'pill live sage' : 'pill linen'
  }
  function connect(cursor) {
    stream?.close()
    connection('连接中')
    stream = new EventSource('/api/timeline/stream?since_seq=' + cursor)
    stream.onopen = () => connection('已连接', true)
    stream.onerror = () => connection('重连中')
    const names = kinds.filter(kind => kind !== 'snapshot.*').concat('snapshot.created', 'snapshot.rollback')
    for (const kind of names) {
      stream.addEventListener(kind, message => {
        insert(JSON.parse(message.data))
        render()
        if (['proxy.fault', 'proxy.dry_run', 'fault.changed'].includes(kind)) schedule(ui.faults)
        if (kind === 'flutter.shot') schedule(reload.gallery)
        if (kind.startsWith('snapshot.')) schedule(reload.history)
      })
    }
  }

  async function refresh() {
    const request = ++revision
    const { events } = await api('timeline?limit=2000')
    if (request !== revision) return
    records.clear()
    $('events').replaceChildren()
    for (const event of events) insert(event)
    const current = records.get(pinned)
    if (current && matches(current)) select(current.event, true)
    render()
    connect(events.at(-1)?.seq || 0)
  }
  action('refreshEvents', refresh)
  action('clearEvents', async () => {
    await api('timeline', undefined, 'DELETE')
    reset()
    await refresh()
  })
  refresh().catch(error => {
    report(error)
    connect(0)
  })
}

function shots(ui) {
  const { $, api, node, icon, action, segment, toast, devices } = ui
  const themes = { light: '浅色', dark: '深色' }
  let theme = 'both'
  let revision = 0
  for (const button of $('shotTheme').children) {
    button.onclick = () => {
      theme = button.dataset.value
      segment('shotTheme', theme)
    }
  }
  function preview(shot) {
    const { name, filename, width, height, theme, url } = shot
    $('caption').textContent = $('full').alt = name || filename
    $('metadata').textContent = ''
    $('full').onload = async () => {
      const size = (width || $('full').naturalWidth) + ' × ' + (height || $('full').naturalHeight)
      const details = [themes[theme], size].filter(Boolean)
      $('metadata').textContent = details.join(' · ')
      let { bytes, sha256 } = shot
      try {
        if (!bytes || !sha256) {
          const data = await (await fetch(url)).arrayBuffer()
          bytes = data.byteLength
          const hash = await crypto.subtle.digest('SHA-256', data)
          sha256 = Array.from(new Uint8Array(hash), n => n.toString(16).padStart(2, '0')).join('')
        }
        details.push(bytes + ' 字节', 'SHA256 ' + sha256.slice(0, 16))
      } catch { details.push('校验失败') }
      if ($('full').getAttribute('src') === url) $('metadata').textContent = details.join(' · ')
    }
    $('full').onerror = () => { $('metadata').textContent = '图片读取失败' }
    $('full').src = url
    $('lightbox').showModal()
  }

  function frame(name, group) {
    const card = node('div', '', group.length > 1 ? 'frame pair' : 'frame')
    const row = node('div', '', 'row')
    for (const shot of group) {
      const button = node('button')
      const image = node('img')
      image.loading = 'lazy'
      image.alt = name
      image.src = shot.url
      const size = shot.width && shot.height ? shot.width + ' × ' + shot.height : ''
      button.append(image, node('span', [themes[shot.theme], size].filter(Boolean).join(' · '), 'mono'))
      button.onclick = () => preview(shot)
      row.append(button)
    }
    card.append(node('h3', name, 'mono truncate'), row)
    return card
  }

  async function gallery() {
    const request = ++revision
    const { runs } = await api('shots')
    if (request !== revision) return
    $('shotCount').textContent = runs.reduce((total, run) => total + run.shots.length, 0)
    $('runs').replaceChildren()
    if (!runs.length) {
      const empty = node('div', '暂无连拍', 'empty')
      empty.prepend(icon('images'))
      $('runs').append(empty)
    }
    for (const run of runs) {
      const section = node('section', '', 'run')
      const title = node('h3', run.run_id, 'mono')
      if (run.ok === false) title.append(node('span', '失败', 'tag crimson'))
      title.append(node('span', run.test_file || '', 'truncate muted'))
      const frames = node('div', '', 'frames')
      const groups = new Map()
      for (const item of run.shots) {
        const name = item.name || item.filename
        if (!groups.has(name)) groups.set(name, [])
        groups.get(name).push(item)
      }
      for (const [name, items] of groups) {
        const light = items.find(shot => shot.theme === 'light')
        const dark = items.find(shot => shot.theme === 'dark')
        if (light && dark) frames.append(frame(name, [light, dark]))
        for (const item of items) {
          if (light && dark && (item === light || item === dark)) continue
          frames.append(frame(name, [item]))
        }
      }
      if (!run.shots.length) frames.append(node('span', '未捕获画面', 'muted'))
      section.append(title, frames)
      $('runs').append(section)
    }
  }
  action('refreshShots', gallery)
  action('shotForm', async () => {
    const args = { test_file: $('testFile').value.trim(), theme, headless: $('headless').checked }
    if ($('avd').value) args.avd = $('avd').value
    const result = await api('flutter-shot', args)
    await Promise.all([gallery(), devices()])
    toast(result.ok ? '连拍完成 · ' + result.shots.length + ' 张' : '连拍失败，请检查测试日志', result.ok ? 'sage' : 'crimson')
  })
  return { gallery, preview }
}

function media(ui) {
  const { $, node, icon, api, action, segment, probe } = ui
  let current, format = 'lrc'
  let revision = 0
  async function lyrics(track) {
    const request = ++revision
    current = track
    $('lyricTitle').textContent = track.id
    $('lyrics').textContent = '读取中'
    for (const row of $('tracks').children) {
      const selected = row.dataset.id === track.id
      row.classList.toggle('current', selected)
      row.querySelector('button').setAttribute('aria-pressed', selected)
    }
    try {
      const response = await fetch('/api/media' + track[format + '_url'])
      if (!response.ok) throw new Error()
      const text = await response.text()
      if (request === revision) $('lyrics').textContent = text
    } catch {
      if (request === revision) $('lyrics').textContent = '歌词读取失败'
    }
  }
  for (const button of $('format').children) {
    button.onclick = () => {
      format = button.dataset.value
      segment('format', format)
      if (current) lyrics(current)
    }
  }
  async function manifest() {
    const { tracks } = await api('media/manifest')
    $('trackCount').textContent = tracks.length
    $('tracks').replaceChildren(...tracks.map(track => {
      const row = node('div', '', 'track')
      row.dataset.id = track.id
      const cover = node('img')
      cover.src = '/api/media' + track.cover_url
      cover.alt = ''
      const details = node('div', '', 'grow')
      const duration = new Date(track.duration_ms).toISOString().slice(14, 19)
      details.append(node('h3', track.title), node('div', track.artist + ' · ' + duration, 'mono'), node('div', track.id, 'mono'))
      const audio = node('audio')
      audio.controls = true
      audio.preload = 'none'
      audio.src = '/api/media' + track.audio_url
      const controls = node('div', '', 'row')
      const view = node('button', '歌词')
      view.prepend(icon('lyrics'))
      view.onclick = () => lyrics(track)
      const test = node('button', '代理演练')
      test.prepend(icon('send'))
      action(test, () => probe(track.audio_url))
      controls.append(view, test)
      row.append(cover, details, audio, controls)
      return row
    }))
    if (tracks.length) await lyrics(tracks.find(track => track.id === current?.id) || tracks[0])
  }
  action('reloadMedia', manifest)
  return manifest
}

function snapshots(ui) {
  const { $, node, icon, api, action, toast } = ui
  let target
  let revision = 0
  async function history() {
    const request = ++revision
    const { snapshots } = await api('snapshots?limit=2000')
    if (request !== revision) return
    $('snapshotCount').textContent = snapshots.length
    if (!snapshots.length) {
      const empty = node('div', '暂无快照', 'empty')
      empty.prepend(icon('history'))
      $('history').replaceChildren(empty)
      return
    }
    const heading = node('div', '', 'snapshot heading')
    for (const label of ['快照 ID', '创建时间', '备注', '操作']) heading.append(node('span', label))
    $('history').replaceChildren(heading, ...snapshots.map(snapshot => {
      const row = node('div', '', 'snapshot')
      const reason = node('div', '', 'row')
      if (snapshot.reason.startsWith('pre-rollback')) reason.append(node('span', '自动备份', 'tag linen'))
      reason.append(node('span', snapshot.reason, 'truncate'))
      reason.title = snapshot.reason
      const rollback = node('button', '回滚', 'ghost danger')
      rollback.prepend(icon('history'))
      rollback.onclick = () => {
        target = snapshot
        $('rollbackId').textContent = target.short_id
        $('confirm').showModal()
      }
      const date = new Date(snapshot.created_at).toLocaleString('sv-SE')
      row.append(node('span', snapshot.short_id, 'tag mauve'), node('time', date), reason, rollback)
      return row
    }))
  }
  action('refreshSnapshots', history)
  action('snapshotForm', async () => {
    const reason = $('reason').value.trim() || '手动快照'
    const result = await api('snapshots', { reason })
    $('reason').value = ''
    toast('快照已创建 · ' + result.short_id)
    await history()
  })
  action('rollback', async () => {
    const id = target.id
    $('confirm').close()
    const result = await api('snapshots/rollback', { snapshot_id: id })
    toast('回滚完成 · 备份 ' + result.pre_rollback_id.slice(0, 8))
    await history()
  })
  return history
}

function rpc(ui) {
  const { $, node, api, action, copy, parseJSON, segment } = ui
  const methods = ['core.info', 'player.state', 'player.queue', 'library.playlists', 'history.recent',
    'history.stats', 'settings.get']
  for (const method of methods) {
    const button = node('button', method)
    button.dataset.value = method
    button.onclick = () => {
      $('method').value = method
      segment('methods', method)
    }
    $('methods').append(button)
  }
  segment('methods', $('method').value)
  $('method').oninput = () => segment('methods', $('method').value)
  action('copyRPC', () => copy($('output').textContent))
  action('rpcForm', async () => {
    const params = parseJSON('params')
    if (!params || typeof params !== 'object' || Array.isArray(params)) throw new Error('参数须为 JSON 对象')
    const args = { method: $('method').value.trim(), params, isolated: $('isolated').checked }
    const start = performance.now()
    try {
      highlight($('output'), await api('daemon/rpc', args))
    } catch (error) {
      highlight($('output'), { error: error.message })
      throw error
    } finally {
      $('latency').textContent = (performance.now() - start).toFixed(1) + ' ms'
      $('latency').hidden = $('copyRPC').disabled = false
    }
  })
}

export function initViews(ui) {
  const { api, toast, report, statusTone } = ui
  for (const dialog of document.querySelectorAll('dialog')) {
    dialog.querySelector('.close').onclick = () => dialog.close()
    dialog.onclick = event => {
      if (event.target !== dialog) return
      const rect = dialog.getBoundingClientRect()
      if (event.clientX < rect.left || event.clientX > rect.right ||
          event.clientY < rect.top || event.clientY > rect.bottom) dialog.close()
    }
  }
  ui.probe = async path => {
    const result = await api('proxy/probe', {
      route: 'media', path: path || '/audio/sample-short.wav', method: 'GET',
      headers: { Range: path ? 'bytes=0-1023' : 'bytes=0-32767' }
    })
    const range = new Headers(result.headers).get('Content-Range')
    const message = ['HTTP ' + result.status, range, result.duration_ms + ' ms', result.truncated && '传输中断']
    toast(message.filter(Boolean).join(' · '), result.truncated ? 'crimson' : statusTone(result.status))
    await ui.faults()
  }
  const { gallery, preview } = shots(ui)
  const history = snapshots(ui)
  const manifest = media(ui)
  rpc(ui)
  timeline(ui, { gallery, history })
  Promise.all([gallery(), history(), manifest()]).catch(report)
  return { preview }
}
