/* Cloud Harness capability center rendered in the DeepSeek Harness desktop shell. */
(() => {
  const remote = window.__CLOUD_HARNESS_REMOTE__
  if (remote === undefined) return

  const state = {
    open: false,
    tab: 'overview',
    loading: false,
    notice: '',
    error: '',
    data: {},
    selectedRun: '',
    selectedChange: null,
    compactionId: '',
    browser: { sessionId: '', source: null, frame: null, token: '', heartbeat: 0 },
    skillEdit: null,
    catalog: null,
  }

  const tabs = [
    ['overview', 'Overview'],
    ['runs', 'Runs'],
    ['workspace', 'Workspace'],
    ['automation', 'Automation'],
    ['memory', 'Memory'],
    ['settings', 'Settings'],
  ]

  const bytesToBase64 = (bytes) => {
    let binary = ''
    for (let offset = 0; offset < bytes.length; offset += 32768) binary += String.fromCharCode(...bytes.subarray(offset, offset + 32768))
    return btoa(binary)
  }
  const esc = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]))
  const json = (value) => esc(JSON.stringify(value, null, 2))
  const api = (path, options = {}) => remote.cloud(path, options)
  const commandsChanged = () => remote.push('$events', { type: 'emit', event: 'commands/change', args: [] })
  const session = () => remote.sessions.get(sessionId())
  const sessionId = () => {
    if (remote.activeSessionId !== undefined && remote.sessions.has(remote.activeSessionId)) return remote.activeSessionId
    const items = [...remote.sessions.values()].filter((item) => !item.archived_at).sort((a, b) => String(b.updated_at ?? '').localeCompare(String(a.updated_at ?? '')))
    return items[0]?.id ?? ''
  }
  const short = (id) => String(id ?? '').replace(/^(ses|run|inv|cmpjob|memjob|mem)_/, '').slice(0, 10)
  const time = (value) => {
    if (!value) return '—'
    const date = new Date(value)
    return Number.isNaN(date.valueOf()) ? String(value) : date.toLocaleString()
  }
  const fmtTime = (seconds) => seconds ? new Date(seconds * 1000).toLocaleString() : '—'

  function injectStyle() {
    if (document.getElementById('cloud-panel-style')) return
    const style = document.createElement('style')
    style.id = 'cloud-panel-style'
    style.textContent = `
      .chp-launch{position:fixed;left:12px;bottom:12px;z-index:70;width:40px;height:40px;border:1px solid rgb(0 0 0/10%);border-radius:13px;background:#111114;box-shadow:0 10px 28px rgb(0 0 0/18%);display:flex;align-items:center;justify-content:center;cursor:pointer;padding:0}
      .chp-launch img{width:25px;height:25px;display:block}
      .chp-panel[hidden]{display:none}
      .chp-panel{position:fixed;left:204px;top:12px;bottom:12px;width:min(1120px,calc(100vw - 224px));z-index:60;display:flex;overflow:hidden;border:1px solid rgb(0 0 0/9%);border-radius:18px;background:#f7f7f8;color:#17171a;box-shadow:0 22px 70px rgb(0 0 0/20%);font:13px/1.45 -apple-system,BlinkMacSystemFont,"SF Pro Text","Helvetica Neue",Arial,sans-serif}
      .chp-nav{width:142px;flex:none;border-right:1px solid rgb(0 0 0/7%);background:#f1f1f3;padding:12px 8px;display:flex;flex-direction:column;gap:2px}
      .chp-brand{display:flex;align-items:center;gap:8px;margin:0 6px 12px;font-weight:650;font-size:13px}
      .chp-brand img{width:22px;height:22px;border-radius:6px}
      .chp-nav button{border:0;border-radius:9px;background:transparent;color:#424247;text-align:left;padding:8px 10px;font:inherit;cursor:pointer}
      .chp-nav button:hover{background:rgb(0 0 0/5%)}
      .chp-nav button.active{background:#fff;color:#111114;font-weight:620;box-shadow:0 1px 4px rgb(0 0 0/8%)}
      .chp-main{min-width:0;flex:1;display:flex;flex-direction:column}
      .chp-head{height:54px;flex:none;display:flex;align-items:center;gap:10px;border-bottom:1px solid rgb(0 0 0/7%);padding:0 16px;background:#fff}
      .chp-title{min-width:0;flex:1}
      .chp-title strong{display:block;font-size:14px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
      .chp-title span{display:block;color:#77777d;font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
      .chp-body{flex:1;overflow:auto;padding:14px 16px 24px}
      .chp-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(270px,1fr));gap:12px}
      .chp-card{background:#fff;border:1px solid rgb(0 0 0/8%);border-radius:14px;padding:13px;margin-bottom:12px;box-shadow:0 1px 2px rgb(0 0 0/3%)}
      .chp-card h3{margin:0 0 10px;font-size:13px;line-height:18px;font-weight:650}
      .chp-card h4{margin:12px 0 6px;font-size:12px;color:#57575d}
      .chp-row{display:flex;align-items:center;gap:8px;margin:6px 0;min-width:0}
      .chp-row.wrap{flex-wrap:wrap}
      .chp-row label{width:108px;flex:none;color:#66666c}
      .chp-grow{flex:1;min-width:0}
      .chp-muted{color:#77777d}.chp-small{font-size:11px}.chp-mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
      .chp-button{border:1px solid rgb(0 0 0/12%);border-radius:8px;background:#fff;color:#1d1d21;padding:5px 10px;font:inherit;cursor:pointer;white-space:nowrap}
      .chp-button:hover{background:#f4f4f6}.chp-button.primary{background:#111114;border-color:#111114;color:#fff}.chp-button.primary:hover{background:#2a2a2e}.chp-button.danger{color:#b42318;border-color:#f0c7c2}.chp-button:disabled{opacity:.45;cursor:default}
      .chp-input,.chp-select,.chp-textarea{box-sizing:border-box;border:1px solid rgb(0 0 0/13%);border-radius:8px;background:#fff;color:#17171a;padding:6px 8px;font:inherit;min-width:0}
      .chp-input{width:100%}.chp-textarea{width:100%;min-height:66px;resize:vertical}.chp-select{max-width:100%}
      .chp-table{width:100%;border-collapse:collapse;font-size:12px}.chp-table th{text-align:left;color:#727278;font-weight:550;padding:5px 7px;border-bottom:1px solid rgb(0 0 0/8%)}.chp-table td{padding:6px 7px;border-bottom:1px solid rgb(0 0 0/5%);vertical-align:top}.chp-table tr:last-child td{border-bottom:0}.chp-table tr.clickable{cursor:pointer}.chp-table tr.clickable:hover{background:#f7f7f9}.chp-table tr.selected{background:#eef3ff}
      .chp-pill{display:inline-flex;align-items:center;border-radius:999px;padding:1px 7px;background:#f0f0f2;color:#55555b;font-size:11px;white-space:nowrap}.chp-pill.ok{background:#e9f7ee;color:#177245}.chp-pill.warn{background:#fff4d8;color:#8a5a00}.chp-pill.bad{background:#feeceb;color:#b42318}.chp-pill.blue{background:#eaf0ff;color:#3457c8}
      .chp-pre{max-height:300px;overflow:auto;margin:8px 0 0;padding:9px;border-radius:9px;background:#f6f6f7;border:1px solid rgb(0 0 0/6%);font:11px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap;word-break:break-word}
      .chp-empty{padding:22px;text-align:center;color:#77777d}
      .chp-error{margin:10px 0;padding:8px 10px;border-radius:9px;background:#fff0ee;color:#9f2d20;border:1px solid #f2c9c3}.chp-note{margin:10px 0;padding:8px 10px;border-radius:9px;background:#eef8f1;color:#216b3d;border:1px solid #c6e8d0}
      .chp-browser{position:relative;overflow:hidden;border-radius:10px;border:1px solid rgb(0 0 0/10%);background:#111}.chp-browser img{display:block;width:100%;min-height:220px;cursor:crosshair}.chp-browser .chp-empty{color:#aaa}
      .chp-kv{display:grid;grid-template-columns:120px 1fr;gap:5px 10px;font-size:12px}.chp-kv dt{color:#737379}.chp-kv dd{margin:0;min-width:0;overflow-wrap:anywhere}
      @media (max-width:900px){.chp-panel{left:54px;width:calc(100vw - 66px)}.chp-nav{width:112px}}
    `
    document.head.append(style)
  }

  function ensureDom() {
    injectStyle()
    if (!document.getElementById('cloud-panel-launch')) {
      const button = document.createElement('button')
      button.id = 'cloud-panel-launch'
      button.className = 'chp-launch'
      button.type = 'button'
      button.title = 'Cloud Harness capabilities'
      button.innerHTML = '<img alt="Cloud Harness" src="/cloud-harness-logo.svg">'
      button.addEventListener('click', () => toggle())
      document.body.append(button)
    }
    if (!document.getElementById('cloud-panel')) {
      const panel = document.createElement('section')
      panel.id = 'cloud-panel'
      panel.className = 'chp-panel'
      panel.hidden = true
      panel.addEventListener('click', (event) => void handleClick(event))
      document.body.append(panel)
    }
  }

  function toggle(force) {
    state.open = force ?? !state.open
    document.getElementById('cloud-panel').hidden = !state.open
    if (state.open) void load()
    else stopBrowser()
  }

  function notice(message) {
    state.notice = message
    state.error = ''
  }

  function fail(error) {
    state.error = error?.remote?.message ?? error?.message ?? String(error)
    state.notice = ''
  }

  async function load() {
    if (!state.open) return
    const id = sessionId()
    state.loading = true
    state.error = ''
    render()
    try {
      if (id === '') throw new Error('No Cloud Harness session is selected.')
      if (state.tab === 'overview') {
        const [settings, goal, stats, usage, doctor, models, approvals] = await Promise.all([
          api(`/v1/sessions/${id}/settings`),
          api(`/v1/sessions/${id}/goal`).catch(() => null),
          api('/v1/stats').catch(() => null),
          api('/v1/usage').catch(() => null),
          api('/v1/doctor').catch(() => null),
          api('/v1/models').catch(() => []),
          api('/v1/approvals').catch(() => []),
        ])
        let compaction = null
        if (state.compactionId !== '') compaction = await api(`/v1/compactions/${state.compactionId}`).catch(() => null)
        const goalRuns = goal && goal.status !== 'cleared' ? await api(`/v1/sessions/${id}/goal/runs`).catch(() => []) : []
        state.data = { settings, goal, goalRuns, stats, usage, doctor, models, approvals, compaction }
      } else if (state.tab === 'runs') {
        const runs = await api(`/v1/sessions/${id}/runs`)
        state.selectedRun = runs.some((run) => run.id === state.selectedRun) ? state.selectedRun : runs.at(-1)?.id ?? ''
        let detail = null, trace = null, recall = null, changes = null, rewind = null
        if (state.selectedRun !== '') {
          ;[detail, trace, recall, changes] = await Promise.all([
            api(`/v1/runs/${state.selectedRun}`).catch(() => null),
            api(`/v1/runs/${state.selectedRun}/trace`).catch(() => null),
            api(`/v1/runs/${state.selectedRun}/memory-recall`).catch(() => []),
            api(`/v1/runs/${state.selectedRun}/changes`).catch(() => null),
          ])
          rewind = await api(`/v1/sessions/${id}/rewind?run_id=${encodeURIComponent(state.selectedRun)}`).catch(() => null)
        }
        state.data = { runs, detail, trace, recall, changes, rewind }
      } else if (state.tab === 'workspace') {
        const [worktree, worktreeDiff, ports, browser] = await Promise.all([
          api(`/v1/sessions/${id}/worktree`).catch(() => null),
          api(`/v1/sessions/${id}/worktree/diff`).catch(() => null),
          api(`/v1/preview/ports?session_id=${encodeURIComponent(id)}`).catch(() => null),
          api(`/v1/sessions/${id}/browser`).catch(() => null),
        ])
        state.data = { worktree, worktreeDiff, ports, browser }
        ensureBrowser(id, browser)
      } else if (state.tab === 'automation') {
        const [schedules, inbox, followups, skills, github] = await Promise.all([
          api('/v1/tasks/schedules').catch(() => []),
          api('/v1/tasks/inbox').catch(() => []),
          api(`/v1/sessions/${id}/follow-ups`).catch(() => []),
          api('/v1/skills').catch(() => []),
          api('/v1/tasks/github/work').catch(() => null),
        ])
        state.data = { ...state.data, schedules, inbox, followups, skills, github }
      } else if (state.tab === 'memory') {
        const [memories, jobs] = await Promise.all([
          api('/v1/project-memories?scope=all&include_archived=true').catch(() => []),
          api('/v1/project-memories/jobs?scope=all').catch(() => []),
        ])
        state.data = { memories, jobs }
      } else if (state.tab === 'settings') {
        const [providers, roles, skills, skillDefinitions, mcp, mcpManagement, doctor] = await Promise.all([
          api('/v1/providers').catch(() => []),
          api('/v1/settings/model-roles').catch(() => null),
          api('/v1/skills').catch(() => []),
          api('/v1/skill-definitions').catch(() => null),
          api('/v1/mcp/servers').catch(() => []),
          api('/v1/mcp/management').catch(() => null),
          api('/v1/doctor').catch(() => null),
        ])
        state.data = { providers, roles, skills, skillDefinitions, mcp, mcpManagement, doctor }
      }
    } catch (error) {
      fail(error)
    } finally {
      state.loading = false
      render()
    }
  }

  function render() {
    ensureDom()
    const panel = document.getElementById('cloud-panel')
    if (!state.open) return
    const item = session()
    panel.innerHTML = `
      <nav class="chp-nav">
        <div class="chp-brand"><img src="/cloud-harness-logo.svg" alt="">Cloud</div>
        ${tabs.map(([id, label]) => `<button type="button" class="${state.tab === id ? 'active' : ''}" data-action="tab" data-tab="${id}">${label}</button>`).join('')}
      </nav>
      <main class="chp-main">
        <header class="chp-head">
          <div class="chp-title"><strong>${esc(item?.title || 'Cloud Harness capabilities')}</strong><span>${esc(item?.workspace ?? '')}</span><span class="chp-row" style="margin-top:4px">${item?.archived_at ? '<button class="chp-button" type="button" data-action="session-unarchive">Unarchive</button>' : '<button class="chp-button" type="button" data-action="session-archive">Archive</button>'}<button class="chp-button danger" type="button" data-action="session-delete">Delete</button></span></div>
          ${state.loading ? '<span class="chp-pill blue">Loading</span>' : ''}
          <button class="chp-button" type="button" data-action="reload">Refresh</button>
          <button class="chp-button" type="button" data-action="close">Close</button>
        </header>
        <div class="chp-body">
          ${state.error ? `<div class="chp-error">${esc(state.error)}</div>` : ''}
          ${state.notice ? `<div class="chp-note">${esc(state.notice)}</div>` : ''}
          ${renderTab()}
        </div>
      </main>
    `
    updateBrowserFrame()
  }

  function renderTab() {
    if (sessionId() === '') return '<div class="chp-empty">Select or create a session first.</div>'
    switch (state.tab) {
      case 'runs': return renderRuns()
      case 'workspace': return renderWorkspace()
      case 'automation': return renderAutomation()
      case 'memory': return renderMemory()
      case 'settings': return renderSettings()
      default: return renderOverview()
    }
  }

  function renderOverview() {
    const { settings, goal, goalRuns, stats, usage, doctor, models, approvals, compaction } = state.data
    if (!settings) return '<div class="chp-empty">Loading session settings…</div>'
    return `<div class="chp-grid">
      <section class="chp-card"><h3>Session</h3>
        <div class="chp-row"><label>Model</label><select id="chp-model" class="chp-select chp-grow">${(models ?? []).map((m) => `<option value="${esc(m.id)}" ${settings.model_id === m.id ? 'selected' : ''}>${esc(m.name || m.id)}</option>`).join('')}</select></div>
        <div class="chp-row"><label>Approval</label><select id="chp-approval" class="chp-select chp-grow">${['ask', 'safe', 'workspace-write', 'full-auto'].map((v) => `<option ${settings.approval_mode === v ? 'selected' : ''}>${v}</option>`).join('')}</select></div>
        <div class="chp-row"><label>Thinking</label><select id="chp-effort" class="chp-select chp-grow">${['default', 'off', 'low', 'medium', 'high'].map((v) => `<option ${settings.reasoning_effort === v ? 'selected' : ''}>${v}</option>`).join('')}</select></div>
        <div class="chp-row"><label>Work mode</label><select id="chp-workmode" class="chp-select chp-grow"><option value="normal" ${settings.work_mode !== 'plan' ? 'selected' : ''}>normal</option><option value="plan" ${settings.work_mode === 'plan' ? 'selected' : ''}>plan</option></select></div>
        <div class="chp-row"><button class="chp-button primary" data-action="save-settings">Save session settings</button></div>
        <h4>Compaction</h4>
        <div class="chp-row wrap"><button class="chp-button" data-action="compact">Compact conversation</button>${compaction ? `<span class="chp-pill ${compaction.status === 'done' ? 'ok' : compaction.status === 'failed' ? 'bad' : 'blue'}">${esc(compaction.status)}</span><span class="chp-small chp-muted">${esc(compaction.id)}</span>` : ''}</div>
        ${compaction?.last_error ? `<div class="chp-error">${esc(compaction.last_error)}</div>` : ''}${compaction?.status === 'failed' ? `<button class="chp-button" data-action="compact-retry" data-id="${esc(compaction.id)}">Retry compaction</button>` : ''}
      </section>
      <section class="chp-card"><h3>Goal</h3>${renderGoal(goal)}</section>
      <section class="chp-card"><h3>Usage</h3>${stats ? `<dl class="chp-kv">
        <dt>Sessions</dt><dd>${stats.sessions ?? 0}</dd><dt>Runs</dt><dd>${stats.runs ?? 0}</dd><dt>Active</dt><dd>${stats.active_runs ?? 0}</dd><dt>Failed</dt><dd>${stats.failed_runs ?? 0}</dd>
        <dt>Input tokens</dt><dd>${stats.usage?.input_tokens ?? 0}</dd><dt>Output tokens</dt><dd>${stats.usage?.output_tokens ?? 0}</dd><dt>Cost</dt><dd>${stats.usage?.cost == null ? '—' : `$${Number(stats.usage.cost).toFixed(4)}`}</dd>
      </dl>` : '<div class="chp-empty">Usage statistics unavailable.</div>'}</section>
      <section class="chp-card"><h3>Usage detail</h3>${usage ? `<pre class="chp-pre">${json(usage)}</pre>` : '<div class="chp-empty">Usage detail unavailable.</div>'}</section>
      <section class="chp-card"><h3>Human queue</h3>${(approvals ?? []).map((item) => `<div class="chp-card" style="box-shadow:none;padding:9px"><div class="chp-row wrap"><span class="chp-pill warn">${esc(item.wait_reason)}</span><span class="chp-grow">${esc(item.summary)}</span><button class="chp-button" data-action="select-run" data-run="${esc(item.run_id)}">Open run</button></div><div class="chp-small chp-muted">waiting ${item.waiting_seconds ?? 0}s · session ${esc(short(item.session_id))}</div></div>`).join('') || '<div class="chp-empty">No pending approvals or questions.</div>'}</section>
      <section class="chp-card"><h3>Doctor</h3>${renderDoctor(doctor)}</section>
    </div>`
  }

  function renderGoal(goal) {
    const open = goal && goal.status !== 'cleared'
    return `${open ? `<dl class="chp-kv">
      <dt>Status</dt><dd><span class="chp-pill ${goal.status === 'active' ? 'ok' : goal.status === 'complete' ? 'blue' : 'warn'}">${esc(goal.status)}</span></dd>
      <dt>Objective</dt><dd>${esc(goal.objective)}</dd><dt>Success</dt><dd>${esc(goal.success_criteria || '—')}</dd>
      <dt>Turns</dt><dd>${goal.turns_used ?? 0} / ${goal.max_turns ?? '—'}</dd><dt>Seconds</dt><dd>${goal.seconds_used ?? 0} / ${goal.max_seconds ?? '—'}</dd><dt>Tokens</dt><dd>${goal.tokens_used ?? 0} / ${goal.max_tokens ?? '—'}</dd>
    </dl><div class="chp-row wrap">
      <button class="chp-button" data-action="goal-pause">Pause</button><button class="chp-button" data-action="goal-resume">Resume</button><button class="chp-button danger" data-action="goal-clear">Clear</button>
    </div><h4>Goal runs</h4>${(state.data.goalRuns ?? []).length ? `<table class="chp-table"><tbody>${state.data.goalRuns.map((run) => `<tr><td class="chp-mono">${esc(short(run.id ?? run.run_id))}</td><td>${esc(run.status)}</td><td>${time(run.created_at)}</td></tr>`).join('')}</tbody></table>` : '<div class="chp-empty">No goal-linked runs.</div>'}` : '<div class="chp-empty">No active goal.</div>'}
    <h4>${open ? 'Edit goal' : 'Start goal'}</h4>
    <textarea id="chp-goal-objective" class="chp-textarea" placeholder="Objective">${esc(open ? goal.objective : '')}</textarea>
    <div class="chp-row"><label>Success criteria</label><input id="chp-goal-success" class="chp-input" value="${esc(open ? goal.success_criteria ?? '' : '')}"></div>
    <div class="chp-row"><label>Limits</label><input id="chp-goal-turns" class="chp-input" style="width:58px;flex:none" type="number" min="1" value="${esc(open ? goal.max_turns ?? 20 : 20)}" title="Turns"><input id="chp-goal-seconds" class="chp-input" style="width:76px;flex:none" type="number" min="60" value="${esc(open ? goal.max_seconds ?? 7200 : 7200)}" title="Seconds"><input id="chp-goal-tokens" class="chp-input" style="width:96px;flex:none" type="number" min="10000" value="${esc(open ? goal.max_tokens ?? 2000000 : 2000000)}" title="Tokens"></div>
    <button class="chp-button primary" data-action="goal-save">${open ? 'Save goal' : 'Start goal'}</button>`
  }

  function renderDoctor(doctor) {
    if (!doctor) return '<div class="chp-empty">Doctor unavailable.</div>'
    const checks = doctor.checks ?? doctor.items ?? []
    return checks.map((check) => `<div class="chp-row"><span class="chp-pill ${check.status === 'ok' ? 'ok' : check.status === 'warn' ? 'warn' : 'bad'}">${esc(check.status)}</span><span class="chp-grow"><strong>${esc(check.name)}</strong><br><span class="chp-muted chp-small">${esc(check.detail)}</span></span></div>`).join('') || '<div class="chp-empty">No checks returned.</div>'
  }

  function renderRuns() {
    const { runs, detail, trace, recall, changes, rewind } = state.data
    if (!runs) return '<div class="chp-empty">Loading runs…</div>'
    return `<div class="chp-grid" style="grid-template-columns:minmax(230px,.75fr) minmax(360px,1.5fr)">
      <section class="chp-card"><h3>Runs</h3><table class="chp-table"><tbody>${runs.map((run) => `<tr class="clickable ${run.id === state.selectedRun ? 'selected' : ''}" data-action="select-run" data-run="${esc(run.id)}"><td><span class="chp-pill ${run.status === 'COMPLETED' ? 'ok' : run.status === 'FAILED' ? 'bad' : run.status === 'WAITING' ? 'warn' : 'blue'}">${esc(run.status)}</span></td><td class="chp-mono">${esc(short(run.id))}</td><td>${esc(run.final_answer || run.error || '').slice(0, 80)}</td></tr>`).join('') || '<tr><td>No runs yet.</td></tr>'}</tbody></table></section>
      <section class="chp-card"><h3>Run detail</h3>${detail ? renderRunDetail(detail, trace, recall, changes, rewind) : '<div class="chp-empty">Select a run.</div>'}</section>
    </div>`
  }

  function renderRunDetail(run, trace, recall, changes, rewind) {
    const steps = trace?.run?.steps ?? []
    const children = trace?.run?.children ?? []
    return `<dl class="chp-kv"><dt>ID</dt><dd class="chp-mono">${esc(run.id)}</dd><dt>Status</dt><dd>${esc(run.status)} ${esc(run.wait_reason ?? '')}</dd><dt>Mode</dt><dd>${run.plan_mode ? 'read-only plan' : 'normal'}${run.plan_source_run_id ? ` · implements ${esc(short(run.plan_source_run_id))}` : ''}</dd><dt>Model</dt><dd>${esc(run.model_id ?? run.model ?? '—')}</dd><dt>Budget</dt><dd>model ${run.budget?.used_model_calls ?? 0}/${run.budget?.max_model_calls ?? 0}, tools ${run.budget?.used_tool_calls ?? 0}/${run.budget?.max_tool_calls ?? 0}, tokens ${(run.budget?.used_input_tokens ?? 0) + (run.budget?.used_output_tokens ?? 0)}</dd></dl>
    ${run.plan_mode && run.status === 'COMPLETED' ? `<div class="chp-row"><button class="chp-button primary" data-action="implement-plan" data-run="${esc(run.id)}">Implement this plan</button><span class="chp-small chp-muted">Starts a normal run and exits plan mode.</span></div>` : ''}
    <div class="chp-row wrap"><button class="chp-button danger" data-action="cancel-run" data-run="${esc(run.id)}">Cancel</button><input id="chp-extra-model" class="chp-input" style="max-width:110px" type="number" placeholder="model calls"><input id="chp-extra-tokens" class="chp-input" style="max-width:110px" type="number" placeholder="tokens"><input id="chp-extra-cost" class="chp-input" style="max-width:90px" type="number" step="0.01" placeholder="cost"><input id="chp-extra-seconds" class="chp-input" style="max-width:90px" type="number" placeholder="seconds"><button class="chp-button" data-action="extend-budget" data-run="${esc(run.id)}">Extend budget</button></div>
    <h4>Rewind</h4>${rewind ? `<div class="chp-small chp-muted">Deletes ${rewind.truncated_runs ?? 0} runs / ${rewind.truncated_turns ?? 0} turns; ${rewind.changed_files_total ?? 0} files differ.</div><div class="chp-row"><button class="chp-button" data-action="rewind" data-mode="chat" data-run="${esc(run.id)}">Rewind chat</button><button class="chp-button danger" data-action="rewind" data-mode="all" data-run="${esc(run.id)}">Rewind chat + files</button></div>` : '<div class="chp-small chp-muted">No rewind preview.</div>'}
    <h4>Execution</h4>${steps.map((step) => `<div class="chp-card" style="box-shadow:none;margin-bottom:8px"><div class="chp-small chp-muted chp-mono">${esc(step.id)}</div>${(step.batches ?? []).flatMap((batch) => batch.calls ?? []).map((call) => `<div class="chp-row wrap"><span class="chp-pill ${call.status === 'SUCCEEDED' ? 'ok' : call.status === 'FAILED' ? 'bad' : 'blue'}">${esc(call.status)}</span><strong>${esc(call.name)}</strong><span class="chp-small chp-muted chp-mono">${esc(short(call.id))}</span></div><pre class="chp-pre">${json({ arguments: call.arguments, result: call.result })}</pre>${(call.result?.data?.image_artifacts ?? []).map((image) => `<div class="chp-row"><span class="chp-pill blue">image ${esc(image.width)}×${esc(image.height)}</span><a class="chp-mono chp-small" target="_blank" href="/cloud/v1/runs/${encodeURIComponent(run.id)}/tool-images/${encodeURIComponent(image.id)}">Open tool image ${esc(short(image.id))}</a></div>`).join('')}`).join('')}</div>`).join('') || '<div class="chp-empty">No tool steps.</div>'}
    ${children.length ? `<h4>Child runs</h4>${children.map((child) => `<div class="chp-row"><span class="chp-pill blue">${esc(child.status)}</span><button class="chp-button" data-action="select-run" data-run="${esc(child.id)}">${esc(short(child.id))}</button><span class="chp-small chp-muted">parent invocation ${esc(short(child.parent_invocation_id))}</span></div>`).join('')}` : ''}
    <h4>File changes</h4>${renderChanges(changes)}
    <div class="chp-row"><button class="chp-button" data-action="raw-events" data-run="${esc(run.id)}">Load raw events</button></div>${state.rawEvents ? `<pre class="chp-pre">${json(state.rawEvents)}</pre>` : ''}
    <h4>Memory recall</h4>${(recall ?? []).length ? `<table class="chp-table"><tbody>${recall.map((item) => `<tr><td>${esc(item.id)}</td><td>${esc(item.scope)}</td><td>${esc(item.reason)}</td><td>${esc(item.score)}</td></tr>`).join('')}</tbody></table>` : '<div class="chp-empty">No memories recalled.</div>'}`
  }

  function renderChanges(changes) {
    if (!changes) return '<div class="chp-empty">No change data.</div>'
    const rows = (changes.batches ?? []).flatMap((batch) => (batch.files ?? []).map((file) => ({ ...file, before: batch.before, after: batch.after, batch: batch.number })))
    return `${rows.length ? `<table class="chp-table"><thead><tr><th>File</th><th>Status</th><th></th></tr></thead><tbody>${rows.map((row) => `<tr><td class="chp-mono">${esc(row.path)}</td><td>${esc(row.status)}</td><td><button class="chp-button" data-action="diff" data-before="${esc(row.before)}" data-after="${esc(row.after)}" data-path="${esc(row.path)}">Diff</button> <button class="chp-button danger" data-action="restore-file" data-before="${esc(row.before)}" data-after="${esc(row.after)}" data-path="${esc(row.path)}">Restore</button></td></tr>`).join('')}</tbody></table>` : '<div class="chp-empty">No reviewable file changes.</div>'}${state.selectedChange?.diff ? `<pre class="chp-pre">${esc(state.selectedChange.diff)}</pre>` : ''}`
  }

  function renderWorkspace() {
    const { worktree, worktreeDiff, ports, browser } = state.data
    return `<div class="chp-grid">
      <section class="chp-card"><h3>Controlled browser</h3>${renderBrowser(browser)}</section>
      <section class="chp-card"><h3>Preview ports</h3>${renderPorts(ports)}</section>
      <section class="chp-card"><h3>Worktree</h3>${renderWorktree(worktree, worktreeDiff)}</section>
      <section class="chp-card"><h3>Workspace files</h3>
        <div class="chp-row"><label>New folder</label><input id="chp-mkdir" class="chp-input" placeholder="relative/path"><button class="chp-button" data-action="mkdir">Create</button></div>
        <div class="chp-row"><label>Upload</label><input id="chp-upload-path" class="chp-input" placeholder="relative/file.txt"><input id="chp-upload-file" type="file"><button class="chp-button" data-action="upload-file">Upload</button></div>
        <div class="chp-row"><label>Rename</label><input id="chp-rename-from" class="chp-input" placeholder="old/path"><input id="chp-rename-to" class="chp-input" placeholder="new/path"><button class="chp-button" data-action="rename-file">Rename</button></div>
        <div class="chp-row"><label>Delete</label><input id="chp-delete-path" class="chp-input" placeholder="relative/path"><button class="chp-button danger" data-action="delete-file">Delete</button></div>
        <div class="chp-small chp-muted">Files and terminal are available in the native right sidebar. This panel covers workspace lifecycle operations.</div>
      </section>
    </div>`
  }

  function renderBrowser(browser) {
    if (!browser) return '<div class="chp-empty">Browser runtime unavailable.</div>'
    return `<dl class="chp-kv"><dt>Status</dt><dd>${browser.ready ? 'ready' : browser.starting ? 'starting' : browser.active ? 'active' : 'idle'}</dd><dt>Page</dt><dd>${esc(browser.title || browser.url || '—')}</dd><dt>Control</dt><dd>${esc(browser.control?.owner || 'none')}</dd></dl>
    <div class="chp-row"><input id="chp-browser-url" class="chp-input" placeholder="https://example.com" value="${esc(browser.url ?? '')}"><button class="chp-button" data-action="browser-navigate">Navigate</button></div>
    <div class="chp-row"><label>Viewport</label><input id="chp-browser-width" class="chp-input" style="max-width:80px" type="number" value="900"><input id="chp-browser-height" class="chp-input" style="max-width:80px" type="number" value="620"><button class="chp-button" data-action="browser-viewport">Resize</button></div>
    <div class="chp-row wrap"><button class="chp-button" data-action="browser-acquire">Take control</button><button class="chp-button" data-action="browser-release">Release</button><input id="chp-browser-text" class="chp-input" placeholder="Text to type"><button class="chp-button" data-action="browser-type">Type</button></div>
    <div class="chp-browser" data-browser-surface><img alt="Controlled browser" data-browser-image style="display:none"><div class="chp-empty" data-browser-placeholder>No frame yet.</div></div>`
  }

  function renderPorts(ports) {
    if (!ports) return '<div class="chp-empty">Preview forwarding unavailable.</div>'
    const rows = ports.listening_ports ?? ports.ports ?? ports.listeners ?? []
    return `${rows.length ? `<table class="chp-table"><tbody>${rows.map((row) => `<tr><td class="chp-mono">${esc(row.port)}</td><td>${esc(row.process ?? row.name ?? '')}</td><td><button class="chp-button" data-action="preview-target" data-port="${esc(row.port)}">Preview</button></td></tr>`).join('')}</tbody></table>` : '<div class="chp-empty">No workspace listeners.</div>'}${ports.preview_url || ports.public_url ? `<div class="chp-row"><a href="${esc(ports.preview_url || ports.public_url)}" target="_blank">Open preview</a></div>` : ''}<pre class="chp-pre">${json(ports)}</pre>`
  }

  function renderWorktree(worktree, diff) {
    if (!worktree) return '<div class="chp-empty">Worktree information unavailable.</div>'
    return `<dl class="chp-kv"><dt>Mode</dt><dd>${esc(worktree.mode)}</dd><dt>State</dt><dd>${esc(worktree.state ?? 'shared')}</dd><dt>Path</dt><dd class="chp-mono">${esc(worktree.path ?? session()?.workspace ?? '')}</dd><dt>Active</dt><dd>${worktree.active ? 'yes' : 'no'}</dd></dl>
    ${worktree.mode === 'isolated' ? `<div class="chp-row wrap"><button class="chp-button" data-action="worktree" data-worktree-action="retain">Retain</button><button class="chp-button primary" data-action="worktree" data-worktree-action="merge">Merge</button><button class="chp-button danger" data-action="worktree" data-worktree-action="discard">Discard</button></div>` : ''}
    ${diff?.files?.length ? `<h4>Changed files</h4>${diff.files.map((file) => `<div class="chp-row"><span class="chp-pill blue">changed</span><span class="chp-mono chp-small">${esc(file)}</span></div>`).join('')}` : worktree.mode === 'isolated' ? '<div class="chp-empty">No isolated worktree changes.</div>' : ''}
    ${diff?.stat ? `<pre class="chp-pre">${esc(diff.stat)}</pre>` : ''}${diff?.diff ? `<pre class="chp-pre" style="max-height:300px">${esc(diff.diff)}</pre>` : ''}`
  }

  function renderAutomation() {
    const { schedules, inbox, followups, skills, github } = state.data
    if (!schedules) return '<div class="chp-empty">Loading automation…</div>'
    return `<div class="chp-grid">
      <section class="chp-card"><h3>Scheduled skills</h3>
        <div class="chp-row"><label>Skill</label><select id="chp-schedule-skill" class="chp-select chp-grow">${(skills ?? []).map((skill) => `<option value="${esc(skill.name)}">${esc(skill.name)}</option>`).join('')}</select></div>
        <textarea id="chp-schedule-prompt" class="chp-textarea" placeholder="Task prompt"></textarea>
        <div class="chp-row"><label>Every minutes</label><input id="chp-schedule-minutes" class="chp-input" type="number" min="1" value="60"></div>
        <div class="chp-row"><label>Cron</label><input id="chp-schedule-cron" class="chp-input" placeholder="0 9 * * 1-5"><input id="chp-schedule-zone" class="chp-input" placeholder="Timezone" value="${esc(Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC')}"></div>
        <button class="chp-button primary" data-action="schedule-create">Create schedule</button>
        <h4>Schedules</h4>${(schedules ?? []).map((row) => `<div class="chp-row wrap"><span class="chp-pill ${row.paused ? 'warn' : 'ok'}">${row.paused ? 'paused' : 'active'}</span><strong>${esc(row.skill)}</strong><span class="chp-grow chp-small">${esc(row.prompt)}</span><span class="chp-small chp-muted">${row.cron ? esc(row.cron) : `${row.minutes}m`} · next ${fmtTime(row.next_at)}</span><button class="chp-button" data-action="schedule-run" data-id="${esc(row.id)}">Run</button><button class="chp-button" data-action="schedule-pause" data-id="${esc(row.id)}" data-paused="${row.paused ? '0' : '1'}">${row.paused ? 'Resume' : 'Pause'}</button><button class="chp-button" data-action="schedule-edit" data-id="${esc(row.id)}" data-skill="${esc(row.skill)}" data-prompt="${esc(row.prompt)}" data-minutes="${esc(row.minutes)}" data-cron="${esc(row.cron)}" data-zone="${esc(row.timezone)}">Edit</button><button class="chp-button danger" data-action="schedule-delete" data-id="${esc(row.id)}">Delete</button></div>`).join('') || '<div class="chp-empty">No schedules.</div>'}
      </section>
      <section class="chp-card"><h3>Task inbox</h3>${(inbox ?? []).length ? `<table class="chp-table"><tbody>${inbox.map((row) => `<tr><td>${esc(row.state ?? row.status)}</td><td>${esc(row.skill ?? '')}</td><td>${esc(row.prompt ?? '')}</td><td>${fmtTime(row.next_at ?? row.created_at)}</td><td class="chp-mono">${esc(short(row.run_id ?? row.id))}</td></tr>`).join('')}</tbody></table>` : '<div class="chp-empty">No scheduled task occurrences.</div>'}</section>
      <section class="chp-card"><h3>Follow-ups</h3>
        <div class="chp-small chp-muted">Follow-ups attach to a running or waiting run. Select a run in Runs first; otherwise the latest run is used.</div>
        <textarea id="chp-followup-content" class="chp-textarea" placeholder="Additional instruction"></textarea>
        <div class="chp-row"><select id="chp-followup-mode" class="chp-select"><option value="next">next</option><option value="steer">steer</option></select><button class="chp-button primary" data-action="followup-create">Add follow-up</button></div>
        ${(followups ?? []).map((item) => `<div class="chp-row wrap"><span class="chp-pill blue">${esc(item.mode)}</span><span class="chp-grow">${esc(item.content)}</span><button class="chp-button" data-action="followup-edit" data-run="${esc(item.run_id)}" data-id="${esc(item.id)}" data-revision="${esc(item.revision)}" data-content="${esc(item.content)}">Edit</button><button class="chp-button danger" data-action="followup-delete" data-run="${esc(item.run_id)}" data-id="${esc(item.id)}" data-revision="${esc(item.revision)}">Delete</button></div>`).join('') || '<div class="chp-empty">No queued follow-ups.</div>'}
      </section>
      <section class="chp-card"><h3>GitHub work</h3>
        <div class="chp-row"><label>Repository</label><input id="chp-gh-repo" class="chp-input" placeholder="owner/repo"><input id="chp-gh-issue" class="chp-input" style="max-width:90px" type="number" placeholder="issue"><button class="chp-button" data-action="gh-preview">Preview</button><button class="chp-button primary" data-action="gh-import">Import</button></div>
        ${state.data.issuePreview ? `<pre class="chp-pre">${json(state.data.issuePreview)}</pre>` : ''}
        ${(github?.items ?? []).map((item) => `<div class="chp-card" style="box-shadow:none;padding:9px"><div class="chp-row wrap"><strong>${esc(item.repo)}#${esc(item.issue)}</strong><span class="chp-pill blue">${esc(item.status ?? item.state ?? '')}</span>${item.pr ? `<span class="chp-pill ok">PR ${esc(item.pr)}</span>` : ''}<span class="chp-grow"></span><button class="chp-button primary" data-action="gh-run" data-id="${esc(item.id)}">Run</button><button class="chp-button" data-action="gh-publish" data-id="${esc(item.id)}">Publish PR</button><button class="chp-button" data-action="gh-link" data-id="${esc(item.id)}" data-pr="${esc(item.pr ?? 0)}">Link PR</button><button class="chp-button" data-action="gh-pull" data-id="${esc(item.id)}">PR details</button></div><div class="chp-small chp-muted">session ${esc(short(item.session_id))} · run ${esc(short(item.run_id))}</div></div>`).join('') || '<div class="chp-empty">No imported GitHub work.</div>'}
        ${state.data.pullDetails ? `<pre class="chp-pre">${json(state.data.pullDetails)}</pre>` : ''}
        ${github?.can_publish === false ? '<div class="chp-small chp-muted">GitHub publish credentials are not configured; link existing PRs manually.</div>' : ''}
      </section>
    </div>`
  }

  function renderMemory() {
    const { memories, jobs } = state.data
    if (!memories) return '<div class="chp-empty">Loading memory…</div>'
    return `<div class="chp-grid">
      <section class="chp-card"><h3>Project memory</h3>
        <div class="chp-row"><label>Scope</label><select id="chp-memory-scope" class="chp-select"><option value="project">project</option><option value="global">global</option></select><label style="width:auto">Kind</label><input id="chp-memory-kind" class="chp-input" value="lesson" style="max-width:110px"></div>
        <textarea id="chp-memory-content" class="chp-textarea" placeholder="Memory content"></textarea>
        <div class="chp-row"><label style="width:auto"><input id="chp-memory-pinned" type="checkbox"> pinned</label><button class="chp-button primary" data-action="memory-create">Save memory</button></div>
        <h4>Memories</h4>${(memories ?? []).map((item) => `<div class="chp-card" style="box-shadow:none;padding:9px"><div class="chp-row wrap"><span class="chp-pill ${item.archived ? 'warn' : 'blue'}">${esc(item.scope)}</span><span class="chp-pill">${esc(item.kind)}</span>${item.pinned ? '<span class="chp-pill ok">pinned</span>' : ''}<span class="chp-small chp-muted chp-mono">${esc(short(item.id))}</span><span class="chp-grow"></span><button class="chp-button" data-action="memory-pin" data-id="${esc(item.id)}" data-kind="${esc(item.kind)}" data-content="${esc(item.content)}" data-scope="${esc(item.scope)}" data-pinned="${item.pinned ? '0' : '1'}">${item.pinned ? 'Unpin' : 'Pin'}</button><button class="chp-button danger" data-action="memory-delete" data-id="${esc(item.id)}">Delete</button>${item.archived ? `<button class="chp-button" data-action="memory-restore" data-id="${esc(item.id)}">Restore</button>` : ''}</div><div>${esc(item.content)}</div></div>`).join('') || '<div class="chp-empty">No memories.</div>'}
      </section>
      <section class="chp-card"><h3>Consolidation</h3>
        <div class="chp-row"><select id="chp-consolidation-scope" class="chp-select"><option value="project">project</option><option value="global">global</option><option value="all">all</option></select><button class="chp-button primary" data-action="memory-preview">Preview consolidation</button></div>
        ${(jobs ?? []).map((job) => `<div class="chp-card" style="box-shadow:none;padding:9px"><div class="chp-row wrap"><span class="chp-pill ${job.status === 'done' || job.status === 'applied' ? 'ok' : job.status === 'failed' ? 'bad' : 'blue'}">${esc(job.status)}</span><span class="chp-mono chp-small">${esc(short(job.id))}</span><span class="chp-small chp-muted">${time(job.updated_at)}</span><span class="chp-grow"></span>${job.status === 'done' ? `<button class="chp-button primary" data-action="memory-apply" data-id="${esc(job.id)}">Apply all</button>` : ''}${job.status === 'failed' ? `<button class="chp-button" data-action="memory-retry" data-id="${esc(job.id)}">Retry</button>` : ''}</div>${job.last_error ? `<div class="chp-error">${esc(job.last_error)}</div>` : ''}${(job.preview?.operations ?? []).map((op) => `<div class="chp-small"><strong>${esc(op.type)}</strong> ${esc(op.reason ?? '')}<br><span class="chp-muted">${esc(op.before ?? '')} → ${esc(op.after ?? '')}</span></div>`).join('')}</div>`).join('') || '<div class="chp-empty">No consolidation jobs.</div>'}
      </section>
    </div>`
  }

  function renderSettings() {
    const { providers, roles, skills, skillDefinitions, mcp, mcpManagement, doctor } = state.data
    if (!providers) return '<div class="chp-empty">Loading settings…</div>'
    const scopedSkills = Array.isArray(skillDefinitions) ? skillDefinitions : []
    const edit = state.skillEdit
    return `<div class="chp-grid">
      <section class="chp-card"><h3>Model providers</h3>
        ${(providers ?? []).map((p) => `<div class="chp-row wrap"><strong>${esc(p.name || p.id)}</strong><span class="chp-pill">${esc(p.protocol)}</span><span class="chp-small chp-muted chp-grow">${esc(p.base_url)}</span><span class="chp-small">${(p.models ?? []).length} models</span><button class="chp-button" data-action="provider-test" data-id="${esc(p.id)}">Test</button><button class="chp-button" data-action="provider-refresh" data-id="${esc(p.id)}">Refresh</button>${p.keychain_available ? `<button class="chp-button" data-action="provider-keychain" data-id="${esc(p.id)}">Move key to keychain</button>` : ''}<button class="chp-button danger" data-action="provider-delete" data-id="${esc(p.id)}">Delete</button></div>`).join('') || '<div class="chp-empty">No custom providers.</div>'}
        <h4>Add or update provider</h4>
        <div class="chp-row"><label>Name</label><input id="chp-provider-name" class="chp-input"><label style="width:auto">ID</label><input id="chp-provider-id" class="chp-input"></div>
        <div class="chp-row"><label>Base URL</label><input id="chp-provider-url" class="chp-input" placeholder="https://api.example.com/v1"></div>
        <div class="chp-row"><label>API key</label><input id="chp-provider-key" class="chp-input" type="password" autocomplete="off"><label style="width:auto">Protocol</label><select id="chp-provider-protocol" class="chp-select"><option>openai</option><option>anthropic</option><option>gemini</option></select></div>
        <div class="chp-row"><label>Default model</label><input id="chp-provider-model" class="chp-input"><label style="width:auto">Enabled models</label><input id="chp-provider-models" class="chp-input" placeholder="comma,separated"></div>
        <div class="chp-row wrap"><button class="chp-button" data-action="provider-detect">Detect catalog</button><button class="chp-button" data-action="provider-enrich">Enrich models</button><button class="chp-button primary" data-action="provider-save">Save provider</button></div>
        ${state.providerProbe ? `<pre class="chp-pre">${json(state.providerProbe)}</pre>` : ''}
      </section>
      <section class="chp-card"><h3>Model roles</h3>${roles ? `<pre class="chp-pre">${json(roles)}</pre><div class="chp-small chp-muted">Edit roles as JSON below.</div><textarea id="chp-roles-json" class="chp-textarea" style="min-height:130px">${esc(JSON.stringify(roles, null, 2))}</textarea><button class="chp-button primary" data-action="roles-save">Save model roles</button>` : '<div class="chp-empty">Model roles unavailable.</div>'}</section>
      <section class="chp-card"><h3>Skills</h3>
        ${scopedSkills.map((skill) => `<div class="chp-row wrap"><strong>${esc(skill.name)}</strong><span class="chp-pill">${esc(skill.scope)}</span>${skill.effective ? '<span class="chp-pill ok">effective</span>' : '<span class="chp-pill warn">shadowed</span>'}<span class="chp-grow chp-small chp-muted">${esc(skill.description ?? '')}</span><button class="chp-button" data-action="skill-edit" data-scope="${esc(skill.scope)}" data-name="${esc(skill.name)}">Edit</button><button class="chp-button danger" data-action="skill-delete" data-scope="${esc(skill.scope)}" data-name="${esc(skill.name)}">Delete</button></div>`).join('') || '<div class="chp-empty">No scoped skills.</div>'}
        <div class="chp-small chp-muted">Effective prompt-time skills: ${(skills ?? []).map((skill) => esc(skill.name)).join(', ') || 'none'}</div>
        <h4>${edit ? `Edit ${esc(edit.scope)}/${esc(edit.name)}` : 'Create project skill'}</h4>
        <textarea id="chp-skill-content" class="chp-textarea" style="min-height:150px" placeholder="---\nname: review\ndescription: Review code\n---\n\nInstructions">${esc(edit?.content ?? '')}</textarea>
        <div class="chp-row"><button class="chp-button primary" data-action="skill-save" data-scope="${esc(edit?.scope ?? 'project')}" data-name="${esc(edit?.name ?? '')}" data-revision="${esc(edit?.revision ?? '')}">${edit ? 'Save skill' : 'Create skill'}</button>${edit ? '<button class="chp-button" data-action="skill-cancel-edit">Cancel edit</button>' : ''}</div>
      </section>
      <section class="chp-card"><h3>Extension catalog</h3>
        <div class="chp-row"><input id="chp-catalog-query" class="chp-input" placeholder="Search skills or MCP servers"><button class="chp-button" data-action="catalog-search" data-kind="skills">Skills</button><button class="chp-button" data-action="catalog-search" data-kind="mcp">MCP</button></div>
        ${state.catalog ? `<h4>${esc(state.catalog.kind)} results</h4>${(state.catalog.items ?? []).map((item) => state.catalog.kind === 'skills'
          ? `<div class="chp-row wrap"><strong>${esc(item.name)}</strong><span class="chp-small chp-muted">${esc(item.owner)}/${esc(item.slug)} ${esc(item.version)}</span><span class="chp-grow chp-small">${esc(item.description)}</span><button class="chp-button primary" data-action="catalog-install-skill" data-owner="${esc(item.owner)}" data-slug="${esc(item.slug)}" data-version="${esc(item.version)}">Install</button></div>`
          : `<div class="chp-row wrap"><strong>${esc(item.title || item.name)}</strong><span class="chp-small chp-muted">${esc(item.version)}</span><span class="chp-grow chp-small">${esc(item.description)}</span>${(item.remotes ?? []).slice(0, 1).map((url) => `<button class="chp-button" data-action="catalog-add-mcp" data-name="${esc(item.name)}" data-url="${esc(url)}">Add HTTP</button>`).join('')}</div>`).join('') || '<div class="chp-empty">No results.</div>'}${state.catalog.next_cursor ? `<div class="chp-small chp-muted">Next cursor: ${esc(state.catalog.next_cursor)}</div>` : ''}` : '<div class="chp-empty">Search ClawHub skills or the MCP registry.</div>'}
      </section>
      <section class="chp-card"><h3>MCP servers</h3>${(mcp ?? []).map((server) => `<div class="chp-row wrap"><strong>${esc(server.name)}</strong><span class="chp-pill ${server.state === 'running' ? 'ok' : 'bad'}">${esc(server.state)}</span><span class="chp-small chp-muted">${esc(server.transport)}</span><span class="chp-grow"></span><button class="chp-button" data-action="mcp-connect" data-name="${esc(server.name)}">Connect</button><button class="chp-button" data-action="mcp-disconnect" data-name="${esc(server.name)}">Disconnect</button><button class="chp-button" data-action="mcp-authorize" data-name="${esc(server.name)}">Authorize</button><button class="chp-button" data-action="mcp-edit" data-name="${esc(server.name)}">Edit</button><button class="chp-button danger" data-action="mcp-delete" data-name="${esc(server.name)}">Delete</button></div><div class="chp-row wrap"><button class="chp-button" data-action="mcp-context" data-name="${esc(server.name)}" data-kind="resources">Resources</button><button class="chp-button" data-action="mcp-context" data-name="${esc(server.name)}" data-kind="prompts">Prompts</button></div>${server.error ? `<div class="chp-error">${esc(server.error)}</div>` : ''}`).join('') || '<div class="chp-empty">No MCP servers.</div>'}
        <h4>${state.mcpEdit ? `Edit ${esc(state.mcpEdit.name)}` : 'Add MCP server'}</h4><div class="chp-row"><label>Name</label><input id="chp-mcp-name" class="chp-input" value="${esc(state.mcpEdit?.name ?? '')}"><label style="width:auto">URL</label><input id="chp-mcp-url" class="chp-input" value="${esc(state.mcpEdit?.url ?? '')}" placeholder="https://server.example/mcp"></div><div class="chp-row"><label>Local command</label><input id="chp-mcp-command" class="chp-input" value="${esc(state.mcpEdit?.command ?? '')}" placeholder="/absolute/executable"><input id="chp-mcp-args" class="chp-input" value="${esc((state.mcpEdit?.args ?? []).join(' '))}" placeholder="arguments"></div><div class="chp-row"><label style="width:auto"><input id="chp-mcp-readonly" type="checkbox" ${state.mcpEdit?.readonly === false ? '' : 'checked'}> readonly</label><button class="chp-button primary" data-action="mcp-create" data-update="${state.mcpEdit ? '1' : '0'}">${state.mcpEdit ? 'Save server' : 'Add server'}</button>${state.mcpEdit ? '<button class="chp-button" data-action="mcp-cancel-edit">Cancel edit</button>' : ''}</div><div class="chp-small chp-muted">Use either a streamable HTTP URL or a local stdio command. OAuth settings are preserved for existing servers but edited only through configuration.</div>
        ${state.mcpContext ? `<h4>MCP context</h4>${(state.mcpContext.items ?? []).map((item) => `<div class="chp-row wrap"><span class="chp-mono chp-small chp-grow">${esc(item.id)}</span><span class="chp-small">${esc(item.name ?? item.title ?? '')}</span><button class="chp-button" data-action="mcp-context-read" data-name="${esc(state.mcpContext.name)}" data-kind="${esc(state.mcpContext.kind)}" data-id="${esc(item.id)}">Read</button><button class="chp-button primary" data-action="mcp-context-use" data-name="${esc(state.mcpContext.name)}" data-kind="${esc(state.mcpContext.kind)}" data-id="${esc(item.id)}">Use in next run</button></div>`).join('') || `<pre class="chp-pre">${json(state.mcpContext.selected ?? state.mcpContext.raw ?? [])}</pre>`}` : ''}
        <div class="chp-row"><span class="chp-small chp-muted chp-grow">Staged MCP context: ${(remote.mcpInputs?.get(sessionId()) ?? []).length}/4</span><button class="chp-button" data-action="mcp-context-clear">Clear staged</button></div><div class="chp-small chp-muted">Management: ${json(mcpManagement)}</div></section>
      <section class="chp-card"><h3>Doctor</h3>${renderDoctor(doctor)}</section>
    </div>`
  }

  function input(id) { return document.getElementById(id) }
  function value(id) { return input(id)?.value?.trim() ?? '' }
  function checked(id) { return Boolean(input(id)?.checked) }

  async function action(fn, message) {
    state.error = ''
    try {
      await fn()
      if (message) notice(message)
      await load()
    } catch (error) {
      fail(error)
      render()
    }
  }

  async function handleClick(event) {
    const target = event.target.closest('[data-action]')
    if (target === null) return
    const actionName = target.dataset.action
    const id = sessionId()
    if (actionName === 'close') { toggle(false); return }
    if (actionName === 'reload') { await load(); return }
    if (actionName === 'tab') {
      state.tab = target.dataset.tab
      state.notice = ''
      state.error = ''
      await load()
      return
    }
    if (actionName === 'select-run') {
      state.selectedRun = target.dataset.run
      state.selectedChange = null
      state.tab = 'runs'
      await load()
      return
    }

    if (actionName === 'session-archive') await action(async () => {
      await api(`/v1/sessions/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify({ archived: true }) })
      await remote.refreshSessions()
    }, 'Session archived.')
    else if (actionName === 'session-unarchive') await action(async () => {
      await api(`/v1/sessions/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify({ archived: false }) })
      await remote.refreshSessions()
    }, 'Session unarchived.')
    else if (actionName === 'session-delete') await action(async () => {
      if (confirm('Delete this session permanently?')) {
        await api(`/v1/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' })
        await remote.refreshSessions()
        toggle(false)
      }
    }, 'Session deleted.')
    else if (actionName === 'save-settings') await action(async () => {
      await api(`/v1/sessions/${id}/settings`, { method: 'PUT', body: JSON.stringify({ approval_mode: value('chp-approval'), model_id: value('chp-model'), reasoning_effort: value('chp-effort'), work_mode: value('chp-workmode') }) })
      await remote.loadPreferences(id)
      remote.pushControlFor(id)
    }, 'Session settings saved.')
    else if (actionName === 'compact') await action(async () => {
      const job = await api(`/v1/sessions/${id}/compact`, { method: 'POST', body: '{}' })
      state.compactionId = job.id
    }, 'Compaction started.')
    else if (actionName === 'compact-retry') await action(async () => {
      await api(`/v1/compactions/${target.dataset.id}/retry`, { method: 'POST', body: '{}' })
    }, 'Compaction retried.')
    else if (actionName === 'goal-save') await action(async () => {
      const goal = state.data.goal
      const body = { objective: value('chp-goal-objective'), success_criteria: value('chp-goal-success'), max_turns: Number(value('chp-goal-turns') || 20), max_seconds: Number(value('chp-goal-seconds') || 7200), max_tokens: Number(value('chp-goal-tokens') || 2000000) }
      if (goal && goal.status !== 'cleared') await api(`/v1/sessions/${id}/goal`, { method: 'PATCH', body: JSON.stringify({ ...body, version: goal.version }) })
      else await api(`/v1/sessions/${id}/goal`, { method: 'POST', body: JSON.stringify(body) })
      await remote.refreshGoal(id)
      remote.pushControlFor(id)
    }, 'Goal saved.')
    else if (actionName === 'goal-pause' || actionName === 'goal-resume') await action(async () => {
      await api(`/v1/sessions/${id}/goal/${actionName === 'goal-pause' ? 'pause' : 'resume'}`, { method: 'POST', body: JSON.stringify({ version: state.data.goal?.version }) })
      await remote.refreshGoal(id)
      remote.pushControlFor(id)
    }, 'Goal updated.')
    else if (actionName === 'goal-clear') await action(async () => {
      if (confirm('Clear the current goal?')) await api(`/v1/sessions/${id}/goal`, { method: 'DELETE', body: '{}' })
      await remote.refreshGoal(id)
      remote.pushControlFor(id)
    }, 'Goal cleared.')
    else if (actionName === 'implement-plan') await action(async () => {
      if (confirm('Implement this plan in a normal run?')) await api(`/v1/sessions/${id}/runs`, { method: 'POST', body: JSON.stringify({ plan_run_id: target.dataset.run }) })
      await remote.refreshSessions()
    }, 'Plan implementation started.')
    else if (actionName === 'cancel-run') await action(async () => {
      if (confirm('Cancel this run?')) await api(`/v1/runs/${target.dataset.run}/cancel`, { method: 'POST', body: '{}' })
    }, 'Run cancelled.')
    else if (actionName === 'extend-budget') await action(async () => {
      const body = {}
      if (Number(value('chp-extra-model')) > 0) body.extra_model_calls = Number(value('chp-extra-model'))
      if (Number(value('chp-extra-tokens')) > 0) body.extra_tokens = Number(value('chp-extra-tokens'))
      if (Number(value('chp-extra-cost')) > 0) body.extra_cost_usd = Number(value('chp-extra-cost'))
      if (Number(value('chp-extra-seconds')) > 0) body.extra_duration_seconds = Number(value('chp-extra-seconds'))
      await api(`/v1/runs/${target.dataset.run}/budget`, { method: 'POST', body: JSON.stringify(body) })
    }, 'Budget extended.')
    else if (actionName === 'rewind') await action(async () => {
      const mode = target.dataset.mode
      if (confirm(mode === 'all' ? 'Rewind chat and restore files? A safety snapshot is created first.' : 'Rewind chat history?')) {
        await api(`/v1/sessions/${id}/rewind`, { method: 'POST', body: JSON.stringify({ run_id: target.dataset.run, mode }) })
        await remote.syncSessionMessages(id)
        await remote.refreshSessions()
      }
    }, 'Session rewound.')
    else if (actionName === 'diff') await action(async () => {
      const query = new URLSearchParams({ before: target.dataset.before, after: target.dataset.after, path: target.dataset.path })
      state.selectedChange = await api(`/v1/runs/${state.selectedRun}/changes/diff?${query}`)
    })
    else if (actionName === 'restore-file') await action(async () => {
      if (confirm(`Restore ${target.dataset.path} to its pre-run contents?`)) await api(`/v1/runs/${state.selectedRun}/changes/restore`, { method: 'POST', body: JSON.stringify({ before: target.dataset.before, after: target.dataset.after, path: target.dataset.path, confirm: true }) })
    }, 'File restored.')
    else if (actionName === 'raw-events') await action(async () => {
      state.rawEvents = await api(`/v1/runs/${target.dataset.run}/events`)
    })
    else if (actionName === 'mkdir') await action(async () => {
      await api('/v1/workspace-files/mkdir', { method: 'POST', body: JSON.stringify({ session_id: id, path: value('chp-mkdir') }) })
    }, 'Folder created.')
    else if (actionName === 'upload-file') await action(async () => {
      const file = input('chp-upload-file')?.files?.[0]
      if (!file) throw new Error('Choose a file first.')
      const bytes = new Uint8Array(await file.arrayBuffer())
      await api('/v1/workspace-files/upload', { method: 'POST', body: JSON.stringify({ session_id: id, path: value('chp-upload-path') || file.name, offset: 0, total_size: bytes.byteLength, data: bytesToBase64(bytes), atomic: true, write_id: crypto.randomUUID().replaceAll('-', '') }) })
    }, 'File uploaded.')
    else if (actionName === 'rename-file') await action(async () => {
      await api('/v1/workspace-files/rename', { method: 'PATCH', body: JSON.stringify({ session_id: id, from: value('chp-rename-from'), to: value('chp-rename-to') }) })
    }, 'File renamed.')
    else if (actionName === 'delete-file') await action(async () => {
      const path = value('chp-delete-path')
      if (confirm(`Delete ${path}?`)) await api(`/v1/workspace-files?session_id=${encodeURIComponent(id)}&path=${encodeURIComponent(path)}`, { method: 'DELETE' })
    }, 'File deleted.')
    else if (actionName === 'browser-viewport') await action(async () => {
      await api(`/v1/sessions/${id}/browser/viewport`, { method: 'POST', body: JSON.stringify({ width: Number(value('chp-browser-width') || 900), height: Number(value('chp-browser-height') || 620) }) })
    }, 'Browser viewport resized.')
    else if (actionName === 'browser-navigate') await action(async () => {
      await api(`/v1/sessions/${id}/browser/navigate`, { method: 'POST', body: JSON.stringify({ url: value('chp-browser-url'), control_token: state.browser.token }) })
    })
    else if (actionName === 'browser-acquire') await action(async () => {
      const lease = await api(`/v1/sessions/${id}/browser/control/acquire`, { method: 'POST', body: '{}' })
      state.browser.token = lease.control_token ?? ''
      startBrowserHeartbeat(id)
    }, 'Browser control acquired.')
    else if (actionName === 'browser-release') await action(async () => {
      await api(`/v1/sessions/${id}/browser/control/release`, { method: 'POST', body: JSON.stringify({ control_token: state.browser.token }) })
      state.browser.token = ''
      stopBrowserHeartbeat()
    }, 'Browser control released.')
    else if (actionName === 'browser-type') await action(async () => {
      await browserEvents([{ type: 'text', text: value('chp-browser-text') }])
    }, 'Text sent.')
    else if (actionName === 'preview-target') await action(async () => {
      await api('/v1/preview/target', { method: 'PUT', body: JSON.stringify({ session_id: id, port: Number(target.dataset.port), path: '/' }) })
    }, 'Preview target updated.')
    else if (actionName === 'worktree') await action(async () => {
      const kind = target.dataset.worktreeAction
      if (kind === 'retain' || confirm(`${kind} this worktree?`)) await api(`/v1/sessions/${id}/worktree`, { method: 'POST', body: JSON.stringify({ action: kind, confirm: kind !== 'retain' }) })
    }, 'Worktree updated.')
    else if (actionName === 'schedule-create') await action(async () => {
      const cron = value('chp-schedule-cron')
      await api('/v1/tasks/schedules', { method: 'POST', body: JSON.stringify({ skill: value('chp-schedule-skill'), prompt: value('chp-schedule-prompt'), minutes: cron === '' ? Number(value('chp-schedule-minutes') || 0) : 0, cron, timezone: cron === '' ? '' : value('chp-schedule-zone') }) })
    }, 'Schedule created.')
    else if (actionName === 'schedule-run') await action(async () => {
      await api(`/v1/tasks/schedules/${target.dataset.id}/run`, { method: 'POST', body: '{}' })
    }, 'Schedule started.')
    else if (actionName === 'schedule-pause') await action(async () => {
      await api(`/v1/tasks/schedules/${target.dataset.id}`, { method: 'PUT', body: JSON.stringify({ paused: target.dataset.paused === '1' }) })
    }, 'Schedule updated.')
    else if (actionName === 'schedule-edit') await action(async () => {
      const promptText = prompt('Schedule prompt', target.dataset.prompt ?? '')
      if (promptText === null) return
      const cron = prompt('Cron expression (blank for fixed minutes)', target.dataset.cron ?? '') ?? ''
      const minutes = cron.trim() === '' ? Number(prompt('Interval minutes', target.dataset.minutes || '60') || 0) : 0
      const timezone = cron.trim() === '' ? '' : (prompt('Timezone', target.dataset.zone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC') ?? '')
      await api(`/v1/tasks/schedules/${target.dataset.id}/configure`, { method: 'POST', body: JSON.stringify({ skill: target.dataset.skill, prompt: promptText.trim(), minutes, cron: cron.trim(), timezone }) })
    }, 'Schedule updated.')
    else if (actionName === 'schedule-delete') await action(async () => {
      if (confirm('Delete this schedule?')) await api(`/v1/tasks/schedules/${target.dataset.id}`, { method: 'DELETE' })
    }, 'Schedule deleted.')
    else if (actionName === 'followup-create') await action(async () => {
      const runs = await api(`/v1/sessions/${id}/runs`)
      const run = state.selectedRun || runs.at(-1)?.id
      if (!run) throw new Error('No run is available for a follow-up.')
      await api(`/v1/sessions/${id}/runs/${run}/follow-ups`, { method: 'POST', body: JSON.stringify({ id: crypto.randomUUID(), mode: value('chp-followup-mode'), content: value('chp-followup-content') }) })
    }, 'Follow-up queued.')
    else if (actionName === 'followup-edit') await action(async () => {
      const content = prompt('Edit follow-up', target.dataset.content ?? '')
      if (content === null) return
      await api(`/v1/sessions/${id}/runs/${target.dataset.run}/follow-ups/${target.dataset.id}`, { method: 'PUT', body: JSON.stringify({ revision: Number(target.dataset.revision), content }) })
    }, 'Follow-up updated.')
    else if (actionName === 'followup-delete') await action(async () => {
      await api(`/v1/sessions/${id}/runs/${target.dataset.run}/follow-ups/${target.dataset.id}`, { method: 'DELETE', body: JSON.stringify({ revision: Number(target.dataset.revision) }) })
    }, 'Follow-up deleted.')
    else if (actionName === 'gh-preview') await action(async () => {
      const query = new URLSearchParams({ repo: value('chp-gh-repo'), issue: value('chp-gh-issue') })
      state.data.issuePreview = await api(`/v1/tasks/github/issue?${query}`)
    })
    else if (actionName === 'gh-import') await action(async () => {
      await api('/v1/tasks/github/work', { method: 'POST', body: JSON.stringify({ repo: value('chp-gh-repo'), issue: Number(value('chp-gh-issue')) }) })
    }, 'GitHub issue imported.')
    else if (actionName === 'gh-run') await action(async () => {
      const message = prompt('Confirmed implementation instruction (GitHub content is not inserted automatically)')
      if (message === null || message.trim() === '') return
      await api(`/v1/tasks/github/work/${target.dataset.id}/run`, { method: 'POST', body: JSON.stringify({ approved: true, message: message.trim() }) })
    }, 'GitHub work run started.')
    else if (actionName === 'gh-publish') await action(async () => {
      const base = prompt('PR base branch', 'main') ?? ''
      const head = prompt('PR head branch') ?? ''
      const title = prompt('PR title') ?? ''
      if (base && head && title) await api(`/v1/tasks/github/work/${target.dataset.id}/publish`, { method: 'POST', body: JSON.stringify({ approved: true, base, head, title }) })
    }, 'Pull request published.')
    else if (actionName === 'gh-link') await action(async () => {
      const pr = Number(prompt('Pull request number', target.dataset.pr || '') || 0)
      if (pr > 0) await api(`/v1/tasks/github/work/${target.dataset.id}/pr`, { method: 'PUT', body: JSON.stringify({ pr, previous_pr: Number(target.dataset.pr || 0) }) })
    }, 'Pull request linked.')
    else if (actionName === 'gh-pull') await action(async () => {
      state.data.pullDetails = await api(`/v1/tasks/github/work/${target.dataset.id}/pr`)
    })
    else if (actionName === 'memory-create') await action(async () => {
      await api('/v1/project-memories', { method: 'POST', body: JSON.stringify({ scope: value('chp-memory-scope'), kind: value('chp-memory-kind'), content: value('chp-memory-content'), pinned: checked('chp-memory-pinned') }) })
    }, 'Memory saved.')
    else if (actionName === 'memory-pin') await action(async () => {
      await api(`/v1/project-memories/${target.dataset.id}`, { method: 'PUT', body: JSON.stringify({ kind: target.dataset.kind, content: target.dataset.content, scope: target.dataset.scope, pinned: target.dataset.pinned === '1' }) })
    }, 'Memory updated.')
    else if (actionName === 'memory-delete') await action(async () => {
      if (confirm('Archive this memory?')) await api(`/v1/project-memories/${target.dataset.id}`, { method: 'DELETE' })
    }, 'Memory archived.')
    else if (actionName === 'memory-restore') await action(async () => {
      await api(`/v1/project-memories/${target.dataset.id}/restore`, { method: 'POST', body: '{}' })
    }, 'Memory restored.')
    else if (actionName === 'memory-preview') await action(async () => {
      await api('/v1/project-memories/consolidations/preview', { method: 'POST', body: JSON.stringify({ scope: value('chp-consolidation-scope') }) })
    }, 'Consolidation preview started.')
    else if (actionName === 'memory-apply') await action(async () => {
      const job = state.data.jobs.find((item) => item.id === target.dataset.id)
      const ids = (job?.preview?.operations ?? []).map((op) => op.id)
      if (confirm(`Apply ${ids.length} memory operations?`)) await api(`/v1/project-memories/consolidations/${target.dataset.id}/apply`, { method: 'POST', body: JSON.stringify({ operation_ids: ids }) })
    }, 'Consolidation applied.')
    else if (actionName === 'memory-retry') await action(async () => {
      await api(`/v1/project-memories/jobs/${target.dataset.id}/retry`, { method: 'POST', body: '{}' })
    }, 'Consolidation retried.')
    else if (actionName === 'provider-detect') await action(async () => {
      state.providerProbe = await api('/v1/providers/detect', { method: 'POST', body: JSON.stringify({ base_url: value('chp-provider-url'), api_key: value('chp-provider-key'), provider_id: value('chp-provider-id'), protocol: value('chp-provider-protocol') }) })
    }, 'Provider catalog detected.')
    else if (actionName === 'provider-enrich') await action(async () => {
      const models = value('chp-provider-models').split(',').map((item) => item.trim()).filter(Boolean).map((model) => ({ id: model }))
      state.providerProbe = await api('/v1/providers/enrich', { method: 'POST', body: JSON.stringify({ base_url: value('chp-provider-url'), protocol: value('chp-provider-protocol'), models }) })
    }, 'Model metadata enriched.')
    else if (actionName === 'provider-keychain') await action(async () => {
      await api(`/v1/providers/${target.dataset.id}/keychain`, { method: 'POST', body: '{}' })
    }, 'Provider key moved to keychain.')
    else if (actionName === 'provider-save') await action(async () => {
      const model = value('chp-provider-model')
      const models = value('chp-provider-models').split(',').map((item) => item.trim()).filter(Boolean)
      if (model !== '' && !models.includes(model)) models.unshift(model)
      await api('/v1/providers', { method: 'PUT', body: JSON.stringify({ id: value('chp-provider-id'), name: value('chp-provider-name'), base_url: value('chp-provider-url'), api_key: value('chp-provider-key'), protocol: value('chp-provider-protocol'), model, models }) })
    }, 'Provider saved.')
    else if (actionName === 'provider-delete') await action(async () => {
      if (confirm('Delete this provider?')) await api(`/v1/providers/${target.dataset.id}`, { method: 'DELETE' })
    }, 'Provider deleted.')
    else if (actionName === 'provider-test') await action(async () => {
      const result = await api(`/v1/providers/${target.dataset.id}/test`, { method: 'POST', body: '{}' })
      notice(`Provider test: ${JSON.stringify(result)}`)
    })
    else if (actionName === 'provider-refresh') await action(async () => {
      await api(`/v1/providers/${target.dataset.id}/refresh-models`, { method: 'POST', body: '{}' })
    }, 'Provider catalog refreshed.')
    else if (actionName === 'roles-save') await action(async () => {
      await api('/v1/settings/model-roles', { method: 'PUT', body: JSON.stringify(JSON.parse(value('chp-roles-json'))) })
    }, 'Model roles saved.')
    else if (actionName === 'skill-edit') await action(async () => {
      state.skillEdit = await api(`/v1/skill-definitions/${encodeURIComponent(target.dataset.scope)}/${encodeURIComponent(target.dataset.name)}`)
    })
    else if (actionName === 'skill-cancel-edit') {
      state.skillEdit = null
      await load()
    }
    else if (actionName === 'skill-save') await action(async () => {
      const name = target.dataset.name
      const scope = target.dataset.scope || 'project'
      const body = { content: value('chp-skill-content'), revision: target.dataset.revision ?? '' }
      if (name === '') await api(`/v1/skill-definitions/${scope}`, { method: 'POST', body: JSON.stringify({ content: body.content }) })
      else await api(`/v1/skill-definitions/${encodeURIComponent(scope)}/${encodeURIComponent(name)}`, { method: 'PUT', body: JSON.stringify(body) })
      state.skillEdit = null
      commandsChanged()
    }, 'Skill saved.')
    else if (actionName === 'skill-delete') await action(async () => {
      const doc = await api(`/v1/skill-definitions/${encodeURIComponent(target.dataset.scope)}/${encodeURIComponent(target.dataset.name)}`)
      if (confirm(`Delete skill ${target.dataset.name}?`)) await api(`/v1/skill-definitions/${encodeURIComponent(target.dataset.scope)}/${encodeURIComponent(target.dataset.name)}`, { method: 'DELETE', body: JSON.stringify({ revision: doc.revision }) })
      if (state.skillEdit?.name === target.dataset.name) state.skillEdit = null
      commandsChanged()
    }, 'Skill deleted.')
    else if (actionName === 'catalog-search') await action(async () => {
      const q = value('chp-catalog-query')
      const kind = target.dataset.kind
      const result = await api(`/v1/catalog/${kind}?q=${encodeURIComponent(q)}`)
      state.catalog = { kind, items: result.items ?? [], next_cursor: result.next_cursor ?? '' }
    })
    else if (actionName === 'catalog-install-skill') await action(async () => {
      const query = new URLSearchParams({ owner: target.dataset.owner, slug: target.dataset.slug, version: target.dataset.version, scope: 'project' })
      const preview = await api(`/v1/catalog/skills/preview?${query}`)
      if (preview.reason || preview.plan?.reason) throw new Error(preview.reason || preview.plan.reason)
      if (!confirm(`Install ${target.dataset.slug} into project skills?`)) return
      await api(`/v1/catalog/skills/install?${query}`, { method: 'POST', body: JSON.stringify({ digest: preview.plan?.digest ?? '', revision: preview.plan?.revision ?? '' }) })
      commandsChanged()
    }, 'Catalog skill installed.')
    else if (actionName === 'catalog-add-mcp') await action(async () => {
      const suggested = target.dataset.name.replace(/[^A-Za-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64) || 'catalog-server'
      const name = prompt('MCP server name', suggested)
      if (name) await api('/v1/mcp/servers', { method: 'POST', body: JSON.stringify({ name, url: target.dataset.url, readonly: true }) })
    }, 'Catalog MCP server added.')
    else if (actionName === 'mcp-edit') await action(async () => {
      state.mcpEdit = await api(`/v1/mcp/servers/${encodeURIComponent(target.dataset.name)}`)
    })
    else if (actionName === 'mcp-cancel-edit') {
      state.mcpEdit = null
      await load()
    }
    else if (actionName === 'mcp-context') await action(async () => {
      const items = await api(`/v1/mcp/servers/${encodeURIComponent(target.dataset.name)}/context/${encodeURIComponent(target.dataset.kind)}`)
      state.mcpContext = { name: target.dataset.name, kind: target.dataset.kind, items }
    })
    else if (actionName === 'mcp-context-read') await action(async () => {
      const selected = await api(`/v1/mcp/servers/${encodeURIComponent(target.dataset.name)}/context/${encodeURIComponent(target.dataset.kind)}`, { method: 'POST', body: JSON.stringify({ id: target.dataset.id, arguments: {} }) })
      state.mcpContext = { name: target.dataset.name, kind: target.dataset.kind, selected }
    })
    else if (actionName === 'mcp-context-use') await action(async () => {
      const selected = await api(`/v1/mcp/servers/${encodeURIComponent(target.dataset.name)}/context/${encodeURIComponent(target.dataset.kind)}`, { method: 'POST', body: JSON.stringify({ id: target.dataset.id, arguments: {} }) })
      const key = sessionId()
      const items = remote.mcpInputs?.get(key) ?? []
      if (items.length >= 4) throw new Error('Cloud Harness accepts at most 4 MCP context items per run.')
      items.push(selected)
      remote.mcpInputs?.set(key, items)
      state.mcpContext = { name: target.dataset.name, kind: target.dataset.kind, selected }
    }, 'MCP context staged for the next run.')
    else if (actionName === 'mcp-context-clear') await action(async () => {
      remote.mcpInputs?.set(sessionId(), [])
    }, 'Staged MCP context cleared.')
    else if (actionName === 'mcp-create') await action(async () => {
      const update = target.dataset.update === '1'
      const body = { name: value('chp-mcp-name'), url: value('chp-mcp-url'), readonly: checked('chp-mcp-readonly'), ...(state.mcpEdit?.oauth ? { oauth: state.mcpEdit.oauth } : {}) }
      const command = value('chp-mcp-command')
      if (command !== '') {
        body.command = command
        body.args = value('chp-mcp-args').split(/\s+/).filter(Boolean)
      }
      await api(update ? `/v1/mcp/servers/${encodeURIComponent(value('chp-mcp-name'))}` : '/v1/mcp/servers', { method: update ? 'PUT' : 'POST', body: JSON.stringify(body) })
      state.mcpEdit = null
    }, 'MCP server saved.')
    else if (actionName === 'mcp-delete') await action(async () => {
      if (confirm('Delete this MCP server?')) await api(`/v1/mcp/servers/${target.dataset.name}`, { method: 'DELETE' })
    }, 'MCP server deleted.')
    else if (actionName === 'mcp-connect') await action(async () => {
      await api(`/v1/mcp/servers/${target.dataset.name}/connect`, { method: 'POST', body: '{}' })
    }, 'MCP connect requested.')
    else if (actionName === 'mcp-disconnect') await action(async () => {
      await api(`/v1/mcp/servers/${target.dataset.name}/disconnect`, { method: 'POST', body: '{}' })
    }, 'MCP disconnected.')
    else if (actionName === 'mcp-authorize') await action(async () => {
      const result = await api(`/v1/mcp/servers/${target.dataset.name}/authorize`, { method: 'POST', body: JSON.stringify({ desktop: false }) })
      if (result.url) window.open(result.url, '_blank', 'noopener')
    }, 'Authorization opened.')
  }

  function stopBrowserHeartbeat() {
    if (state.browser.heartbeat) clearInterval(state.browser.heartbeat)
    state.browser.heartbeat = 0
  }

  function startBrowserHeartbeat(id) {
    stopBrowserHeartbeat()
    if (state.browser.token === '') return
    state.browser.heartbeat = setInterval(() => {
      void api(`/v1/sessions/${id}/browser/control/heartbeat`, { method: 'POST', body: JSON.stringify({ control_token: state.browser.token }) }).catch(() => {})
    }, 15000)
  }

  function stopBrowser() {
    state.browser.source?.close()
    state.browser.source = null
    state.browser.sessionId = ''
    state.browser.frame = null
    stopBrowserHeartbeat()
  }

  function ensureBrowser(id, status) {
    if (!status?.ready && !status?.active) {
      stopBrowser()
      return
    }
    if (state.browser.sessionId === id && state.browser.source !== null) return
    stopBrowser()
    state.browser.sessionId = id
    const source = new EventSource(`/cloud/v1/sessions/${encodeURIComponent(id)}/browser/frames`)
    state.browser.source = source
    source.addEventListener('browser.frame', (event) => {
      try {
        state.browser.frame = JSON.parse(event.data)
        updateBrowserFrame()
      } catch (_error) {}
    })
    source.onerror = () => {}
    wireBrowserSurface()
  }

  function updateBrowserFrame() {
    const image = document.querySelector('[data-browser-image]')
    const placeholder = document.querySelector('[data-browser-placeholder]')
    if (!image) return
    if (state.browser.frame?.data) {
      image.src = `data:${state.browser.frame.media_type || 'image/jpeg'};base64,${state.browser.frame.data}`
      image.style.display = 'block'
      if (placeholder) placeholder.style.display = 'none'
    } else {
      image.style.display = 'none'
      if (placeholder) placeholder.style.display = ''
    }
    wireBrowserSurface()
  }

  function wireBrowserSurface() {
    const image = document.querySelector('[data-browser-image]')
    if (!image || image.dataset.wired === '1') return
    image.dataset.wired = '1'
    image.addEventListener('click', (event) => {
      const frame = state.browser.frame
      if (!frame) return
      const rect = image.getBoundingClientRect()
      const x = (event.clientX - rect.left) * Number(frame.viewport_width || frame.image_width || rect.width) / rect.width
      const y = (event.clientY - rect.top) * Number(frame.viewport_height || frame.image_height || rect.height) / rect.height
      void browserEvents([
        { type: 'mouse_move', x, y, button: 'none', buttons: 0 },
        { type: 'mouse_down', x, y, button: 'left', buttons: 1, click_count: 1 },
        { type: 'mouse_up', x, y, button: 'left', buttons: 0, click_count: 1 },
      ]).catch(fail)
    })
    image.addEventListener('wheel', (event) => {
      event.preventDefault()
      const frame = state.browser.frame
      if (!frame) return
      void browserEvents([{ type: 'wheel', x: Number(frame.viewport_width || 800) / 2, y: Number(frame.viewport_height || 600) / 2, delta_x: event.deltaX, delta_y: event.deltaY }]).catch(fail)
    }, { passive: false })
  }

  async function browserEvents(events) {
    const id = sessionId()
    if (state.browser.token === '') throw new Error('Take browser control first.')
    await api(`/v1/sessions/${id}/browser/input`, { method: 'POST', body: JSON.stringify({ control_token: state.browser.token, events }) })
  }

  function boot() {
    const start = () => {
      ensureDom()
      setInterval(() => {
        if (!state.open) return
        const current = sessionId()
        if (state.session !== current) {
          state.session = current
          void load()
        }
      }, 1000)
    }
    if (document.body) start()
    else document.addEventListener('DOMContentLoaded', start, { once: true })
  }

  boot()
})()
