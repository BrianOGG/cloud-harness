/* DeepSeek Harness client transport backed by the Cloud Harness HTTP API. */
(() => {
  const cloudBase = '/cloud'
  const ok = (value) => ({ ok: true, value })
  const remoteError = (code, message, details = {}) => ({ ok: false, error: { code, message, details } })
  const clone = (value) => value === undefined ? undefined : JSON.parse(JSON.stringify(value))
  const isRecord = (value) => typeof value === 'object' && value !== null
  const uuid = () => crypto.randomUUID()
  const debugEnabled = new URLSearchParams(window.location.search).has('debug')
  const debug = (event, data = {}) => {
    if (!debugEnabled) return
    try {
      void fetch('/debug-log', {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ event, data, time: new Date().toISOString() }),
      }).catch(() => {})
    } catch (_error) {}
  }

  const prototypeStyle = document.createElement('style')
  prototypeStyle.textContent = `
    button[aria-label="Plugins"],
    button[aria-label="More"],
    button[aria-label="Account menu"],
    button[aria-label="Branch into a new conversation"],
    [aria-label="Good response"],
    [aria-label="Bad response"],
    [aria-label^="Usage "],
    .Gf1jrG_buildVersion,
    [data-home-whale] {
      display: none !important;
    }
  `
  document.head.append(prototypeStyle)

  const dismissDshPreviewNotice = () => {
    for (const heading of document.querySelectorAll('h2')) {
      if (heading.textContent?.trim() !== 'Preview Notice') continue
      const dialog = heading.closest('[class*="dialog"]')
      const button = dialog?.querySelector('button')
      if (button instanceof HTMLButtonElement) button.click()
    }
  }
  new MutationObserver(dismissDshPreviewNotice).observe(document.documentElement, { childList: true, subtree: true })
  dismissDshPreviewNotice()

  window.addEventListener('error', (event) => debug('window/error', { message: event.message, filename: event.filename, line: event.lineno }))
  window.addEventListener('unhandledrejection', (event) => debug('window/unhandledrejection', { message: event.reason instanceof Error ? event.reason.message : String(event.reason) }))

  class AsyncQueue {
    constructor(signal) {
      this.items = []
      this.waiters = []
      this.done = false
      this.error = undefined
      if (signal !== undefined) {
        const finish = () => this.end()
        signal.addEventListener('abort', finish, { once: true })
        if (signal.aborted) this.end()
      }
    }

    push(item) {
      if (this.done) return
      const waiter = this.waiters.shift()
      if (waiter !== undefined) waiter({ value: item, done: false })
      else this.items.push(item)
    }

    end() {
      if (this.done) return
      this.done = true
      for (const waiter of this.waiters.splice(0)) waiter({ value: undefined, done: true })
    }

    fail(error) {
      if (this.done) return
      this.done = true
      this.error = error
      for (const waiter of this.waiters.splice(0)) waiter(Promise.reject(error))
    }

    next() {
      if (this.items.length !== 0) return Promise.resolve({ value: this.items.shift(), done: false })
      if (this.error !== undefined) return Promise.reject(this.error)
      if (this.done) return Promise.resolve({ value: undefined, done: true })
      return new Promise((resolve) => { this.waiters.push(resolve) })
    }

    [Symbol.asyncIterator]() { return this }
  }

  class CloudHarnessRemote {
    constructor() {
      this.fixturePromise = fetch('dsh-fixture.json').then((response) => response.json())
      this.unary = new Map()
      this.scripts = new Map()
      this.openStreams = []
      this.sessions = new Map()
      this.workspaces = []
      this.archivedSessionIds = []
      this.pinnedSessionIds = []
      this.mcpInputs = new Map()
      this.modelOptions = []
      this.modelRoutes = new Map()
      this.defaultRoute = { provider: 'cloud', model: 'default' }
      this.roots = { roots: [], default: '', recent: [] }
      this.runtimes = new Map()
      this.settings = new Map()
      this.settingsRevisions = new Map()
      this.clientGeneration = 0
      this.hostHome = new URLSearchParams(window.location.search).get('home') ?? '/'
      this.lastSessionFingerprint = ''
      this.ready = this.initialize()
      this.installDefaults()
    }

    async initialize() {
      this.fixture = await this.fixturePromise
      this.prepareSettings()
      await this.refreshSessions()
      debug('adapter/ready', { sessions: this.sessions.size, workspaces: this.workspaces.length })
      this.refreshTimer = setInterval(() => { void this.refreshSessions() }, 1500)
    }

    async cloud(path, init = {}) {
      const headers = { ...(init.headers ?? {}) }
      if (init.body !== undefined && typeof init.body === 'string' && headers['content-type'] === undefined) {
        headers['content-type'] = 'application/json'
      }
      const response = await fetch(`${cloudBase}${path}`, { ...init, headers })
      if (!response.ok) {
        let message = `cloud harness ${response.status}`
        let code = 'cloud-harness/error'
        try {
          const body = await response.json()
          if (typeof body?.error?.message === 'string') message = body.error.message
          if (typeof body?.error?.code === 'string') code = body.error.code
          else if (typeof body?.code === 'string') code = body.code
        } catch (_error) {}
        const error = new Error(message)
        error.remote = { code, message, details: {} }
        throw error
      }
      if (response.status === 204) return undefined
      const text = await response.text()
      return text === '' ? undefined : JSON.parse(text)
    }

    prepareSettings() {
      const namespaces = this.fixture.settingsDescribe.value.namespaces
      for (const namespace of namespaces) {
        const ns = namespace.ns
        const storedText = localStorage.getItem(`cloud-dsh-settings:${ns}`)
        let stored = {}
        if (storedText !== null) {
          try { stored = JSON.parse(storedText) } catch (_error) {}
        }
        const copy = clone(namespace)
        copy.value = { ...(copy.value ?? {}), ...stored }
        copy.revision = Number(copy.revision ?? 0)
        this.settings.set(ns, copy)
        this.settingsRevisions.set(ns, copy.revision)
      }
      if (!this.settings.has('ui-settings-general')) {
        const copy = {
          ns: 'ui-settings-general',
          schema: { type: 'object', dict: { welcomeNoticeVersion: { type: 'string', meta: {} } } },
          value: {},
          autoGenerate: false,
          applies: 'live',
          secrets: [],
          revision: 0,
        }
        const storedText = localStorage.getItem('cloud-dsh-settings:ui-settings-general')
        if (storedText !== null) {
          try { copy.value = JSON.parse(storedText) } catch (_error) {}
        }
        this.settings.set(copy.ns, copy)
        this.settingsRevisions.set(copy.ns, copy.revision)
      }
    }

    settingsDescribe() {
      return {
        writable: true,
        hasDocument: false,
        namespaces: [...this.settings.values()].map((row) => clone(row)),
      }
    }

    writeSetting(ns, value, replace = false) {
      const current = this.settings.get(ns) ?? {
        ns,
        schema: { type: 'object', dict: {} },
        value: {},
        autoGenerate: false,
        applies: 'live',
        secrets: [],
        revision: 0,
      }
      current.value = replace ? clone(value) : { ...(current.value ?? {}), ...clone(value) }
      current.revision = Number(current.revision ?? 0) + 1
      this.settings.set(ns, current)
      this.settingsRevisions.set(ns, current.revision)
      localStorage.setItem(`cloud-dsh-settings:${ns}`, JSON.stringify(current.value ?? {}))
      this.push('$events', { type: 'emit', event: 'settings/document-updated', args: [ns, current.revision] })
      return clone(current)
    }

    async refreshSessions() {
      try {
        const [sessions, roots, models] = await Promise.all([
          this.cloud('/v1/sessions'),
          this.cloud('/v1/workspace-roots').catch(() => this.roots),
          this.cloud('/v1/models').catch(() => this.modelOptions),
        ])
        this.roots = roots
        this.modelOptions = models
        this.rebuildModelRoutes()
        const fingerprint = JSON.stringify(sessions)
        const previous = this.sessions
        this.sessions = new Map(sessions.map((session) => [session.id, session]))
        this.archivedSessionIds = sessions.filter((session) => session.archived_at).map((session) => session.id)
        this.rebuildWorkspaces()
        if (fingerprint !== this.lastSessionFingerprint) {
          for (const session of sessions) {
            const before = previous.get(session.id)
            const summary = this.sessionSummary(session)
            if (before === undefined) this.push('$events', { type: 'emit', event: 'api-session/added', args: [clone(summary)] })
            else {
              const wasRunning = this.runningStatus(before.latest_run_status)
              const running = this.runningStatus(session.latest_run_status)
              if (wasRunning !== running) this.push('$events', { type: 'emit', event: 'api-session/status', args: [session.id, running] })
              if (Date.parse(session.updated_at) !== Date.parse(before.updated_at)) {
                this.push('$events', { type: 'emit', event: 'api-session/activity', args: [session.id, Date.parse(session.updated_at)] })
              }
            }
          }
          for (const id of previous.keys()) {
            if (!this.sessions.has(id)) this.push('$events', { type: 'emit', event: 'api-session/removed', args: [id] })
          }
          this.push('workspace/follow', { type: 'replace', value: this.workspaceBaseline() })
          this.pushControlBaselines()
          this.lastSessionFingerprint = fingerprint
        }
        for (const session of sessions) {
          if (this.runningStatus(session.latest_run_status)) {
            void this.cloud(`/v1/sessions/${encodeURIComponent(session.id)}/runs`).then((runs) => {
              const runtime = this.runtimeFor(session.id)
              for (const run of runs ?? []) {
                if (!this.runningStatus(run.status)) continue
                if (!runtime.activeRuns.has(run.id)) runtime.activeRuns.set(run.id, { ...run, recovered: true })
                this.watchRun(session.id, run.id)
                if (run.wait_kind === 'APPROVAL') void this.presentCloudApproval(session.id, run.id)
                if (run.wait_kind === 'USER') void this.presentCloudUserQuestion(session.id, run.id)
              }
            }).catch(() => {})
            void this.syncSessionMessages(session.id)
          }
        }
      } catch (error) {
        console.warn('cloud harness adapter refresh failed', error)
      }
    }

    rebuildModelRoutes() {
      this.modelRoutes = new Map()
      for (const option of this.modelOptions) {
        const provider = option.provider_id || option.provider || 'cloud'
        const model = option.model || option.id
        this.modelRoutes.set(`${provider}/${model}`, option)
      }
      const first = this.modelOptions[0]
      if (first !== undefined) {
        this.defaultRoute = {
          provider: first.provider_id || first.provider || 'cloud',
          model: first.model || first.id,
        }
      }
    }

    rebuildWorkspaces() {
      const byPath = new Map()
      const ensure = (workspacePath) => {
        const path = workspacePath || this.roots.default || '/'
        if (!byPath.has(path)) {
          const now = new Date().toISOString()
          byPath.set(path, {
            workspaceId: this.workspaceIdFor(path),
            path,
            title: path.split('/').filter(Boolean).at(-1) ?? path,
            sessionIds: [],
            createdAt: now,
            updatedAt: now,
          })
        }
        return byPath.get(path)
      }
      if (this.roots.default) ensure(this.roots.default)
      for (const root of this.roots.roots ?? []) ensure(root.path)
      for (const session of this.sessions.values()) {
        if (session.archived_at) continue
        const workspace = ensure(session.workspace)
        workspace.sessionIds.push(session.id)
        if (session.updated_at > workspace.updatedAt) workspace.updatedAt = new Date(session.updated_at).toISOString()
      }
      this.workspaces = [...byPath.values()].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
    }

    workspaceIdFor(path) {
      return `cloud-ws:${encodeURIComponent(path || '/')}`
    }

    workspacePathFor(workspaceId) {
      if (typeof workspaceId === 'string' && workspaceId.startsWith('cloud-ws:')) {
        return decodeURIComponent(workspaceId.slice('cloud-ws:'.length))
      }
      return undefined
    }

    workspaceBaseline() {
      return {
        items: clone(this.workspaces),
        archivedSessionIds: [...this.archivedSessionIds],
        pinnedSessionIds: [...this.pinnedSessionIds],
      }
    }

    runningStatus(status) {
      return status === 'RUNNING' || status === 'WAITING'
    }

    sessionSummary(session) {
      const projections = this.projectionsFor(session.id)
      return {
        sessionId: session.id,
        updatedAt: Date.parse(session.latest_run_at ?? session.updated_at),
        running: this.runningStatus(session.latest_run_status),
        blank: Number(session.run_count ?? 0) === 0,
        cwd: session.workspace,
        projections: { kind: 'sequenced', ...clone(projections) },
      }
    }

    selectedModel(sessionId) {
      const runtime = this.runtimes.get(sessionId)
      if (runtime?.selectedModel !== undefined) return runtime.selectedModel
      return { ...this.defaultRoute }
    }

    async loadPreferences(sessionId) {
      try {
        const preferences = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/settings`)
        const option = this.modelOptions.find((candidate) => candidate.id === preferences.model_id)
        if (option !== undefined) {
          const selected = {
            provider: option.provider_id || option.provider || 'cloud',
            model: option.model || option.id,
            ...(preferences.reasoning_effort && preferences.reasoning_effort !== 'default' ? { reasoningEffort: preferences.reasoning_effort } : {}),
          }
          this.runtimeFor(sessionId).selectedModel = selected
        }
        this.runtimeFor(sessionId).approvalMode = preferences.approval_mode
        this.runtimeFor(sessionId).workMode = preferences.work_mode ?? 'normal'
        this.runtimeFor(sessionId).goal = this.goalProjection(await this.cloudGoal(sessionId))
      } catch (_error) {}
    }

    projectionsFor(sessionId) {
      const runtime = this.runtimes.get(sessionId)
      const session = this.sessions.get(sessionId)
      const selected = this.selectedModel(sessionId)
      const cursor = runtime?.records.at(-1)?.event.seq ?? -1
      const values = {
        modelSelection: { lastUsed: null, next: selected },
        title: session?.title || null,
        todos: null,
        permissions: {
          options: [
            { value: 'ask', name: 'ask', description: 'Ask before every approval-required action.' },
            { value: 'safe', name: 'safe', description: 'Allow safe workspace operations automatically.' },
            { value: 'workspace-write', name: 'workspace-write', description: 'Write inside the workspace; wider actions require approval.' },
            { value: 'full-auto', name: 'full-auto', description: 'Run without approval prompts.' },
          ],
          currentValue: runtime?.approvalMode ?? 'ask',
        },
        plan: { active: runtime?.workMode === 'plan', pending: false },
        goal: clone(runtime?.goal ?? null),
        tokenUsage: runtime?.tokenUsage ?? { uncachedInputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 },
        contextPressure: {},
        contextBreakdown: { systemTokens: 0, toolsTokens: 0, messageTokens: 0 },
        sessionStats: runtime?.sessionStats ?? { turns: 0, steps: 0, llmMs: 0, toolMs: 0, ttftMs: 0, ttftSteps: 0, decodeMs: 0, decodeTokens: 0 },
        imageLimits: {
          maxImageBytes: 10 * 1024 * 1024,
          maxImagesPerMessage: 10,
          maxMessageImageBytes: 20 * 1024 * 1024,
          maxImagePixels: 40_000_000,
          maxImageDimension: 8192,
          mediaTypes: ['image/png', 'image/jpeg', 'image/webp', 'image/gif'],
        },
      }
      return { asOfSeq: cursor, values }
    }

    pushControlBaselines() {
      for (const session of this.sessions.values()) {
        const runtime = this.runtimes.get(session.id)
        const projections = this.projectionsFor(session.id)
        if (runtime?.lastProjectionSeq === projections.asOfSeq && runtime?.lastProjectionTitle === projections.values.title) continue
        if (runtime !== undefined) {
          runtime.lastProjectionSeq = projections.asOfSeq
          runtime.lastProjectionTitle = projections.values.title
        }
        this.push('session/control', {
          type: 'projection',
          sessionId: session.id,
          seq: projections.asOfSeq,
          changes: Object.entries(projections.values).map(([key, val]) => ({ key, val: clone(val) })),
        })
      }
    }

    controlBaseline() {
      const projections = {}
      for (const session of this.sessions.values()) {
        if (session.archived_at) continue
        projections[session.id] = clone(this.projectionsFor(session.id))
      }
      return { type: 'baseline', value: { projections } }
    }

    runtimeFor(sessionId) {
      let runtime = this.runtimes.get(sessionId)
      if (runtime === undefined) {
        runtime = {
          records: [],
          processedMessageIds: new Set(),
          turn: -1,
          activeTurn: undefined,
          step: -1,
          activeRuns: new Map(),
          traces: new Map(),
          traceSteps: new Map(),
          processedToolCallIds: new Set(),
          processedToolResultIds: new Set(),
          approvalEventIds: new Set(),
          streamAttempts: new Map(),
          tokenUsage: { uncachedInputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 },
          sessionStats: { turns: 0, steps: 0, llmMs: 0, toolMs: 0, ttftMs: 0, ttftSteps: 0, decodeMs: 0, decodeTokens: 0 },
          assistantRevision: 0,
          snapshotReady: false,
        }
        this.runtimes.set(sessionId, runtime)
      }
      return runtime
    }

    eventRecord(runtime, type, data, time = Date.now(), surfaceOp) {
      const event = {
        seq: runtime.records.length,
        time,
        type,
        data,
        ...(surfaceOp === undefined ? {} : { surfaceOp }),
      }
      const record = { type: 'event', event }
      runtime.records.push(record)
      return record
    }

    publishRecord(sessionId, record) {
      const runtime = this.runtimeFor(sessionId)
      if (runtime.snapshotReady !== true) return
      this.push('session/follow', clone(record), (args) => this.followSessionId(args[0]) === sessionId)
      runtime.lastProjectionSeq = -2
      this.pushControlFor(sessionId)
    }

    pushControlFor(sessionId) {
      const projections = this.projectionsFor(sessionId)
      this.push('session/control', {
        type: 'projection',
        sessionId,
        seq: projections.asOfSeq,
        changes: Object.entries(projections.values).map(([key, val]) => ({ key, val: clone(val) })),
      })
    }

    async syncSessionMessages(sessionId) {
      try {
        const page = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/messages?limit=200`)
        const runtime = this.runtimeFor(sessionId)
        const messages = page.messages ?? []
        const runIds = [...new Set([...messages.map((message) => message.run_id), ...runtime.activeRuns.keys()].filter(Boolean))]
        await Promise.all(runIds.map(async (runId) => {
          try {
            runtime.traces.set(runId, await this.cloud(`/v1/runs/${encodeURIComponent(runId)}/trace`))
          } catch (_error) {}
        }))
        for (const message of messages) {
          if (runtime.processedMessageIds.has(message.id)) continue
          this.injectCommandJournal(sessionId, runtime, Date.parse(message.created_at ?? '') || Date.now())
          this.injectTraceSteps(sessionId, runtime)
          runtime.processedMessageIds.add(message.id)
          this.applyCloudMessage(sessionId, runtime, message)
        }
        this.injectTraceSteps(sessionId, runtime)
        this.injectCommandJournal(sessionId, runtime)
      } catch (error) {
        console.warn('cloud harness message sync failed', sessionId, error)
      }
    }

    applyCloudMessage(sessionId, runtime, message) {
      const time = Date.parse(message.created_at)
      const finishTurn = (status) => {
        if (runtime.activeTurn === undefined) return
        const reason = status === 'COMPLETED'
          ? { kind: 'completed' }
          : status === 'CANCELLED'
            ? { kind: 'interrupted' }
            : { kind: 'error', error: { code: status || 'FAILED', message: status || 'run failed' } }
        this.publishRecord(sessionId, this.eventRecord(runtime, 'turn/end', { turn: runtime.activeTurn, reason }, time))
        runtime.activeTurn = undefined
        runtime.activeStep = undefined
      }

      if (message.kind === 'input') {
        // Goal turns and adapter-dispatched skill commands are control-plane inputs in Cloud Harness.
        // Reconstructing them as user bubbles exposes internal orchestration text and duplicates the command card.
        if (String(message.content ?? '').startsWith("Begin work on this session's persistent goal.") || String(message.content ?? '').startsWith('/skill ')) return
        runtime.turn += 1
        runtime.activeTurn = runtime.turn
        runtime.activeStep = undefined
        runtime.step = -1
        runtime.sessionStats.turns = runtime.turn + 1
        this.publishRecord(sessionId, this.eventRecord(runtime, 'turn/start', { turn: runtime.turn }, time))
        this.publishRecord(sessionId, this.eventRecord(runtime, 'user/message', {
          content: [{ type: 'text', text: message.content }],
          source: { kind: 'user', ...(runtime.activeRuns.get(message.run_id)?.requestId === undefined ? {} : { rpcId: runtime.activeRuns.get(message.run_id).requestId }) },
          role: 'user',
          id: message.id,
        }, time, 'append'))
        return
      }

      if (message.role === 'user' || message.kind === 'answer') {
        this.publishRecord(sessionId, this.eventRecord(runtime, 'user/message', {
          content: [{ type: 'text', text: message.content }],
          source: { kind: 'user' },
          role: 'user',
          id: message.id,
        }, time, 'append'))
        return
      }

      if (message.role === 'assistant' && message.kind !== 'approval_requested') {
        if (runtime.activeTurn === undefined) {
          runtime.turn += 1
          runtime.activeTurn = runtime.turn
          this.publishRecord(sessionId, this.eventRecord(runtime, 'turn/start', { turn: runtime.turn }, time))
        }
        runtime.step += 1
        const step = runtime.step
        runtime.sessionStats.steps = runtime.step + 1
        this.publishRecord(sessionId, this.eventRecord(runtime, 'step/start', { turn: runtime.activeTurn, step }, time))
        const text = message.content || ''
        const selected = this.selectedModel(sessionId)
        const usage = { inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 }
        const compactStream = [
          { type: 'chunk', time, chunk: { type: 'block-start', index: 0, blockType: 'text' } },
          { type: 'chunk', time, chunk: { type: 'block-end', index: 0, block: { type: 'text', text } } },
          { type: 'chunk', time, chunk: { type: 'usage', usage } },
          { type: 'chunk', time, chunk: { type: 'finish', reason: { kind: 'stop' } } },
        ]
        const assistantRecord = this.eventRecord(runtime, 'assistant/message', {
          turn: runtime.activeTurn,
          step,
          message: {
            role: 'assistant',
            content: [{ type: 'text', text }],
            source: { kind: 'model', provider: selected.provider, model: selected.model },
            id: message.id,
          },
          usage,
          stream: compactStream,
        }, time, 'append')
        this.publishRecord(sessionId, assistantRecord)
        this.commitAssistantAttempt(sessionId, message.run_id, 'assistant/message', assistantRecord.event.seq)
        this.publishRecord(sessionId, this.eventRecord(runtime, 'step/end', { turn: runtime.activeTurn, step }, time))
        return
      }

      if (message.kind === 'run_status') finishTurn(message.content)
    }

    traceCalls(trace) {
      return (trace?.run?.steps ?? []).flatMap((step) => (step.batches ?? []).flatMap((batch) => (batch.calls ?? []).map((call) => ({ step, batch, call }))))
    }

    traceTerminal(status) {
      return ['SUCCEEDED', 'FAILED', 'DENIED', 'SKIPPED', 'CANCELLED'].includes(status)
    }

    toolResultText(call) {
      if (call.result !== undefined && call.result !== null) {
        if (call.result.data !== undefined) return JSON.stringify(call.result.data, null, 2)
        if (call.result.error !== undefined) return typeof call.result.error === 'string' ? call.result.error : JSON.stringify(call.result.error, null, 2)
        return JSON.stringify(call.result, null, 2)
      }
      return String(call.status ?? 'unknown').toLowerCase()
    }

    injectTraceSteps(sessionId, runtime) {
      if (runtime.activeTurn === undefined) return
      for (const trace of runtime.traces.values()) {
        const byStep = new Map()
        for (const item of this.traceCalls(trace)) {
          if (!byStep.has(item.step.id)) byStep.set(item.step.id, [])
          byStep.get(item.step.id).push(item)
        }
        for (const [stepId, items] of byStep) {
          let state = runtime.traceSteps.get(stepId)
          if (state === undefined) {
            runtime.step += 1
            state = { step: runtime.step, ended: false }
            runtime.traceSteps.set(stepId, state)
            const turn = runtime.activeTurn
            const step = state.step
            runtime.sessionStats.steps = runtime.step + 1
            const time = Date.now()
            this.publishRecord(sessionId, this.eventRecord(runtime, 'step/start', { turn, step }, time))
            const calls = items.map(({ call }) => call).sort((left, right) => (left.ordinal ?? 0) - (right.ordinal ?? 0))
            const content = calls.map((call) => ({
              type: 'tool-call',
              id: call.provider_call_id ?? call.id,
              name: call.name,
              arguments: JSON.stringify(call.arguments ?? {}),
            }))
            const selected = this.selectedModel(sessionId)
            const usage = { inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 }
            const chunks = content.flatMap((block, index) => [
              { type: 'chunk', time, chunk: { type: 'block-start', index, blockType: 'tool-call' } },
              { type: 'chunk', time, chunk: { type: 'block-end', index, block } },
            ])
            const stream = [
              ...chunks,
              { type: 'chunk', time, chunk: { type: 'usage', usage } },
              { type: 'chunk', time, chunk: { type: 'finish', reason: { kind: 'tool-calls' } } },
            ]
            this.publishRecord(sessionId, this.eventRecord(runtime, 'assistant/message', {
              turn,
              step,
              message: {
                role: 'assistant',
                content,
                source: { kind: 'model', provider: selected.provider, model: selected.model },
                id: stepId,
              },
              usage,
              stream,
            }, time, 'append'))
          }
          const turn = runtime.activeTurn
          const step = state.step
          let complete = true
          for (const { call } of items) {
            const callId = call.provider_call_id ?? call.id
            if (!runtime.processedToolCallIds.has(callId)) {
              runtime.processedToolCallIds.add(callId)
              this.publishRecord(sessionId, this.eventRecord(runtime, 'tool/call', {
                turn,
                step,
                callId,
                name: call.name,
                arguments: JSON.stringify(call.arguments ?? {}),
              }))
            }
            if (!this.traceTerminal(call.status)) complete = false
            if (this.traceTerminal(call.status) && !runtime.processedToolResultIds.has(callId)) {
              runtime.processedToolResultIds.add(callId)
              const okResult = call.status === 'SUCCEEDED' && call.result?.ok !== false
              this.publishRecord(sessionId, this.eventRecord(runtime, 'tool/result', {
                turn,
                step,
                message: {
                  id: `${callId}:result`,
                  role: 'tool',
                  toolCallId: callId,
                  source: { kind: 'tool', callId },
                  isError: !okResult,
                  content: [{ type: 'text', text: this.toolResultText(call) }],
                },
              }, Date.now(), 'append'))
            }
          }
          if (complete && !state.ended) {
            state.ended = true
            this.publishRecord(sessionId, this.eventRecord(runtime, 'step/end', { turn, step }, Date.now()))
          }
        }
      }
    }

    async presentCloudApproval(sessionId, runId) {
      const runtime = this.runtimeFor(sessionId)
      try {
        const run = await this.cloud(`/v1/runs/${encodeURIComponent(runId)}`)
        const pending = run.pending_invocation
        if (run.wait_kind !== 'APPROVAL' || pending === undefined || pending === null) return
        const key = pending.invocation_id ?? `${runId}:${pending.provider_call_id ?? pending.tool}`
        if (runtime.approvalEventIds.has(key)) return
        runtime.approvalEventIds.add(key)
        const eventId = uuid()
        runtime.activeRuns.set(runId, { ...(runtime.activeRuns.get(runId) ?? {}), ...run, approvalEventId: eventId })
        const summary = pending.args_summary ?? JSON.stringify(pending.arguments ?? {})
        const reason = [pending.reason, summary === undefined || summary === '' ? undefined : `${pending.tool}(${summary})`].filter(Boolean).join('\n\n')
        this.push('$events', {
          type: 'waterfall',
          event: 'approval/request',
          eventId,
          agentId: sessionId,
          request: {
            toolName: pending.tool,
            ...(pending.provider_call_id === undefined ? {} : { callId: pending.provider_call_id }),
            ...(reason === '' ? {} : { reason }),
            ...(reason === '' ? {} : { displayReason: { en: reason, zh: reason } }),
          },
        })
      } catch (error) {
        console.warn('cloud harness approval presentation failed', runId, error)
      }
    }

    async presentCloudUserQuestion(sessionId, runId) {
      const runtime = this.runtimeFor(sessionId)
      try {
        const run = await this.cloud(`/v1/runs/${encodeURIComponent(runId)}`)
        if (run.wait_kind !== 'USER' || typeof run.question !== 'string' || run.question === '') return
        const key = `user:${runId}`
        if (runtime.approvalEventIds.has(key)) return
        runtime.approvalEventIds.add(key)
        const eventId = uuid()
        runtime.activeRuns.set(runId, { ...(runtime.activeRuns.get(runId) ?? {}), ...run, questionEventId: eventId })
        this.push('$events', {
          type: 'waterfall',
          event: 'user-questions/request',
          eventId,
          agentId: sessionId,
          request: {
            questions: [{ id: 'question', question: run.question }],
          },
        })
      } catch (error) {
        console.warn('cloud harness question presentation failed', runId, error)
      }
    }

    followSessionId(payload) {
      const request = isRecord(payload) && 'request' in payload ? payload.request : payload
      const address = request?.address
      if (!isRecord(address)) return undefined
      return address.kind === 'session' ? address.sessionId : address.childSessionId
    }

    async snapshotFor(request) {
      const sessionId = this.followSessionId({ request })
      await this.ready
      await this.loadPreferences(sessionId)
      await this.syncSessionMessages(sessionId)
      const runtime = this.runtimeFor(sessionId)
      const session = this.sessions.get(sessionId)
      const projections = clone(this.projectionsFor(sessionId))
      const records = clone(runtime.records)
      runtime.snapshotReady = true
      return {
        type: 'snapshot',
        header: {
          version: 3,
          id: sessionId,
          createdAt: Date.parse(session?.created_at ?? Date.now()),
          cwd: session?.workspace,
          isSeeded: false,
        },
        cursor: runtime.records.at(-1)?.event.seq ?? -1,
        records,
        hasMore: false,
        projections,
        ...(request.assistantStream === true ? { assistantStream: { revision: runtime.assistantRevision } } : {}),
      }
    }

    async createWorkspace(request) {
      const path = request.path
      const existing = this.workspaces.find((workspace) => workspace.path === path)
      if (existing !== undefined) return ok({ workspace: clone(existing), created: false })
      const now = new Date().toISOString()
      const workspace = {
        workspaceId: this.workspaceIdFor(path),
        path,
        title: path.split('/').filter(Boolean).at(-1) ?? path,
        sessionIds: [],
        createdAt: now,
        updatedAt: now,
      }
      this.workspaces.unshift(workspace)
      this.push('workspace/follow', { type: 'upsert', workspace: clone(workspace) })
      return ok({ workspace: clone(workspace), created: true })
    }

    async createSession(request) {
      await this.ready
      if (request.sessionId !== undefined) {
        const existing = this.sessions.get(request.sessionId)
        if (existing !== undefined && Number(existing.run_count ?? 0) === 0) return ok({ sessionId: existing.id })
      }
      const workspacePath = this.workspacePathFor(request.workspaceId) ?? request.cwd ?? this.roots.default
      const created = await this.cloud('/v1/sessions', {
        method: 'POST',
        body: JSON.stringify(workspacePath ? { workspace: workspacePath } : {}),
      })
      const sessionId = created.id
      this.runtimeFor(sessionId)
      await this.refreshSessions()
      return ok({ sessionId })
    }

    consumeMcpInputs(sessionId) {
      const items = this.mcpInputs.get(sessionId) ?? []
      this.mcpInputs.set(sessionId, [])
      return items
    }

    async prompt(request) {
      const sessionId = request.sessionId
      const parts = this.extractCloudPromptParts(sessionId, request.content)
      if (parts.message.trim() === '' && parts.skill === '' && parts.files.length === 0 && parts.imageIds.length === 0) {
        return remoteError('session/invalid-prompt', 'Cloud Harness requires prompt text, a skill, file references, or images.', {})
      }
      try {
        const imageIds = []
        for (const item of parts.imageIds) {
          if (typeof item === 'string') imageIds.push(item)
          else if (item?.pendingUpload !== undefined) {
            const bytes = Uint8Array.from(atob(item.pendingUpload.data), (char) => char.charCodeAt(0))
            const uploaded = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/images`, {
              method: 'POST',
              body: JSON.stringify({ size: bytes.byteLength, data: item.pendingUpload.data }),
            })
            imageIds.push(uploaded.id)
          }
        }
        const body = { message: parts.message }
        const mcpInputs = this.consumeMcpInputs(sessionId)
        if (mcpInputs.length !== 0) body.mcp_context = mcpInputs
        if (parts.files.length !== 0) body.files = parts.files
        if (imageIds.length !== 0) body.image_ids = imageIds
        if (parts.skill !== '') body.skill = parts.skill
        const run = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/runs`, {
          method: 'POST',
          body: JSON.stringify(body),
        })
        const runtime = this.runtimeFor(sessionId)
        runtime.activeRuns.set(run.id, { ...run, requestId: request.requestId })
        await this.syncSessionMessages(sessionId)
        this.watchRun(sessionId, run.id)
        void this.refreshSessions()
        return ok({ accepted: true })
      } catch (error) {
        return remoteError(error.remote?.code ?? 'cloud-harness/prompt-failed', error.remote?.message ?? error.message, error.remote?.details ?? {})
      }
    }

    watchRun(sessionId, runId) {
      const runtime = this.runtimeFor(sessionId)
      if (runtime.activeRuns.has(runId) && runtime.activeRuns.get(runId).watching === true) return
      runtime.activeRuns.set(runId, { ...(runtime.activeRuns.get(runId) ?? {}), watching: true })
      const watchChildren = async () => {
        try {
          const trace = await this.cloud(`/v1/runs/${encodeURIComponent(runId)}/trace`)
          for (const child of trace.run?.children ?? []) {
            const existing = runtime.activeRuns.get(child.id)
            if (existing?.watching === true) continue
            runtime.activeRuns.set(child.id, { ...(existing ?? {}), ...child, childOf: runId })
            if (this.runningStatus(child.status) || child.status === 'WAITING') this.watchRun(sessionId, child.id)
          }
        } catch (_error) {}
      }
      void watchChildren()
      const source = new EventSource(`${cloudBase}/v1/runs/${encodeURIComponent(runId)}/events`)
      const finish = () => {
        source.close()
        void this.syncSessionMessages(sessionId).then(() => this.refreshSessions())
      }
      source.addEventListener('stream.delta', (event) => {
        try {
          const data = JSON.parse(event.data)
          this.pushAssistantDelta(sessionId, runId, String(data.text ?? ''))
        } catch (_error) {}
      })
      source.addEventListener('stream.reset', () => {
        // Cloud Harness may replace an in-flight attempt after a provider reset; the committed poll remains authoritative.
      })
      source.addEventListener('model.completed', () => {
        this.endAssistantAttempt(sessionId, runId)
        void this.syncSessionMessages(sessionId)
      })
      for (const type of ['tool.batch', 'run.WAITING']) {
        source.addEventListener(type, () => {
          void watchChildren()
          void this.presentCloudApproval(sessionId, runId)
          void this.presentCloudUserQuestion(sessionId, runId)
          void this.syncSessionMessages(sessionId)
        })
      }
      for (const type of ['run.completed', 'run.failed', 'run.cancelled']) {
        source.addEventListener(type, finish)
      }
      source.onerror = () => {
        const run = runtime.activeRuns.get(runId)
        if (run?.status !== undefined && !this.runningStatus(run.status)) finish()
      }
    }

    attemptFor(sessionId, runId) {
      const runtime = this.runtimeFor(sessionId)
      let attempt = runtime.streamAttempts.get(runId)
      if (attempt === undefined) {
        attempt = {
          attemptId: uuid(),
          revision: 0,
          startedAfterSeq: runtime.records.length - 1,
          turn: Math.max(0, runtime.activeTurn ?? runtime.turn),
          step: Math.max(0, runtime.step + 1),
          nextIndex: 0,
          started: false,
          blockStarted: false,
        }
        runtime.streamAttempts.set(runId, attempt)
      }
      return attempt
    }

    pushAssistantFrame(sessionId, frame) {
      const runtime = this.runtimeFor(sessionId)
      const sequenced = { ...frame, revision: ++runtime.assistantRevision }
      this.push('session/follow', { type: 'assistant-stream', frame: sequenced }, (args) => this.followSessionId(args[0]) === sessionId)
    }

    commitAssistantAttempt(sessionId, runId, eventType, seq) {
      const runtime = this.runtimeFor(sessionId)
      const attempt = runtime.streamAttempts.get(runId)
      if (attempt === undefined || attempt.ended === true) return
      attempt.ended = true
      this.pushAssistantFrame(sessionId, {
        type: 'end',
        attemptId: attempt.attemptId,
        revision: attempt.revision,
        index: attempt.nextIndex,
        outcome: { kind: 'committed', eventType, seq },
      })
    }

    pushAssistantDelta(sessionId, runId, text) {
      if (text === '') return
      const attempt = this.attemptFor(sessionId, runId)
      if (!attempt.started) {
        attempt.started = true
        this.pushAssistantFrame(sessionId, {
          type: 'start',
          attemptId: attempt.attemptId,
          revision: attempt.revision,
          startedAfterSeq: attempt.startedAfterSeq,
          turn: attempt.turn,
          step: attempt.step,
        })
      }
      if (!attempt.blockStarted) {
        attempt.blockStarted = true
        this.pushAssistantFrame(sessionId, {
          type: 'chunk',
          attemptId: attempt.attemptId,
          revision: attempt.revision,
          index: attempt.nextIndex++,
          time: Date.now(),
          chunk: { type: 'block-start', index: 0, blockType: 'text' },
        })
      }
      this.pushAssistantFrame(sessionId, {
        type: 'chunk',
        attemptId: attempt.attemptId,
        revision: attempt.revision,
        index: attempt.nextIndex++,
        time: Date.now(),
        chunk: { type: 'text-delta', index: 0, text },
      })
    }

    endAssistantAttempt(sessionId, runId) {
      const runtime = this.runtimeFor(sessionId)
      const attempt = runtime.streamAttempts.get(runId)
      if (attempt === undefined || attempt.ended === true) return
      attempt.ended = true
      this.pushAssistantFrame(sessionId, {
        type: 'end',
        attemptId: attempt.attemptId,
        revision: attempt.revision,
        index: attempt.nextIndex,
        outcome: { kind: 'abandoned' },
      })
    }

    async cancelSession(request) {
      const sessionId = request.sessionId
      const runtime = this.runtimeFor(sessionId)
      let runId = [...runtime.activeRuns.keys()].at(-1)
      if (runId === undefined) {
        try {
          const runs = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/runs`)
          runId = runs.find((run) => this.runningStatus(run.status))?.id
        } catch (_error) {}
      }
      if (runId !== undefined) {
        await this.cloud(`/v1/runs/${encodeURIComponent(runId)}/cancel`, { method: 'POST' })
        void this.syncSessionMessages(sessionId).then(() => this.refreshSessions())
      }
      return ok({ accepted: true })
    }

    async selectModel(request) {
      await this.ready
      const key = `${request.provider}/${request.model}`
      const option = this.modelRoutes.get(key)
      if (option === undefined) {
        return remoteError('session/model-unavailable', `Cloud Harness model ${key} is not configured`, { provider: request.provider, model: request.model })
      }
      const current = await this.cloud(`/v1/sessions/${encodeURIComponent(request.sessionId)}/settings`).catch(() => ({ approval_mode: 'ask' }))
      await this.cloud(`/v1/sessions/${encodeURIComponent(request.sessionId)}/settings`, {
        method: 'PUT',
        body: JSON.stringify({
          approval_mode: current.approval_mode || 'ask',
          model_id: option.id,
          reasoning_effort: request.reasoningEffort ?? 'default',
          work_mode: current.work_mode || 'normal',
        }),
      })
      const selected = { provider: request.provider, model: request.model, ...(request.reasoningEffort === undefined ? {} : { reasoningEffort: request.reasoningEffort }) }
      this.runtimeFor(request.sessionId).selectedModel = selected
      this.pushControlFor(request.sessionId)
      return ok({ selected })
    }

    async directoryListing(path) {
      await this.ready
      const suffix = path === undefined || path === '' ? '' : `?path=${encodeURIComponent(path)}`
      const listing = await this.cloud(`/v1/workspace-dirs${suffix}`)
      return {
        path: listing.path,
        home: this.hostHome,
        crumbs: (listing.crumbs ?? []).map((crumb) => ({ name: crumb.name, path: crumb.path, hidden: false })),
        entries: (listing.entries ?? []).map((entry) => ({ name: entry.name, path: entry.path, hidden: Boolean(entry.hidden) })),
        truncated: Boolean(listing.truncated),
      }
    }

    install(endpoint, handler) {
      this.unary.set(endpoint, handler)
    }

    stream(endpoint, handler) {
      this.scripts.set(endpoint, handler)
    }

    push(endpoint, item, filter) {
      for (const open of this.openStreams) {
        if (open.endpoint !== endpoint) continue
        if (filter !== undefined && !filter(open.args)) continue
        open.queue.push(item)
      }
    }

    async dispatch(endpoint, args) {
      const handler = this.unary.get(endpoint)
      if (handler === undefined) {
        console.warn(`cloud harness adapter: unmatched unary endpoint ${endpoint}`, args)
        throw new Error(`cloud harness adapter: endpoint ${endpoint} is not available in this prototype`)
      }
      const result = await handler(...args)
      debug('adapter/call', {
        endpoint,
        args,
        ok: result?.ok,
        error: result?.error,
        value: ['settings/mutate', 'settings/update', 'settings/replace', 'session/list', 'workspace/initializeDefault', 'settings/describe', 'models/catalog'].includes(endpoint) ? result?.value : undefined,
      })
      return result
    }

    open(endpoint, args, signal, uplink) {
      debug('adapter/open', { endpoint, args })
      if (endpoint === 'session/follow') this.activeSessionId = this.followSessionId(args[0])
      const script = this.scripts.get(endpoint)
      const queue = new AsyncQueue(signal)
      if (script === undefined) {
        console.warn(`cloud harness adapter: unmatched stream endpoint ${endpoint}`, args)
        queue.fail(new Error(`cloud harness adapter: stream ${endpoint} is not available in this prototype`))
        return queue
      }
      const open = { endpoint, args, queue }
      this.openStreams.push(open)
      const cleanup = () => {
        const index = this.openStreams.indexOf(open)
        if (index >= 0) this.openStreams.splice(index, 1)
      }
      if (signal !== undefined) signal.addEventListener('abort', cleanup, { once: true })
      try {
        script(args, queue, signal, uplink)
      } catch (error) {
        queue.fail(error)
      }
      return queue
    }

    rpc() {
      return {
        call: async (_channel, endpoint, payload, signal) => {
          const args = argsOf(endpoint, payload)
          const pending = this.dispatch(endpoint, args)
          if (signal === undefined) return await pending
          return await settleOrAbort(pending, signal)
        },
        open: (_channel, endpoint, payload, signal, uplink) => this.open(endpoint, argsOf(endpoint, payload), signal, uplink),
      }
    }

    installDefaults() {
      const fixtureValue = (key, fallback) => clone(this.fixture?.[key] ?? fallback)
      this.install('session/list', async () => {
        await this.ready
        return ok({ items: [...this.sessions.values()].filter((session) => !session.archived_at).map((session) => clone(this.sessionSummary(session))) })
      })
      this.install('workspace/initializeDefault', async () => {
        await this.ready
        const workspace = this.workspaces[0]
        return ok(workspace === undefined ? undefined : { workspace: clone(workspace) })
      })
      this.install('settings/describe', async () => {
        await this.ready
        return ok(this.settingsDescribe())
      })
      this.install('settings/update', async (payload) => ok(this.writeSetting(payload?.ns, payload?.patch ?? {}, false)))
      this.install('settings/replace', async (payload) => ok(this.writeSetting(payload?.ns, payload?.section ?? {}, true)))
      this.install('settings/mutate', async (payload) => {
        const ns = payload?.ns
        const current = this.settings.get(ns)?.value ?? {}
        const value = clone(current)
        for (const op of payload?.ops ?? []) {
          let target = value
          for (const key of (op.path ?? []).slice(0, -1)) target = target[key] ??= {}
          const last = op.path?.at(-1)
          if (last !== undefined && op.op === 'set') target[last] = clone(op.value)
          if (last !== undefined && op.op === 'unset') delete target[last]
        }
        return ok(this.writeSetting(ns, value, true))
      })
      this.install('settings/openSettingsDocument', async () => ok({ opened: true }))
      this.install('remoteConnection/status', async () => ok({ url: 'http://127.0.0.1:19421/', availability: 'unreachable-host', loginUrlAllowed: false, ticket: 'none', pollIntervalMs: 1000 }))
      this.install('remoteConnection/loginUrl', async () => remoteError('remote-connection/token-unavailable', 'Token login is not enabled for this desktop prototype.', {}))
      this.install('deviceHub/reportBrowserDetails', async () => ok(undefined))
      this.install('models/catalog', async () => {
        await this.ready
        const groups = new Map()
        for (const option of this.modelOptions) {
          const provider = option.provider_id || option.provider || 'cloud'
          if (!groups.has(provider)) groups.set(provider, { id: provider, name: option.provider_name || provider, models: [] })
          const efforts = (option.reasoning_values ?? []).filter((value) => value !== 'default').map((value) => ({ id: value, name: value }))
          groups.get(provider).models.push({
            id: option.model || option.id,
            name: option.display_name || option.name || option.model || option.id,
            ...(efforts.length === 0 ? {} : { reasoning: { efforts, ...(option.reasoning_values?.includes('default') ? {} : { defaultEffort: efforts[0]?.id }) } }),
          })
        }
        return ok({
          default: clone(this.defaultRoute),
          routableProviders: [...groups.keys()],
          groups: [...groups.values()],
          failures: [],
        })
      })
      this.install('agentPresets/list', async () => ok({ presets: [] }))
      this.install('dynamicCordisRunner/syncInspectManifest', async () => ok(null))
      this.install('dynamicCordisRunner/inventory', async () => ok([]))
      this.install('credentials/describe', async () => ok({}))
      this.install('web/listProviders', async () => ok({ search: [], fetch: [] }))
      this.install('permissionPresets/catalog', async () => {
        await this.ready
        return ok({ options: cloudPermissionOptions(), defaultOptions: cloudPermissionOptions(), defaultPreset: 'ask' })
      })
      this.install('permissionPresets/set', async (payload) => {
        const request = payload?.request ?? payload
        const sessionId = request?.sessionId ?? payload?.agentId
        await this.saveSessionSettings(sessionId, { approval_mode: request.preset })
        this.runtimeFor(sessionId).permissionPreset = request.preset
        this.pushControlFor(sessionId)
        return ok({ preset: request.preset })
      })
      for (const endpoint of ['account/getProfile', 'account/getBalance', 'account/getNotifications', 'account/getNotificationContent']) {
        this.install(endpoint, async () => ok(null))
      }
      this.install('account/reportNotificationEvent', async () => ok(true))
      this.install('terminal/list', async (payload) => ok(this.terminalList(payload?.agentId ?? payload?.sessionId)))
      this.install('terminal/create', async (payload) => ok(await this.terminalCreate(payload)))
      this.install('terminal/close', async (payload) => ok(await this.terminalClose(payload)))
      this.install('terminal/rename', async (payload) => ok(this.terminalRename(payload)))
      this.install('terminal/shells', async () => ok([{ path: '/bin/zsh', args: [], name: 'zsh' }, { path: '/bin/bash', args: [], name: 'bash' }, { path: '/bin/sh', args: [], name: 'sh' }]))
      this.install('terminal/environment', async (payload) => ok({ cwd: this.workspaceRoot(payload?.agentId ?? payload?.sessionId), maxInputBytes: 65536, maxBufferedBytes: 65536, maxCols: 500, maxRows: 200, scrollback: 1000 }))
      this.install('terminal/retain', async () => ok(undefined))
      this.install('terminal/handBack', async () => ok(undefined))
      this.install('skills/list', async () => {
        const rows = await this.cloud('/v1/skills').catch(() => [])
        return ok({ skills: (Array.isArray(rows) ? rows : []).map((row) => ({ name: row.name, description: row.description ?? '' })) })
      })
      this.install('workspaceFiles/list', async (payload) => ok(await this.workspaceFilesList(payload)))
      this.install('workspaceFiles/read', async (payload) => ok(await this.workspaceFilesRead(payload)))
      this.install('workspaceFiles/readBytes', async (payload) => ok(await this.workspaceFilesReadBytes(payload)))
      this.install('workspaceFiles/stat', async (payload) => ok(await this.workspaceFilesStat(payload)))
      this.install('workspaceFiles/search', async (payload) => ok(await this.workspaceFilesSearch(payload)))
      this.install('fileReferences/list', async (payload) => ok(await this.fileReferenceCandidates(payload)))
      this.install('sessionReferenceResolver/candidates', async (payload) => ok(this.sessionReferenceCandidates(payload)))
      this.install('desktopFiles/canOpen', async () => ok(true))
      this.install('desktopFiles/open', async () => ok({ opened: true }))
      this.install('session/updateQueue', async () => remoteError('session/queue-item-not-found', 'Cloud Harness has no pending editable queue item.', {}))
      this.install('session/projections', async (payload) => {
        await this.ready
        const request = payload?.request ?? payload
        await this.loadPreferences(request.sessionId)
        return ok(clone({ kind: 'sequenced', ...this.projectionsFor(request.sessionId) }))
      })
      this.install('workspace/create', async (payload) => await this.createWorkspace((payload?.request ?? payload)))
      this.install('session/create', async (payload) => await this.createSession(payload?.request ?? payload))
      this.install('session/prompt', async (payload) => await this.prompt(payload?.request ?? payload))
      this.install('session/cancel', async (payload) => await this.cancelSession(payload?.request ?? payload))
      this.install('session/selectModel', async (payload) => await this.selectModel(payload?.request ?? payload))
      this.install('commands/list', async () => {
        const rows = await this.cloud('/v1/skills').catch(() => [])
        const builtins = [
          { name: 'permission', description: 'Change approval mode', input: { hint: 'ask | safe | workspace-write | full-auto' } },
          { name: 'compact', description: 'Compact this conversation' },
          { name: 'plan', description: 'Toggle plan mode', input: { hint: 'optional off or normal' } },
          { name: 'goal', description: 'Show, start, or clear the session goal', input: { hint: 'objective, or clear' } },
        ]
        const skills = (Array.isArray(rows) ? rows : []).map((row) => ({ name: row.name, description: row.description ?? 'Cloud Harness skill', input: { hint: 'Task for this skill', attachments: true } }))
        return ok([...builtins, ...skills].filter((item, index, items) => item.name && items.findIndex((candidate) => candidate.name === item.name) === index))
      })
      this.install('commands/execute', async (payload) => ok(await this.executeCloudCommand(payload)))
      this.install('goals/get', async (payload) => {
        const sessionId = payload?.agentId ?? payload?.sessionId
        const goal = await this.cloudGoal(sessionId)
        return ok(this.goalView(goal))
      })
      this.install('goals/create', async (payload) => {
        const sessionId = payload?.agentId ?? payload?.sessionId
        const request = payload?.request ?? payload
        const view = await this.goalMutation(sessionId, 'POST', '', { objective: request.objective, ...(request.maxGoalRounds === undefined ? {} : { max_turns: request.maxGoalRounds }) })
        return ok({ ref: { id: view.id, revision: view.revision }, view })
      })
      this.install('goals/edit', async (payload) => {
        const sessionId = payload?.agentId ?? payload?.sessionId
        const ref = payload?.ref ?? payload?.goal ?? {}
        const request = payload?.request ?? {}
        const view = await this.goalMutation(sessionId, 'PATCH', '', {
          version: ref.revision,
          ...(request.objective === undefined ? {} : { objective: request.objective }),
          ...(request.maxGoalRounds === undefined ? {} : { max_turns: request.maxGoalRounds }),
        })
        return ok(view)
      })
      for (const [endpoint, action] of [['goals/pause', 'pause'], ['goals/resume', 'resume']]) {
        this.install(endpoint, async (payload) => {
          const sessionId = payload?.agentId ?? payload?.sessionId
          const ref = payload?.ref ?? payload?.goal ?? {}
          return ok(await this.goalMutation(sessionId, 'POST', `/${action}`, { version: ref.revision }))
        })
      }
      this.install('goals/complete', async () => remoteError('goals/complete-unsupported', 'Cloud Harness completes goals automatically when their success criteria are met; there is no manual complete operation.', {}))
      this.install('goals/clear', async (payload) => {
        const sessionId = payload?.agentId ?? payload?.sessionId
        const goal = await this.cloudGoal(sessionId)
        if (goal !== undefined) await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { method: 'DELETE', body: '{}' })
        await this.refreshGoal(sessionId)
        this.pushControlFor(sessionId)
        return ok({ id: goal?.id ?? '', revision: Number(goal?.version ?? 0) + 1 })
      })
      this.install('schedule/catalog', async () => ok(await this.scheduleCatalog()))
      this.install('schedule/create', async (payload) => ok(await this.scheduleCreate(payload)))
      this.install('schedule/list', async (payload) => ok(await this.scheduleList(payload)))
      this.install('schedule/view', async (payload) => ok(await this.scheduleView(payload)))
      this.install('schedule/run', async (payload) => ok(await this.scheduleRunNow(payload)))
      this.install('schedule/edit', async (payload) => ok(await this.scheduleEditCloud(payload)))
      this.install('schedule/history', async (payload) => ok(this.scheduleHistoryEmpty(payload)))
      this.install('schedule/deleteInactive', async () => ok({ deleted: 0 }))
      this.install('schedule/deliveryLimits', async () => ok({ newSessionIntervalSeconds: 60 }))
      this.install('mcpManager/restart', async (payload) => {
        const name = payload?.name ?? payload?.request?.name
        await this.cloud(`/v1/mcp/servers/${encodeURIComponent(name)}/connect`, { method: 'POST', body: '{}' })
        return ok(undefined)
      })
      this.install('mcpManager/probe', async () => ok({ ok: false, stage: 'connect', message: 'Cloud Harness manages configured MCP servers directly.', durationMs: 0, stderr: '', exitCode: null }))
      this.install('llm/listProviders', async () => ok(await this.llmProvidersCloud()))
      this.install('directoryPicker/list', async (payload) => ok(await this.directoryListing(payload?.path)))
      this.install('directoryPicker/pick', async () => ok(null))
      this.install('directoryPicker/createDirectory', async () => remoteError('directory-picker/create-failed', 'Creating directories is not implemented in the Cloud Harness prototype.', { path: '' }))
      this.install('session/search', async (payload) => {
        await this.ready
        const request = payload?.request ?? payload
        const query = String(request?.query ?? '').toLowerCase()
        const items = []
        for (const session of this.sessions.values()) {
          await this.syncSessionMessages(session.id)
          const runtime = this.runtimeFor(session.id)
          const text = runtime.records.map((record) => JSON.stringify(record.event.data)).join('\n').toLowerCase()
          const index = text.indexOf(query)
          if (query !== '' && index >= 0) items.push({ sessionId: session.id, snippet: text.slice(Math.max(0, index - 80), index + 160) })
          if (items.length >= 20) break
        }
        return ok({ items, hasMore: false })
      })
      this.install('session/state', async (payload) => {
        await this.ready
        const request = payload?.request ?? payload
        const session = this.sessions.get(request.sessionId)
        const runtime = this.runtimeFor(request.sessionId)
        const running = this.runningStatus(session?.latest_run_status)
        return ok({
          cursor: runtime.records.at(-1)?.event.seq ?? -1,
          active: running,
          running,
          queue: [],
          pendingInput: session?.latest_run_status === 'WAITING' ? ['other'] : [],
        })
      })
      this.install('session/page', async (payload) => {
        const request = payload?.request ?? payload
        const sessionId = this.followSessionId({ request })
        await this.syncSessionMessages(sessionId)
        const runtime = this.runtimeFor(sessionId)
        return ok({ records: clone(runtime.records), hasMore: false, cursor: runtime.records.at(-1)?.event.seq ?? -1 })
      })
      this.install('session/events', async (payload) => {
        const request = payload?.request ?? payload
        const sessionId = this.followSessionId({ request })
        await this.syncSessionMessages(sessionId)
        const runtime = this.runtimeFor(sessionId)
        return ok({ records: clone(runtime.records), hasMore: false, cursor: runtime.records.at(-1)?.event.seq ?? -1 })
      })
      this.install('session/rename', async () => remoteError('session/rename-unsupported', 'Cloud Harness derives session titles from the first prompt and does not support manual rename.', {}))
      this.install('workspace/archiveSession', async (payload) => {
        const request = payload?.request ?? payload
        await this.cloud(`/v1/sessions/${encodeURIComponent(request.sessionId)}`, { method: 'PATCH', body: JSON.stringify({ archived: true }) })
        await this.refreshSessions()
        return ok({ archivedSessionIds: [...this.archivedSessionIds] })
      })
      this.install('workspace/unarchiveSession', async (payload) => {
        const request = payload?.request ?? payload
        await this.cloud(`/v1/sessions/${encodeURIComponent(request.sessionId)}`, { method: 'PATCH', body: JSON.stringify({ archived: false }) })
        await this.refreshSessions()
        return ok({ archivedSessionIds: [...this.archivedSessionIds] })
      })
      this.install('workspace/pinSession', async (payload) => {
        const request = payload?.request ?? payload
        this.pinnedSessionIds = [request.sessionId, ...this.pinnedSessionIds.filter((id) => id !== request.sessionId)]
        this.push('workspace/follow', { type: 'pinned', pinnedSessionIds: [...this.pinnedSessionIds] })
        return ok({ pinnedSessionIds: [...this.pinnedSessionIds] })
      })
      this.install('workspace/unpinSession', async (payload) => {
        const request = payload?.request ?? payload
        this.pinnedSessionIds = this.pinnedSessionIds.filter((id) => id !== request.sessionId)
        this.push('workspace/follow', { type: 'pinned', pinnedSessionIds: [...this.pinnedSessionIds] })
        return ok({ pinnedSessionIds: [...this.pinnedSessionIds] })
      })
      this.install('$events/result', async (result) => {
        const eventId = result?.eventId
        const outcome = result?.outcome
        for (const [sessionId, runtime] of this.runtimes) {
          for (const [runId, run] of runtime.activeRuns) {
            if (run.approvalEventId === eventId) {
              const decision = outcome?.kind === 'result' && outcome.value === 'allowed-once' ? 'approve' : 'deny'
              await this.cloud(`/v1/runs/${encodeURIComponent(runId)}/responses`, { method: 'POST', body: JSON.stringify({ decision }) })
              void this.syncSessionMessages(sessionId).then(() => this.refreshSessions())
              return ok(undefined)
            }
            if (run.questionEventId === eventId) {
              const item = outcome?.kind === 'result' ? outcome.value?.answers?.[0] : undefined
              const answer = [item?.custom, ...(item?.selected ?? [])].filter((part) => typeof part === 'string' && part !== '').join(', ')
              if (answer !== '') await this.cloud(`/v1/runs/${encodeURIComponent(runId)}/answer`, { method: 'POST', body: JSON.stringify({ answer }) })
              void this.syncSessionMessages(sessionId).then(() => this.refreshSessions())
              return ok(undefined)
            }
          }
        }
        return ok(undefined)
      })

      this.stream('$events', (_args, queue) => {
        this.clientGeneration += 1
        queue.push({ type: 'ready', clientId: `cloud-harness-client-${this.clientGeneration}`, host: { home: this.hostHome } })
      })
      this.stream('deviceHub/presence', (_args, queue) => {
        queue.push({ hostId: 'cloud-harness-desktop', recognition: null })
      })
      this.stream('sessionStatus/follow', (_args, queue) => {
        queue.push({ type: 'baseline', items: [] })
      })
      this.stream('session/control', async (_args, queue) => {
        await this.ready
        queue.push(clone(this.controlBaseline()))
      })
      this.stream('account/watch', (_args, queue) => {
        queue.push({ type: 'snapshot', state: { status: 'signed-out', attempt: null, links: { usageUrl: '', topUpUrl: '' } } })
      })
      this.stream('workspace/follow', async (_args, queue) => {
        await this.ready
        queue.push({ type: 'baseline', value: this.workspaceBaseline() })
      })
      this.stream('remoteAccess/follow', (_args, queue) => {
        queue.push({ type: 'baseline', owner: true })
      })
      this.stream('terminal/watch', (args, queue) => {
        const sessionId = args[0]?.sessionId ?? args[0]
        queue.push(this.terminalList(sessionId))
      })
      this.stream('terminal/retain', (args, queue) => {
        const payload = args[0] ?? {}
        const entry = this.terminalStore().get(payload.sessionId)?.get(payload.id)
        if (entry === undefined) queue.fail(new Error('cloud harness adapter: terminal is closing or unavailable'))
        else queue.push({ type: 'retained' })
      })
      this.stream('terminal/attach', (args, queue, signal, uplink) => this.attachTerminal(args, queue, signal, uplink))
      this.stream('workspaceFiles/changes', async (args, queue, signal) => {
        const payload = args[0] ?? {}
        const sessionId = payload.workspaceFileScopeId ?? payload.sessionId
        const relative = this.workspaceRelativePath(sessionId, payload.path ?? '')
        const snapshot = async () => {
          try {
            const stat = await this.workspaceFilesStat({ workspaceFileScopeId: sessionId, path: payload.path ?? '' })
            return { absolutePath: stat.absolutePath, version: stat.version }
          } catch (_statError) {
            const listing = await this.workspaceFilesList({ workspaceFileScopeId: sessionId, path: payload.path ?? '' })
            const version = JSON.stringify(listing.entries.map((entry) => [entry.name, entry.type, entry.size ?? 0]))
            return { absolutePath: joinWorkspacePath(this.workspaceRoot(sessionId), relative), version }
          }
        }
        queue.push({ kind: 'ready' })
        let current = await snapshot().catch(() => undefined)
        const timer = setInterval(() => {
          void snapshot().then((next) => {
            if (current === undefined || next.version !== current.version) queue.push({ kind: 'change', change: next })
            current = next
          }).catch(() => {
            if (current !== undefined) queue.push({ kind: 'change', change: { absolutePath: current.absolutePath, absent: true } })
            current = undefined
          })
        }, 2000)
        signal?.addEventListener('abort', () => clearInterval(timer), { once: true })
      })
      this.stream('mcpManager/watch', async (_args, queue, signal) => {
        let fingerprint = ''
        const publish = async () => {
          const rows = await this.cloud('/v1/mcp/servers').catch(() => [])
          const views = this.mcpViews(rows)
          const next = JSON.stringify(views)
          if (next !== fingerprint) {
            fingerprint = next
            queue.push(views)
          }
        }
        await publish()
        const timer = setInterval(() => void publish(), 3000)
        signal?.addEventListener('abort', () => clearInterval(timer), { once: true })
      })
      this.stream('connectorAccounts/watch', (_args, queue) => { queue.push({ accounts: [] }) })
      this.stream('pluginEvents/follow', () => {})
      this.stream('job/list', (_args, queue) => { queue.push({ type: 'rows', jobs: [] }) })
      this.stream('session/follow', async (args, queue) => {
        const request = args[0]?.request ?? args[0]
        queue.push(await this.snapshotFor(request))
      })
    }
  }

  function argsOf(endpoint, payload) {
    if (typeof payload === 'object' && payload !== null && 'args' in payload) {
      const { args } = payload
      if (Array.isArray(args)) return args
      if (typeof args === 'object' && args !== null) return [args]
    }
    throw new TypeError(`cloud harness adapter: payload of ${endpoint} must be { args: unknown[] | object }`)
  }

  function settleOrAbort(pending, signal) {
    return new Promise((resolve, reject) => {
      const abort = () => reject(signal.reason instanceof Error ? signal.reason : new Error('cloud harness adapter: call aborted', { cause: signal.reason }))
      signal.addEventListener('abort', abort, { once: true })
      pending.then(resolve, reject).finally(() => signal.removeEventListener('abort', abort))
      if (signal.aborted) abort()
    })
  }

  function decodeBase64Utf8(data, decoder = new TextDecoder(), stream = false) {
    const binary = atob(data)
    const bytes = new Uint8Array(binary.length)
    for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index)
    return decoder.decode(bytes, { stream })
  }

  function joinWorkspacePath(root, relative) {
    const cleanRoot = String(root ?? '').replace(/\/+$/, '')
    const cleanRelative = String(relative ?? '').replace(/^\/+/, '')
    if (cleanRelative === '') return cleanRoot || '/'
    return `${cleanRoot}/${cleanRelative}`
  }

  function cloudPermissionOptions() {
    return [
      { value: 'ask', name: 'Ask', description: 'Ask before every approval-required action.' },
      { value: 'safe', name: 'Safe', description: 'Allow safe workspace operations automatically.' },
      { value: 'workspace-write', name: 'Workspace write', description: 'Write inside the workspace; wider actions require approval.' },
      { value: 'full-auto', name: 'Full auto', description: 'Run without approval prompts.' },
    ]
  }

  Object.assign(CloudHarnessRemote.prototype, {
    workspaceRoot(sessionId) {
      return this.sessions.get(sessionId)?.workspace || this.roots.default || '/'
    },

    workspaceRelativePath(sessionId, input) {
      const root = this.workspaceRoot(sessionId).replace(/\/+$/, '')
      let value = String(input ?? '').replace(/\\/g, '/')
      if (value === '' || value === '.') return ''
      if (value.startsWith(`${root}/`)) value = value.slice(root.length + 1)
      else if (value === root) value = ''
      return value.replace(/^\/+/, '')
    },

    async cloudRaw(path) {
      const response = await fetch(`${cloudBase}${path}`)
      if (!response.ok) {
        const error = new Error(`cloud harness ${response.status}`)
        error.remote = { code: 'cloud-harness/raw-failed', message: error.message, details: {} }
        throw error
      }
      return response
    },

    async workspaceFileReadRaw(sessionId, relative) {
      const query = new URLSearchParams({ session_id: sessionId, path: relative })
      const response = await this.cloudRaw(`/v1/workspace-files/raw?${query}`)
      return response.arrayBuffer()
    },

    async workspaceFileInfo(sessionId, relative) {
      const query = new URLSearchParams({ session_id: sessionId, path: relative })
      const info = await this.cloud(`/v1/workspace-files/content?${query}`)
      return {
        absolutePath: joinWorkspacePath(info.workspace, info.path),
        version: `${info.mod_time ?? ''}:${info.size ?? 0}`,
        bytes: Number(info.size ?? 0),
        cloud: info,
      }
    },

    async workspaceFilesList(payload) {
      const sessionId = payload?.workspaceFileScopeId ?? payload?.sessionId
      const relative = this.workspaceRelativePath(sessionId, payload?.path ?? '')
      const query = new URLSearchParams({ session_id: sessionId, path: relative, show_hidden: '1' })
      const listing = await this.cloud(`/v1/workspace-files/tree?${query}`)
      return {
        path: listing.path ?? '',
        entries: (listing.entries ?? []).map((entry) => ({
          name: entry.name,
          type: entry.is_dir ? 'directory' : 'file',
          ...(entry.size === undefined ? {} : { size: entry.size }),
        })),
        truncated: Boolean(listing.truncated),
      }
    },

    async workspaceFilesRead(payload) {
      const sessionId = payload?.workspaceFileScopeId ?? payload?.sessionId
      const relative = this.workspaceRelativePath(sessionId, payload?.path ?? '')
      const range = payload?.range ?? {}
      const offset = Math.max(1, Number(range.offset ?? 1))
      const limit = Math.min(5000, Math.max(1, Number(range.limit ?? 5000)))
      const info = await this.workspaceFileInfo(sessionId, relative)
      const buffer = await this.workspaceFileReadRaw(sessionId, relative)
      const text = new TextDecoder().decode(buffer)
      if (text.includes('\0')) throw new Error(`"${relative}" contains NUL bytes`)
      const lines = text.split('\n')
      if (lines.at(-1) === '') lines.pop()
      const page = lines.slice(offset - 1, offset - 1 + limit)
      const eof = offset - 1 + page.length >= lines.length
      return {
        absolutePath: info.absolutePath,
        version: info.version,
        bytes: info.bytes,
        offset,
        text: page.join('\n'),
        lines: page.length,
        eof,
      }
    },

    async workspaceFilesReadBytes(payload) {
      const sessionId = payload?.workspaceFileScopeId ?? payload?.sessionId
      let relative = this.workspaceRelativePath(sessionId, payload?.path ?? '')
      const options = payload?.options ?? payload ?? {}
      if (options.baseFile !== undefined && !String(payload?.path ?? '').startsWith('/')) {
        const base = this.workspaceRelativePath(sessionId, options.baseFile)
        const baseDirectory = base.split('/').slice(0, -1).join('/')
        const parts = [...baseDirectory.split('/').filter(Boolean), ...relative.split('/').filter(Boolean)]
        const resolved = []
        for (const part of parts) {
          if (part === '..') resolved.pop()
          else if (part !== '.') resolved.push(part)
        }
        relative = resolved.join('/')
      }
      const info = await this.workspaceFileInfo(sessionId, relative)
      const buffer = await this.workspaceFileReadRaw(sessionId, relative)
      const range = options.range
      const offset = Math.max(0, Number(range?.offset ?? 0))
      const length = range?.length === undefined ? buffer.byteLength - offset : Math.max(0, Number(range.length))
      return {
        absolutePath: info.absolutePath,
        version: info.version,
        bytes: info.bytes,
        offset,
        data: new Uint8Array(buffer, Math.min(offset, buffer.byteLength), Math.min(length, Math.max(0, buffer.byteLength - offset))),
        eof: offset + length >= buffer.byteLength,
      }
    },

    async workspaceFilesStat(payload) {
      const sessionId = payload?.workspaceFileScopeId ?? payload?.sessionId
      const relative = this.workspaceRelativePath(sessionId, payload?.path ?? '')
      const info = await this.workspaceFileInfo(sessionId, relative)
      return { absolutePath: info.absolutePath, version: info.version, bytes: info.bytes }
    },

    async workspaceFilesSearch(payload) {
      const sessionId = payload?.workspaceFileScopeId ?? payload?.sessionId
      const request = payload?.request ?? payload
      const queryText = String(request.query ?? '').trim()
      const query = new URLSearchParams({ session_id: sessionId, path: '', q: queryText, show_hidden: request.includeHidden ? '1' : '0' })
      const listing = await this.cloud(`/v1/workspace-files/tree?${query}`)
      const excluded = new Set(request.excludedPaths ?? [])
      const matches = (listing.entries ?? [])
        .filter((entry) => !excluded.has(entry.name) && !excluded.has(entry.path))
        .map((entry) => ({ path: entry.path, type: entry.is_dir ? 'directory' : 'file' }))
      return { matches, truncated: Boolean(listing.truncated), incomplete: false }
    },

    async fileReferenceCandidates(payload) {
      const sessionId = payload?.agentId ?? payload?.sessionId
      const queryText = String(payload?.query ?? '').trim()
      if (queryText === '') return []
      const projectQuery = new URLSearchParams({ session_id: sessionId, q: queryText })
      const project = await this.cloud(`/v1/project-files?${projectQuery}`).catch(() => undefined)
      if (project !== undefined) return (project.files ?? []).slice(0, 50).map((path) => ({ path, kind: 'file' }))
      const query = new URLSearchParams({ session_id: sessionId, path: '', q: queryText, show_hidden: '0' })
      const listing = await this.cloud(`/v1/workspace-files/tree?${query}`).catch(() => ({ entries: [] }))
      return (listing.entries ?? []).slice(0, 50).map((entry) => ({ path: entry.path, kind: entry.is_dir ? 'directory' : 'file' }))
    },

    sessionReferenceCandidates(payload) {
      const requester = payload?.agentId ?? payload?.sessionId
      const query = String(payload?.query ?? '').toLowerCase()
      const requesterWorkspace = this.sessions.get(requester)?.workspace
      return [...this.sessions.values()]
        .filter((session) => session.id !== requester && !session.archived_at)
        .filter((session) => query === '' || `${session.title ?? ''} ${session.id}`.toLowerCase().includes(query))
        .slice(0, 20)
        .map((session) => {
          const label = session.title || 'Untitled session'
          return {
            mention: `@[${label}](dsh-session:${session.id})`,
            sessionId: session.id,
            label,
            displayTitle: label,
            cwd: session.workspace,
            sameWorkspace: session.workspace === requesterWorkspace,
            createdAt: Date.parse(session.created_at ?? session.updated_at ?? 0) || 0,
          }
        })
    },

    terminalStore() {
      this.terminals ??= new Map()
      return this.terminals
    },

    terminalInfo(sessionId, view, terminalId, title) {
      const shellPath = view.shell?.startsWith('/') ? view.shell : `/bin/${view.shell || 'sh'}`
      return {
        id: terminalId,
        title: title ?? 'Terminal',
        shell: { path: shellPath, args: [], name: view.shell || 'sh' },
        cwd: view.workspace ?? this.workspaceRoot(sessionId),
        cols: view.cols ?? 80,
        rows: view.rows ?? 24,
        state: view.running ? 'running' : 'exited',
        exitCode: view.running ? null : Number(view.exit_code ?? 0),
        origin: 'user',
        control: 'user',
      }
    },

    terminalList(sessionId) {
      return [...(this.terminalStore().get(sessionId)?.values() ?? [])].map((entry) => clone(entry.info))
    },

    pushTerminalRoster(sessionId) {
      this.push('terminal/watch', this.terminalList(sessionId), (args) => (args[0]?.sessionId ?? args[0]) === sessionId)
    },

    async terminalCreate(payload) {
      const sessionId = payload?.agentId ?? payload?.sessionId
      const request = payload?.request ?? payload
      const existing = this.terminalStore().get(sessionId)?.get(request.id)
      if (existing !== undefined) return clone(existing.info)
      const view = await this.cloud('/v1/terminal/sessions', {
        method: 'POST',
        body: JSON.stringify({ session_id: sessionId, cols: request.cols, rows: request.rows, restart: false }),
      })
      const info = this.terminalInfo(sessionId, view, request.id, request.id === undefined ? 'Terminal' : 'Terminal')
      const entry = { info, backendId: view.id }
      let owned = this.terminalStore().get(sessionId)
      if (owned === undefined) {
        owned = new Map()
        this.terminalStore().set(sessionId, owned)
      }
      owned.set(request.id, entry)
      this.pushTerminalRoster(sessionId)
      return clone(info)
    },

    terminalEntry(sessionId, terminalId) {
      const entry = this.terminalStore().get(sessionId)?.get(terminalId)
      if (entry === undefined) throw new Error('Terminal is closing or unavailable')
      return entry
    },

    async terminalClose(payload) {
      const sessionId = payload?.agentId ?? payload?.sessionId
      const terminalId = payload?.id
      const entry = this.terminalEntry(sessionId, terminalId)
      await this.cloud(`/v1/terminal/sessions/${encodeURIComponent(entry.backendId)}`, { method: 'DELETE' })
      this.terminalStore().get(sessionId)?.delete(terminalId)
      this.pushTerminalRoster(sessionId)
    },

    terminalRename(payload) {
      const sessionId = payload?.agentId ?? payload?.sessionId
      const entry = this.terminalEntry(sessionId, payload?.id)
      entry.info = { ...entry.info, title: String(payload?.title ?? entry.info.title).trim() || entry.info.title }
      this.pushTerminalRoster(sessionId)
    },

    attachTerminal(args, queue, signal, uplink) {
      const payload = args[0] ?? {}
      const sessionId = payload.agentId ?? payload.sessionId
      let entry
      try {
        entry = this.terminalEntry(sessionId, payload.id)
      } catch (error) {
        queue.fail(error)
        return
      }
      let sequence = 0
      let ended = false
      const decoder = new TextDecoder()
      const writable = () => entry.info.state === 'running'
      queue.push({
        type: 'snapshot',
        sequence: sequence++,
        screen: '',
        info: clone(entry.info),
        writable: writable(),
      })
      const source = new EventSource(`${cloudBase}/v1/terminal/sessions/${encodeURIComponent(entry.backendId)}/stream`)
      const close = () => {
        if (ended) return
        ended = true
        source.close()
        queue.end()
      }
      if (signal !== undefined) signal.addEventListener('abort', close, { once: true })
      source.addEventListener('terminal.snapshot', (event) => {
        try {
          const data = JSON.parse(event.data)
          const text = decodeBase64Utf8(data.data ?? '', decoder, false)
          if (text !== '') queue.push({ type: 'output', sequence: sequence++, data: text })
          const running = Boolean(data.running)
          entry.info = { ...entry.info, state: running ? 'running' : 'exited', exitCode: running ? null : Number(data.exit_code ?? 0) }
          queue.push({ type: 'state', info: clone(entry.info), writable: writable() })
        } catch (_error) {}
      })
      source.addEventListener('terminal.output', (event) => {
        try {
          const data = JSON.parse(event.data)
          const text = decodeBase64Utf8(data.data ?? '', decoder, true)
          if (text !== '') queue.push({ type: 'output', sequence: sequence++, data: text })
        } catch (_error) {}
      })
      source.addEventListener('terminal.exit', (event) => {
        try {
          const data = JSON.parse(event.data)
          entry.info = { ...entry.info, state: 'exited', exitCode: Number(data.exit_code ?? 0) }
          queue.push({ type: 'state', info: clone(entry.info), writable: false })
        } catch (_error) {}
        close()
      })
      source.onerror = () => {
        if (!ended && entry.info.state !== 'running') close()
      }
      if (uplink?.[Symbol.asyncIterator] !== undefined) {
        void (async () => {
          for await (const input of uplink) {
            if (ended) break
            try {
              if (input?.type === 'write') {
                await this.cloud(`/v1/terminal/sessions/${encodeURIComponent(entry.backendId)}/input`, {
                  method: 'POST',
                  body: JSON.stringify({ data: String(input.data ?? '') }),
                })
              } else if (input?.type === 'resize') {
                const view = await this.cloud(`/v1/terminal/sessions/${encodeURIComponent(entry.backendId)}/resize`, {
                  method: 'POST',
                  body: JSON.stringify({ cols: input.cols, rows: input.rows }),
                })
                entry.info = { ...entry.info, cols: view.cols ?? input.cols, rows: view.rows ?? input.rows }
              }
              queue.push({ type: 'ack', sequence: input.sequence })
            } catch (_error) {
              queue.push({ type: 'ack', sequence: input.sequence, refusal: entry.info.state === 'running' ? 'read-only' : 'not-running' })
            }
          }
        })().catch(() => {})
      }
    },

    async cloudGoal(sessionId) {
      try {
        const goal = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`)
        return goal === null ? undefined : goal
      } catch (_error) {
        return undefined
      }
    },

    goalView(goal) {
      if (goal === undefined || goal.status === 'cleared') return undefined
      const phase = goal.status === 'active'
        ? 'active'
        : goal.status === 'blocked'
          ? 'blocked'
          : goal.status === 'complete'
            ? 'complete'
            : 'paused'
      const snapshot = {
        id: goal.id,
        revision: Number(goal.version ?? 1),
        objective: goal.objective ?? '',
        phase,
        ...(goal.status === 'blocked' ? { blockedReason: { code: 'cloud-goal-blocked', message: goal.last_blocker || goal.pause_reason || 'Goal is blocked' } } : {}),
        maxGoalRounds: Number(goal.max_turns ?? 20),
      }
      return {
        ...snapshot,
        roundsStarted: Number(goal.turns_used ?? 0),
        createdAt: Date.parse(goal.created_at ?? 0) || Date.now(),
        updatedAt: Date.parse(goal.updated_at ?? 0) || Date.now(),
        activation: goal.status === 'active' ? 'armed' : 'disarmed',
        cloud: clone(goal),
      }
    },

    goalProjection(goal) {
      const view = this.goalView(goal)
      if (view === undefined) return null
      const { activation: _activation, cloud: _cloud, ...projection } = view
      return projection
    },

    async refreshGoal(sessionId) {
      const goal = await this.cloudGoal(sessionId)
      this.runtimeFor(sessionId).goal = this.goalProjection(goal)
      return goal
    },

    async goalMutation(sessionId, method, path, body = {}) {
      const goal = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/goal${path}`, {
        method,
        body: JSON.stringify(body),
      })
      this.runtimeFor(sessionId).goal = this.goalProjection(goal)
      this.pushControlFor(sessionId)
      return this.goalView(goal)
    },

    scheduleEntry(row) {
      const timing = row.cron
        ? { kind: 'cron', expression: row.cron, timeZone: row.timezone || 'UTC' }
        : { kind: 'every', everySeconds: Math.max(60, Number(row.minutes ?? 1) * 60) }
      return {
        id: row.id,
        ...timing,
        title: row.skill || row.prompt.slice(0, 80) || 'Scheduled task',
        prompt: row.prompt ?? '',
        scheduledAt: new Date(Number(row.next_at ?? 0) * 1000).toISOString(),
        target: { kind: 'session', sessionId: row.session_id },
        involvedSessionIds: [row.session_id].filter(Boolean),
        status: row.paused ? 'paused' : 'active',
        cloud: clone(row),
      }
    },

    async scheduleRows() {
      const rows = await this.cloud('/v1/tasks/schedules').catch(() => [])
      return Array.isArray(rows) ? rows : []
    },

    async scheduleCatalog() {
      return (await this.scheduleRows()).map((row) => this.scheduleEntry(row))
    },

    scheduleTimingPayload(timing) {
      if (timing?.kind === 'cron') return { minutes: 0, cron: timing.cron?.expression ?? '', timezone: timing.cron?.time_zone ?? 'UTC' }
      if (timing?.kind === 'every') return { minutes: Math.max(1, Math.round(Number(timing.every_seconds ?? 60) / 60)), cron: '', timezone: '' }
      return { minutes: 60, cron: '', timezone: '' }
    },

    mcpViews(rows) {
      return (Array.isArray(rows) ? rows : []).map((row) => ({
        name: row.name,
        configured: true,
        status: row.state === 'running'
          ? { state: 'connected', toolCount: row.tools?.length ?? 0, connectedAt: Date.now() }
          : row.readonly === true && row.state === 'disabled'
            ? { state: 'disabled' }
            : { state: 'failed', reason: 'load', lastError: row.error || row.state || 'MCP server is not running' },
        cloud: clone(row),
      }))
    },
  })

  Object.assign(CloudHarnessRemote.prototype, {
    commandJournal(sessionId) {
      try {
        const rows = JSON.parse(localStorage.getItem(`cloud-harness-command-journal:${sessionId}`) ?? '[]')
        return Array.isArray(rows) ? rows : []
      } catch (_error) {
        return []
      }
    },

    saveCommandJournal(sessionId, rows) {
      try {
        localStorage.setItem(`cloud-harness-command-journal:${sessionId}`, JSON.stringify(rows.slice(-200)))
      } catch (_error) {}
    },

    injectCommandJournal(sessionId, runtime, beforeTime = Number.POSITIVE_INFINITY) {
      runtime.commandJournalIds ??= new Set()
      runtime.commandJournalCursor ??= 0
      const rows = this.commandJournal(sessionId)
      while (runtime.commandJournalCursor < rows.length && Number(rows[runtime.commandJournalCursor]?.time ?? 0) <= beforeTime) {
        const row = rows[runtime.commandJournalCursor]
        runtime.commandJournalCursor += 1
        if (row?.run?.event?.data?.commandId === undefined || runtime.commandJournalIds.has(row.run.event.data.commandId)) continue
        runtime.commandJournalIds.add(row.run.event.data.commandId)
        this.publishRecord(sessionId, this.eventRecord(runtime, 'command/run', clone(row.run.event.data), Number(row.time ?? Date.now())))
        if (row.done?.event?.data !== undefined) this.publishRecord(sessionId, this.eventRecord(runtime, 'command/done', clone(row.done.event.data), Number(row.time ?? Date.now())))
      }
    },

    appendCommandEvents(sessionId, name, args, result, commandId = uuid()) {
      const runtime = this.runtimeFor(sessionId)
      const time = Date.now()
      const run = this.eventRecord(runtime, 'command/run', { commandId, name, args, source: { kind: 'user' } }, time)
      this.publishRecord(sessionId, run)
      const done = this.eventRecord(runtime, 'command/done', {
        commandId,
        kind: result.kind,
        ...(result.text === undefined ? {} : { text: result.text }),
      }, Date.now())
      this.publishRecord(sessionId, done)
      const rows = this.commandJournal(sessionId)
      rows.push({ time, run: clone(run), done: clone(done) })
      this.saveCommandJournal(sessionId, rows)
      const runtimeIds = runtime.commandJournalIds ??= new Set()
      runtimeIds.add(commandId)
      runtime.commandJournalCursor = Math.max(runtime.commandJournalCursor ?? 0, rows.length)
    },

    commandExecution(commandId, result) {
      return { commandId, result, silent: false }
    },

    async currentSettings(sessionId) {
      return await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/settings`)
    },

    async saveSessionSettings(sessionId, patch) {
      const current = await this.currentSettings(sessionId)
      const next = {
        approval_mode: patch.approval_mode ?? current.approval_mode ?? 'ask',
        model_id: patch.model_id ?? current.model_id,
        reasoning_effort: patch.reasoning_effort ?? current.reasoning_effort ?? 'default',
        work_mode: patch.work_mode ?? current.work_mode ?? 'normal',
      }
      return await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/settings`, {
        method: 'PUT',
        body: JSON.stringify(next),
      })
    },

    async executeCloudCommand(payload) {
      const sessionId = payload?.agentId ?? payload?.sessionId
      const line = String(payload?.line ?? '').trim()
      if (line === '') return undefined
      const commandId = uuid()
      const space = line.indexOf(' ')
      const name = (space < 0 ? line : line.slice(0, space)).replace(/^\//, '')
      const args = space < 0 ? '' : line.slice(space + 1).trim()
      try {
        if (name === 'permission') {
          const preset = args.split(/\s+/)[0]
          if (!cloudPermissionOptions().some((option) => option.value === preset)) {
            const result = { kind: 'error', text: `Unknown permission preset: ${preset || '(missing)'}` }
            this.appendCommandEvents(sessionId, name, args, result, commandId)
            return this.commandExecution(commandId, result)
          }
          await this.saveSessionSettings(sessionId, { approval_mode: preset })
          this.runtimeFor(sessionId).permissionPreset = preset
          this.pushControlFor(sessionId)
          const result = { kind: 'success', text: `Permission mode set to ${preset}.` }
          this.appendCommandEvents(sessionId, name, args, result, commandId)
          return this.commandExecution(commandId, result)
        }
        if (name === 'compact') {
          const job = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/compact`, { method: 'POST', body: '{}' })
          const result = { kind: 'success', text: `Compaction ${job.id} is ${job.status}.` }
          this.appendCommandEvents(sessionId, name, args, result, commandId)
          return this.commandExecution(commandId, result)
        }
        if (name === 'plan') {
          const current = await this.currentSettings(sessionId)
          const workMode = args === 'off' || args === 'normal' ? 'normal' : current.work_mode === 'plan' && args === '' ? 'normal' : 'plan'
          await this.saveSessionSettings(sessionId, { work_mode: workMode })
          const result = { kind: 'success', text: workMode === 'plan' ? 'Plan mode is on.' : 'Plan mode is off.' }
          this.appendCommandEvents(sessionId, name, args, result, commandId)
          return this.commandExecution(commandId, result)
        }
        if (name === 'goal') {
          const existing = await this.cloudGoal(sessionId)
          if (args === 'clear') {
            if (existing !== undefined && existing.id !== undefined) await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { method: 'DELETE', body: '{}' })
            await this.refreshGoal(sessionId)
            this.pushControlFor(sessionId)
            const result = { kind: 'success', text: 'Goal cleared.' }
            this.appendCommandEvents(sessionId, name, args, result, commandId)
            return this.commandExecution(commandId, result)
          }
          if (args === '') {
            const text = existing?.objective === undefined || existing.status === 'cleared'
              ? 'No active goal.'
              : `Goal: ${existing.objective}`
            const result = { kind: 'success', text }
            this.appendCommandEvents(sessionId, name, args, result, commandId)
            return this.commandExecution(commandId, result)
          }
          const goal = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, {
            method: 'POST',
            body: JSON.stringify({ objective: args }),
          })
          await this.refreshGoal(sessionId)
          this.pushControlFor(sessionId)
          const result = { kind: 'success', text: `Goal started: ${goal.objective}` }
          this.appendCommandEvents(sessionId, name, args, result, commandId)
          return this.commandExecution(commandId, result)
        }
        const skills = await this.cloud('/v1/skills').catch(() => [])
        if ((Array.isArray(skills) ? skills : []).some((skill) => skill.name === name)) {
          const attachments = Array.isArray(payload?.submittedAttachments) ? payload.submittedAttachments : []
          const imageIds = []
          const inlineFiles = []
          for (const part of attachments) {
            if (part?.type !== 'file') continue
            const upload = this.uploadRegistry().get(part.receiptId)
            if (upload?.type === 'image') imageIds.push(upload.imageId)
            else if (upload?.type === 'file') inlineFiles.push(upload)
          }
          let message = args
          if (inlineFiles.length !== 0) {
            message = `${message}\n\n${inlineFiles.map((file) => `Attached file ${file.name}:\n\n${new TextDecoder().decode(file.bytes.slice(0, 64 * 1024))}`).join('\n\n')}`.trim()
          }
          const body = { skill: name, message }
          const mcpInputs = this.consumeMcpInputs(sessionId)
          if (mcpInputs.length !== 0) body.mcp_context = mcpInputs
          if (imageIds.length !== 0) body.image_ids = imageIds
          const run = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/runs`, { method: 'POST', body: JSON.stringify(body) })
          const runtime = this.runtimeFor(sessionId)
          runtime.activeRuns.set(run.id, { ...run })
          await this.syncSessionMessages(sessionId)
          this.watchRun(sessionId, run.id)
          void this.refreshSessions()
          const result = { kind: 'success', text: `Skill ${name} started.` }
          this.appendCommandEvents(sessionId, name, args, result, commandId)
          return this.commandExecution(commandId, result)
        }
      } catch (error) {
        const result = { kind: 'error', text: error.remote?.message ?? error.message }
        this.appendCommandEvents(sessionId, name, args, result, commandId)
        return this.commandExecution(commandId, result)
      }
      return undefined
    },

    async scheduleCreate(payload) {
      const request = payload?.request ?? payload
      const timing = request?.timing
      if (timing?.kind !== 'every' && timing?.kind !== 'cron') {
        return { id: '', code: 'schedule_input_invalid', message: 'Cloud Harness schedules support fixed intervals and cron expressions.' }
      }
      const skills = await this.cloud('/v1/skills').catch(() => [])
      const skill = skills[0]?.name ?? ''
      const base = timing.kind === 'every'
        ? { minutes: Math.max(1, Math.round(Number(timing.every_seconds ?? 60) / 60)), cron: '', timezone: '' }
        : { minutes: 0, cron: timing.cron?.expression ?? '', timezone: timing.cron?.time_zone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC' }
      const created = await this.cloud('/v1/tasks/schedules', {
        method: 'POST',
        body: JSON.stringify({ skill, prompt: request.prompt ?? request.title ?? '', ...base }),
      })
      return this.scheduleEntry(created)
    },

    async scheduleList(payload) {
      const request = payload?.request ?? payload ?? {}
      const rows = (await this.scheduleRows()).filter((row) => request.active === undefined || row.paused !== Boolean(request.active))
      const offset = Math.max(0, Number(request.offset ?? 0))
      const limit = Math.min(500, Math.max(1, Number(request.limit ?? 100)))
      return {
        items: rows.slice(offset, offset + limit).map((row) => this.scheduleEntry(row)),
        shown: Math.min(limit, Math.max(0, rows.length - offset)),
        total: rows.length,
        limit,
        offset,
      }
    },

    async scheduleView(payload) {
      const id = (payload?.request ?? payload)?.id
      const row = (await this.scheduleRows()).find((candidate) => candidate.id === id)
      return row === undefined ? { id, code: 'schedule_not_found' } : this.scheduleEntry(row)
    },

    async scheduleRunNow(payload) {
      const id = (payload?.request ?? payload)?.id
      await this.cloud(`/v1/tasks/schedules/${encodeURIComponent(id)}/run`, { method: 'POST', body: '{}' })
      const row = (await this.scheduleRows()).find((candidate) => candidate.id === id)
      return row === undefined ? { id, code: 'schedule_not_found' } : this.scheduleEntry(row)
    },

    async scheduleEditCloud(payload) {
      const request = payload?.request ?? payload
      const id = request?.id
      const rows = await this.scheduleRows()
      const row = rows.find((candidate) => candidate.id === id)
      if (row === undefined) return { id, code: 'schedule_not_found' }
      if (request.action === 'delete') {
        await this.cloud(`/v1/tasks/schedules/${encodeURIComponent(id)}`, { method: 'DELETE' })
        return { id, code: 'schedule_deleted' }
      }
      const patch = request.patch ?? {}
      if (patch.active !== undefined) {
        await this.cloud(`/v1/tasks/schedules/${encodeURIComponent(id)}`, {
          method: 'PUT',
          body: JSON.stringify({ paused: !patch.active }),
        })
      }
      if (patch.prompt !== undefined || patch.timing !== undefined) {
        const timing = patch.timing
        const timingPayload = timing === undefined
          ? { minutes: row.minutes, cron: row.cron, timezone: row.timezone }
          : timing.kind === 'every'
            ? { minutes: Math.max(1, Math.round(Number(timing.every_seconds ?? 60) / 60)), cron: '', timezone: '' }
            : timing.kind === 'cron'
              ? { minutes: 0, cron: timing.cron?.expression ?? '', timezone: timing.cron?.time_zone ?? row.timezone }
              : undefined
        if (timingPayload === undefined) return { id, code: 'schedule_input_invalid', message: 'Cloud Harness supports fixed intervals and cron expressions.' }
        await this.cloud(`/v1/tasks/schedules/${encodeURIComponent(id)}/configure`, {
          method: 'POST',
          body: JSON.stringify({ skill: row.skill, prompt: patch.prompt ?? row.prompt, ...timingPayload }),
        })
      }
      const updated = (await this.scheduleRows()).find((candidate) => candidate.id === id)
      return updated === undefined ? { id, code: 'schedule_not_found' } : this.scheduleEntry(updated)
    },

    scheduleHistoryEmpty(payload) {
      const id = (payload?.request ?? payload)?.id
      return { id, deliveries: [], hasMore: false }
    },

    async llmProvidersCloud() {
      const rows = await this.cloud('/v1/providers').catch(() => [])
      const providers = (Array.isArray(rows) ? rows : []).map((row) => ({
        id: row.id,
        name: row.name || row.id,
        protocol: row.protocol || 'openai-compatible',
        configured: Boolean(row.has_api_key),
        models: (row.models ?? []).map((model) => String(model)),
        cloud: clone(row),
      }))
      return { providers, errors: [] }
    },
  })

  function bytesToBase64(bytes) {
    let binary = ''
    for (let offset = 0; offset < bytes.length; offset += 32768) binary += String.fromCharCode(...bytes.subarray(offset, offset + 32768))
    return btoa(binary)
  }

  Object.assign(CloudHarnessRemote.prototype, {
    uploadRegistry() {
      this.uploads ??= new Map()
      return this.uploads
    },

    async handleFileUpload(input, init) {
      const request = new Request(input, init)
      const url = new URL(request.url, window.location.href)
      const fail = (message, status = 400) => new Response(message, { status })
      if (!url.pathname.endsWith('/api/session/uploadFileBinary')) return fail('not found', 404)
      if (request.method !== 'POST') return fail('method not allowed', 405)
      const sessionId = url.searchParams.get('sessionId')
      if (!sessionId) return fail('sessionId is required')
      const name = url.searchParams.get('name') ?? undefined
      const mediaType = url.searchParams.get('mediaType') ?? undefined
      const bytes = new Uint8Array(await request.arrayBuffer())
      const receiptId = uuid()
      try {
        if (mediaType !== undefined) {
          const uploaded = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/images`, {
            method: 'POST',
            body: JSON.stringify({ size: bytes.byteLength, data: bytesToBase64(bytes) }),
          })
          let width = 1
          let height = 1
          try {
            const bitmap = await createImageBitmap(new Blob([bytes], { type: mediaType }))
            width = bitmap.width
            height = bitmap.height
            bitmap.close()
          } catch (_bitmapError) {}
          const image = { attachmentId: uploaded.id, mediaType, bytes: bytes.byteLength, width, height, ...(name === undefined ? {} : { name }) }
          this.uploadRegistry().set(receiptId, { type: 'image', imageId: uploaded.id, bytes, mediaType, name })
          return Response.json({ ok: true, value: { receiptId, image } })
        }
        const file = { attachmentId: receiptId, name: name ?? 'attachment', bytes: bytes.byteLength }
        this.uploadRegistry().set(receiptId, { type: 'file', bytes, name: file.name })
        return Response.json({ ok: true, value: { receiptId, file } })
      } catch (error) {
        return Response.json({
          ok: false,
          error: { code: error.remote?.code ?? 'cloud-harness/upload-failed', message: error.remote?.message ?? error.message, details: error.remote?.details ?? {} },
        })
      }
    },

    extractCloudPromptParts(sessionId, content) {
      const files = []
      const inlineFiles = []
      const imageIds = []
      let skill = ''
      const text = (content ?? []).filter((part) => part?.type === 'text').map((part) => part.text).join('\n')
      const mentionPattern = /(?:^|\s)@(?:"([^"]+)"|([^\s]+))/g
      const mentions = []
      for (const match of text.matchAll(mentionPattern)) mentions.push((match[1] ?? match[2] ?? '').replace(/\/$/, ''))
      for (const mention of new Set(mentions)) {
        if (mention !== '' && !mention.includes('dsh-session:')) files.push(mention)
      }
      for (const part of content ?? []) {
        if (part?.type === 'image' && typeof part.data === 'string') {
          imageIds.push({ pendingUpload: { mediaType: part.mediaType, data: part.data } })
        } else if (part?.type === 'file') {
          const upload = this.uploadRegistry().get(part.receiptId)
          if (upload?.type === 'image') imageIds.push(upload.imageId)
          else if (upload?.type === 'file') inlineFiles.push(upload)
        }
      }
      const first = /^\/([A-Za-z0-9_-]+)(?:\s+([\s\S]*))?$/.exec(text.trim())
      if (first !== null && !['permission', 'compact', 'plan', 'goal'].includes(first[1])) {
        skill = first[1]
      }
      let message = skill === '' ? text : (first?.[2] ?? '')
      if (inlineFiles.length !== 0) {
        const sections = inlineFiles.map((file) => {
          const textBody = new TextDecoder().decode(file.bytes.slice(0, 64 * 1024))
          return `Attached file ${file.name}:\n\n${textBody}${file.bytes.byteLength > 64 * 1024 ? '\n[truncated]' : ''}`
        })
        message = `${message}\n\n${sections.join('\n\n')}`.trim()
      }
      return { message, files, imageIds, inlineFiles, skill, sessionId }
    },
  })

  const remote = new CloudHarnessRemote()
  globalThis.__DSH_TRANSPORT__ = {
    rpc: remote.rpc(),
    fileUpload: (input, init) => remote.handleFileUpload(input, init),
    ownsHost: true,
  }
  globalThis.__DSH_FILE_UPLOAD__ = {
    fetch: (input, init) => remote.handleFileUpload(input, init),
  }
  globalThis.__CLOUD_HARNESS_REMOTE__ = remote
})()
