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
    button[aria-label="Add files or run commands"],
    button[aria-label="Branch into a new conversation"],
    [aria-label="Good response"],
    [aria-label="Bad response"],
    [aria-label^="Usage "],
    [data-sidebar-right-expand],
    [data-dockkit-surface] {
      display: none !important;
    }
  `
  document.head.append(prototypeStyle)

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
          if (this.runningStatus(session.latest_run_status)) void this.syncSessionMessages(session.id)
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
          this.runtimeFor(sessionId).approvalMode = preferences.approval_mode
        }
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
        plan: { active: false, pending: false },
        goal: null,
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
          this.injectTraceSteps(sessionId, runtime)
          runtime.processedMessageIds.add(message.id)
          this.applyCloudMessage(sessionId, runtime, message)
        }
        this.injectTraceSteps(sessionId, runtime)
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
                  role: 'user',
                  toolCallId: callId,
                  source: { kind: 'tool', callId },
                  content: [{
                    type: 'tool-result',
                    toolCallId: callId,
                    content: [{ type: 'text', text: this.toolResultText(call) }],
                    isError: !okResult,
                  }],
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

    async prompt(request) {
      const sessionId = request.sessionId
      const text = (request.content ?? [])
        .filter((part) => part?.type === 'text')
        .map((part) => part.text)
        .join('\n')
      if (text.trim() === '') {
        return remoteError('session/invalid-prompt', 'Cloud Harness prototype currently requires text prompt content.', {})
      }
      try {
        const run = await this.cloud(`/v1/sessions/${encodeURIComponent(sessionId)}/runs`, {
          method: 'POST',
          body: JSON.stringify({ message: text }),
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

    open(endpoint, args, signal) {
      debug('adapter/open', { endpoint, args })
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
        script(args, queue)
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
        open: (_channel, endpoint, payload, signal) => this.open(endpoint, argsOf(endpoint, payload), signal),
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
      this.install('permissionPresets/catalog', async () => ok({ options: [] }))
      for (const endpoint of ['account/getProfile', 'account/getBalance', 'account/getNotifications', 'account/getNotificationContent']) {
        this.install(endpoint, async () => ok(null))
      }
      this.install('account/reportNotificationEvent', async () => ok(true))
      this.install('terminal/list', async () => ok([]))
      this.install('skills/list', async () => ok({ skills: [] }))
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
      this.install('commands/execute', async () => ok(undefined))
      this.install('schedule/catalog', async () => ok([]))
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
      this.install('session/rename', async (payload) => {
        const request = payload?.request ?? payload
        return ok({ title: request.title, seq: this.runtimeFor(request.sessionId).records.length - 1 })
      })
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
      this.stream('terminal/watch', (_args, queue) => { queue.push([]) })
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

  const remote = new CloudHarnessRemote()
  globalThis.__DSH_TRANSPORT__ = {
    rpc: remote.rpc(),
    ownsHost: true,
  }
  globalThis.__CLOUD_HARNESS_REMOTE__ = remote
})()
