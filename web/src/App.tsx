import { MCPContextPicker } from './MCPContextPicker';
import { useMCPDraft, mcpTrigger } from './mcpDraft';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ApiError, api, isNotFound } from './api';
import type { ModelOption, SessionPreferences, BudgetExtension, HarnessEvent, RunView, SessionMessage, SessionView, TraceView } from './api';
import { emptyContext, hasReferences, withUploadedImages, type DraftContext } from './composerAttachments';
import { Composer, PendingTurn } from './Chat';
import { skillInvocation } from './skills';
import type { TurnActions } from './Chat';
import { actionLabels, dayGroup, errorText, isActive, shortId, statusName, statusTone, waitLabels } from './format';
import { Icon, type IconName } from './Icon';
import { BrowserEntry } from './BrowserEntry';
import { useWorkspaceAppearance } from './WorkspaceAppearance';
import { RuleSources } from './RuleSources';
import { Observability } from './Observability';
import { SessionWorkspace } from './SessionWorkspace';
import { WorkspacePicker } from './WorkspacePicker';
import { WorkModeSelector } from './WorkModeSelector';
import { GoalEditor } from './GoalEditor';
import { GoalCard } from './GoalCard';
import { emptyGoalDraft, goalPayload, openGoalStatus, useSessionGoal, type GoalDraft, type WorkMode } from './goalUtils';
import { SessionDirectory } from './SessionDirectory';
import { preferredWorkspace } from './workspacePaths';
import { RunChanges } from './RunChanges';
import { RunBudget } from './RunBudget';
import { RunEventStatus } from './RunEventStatus';
import { EventReads, type EventRead } from './eventReads';
import { RunInspector } from './RunInspector';
import { syncSessionMessages, type TranscriptSnapshot } from './history';
import { SessionHistory } from './SessionHistory';
import { Settings } from './Settings';
import { SettingsPanel } from './SettingsPanel';
import { Tasks } from './tasks/Tasks';
import { SkillSettings } from './SkillSettings';
import { MCPSettings } from './MCPSettings';
import { SegmentedControl } from './components/ui/segmented-control';
import { approvalModeLabel } from './approval';
import { mergeEvents, prepareLiveReconnect, updateLiveReply } from './timeline';
import type { LiveReply } from './timeline';

type View = 'chat' | 'observability' | 'settings' | 'skills' | 'mcp' | 'tasks';
function currentView(): View {
  const value = window.location.hash.slice(1);
  return value === 'tasks' || value === 'skills' || value === 'mcp' || value === 'settings' || value === 'observability' ? value : 'chat';
}
const TITLES_KEY = 'cloud-harness.web-titles';
const SESSION_KEY = 'cloud-harness.web-session';
const SIDEBAR_KEY = 'cloud-harness.web-sidebar';
const DRAFT_PREFERENCES_KEY = 'cloud-harness.web-draft-preferences';
const DEFAULT_PREFERENCES: SessionPreferences = { model_id: 'default', approval_mode: 'ask', work_mode: 'normal' };
const NARROW = '(max-width: 860px)';

function sessionTitle(session: SessionView | undefined, fallback?: string) {
  return session?.title || fallback || '未命名对话';
}

const suggestions = [
  { label: '了解助手能力', icon: 'spark', prompt: '介绍一下你能做什么' },
  { label: '创建工作区文件', icon: 'folder-edit', prompt: '在工作区写一个 hello.txt，然后列出文件' },
  { label: '规划一次部署', icon: 'question', prompt: '部署前先问我要用哪个区域' },
  { label: '委派文件检查', icon: 'branch', prompt: '派一个子任务检查工作区里的文件' },
] as const;

function readStored<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
}

// State that is also written to localStorage as JSON.
function useStored<T>(key: string, fallback: T) {
  const [value, setValue] = useState<T>(() => readStored(key, fallback));
  useEffect(() => {
    localStorage.setItem(key, JSON.stringify(value));
  }, [key, value]);
  return [value, setValue] as const;
}

const sleep = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));

function createSessionError(reason: unknown) {
  const message = errorText(reason);
  if (reason instanceof ApiError) {
    if (reason.status === 400) return message.includes('路径') ? message : `工作区路径无效：${message}`;
    if (reason.status === 403) return message.includes('允许') ? message : `此目录不在允许范围内，不能作为工作区：${message}`;
    if (reason.status === 404) return message.includes('不存在') ? message : `工作区目录不存在或不是目录：${message}`;
    if (reason.status === 409) return message.includes('工作区') || message.includes('工作树') ? message : `此目录当前不能作为工作区：${message}`;
  }
  return message;
}

function sendRunError(reason: unknown) {
  const message = errorText(reason);
  if (reason instanceof ApiError && reason.status === 409 && message.includes('工作区目录不存在')) {
    return `${message}。请新建对话并选择其他文件夹`;
  }
  return `发送失败：${message}`;
}

// Coalesce updates while a sync is in flight. Each selected session owns its cursor.
function useSessionMessages(sessionId: string | null, revision: string, onMissing: (sessionId: string) => void) {
  const [state, setState] = useState<{ sessionId: string | null; messages: SessionMessage[]; loading: boolean; error: string }>({ sessionId: null, messages: [], loading: false, error: '' });
  const current = useRef<{ sync: () => Promise<void> } | null>(null);
  const refresh = useCallback(() => { void current.current?.sync(); }, []);

  useEffect(() => {
    if (!sessionId) return;
    const controller = new AbortController();
    let snapshot: TranscriptSnapshot = { cursor: '0.0', messages: [] };
    const request = {
      syncing: false,
      again: false,
      sync: async () => {
        if (controller.signal.aborted || current.current !== request) return;
        if (request.syncing) {
          request.again = true;
          return;
        }
        request.syncing = true;
        do {
          request.again = false;
          setState((previous) => ({ sessionId, messages: previous.sessionId === sessionId ? previous.messages : [], loading: true, error: '' }));
          try {
            const next = await syncSessionMessages(sessionId, snapshot, controller.signal);
            if (controller.signal.aborted || current.current !== request) return;
            snapshot = next;
            setState({ sessionId, messages: next.messages, loading: request.again, error: '' });
          } catch (reason) {
            if (controller.signal.aborted || current.current !== request) return;
            if (isNotFound(reason)) {
              onMissing(sessionId);
              return;
            }
            setState((previous) => ({ ...previous, loading: request.again, error: errorText(reason) }));
          }
        } while (request.again && !controller.signal.aborted);
        request.syncing = false;
      },
    };
    current.current = request;
    const onFocus = () => { void request.sync(); };
    const onVisible = () => { if (document.visibilityState === 'visible') onFocus(); };
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      controller.abort();
      if (current.current === request) current.current = null;
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [sessionId, onMissing]);

  useEffect(refresh, [sessionId, revision, refresh]);

  // Mask the previous session during the render before effect cleanup, too.
  const matches = state.sessionId === sessionId;
  return { messages: matches ? state.messages : [], loading: Boolean(sessionId) && (!matches || state.loading), error: matches ? state.error : '', refresh };
}

export default function App() {
  const appearanceControl = useWorkspaceAppearance();
  const [view, setView] = useState<View>(currentView);
  const [inspected, setInspected] = useState<string | null>(() => window.history.state?.inspectorRun || null);
  const inExtensions = view === 'skills' || view === 'mcp';
  const [narrow, setNarrow] = useState(() => window.matchMedia(NARROW).matches);
  const drawer = useRef<HTMLDialogElement>(null);
  const openSidebarButton = useRef<HTMLButtonElement>(null);
  const [sidebarOpen, setSidebarOpen] = useState(() => localStorage.getItem(SIDEBAR_KEY) !== 'closed' && !window.matchMedia(NARROW).matches);
  const [sessions, setSessions] = useState<SessionView[]>([]);
  const [listState, setListState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [listError, setListError] = useState('');
  const listRequest = useRef(0);
  const [sessionQuery, setSessionQuery] = useState('');
  const [runs, setRuns] = useState<Record<string, RunView[]>>({});
  const [titles, setTitles] = useStored<Record<string, string>>(TITLES_KEY, {});
  const [linkedRun, setLinkedRun] = useState(() => new URLSearchParams(window.location.search).get('run'));
  const [linkFailure, setLinkFailure] = useState<{ id: string; message: string } | null>(null);
  const [linkRetry, setLinkRetry] = useState(0);
  const [activeSession, setActiveSession] = useState<string | null>(() => new URLSearchParams(window.location.search).get('session') || (linkedRun ? null : localStorage.getItem(SESSION_KEY)));
  // The empty key belongs to the new-conversation composer until a session exists.
  const draftKey = activeSession ?? '';
  const [pendingBySession, setPendingBySession] = useState<Record<string, { text: string; runId?: string }>>({});
  const mcpDraft = useMCPDraft(draftKey);
  const pending = pendingBySession[draftKey];
  const clearPending = (key: string) => setPendingBySession(previous => {
    const next = { ...previous };
    delete next[key];
    return next;
  });
  const [events, setEvents] = useState<Record<string, HarnessEvent[]>>({});
  const [eventReads, setEventReads] = useState<Record<string, EventRead>>({});
  const replayRequests = useRef(new Map<string, AbortController>());
  const [live, setLive] = useState<Record<string, LiveReply>>({});
  const [acting, setActing] = useState<Record<string, boolean>>({});
  const [models, setModels] = useState<ModelOption[]>([]);
  const [modelsLoading, setModelsLoading] = useState(true);
  const [modelsError, setModelsError] = useState('');
  const [connectionRevision, setConnectionRevision] = useState(0);
  const [workspaceSelection, setWorkspaceSelection] = useState('');
  const [workspaceBlocked, setWorkspaceBlocked] = useState('');
  const onWorkspaceBlocked = useCallback((id: string, blocked: boolean) => {
    setWorkspaceBlocked(current => blocked ? id : current === id ? '' : current);
  }, []);
  const [draftPreferences, setDraftPreferences] = useStored<SessionPreferences>(DRAFT_PREFERENCES_KEY, DEFAULT_PREFERENCES);
  const [loadedPreferences, setLoadedPreferences] = useState<{ sessionId: string; value: SessionPreferences } | null>(null);
  const [savingPreferences, setSavingPreferences] = useState(false);
  const preferenceRequest = useRef(false);
  const [preferenceError, setPreferenceError] = useState('');
  const [preferenceRetry, setPreferenceRetry] = useState(0);
  const preferences = activeSession ? (loadedPreferences?.sessionId === activeSession ? loadedPreferences.value : DEFAULT_PREFERENCES) : draftPreferences;
  const preferencesBusy = savingPreferences || Boolean(activeSession && loadedPreferences?.sessionId !== activeSession);
  const inspectorTrigger = useRef<HTMLElement | null>(null);
  const [panel, setPanel] = useState<'trace' | 'events'>('trace');
  const [perRunDefault, setPerRunDefault] = useState(false);
  const [online, setOnline] = useState<boolean | null>(null);
  const [error, setError] = useState('');
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [draftContexts, setDraftContexts] = useState<Record<string, DraftContext>>({});
  const draftContext = draftContexts[draftKey] ?? emptyContext;
  const setSessionContext = (key: string, context: DraftContext) =>
    setDraftContexts(previous => ({ ...previous, [key]: context }));
  const [submitErrors, setSubmitErrors] = useState<Record<string, string>>({});
  const submitError = view === 'chat' ? submitErrors[draftKey] : '';
  const setSubmitError = (key: string, message: string) => setSubmitErrors(previous => ({ ...previous, [key]: message }));
  const [lastSubmitted, setLastSubmitted] = useState<Record<string, string>>({});
  const draft = drafts[draftKey] ?? '';
  const setSessionDraft = (key: string, text: string, onlyIfEmpty = false) => {
    setDrafts(previous => onlyIfEmpty && previous[key] ? previous : { ...previous, [key]: text });
  };
  const setDraft = (text: string) => setSessionDraft(draftKey, text);
  const [answerRun, setAnswerRun] = useState<string | null>(null);
  const [goalEditorModes, setGoalEditorModes] = useState<Record<string, boolean>>({});
  const persistedWorkMode: WorkMode = preferences.work_mode === 'plan' ? 'plan' : 'normal';
  const workMode = goalEditorModes[draftKey] ? 'goal' : persistedWorkMode;
  const setGoalEditorMode = (key: string, open: boolean) =>
    setGoalEditorModes(previous => ({ ...previous, [key]: open }));
  const [goalDrafts, setGoalDrafts] = useState<Record<string, GoalDraft>>({});
  const goalDraft = goalDrafts[draftKey] ?? emptyGoalDraft;
  const [goalStarting, setGoalStarting] = useState(false);
  const setGoalDraft = (key: string, value: GoalDraft) => setGoalDrafts(previous => ({ ...previous, [key]: value }));

  const routeURL = useRef(window.location.href);
  const writeLocation = useCallback((session: string | null, page: View, run: string | null, replace = false) => {
    const url = new URL(window.location.href);
    for (const [key, value] of [['session', session], ['run', run]] as const) {
      if (value) url.searchParams.set(key, value);
      else url.searchParams.delete(key);
    }
    url.hash = page === 'chat' ? '' : page;
    if (url.href !== window.location.href) {
      if (replace) window.history.replaceState(null, '', url);
      else window.history.pushState(null, '', url);
    }
    routeURL.current = url.href;
  }, []);
  const activeSessionRef = useRef(activeSession);
  const selectionVersion = useRef(0);
  const navRevision = useRef(0);
  const selectSession = useCallback((sessionId: string | null, updateURL = true) => {
    // Save inside the selection action: a reload must not beat a passive
    // effect, and an old effect must not overwrite a newer selection.
    if (sessionId) localStorage.setItem(SESSION_KEY, sessionId);
    else localStorage.removeItem(SESSION_KEY);
    if (activeSessionRef.current !== sessionId) {
      selectionVersion.current++;
      setLoadedPreferences(null);
      setPreferenceError('');
      setAnswerRun(null);
    }
    activeSessionRef.current = sessionId;
    setActiveSession(sessionId);
    if (updateURL) {
      navRevision.current++;
      writeLocation(sessionId, 'chat', null);
      setLinkedRun(null);
    }
  }, [writeLocation]);
  const forgetMissingSession = useCallback((sessionId: string) => {
    if (activeSessionRef.current !== sessionId) return;
    selectSession(null, false);
    writeLocation(null, currentView(), new URLSearchParams(window.location.search).get('run'), true);
    setError('');
  }, [selectSession, writeLocation]);

  const lastSeq = useRef<Record<string, number>>({});
  const streamedAt = useRef<Record<string, number>>({});
  const responding = useRef(new Set<string>());
  const seenVersion = useRef<Record<string, number>>({});
  const liveNow = useRef<Record<string, LiveReply>>({});
  const liveFrame = useRef(0);
  const threadRef = useRef<HTMLDivElement>(null);
  const composerInput = useRef<HTMLTextAreaElement>(null);
  const stickToBottom = useRef(true);
  const [awayFromBottom, setAwayFromBottom] = useState(false);
  const focusRun = useRef<string | null>(null);
  useEffect(() => {
    const sync = () => {
      setInspected(window.history.state?.inspectorRun || null);
      // Inspector-only entries share the URL and preserve the current answer target.
      if (window.location.href === routeURL.current) return;
      routeURL.current = window.location.href;
      navRevision.current++;
      const params = new URLSearchParams(window.location.search);
      setView(currentView());
      setError('');
      setAnswerRun(null);
      focusRun.current = null;
      setLinkedRun(params.get('run'));
      setLinkFailure(null);
      selectSession(params.get('session'), false);
      if (window.matchMedia(NARROW).matches) setSidebarOpen(false);
    };
    const params = new URLSearchParams(window.location.search);
    if (!params.has('run') && !params.has('session') && activeSessionRef.current) {
      writeLocation(activeSessionRef.current, currentView(), null, true);
    }
    window.addEventListener('popstate', sync);
    window.addEventListener('hashchange', sync);
    return () => {
      window.removeEventListener('popstate', sync);
      window.removeEventListener('hashchange', sync);
    };
  }, [selectSession, writeLocation]);
  const runsRef = useRef(runs);
  const runRequests = useRef<Record<string, number>>({});

  // History is never filtered by a root run; children retain their own facts
  // and current waits. Prefer the newest root for the main stop/status control.
  const activeRuns = useMemo(() => activeSession ? (runs[activeSession] || []) : [], [activeSession, runs]);
  const sessionSummary = sessions.find((session) => session.id === activeSession);
  const sessionRevision = sessionSummary ? `${sessionSummary.updated_at}:${sessionSummary.run_count}:${sessionSummary.latest_run_at}:${sessionSummary.latest_run_status}` : '';
  const latestRun = [...activeRuns].reverse().find((run) => !run.parent_id) || activeRuns[activeRuns.length - 1] || null;
  const followKey = useMemo(() => activeRuns.filter(isActive).map((run) => run.id).join(','), [activeRuns]);
  const historyRevision = `${connectionRevision}|${sessionRevision}|${activeRuns.map((run) => `${run.id}:${run.version}:${run.status}:${events[run.id]?.at(-1)?.seq || 0}`).join('|')}`;
  const history = useSessionMessages(activeSession, historyRevision, forgetMissingSession);
  const goalActivityKey = activeRuns.map((run) => `${run.id}:${run.version}:${run.status}:${events[run.id]?.at(-1)?.seq || 0}`).join('|');
  const sessionGoal = useSessionGoal(activeSession, goalActivityKey);
  const openGoal = Boolean(sessionGoal.goal && openGoalStatus(sessionGoal.goal.status));
  const goalBlocksPlan = sessionGoal.goal?.status === 'active' || sessionGoal.goal?.status === 'waiting';
  const previousPrompt = useMemo(() => {
    if (lastSubmitted[draftKey]) return lastSubmitted[draftKey];
    const roots = new Set(activeRuns.filter(run => !run.parent_id).map(run => run.id));
    return history.messages.findLast(message => message.kind === 'input' && message.role === 'user'
      && (!message.run_id || roots.has(message.run_id)))?.content;
  }, [lastSubmitted, draftKey, history.messages, activeRuns]);
  const sending = Boolean(pending);
  const optimistic = activeSession && pending && !history.messages.some((message) => message.kind === 'input' && message.run_id === pending.runId) ? pending : null;
  // A question can also wait on a run that is no longer the newest of the session.
  const routedRunId = new URLSearchParams(window.location.search).get('run');
  const asking = useMemo(() => {
    const waiting = activeRuns.filter((run) => run.status === 'WAITING' && run.wait_reason === 'USER');
    if (answerRun) return waiting.find((run) => run.id === answerRun) ?? null;
    if (routedRunId) return waiting.find((run) => run.id === routedRunId) ?? null;
    return waiting.length === 1 ? waiting[0] : null;
  }, [activeRuns, answerRun, routedRunId]);
  const answering = sending ? null : asking;
  const busy = Boolean(activeSession && activeSession === workspaceBlocked) || Boolean(linkedRun || (answerRun && !asking)) || preferencesBusy || sending || goalStarting || (answering ? Boolean(acting[answering.id]) : activeRuns.some(isActive));

  const upsertRun = useCallback((run: RunView) => {
    setRuns((previous) => {
      const list = previous[run.session_id] || [];
      const index = list.findIndex((item) => item.id === run.id);
      if (index >= 0 && list[index].version > run.version) return previous;
      const next = [...list];
      if (index >= 0) next[index] = run;
      else next.push(run);
      return { ...previous, [run.session_id]: next };
    });
  }, []);

  const refreshSessions = useCallback(() => {
    const request = ++listRequest.current;
    return api.listSessions().then(rows => {
      if (request !== listRequest.current) return;
      setSessions(rows);
      setListState('ready');
      setListError('');
    }, reason => {
      if (request !== listRequest.current) return;
      setListState('error');
      setListError(errorText(reason));
    });
  }, []);

  const refreshRuns = useCallback(async (sessionId: string) => {
    const identity = (runRequests.current[sessionId] || 0) + 1;
    runRequests.current[sessionId] = identity;
    const known = new Set((runsRef.current[sessionId] || []).map((run) => run.id));
    const rows = await api.listRuns(sessionId);
    if (runRequests.current[sessionId] !== identity) return rows;
    setRuns((previous) => {
      const existing = previous[sessionId] || [];
      const merged = rows.map((run) => {
        const cached = existing.find((item) => item.id === run.id);
        return cached && cached.version > run.version ? cached : run;
      });
      // Do not drop a run discovered while this list request was in flight.
      merged.push(...existing.filter((run) => !known.has(run.id) && !rows.some((row) => row.id === run.id)));
      return { ...previous, [sessionId]: merged };
    });
    return rows;
  }, []);

  const refreshRun = useCallback(async (runId: string) => {
    const run = await api.getRun(runId);
    upsertRun(run);
    return run;
  }, [upsertRun]);

  const refreshModels = useCallback(async () => {
    setModelsLoading(true); setModelsError('');
    try { setModels(await api.listModels()); }
    catch (reason) { setModelsError('模型加载失败：' + errorText(reason)); }
    finally { setModelsLoading(false); }
  }, []);
  useEffect(() => {
    let cancelled = false;
    api.listModels().then((items) => { if (!cancelled) setModels(items); })
      .catch((reason: unknown) => { if (!cancelled) setModelsError('模型加载失败：' + errorText(reason)); })
      .finally(() => { if (!cancelled) setModelsLoading(false); });
    return () => { cancelled = true; };
  }, []);

  useEffect(() => {
    if (!activeSession) return;
    const sessionId = activeSession;
    let cancelled = false;
    api.getPreferences(sessionId).then((value) => {
      if (!cancelled) {
        setPreferenceError('');
        setLoadedPreferences({ sessionId, value });
      }
    }).catch((reason: unknown) => {
      if (cancelled) return;
      if (isNotFound(reason)) forgetMissingSession(sessionId);
      else setPreferenceError('会话偏好加载失败：' + errorText(reason));
    });
    return () => { cancelled = true; };
  }, [activeSession, forgetMissingSession, connectionRevision, preferenceRetry]);

  const changePreferences = async (value: SessionPreferences) => {
    const sessionId = activeSession;
    if (!sessionId) { setDraftPreferences(value); return; }
    if (preferenceRequest.current) return;
    preferenceRequest.current = true;
    setSavingPreferences(true);
    try {
      const saved = await api.savePreferences(sessionId, value);
      if (activeSessionRef.current === sessionId) setLoadedPreferences({ sessionId, value: saved });
    } catch (reason) {
      setError('会话偏好保存失败：' + errorText(reason));
      throw reason;
    } finally {
      preferenceRequest.current = false;
      setSavingPreferences(false);
    }
  };

  // Live reply segments are drawn once per frame from what the stream has delivered so far.
  const flushLive = useCallback(() => {
    liveFrame.current = 0;
    const latest = { ...liveNow.current };
    setLive((previous) => {
      let next = previous;
      for (const [runId, reply] of Object.entries(latest)) {
        if (previous[runId] === reply) continue;
        if (next === previous) next = { ...previous };
        next[runId] = reply;
      }
      return next;
    });
  }, []);

  const setLiveReply = useCallback((runId: string, reply: LiveReply | undefined) => {
    if (!reply || liveNow.current[runId] === reply) return;
    liveNow.current[runId] = reply;
    if (!liveFrame.current) liveFrame.current = window.requestAnimationFrame(flushLive);
  }, [flushLive]);

  const onEvent = useCallback((runId: string, event: HarnessEvent) => {
    streamedAt.current[runId] = Date.now();
    // A completed model response remains visible while the durable message and
    // terminal run catch up; only the response still streaming is resettable.
    setLiveReply(runId, updateLiveReply(liveNow.current[runId], event));
    // Stream deltas and resets are not stored and carry no id.
    if (event.seq <= 0) return;
    lastSeq.current[runId] = Math.max(lastSeq.current[runId] || 0, event.seq);
    setEvents((previous) => {
      const current = previous[runId] || [];
      const merged = mergeEvents(current, [event]);
      return merged === current ? previous : { ...previous, [runId]: merged };
    });
  }, [setLiveReply]);

  const pullEvents = useCallback(async (runId: string) => {
    const fresh = await api.fetchEvents(runId, lastSeq.current[runId] || 0);
    for (const event of fresh) if (event.seq > 0) onEvent(runId, event);
  }, [onEvent]);

  const setEventRead = useCallback((id: string, read: EventRead) => {
    setEventReads(previous => ({ ...previous, [id]: read }));
  }, []);

  useEffect(() => {
    const requests = replayRequests.current;
    return () => {
      for (const ctl of requests.values()) ctl.abort();
      requests.clear();
    };
  }, []);

  // Loads the whole event log of a finished run. serve closes that stream itself.
  const loadEvents = useCallback((run: Pick<RunView, 'id' | 'status'>) => {
    if (isActive(run) || replayRequests.current.has(run.id)) return;
    const controller = new AbortController();
    replayRequests.current.set(run.id, controller);
    setEventRead(run.id, { phase: 'loading' });
    const timeout = window.setTimeout(() => controller.abort(), 8000);
    const isCurrent = () => replayRequests.current.get(run.id) === controller;
    api.streamEvents(run.id, lastSeq.current[run.id] || 0, event => {
      if (isCurrent()) onEvent(run.id, event);
    }, controller.signal, { requireComplete: true }).then(() => {
      if (controller.signal.aborted) throw new Error('读取超时');
      if (isCurrent()) setEventRead(run.id, { phase: 'complete' });
    }).catch(reason => {
      if (isCurrent()) setEventRead(run.id, { phase: 'failed', error: controller.signal.aborted ? '读取超时' : errorText(reason) });
    }).finally(() => {
      window.clearTimeout(timeout);
      if (isCurrent()) replayRequests.current.delete(run.id);
    });
  }, [onEvent, setEventRead]);

  useEffect(() => {
    runsRef.current = runs;
  }, [runs]);

  // The sidebar is an overlay on a narrow window: it closes when the window
  // becomes narrow and returns to the saved choice when it widens again.
  useEffect(() => {
    const query = window.matchMedia(NARROW);
    const onChange = () => {
      setNarrow(query.matches);
      setSidebarOpen(!query.matches && localStorage.getItem(SIDEBAR_KEY) !== 'closed');
    };
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);

  const toggleSidebar = useCallback((open: boolean) => {
    setSidebarOpen(open);
    if (!window.matchMedia(NARROW).matches) localStorage.setItem(SIDEBAR_KEY, open ? 'open' : 'closed');
  }, []);

  useLayoutEffect(() => {
    const dialog = drawer.current;
    if (!dialog) return;
    if (sidebarOpen && !dialog.open) {
      dialog.showModal();
      dialog.querySelector<HTMLInputElement>('input[type=search]')?.focus();
    } else if (!sidebarOpen && dialog.open) {
      dialog.close();
      openSidebarButton.current?.focus();
    }
  }, [narrow, sidebarOpen]);

  // Connection state and the session list.
  useEffect(() => {
    let stopped = false;
    const check = () => {
      api.health().then(health => {
        if (stopped) return;
        setPerRunDefault(health?.workspace_mode === 'per_run');
        setOnline(true);
      }).catch(() => {
        if (!stopped) setOnline(false);
      });
    };
    check();
    void refreshSessions();
    const slow = window.setInterval(() => {
      check();
      void refreshSessions();
    }, 8000);
    return () => {
      stopped = true;
      window.clearInterval(slow);
    };
  }, [refreshSessions]);

  useEffect(() => {
    if (!activeSession) return;
    const sessionId = activeSession;
    let stopped = false;
    refreshRuns(sessionId).catch((reason: unknown) => {
      if (stopped || activeSessionRef.current !== sessionId) return;
      // A session id saved by an earlier serve database no longer exists.
      if (isNotFound(reason)) forgetMissingSession(sessionId);
      else setError(`运行状态加载失败：${errorText(reason)}`);
    });
    return () => { stopped = true; };
  }, [activeSession, sessionRevision, refreshRuns, forgetMissingSession, connectionRevision]);

  // Follow every run of the open session that has not finished: one event
  // stream each, plus a poll of the run view once a second.
  useEffect(() => {
    if (!followKey) return;
    const ids = followKey.split(',');
    const controller = new AbortController();
    const follow = async (runId: string) => {
      while (!controller.signal.aborted) {
        // A new connection starts with the text so far of the response in
        // progress. Keep its segment identity and replace, rather than append,
        // the first replayed delta.
        setLiveReply(runId, prepareLiveReconnect(liveNow.current[runId]));
        try {
          await api.streamEvents(runId, lastSeq.current[runId] || 0, (event) => onEvent(runId, event), controller.signal, {
            onOpen: () => { if (!controller.signal.aborted) setEventRead(runId, { phase: 'live' }); },
          });
        } catch (reason) {
          if (!controller.signal.aborted) setEventRead(runId, { phase: 'failed', error: errorText(reason) });
        }
        if (controller.signal.aborted) return;
        const run = await refreshRun(runId).catch(() => null);
        if (run && !isActive(run)) return;
        await sleep(600);
      }
    };
    for (const runId of ids) void follow(runId);
    const timer = window.setInterval(() => {
      for (const runId of ids) {
        refreshRun(runId).then((run) => {
          const changed = seenVersion.current[runId] !== run.version;
          seenVersion.current[runId] = run.version;
          // A proxy that buffers the stream would hide events until the run ends.
          if (changed && Date.now() - (streamedAt.current[runId] || 0) > 2000) pullEvents(runId).catch(() => undefined);
        }).catch(() => undefined);
      }
    }, 1000);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      void refreshSessions();
    };
  }, [followKey, onEvent, pullEvents, refreshRun, refreshSessions, setLiveReply, setEventRead]);

  // Titles are a UI preference; turn output uses the authoritative root run final_answer.
  useEffect(() => {
    if (!activeSession || titles[activeSession]) return;
    const text = history.messages.find((message) => message.kind === 'input')?.content;
    if (text) setTitles((previous) => ({ ...previous, [activeSession]: text.slice(0, 80) }));
  }, [activeSession, history.messages, setTitles, titles]);

  const inspectedRun = activeRuns.find(row => row.id === inspected);
  const inspectedStatus = inspectedRun?.status;
  useEffect(() => {
    if (!inspected || !inspectedStatus) return;
    loadEvents({ id: inspected, status: inspectedStatus });
  }, [inspected, inspectedStatus, loadEvents]);

  // Keep the newest content in view unless the reader scrolled up.
  useEffect(() => {
    const node = threadRef.current;
    if (!node) return;
    const runSelector = focusRun.current ? '[data-run-id="' + CSS.escape(focusRun.current) + '"]' : '';
    const target = runSelector ? node.querySelector('.current-run' + runSelector + ' :is(.wait-card, .question)') || node.querySelector('.turn' + runSelector) || node.querySelector('.history-message' + runSelector) : null;
    if (target) {
      // A run opened by id is shown at its own turn, not at the newest one.
      stickToBottom.current = false;
      target.scrollIntoView({ block: 'start' });
      if (!history.loading) focusRun.current = null;
    } else if (stickToBottom.current) {
      node.scrollTop = node.scrollHeight;
    }
  }, [activeRuns, events, history.loading, history.messages, live, optimistic, view]);

  const openSession = useCallback((sessionId: string | null) => {
    stickToBottom.current = true;
    setAwayFromBottom(false);
    setError('');
    focusRun.current = null;
    setView('chat');
    if (window.matchMedia(NARROW).matches) setSidebarOpen(false);
    if (window.history.state?.inspectorRun) window.history.replaceState(null, '');
    setInspected(null);
    setAnswerRun(null);
    selectSession(sessionId);
  }, [selectSession]);

  const showPage = useCallback((page: View) => {
    navRevision.current++;
    // Keep a notification while the user supplies its missing credential.
    const pendingLink = page === 'settings' ? linkedRun : null;
    writeLocation(activeSessionRef.current, page, pendingLink);
    setLinkedRun(pendingLink);
    setInspected(null);
    setView(page);
    if (window.matchMedia(NARROW).matches) setSidebarOpen(false);
  }, [linkedRun, writeLocation]);

  useEffect(() => {
    const onCommand = (event: Event) => {
      if (document.querySelector('dialog:modal:not(.sidebar)')) return;
      switch ((event as CustomEvent<string>).detail) {
        case 'new-chat': openSession(null); break;
        case 'settings': showPage('settings'); break;
        case 'sidebar': toggleSidebar(!sidebarOpen); break;
      }
    };
    window.addEventListener('workspace-command', onCommand);
    return () => window.removeEventListener('workspace-command', onCommand);
  }, [openSession, showPage, sidebarOpen, toggleSidebar]);

  const focusGoalCard = () => {
    const node = document.querySelector<HTMLElement>('.goal-card');
    node?.scrollIntoView({ block: 'nearest' });
    node?.focus({ preventScroll: true });
  };
  const changeWorkMode = (mode: WorkMode) => {
    if (mode === 'goal' && openGoal) {
      focusGoalCard();
      return;
    }
    if (mode === 'goal') {
      setGoalEditorMode(draftKey, true);
      window.setTimeout(() => document.querySelector<HTMLTextAreaElement>('.goal-editor textarea')?.focus(), 0);
      return;
    }
    setGoalEditorMode(draftKey, false);
    void changePreferences({ ...preferences, work_mode: mode }).catch(() => undefined);
  };
  const startNewGoal = () => {
    setGoalEditorMode(draftKey, true);
    window.setTimeout(() => document.querySelector<HTMLTextAreaElement>('.goal-editor textarea')?.focus(), 0);
  };
  const goalCreateError = (reason: unknown) => {
    const message = errorText(reason);
    if (reason instanceof ApiError) {
      if (reason.status === 400) return `目标内容或上限无效：${message}`;
      if (reason.status === 404) return '会话不存在，无法创建目标';
      if (reason.status === 409) return `已有未结束的目标；请查看目标状态卡。${message}`;
    }
    return `创建目标失败：${message}`;
  };
  const startGoal = async () => {
    const sourceKey = draftKey;
    const draftForGoal = goalDraft;
    setError('');
    setSubmitError(sourceKey, '');
    setGoalStarting(true);
    const originVersion = selectionVersion.current;
    let sessionId = activeSession;
    let created = false;
    try {
      if (!sessionId) {
        let workspace = workspaceSelection || undefined;
        if (!workspace && !perRunDefault) {
          const roots = await api.workspaceRoots().catch(() => undefined);
          workspace = roots ? preferredWorkspace(roots) || undefined : undefined;
          if (workspace) setWorkspaceSelection(workspace);
        }
        sessionId = (await api.createSession(workspace)).id;
        created = true;
        const saved = await api.savePreferences(sessionId, { ...preferences });
        const now = new Date().toISOString();
        const row = { id: sessionId, workspace, workspace_exists: true, created_at: now, updated_at: now, run_count: 0 };
        setSessions((previous) => [row, ...previous.filter(item => item.id !== row.id)]);
        setRuns((previous) => ({ ...previous, [sessionId as string]: [] }));
        if (selectionVersion.current === originVersion) {
          setDrafts(previous => ({ ...previous, [sessionId as string]: previous[''] ?? '', '': '' }));
          setGoalDrafts(previous => ({ ...previous, [sessionId as string]: previous[''] ?? emptyGoalDraft, '': emptyGoalDraft }));
          selectSession(sessionId);
          setLoadedPreferences({ sessionId, value: saved });
        }
      }
      await api.createGoal(sessionId, goalPayload(draftForGoal));
      const target = sessionId;
      setGoalDrafts(previous => ({ ...previous, [target]: emptyGoalDraft, '': emptyGoalDraft }));
      setGoalEditorModes(previous => ({ ...previous, [target]: false, '': false }));
      setTitles((previous) => (previous[target] ? previous : { ...previous, [target]: draftForGoal.objective.slice(0, 80) }));
      if (activeSessionRef.current === target) {
        void sessionGoal.refresh();
        void refreshRuns(target).catch(() => undefined);
      }
      void refreshSessions();
    } catch (reason) {
      const key = sessionId ?? sourceKey;
      if (created && sessionId) setGoalDrafts(previous => ({ ...previous, [sessionId as string]: draftForGoal }));
      else setGoalDrafts(previous => ({ ...previous, [key]: draftForGoal }));
      setSubmitError(key, created ? `新建对话后创建目标失败：${goalCreateError(reason)}` : goalCreateError(reason));
    } finally {
      setGoalStarting(false);
    }
  };

  const send = async (text: string, planRunId?: string) => {
    setError('');
    setSubmitError(draftKey, '');
    const context = planRunId ? emptyContext : draftContext;
    if (!planRunId) { setDraft(''); setSessionContext(draftKey, emptyContext); }
    const mcpInputs = planRunId ? [] : mcpDraft.take();
    const selectedPreferences = { ...preferences };
    const runPreferences = { ...selectedPreferences };
    delete runPreferences.work_mode;
    const originVersion = selectionVersion.current;
    setPendingBySession(previous => ({ ...previous, [draftKey]: { text } }));
    let sessionId = activeSession;
    try {
      if (!sessionId) {
        let workspace = workspaceSelection || undefined;
        if (!workspace && !perRunDefault) {
          const roots = await api.workspaceRoots().catch(() => undefined);
          workspace = roots ? preferredWorkspace(roots) || undefined : undefined;
          if (workspace) setWorkspaceSelection(workspace);
        }
        sessionId = (await api.createSession(workspace)).id;
        const saved = await api.savePreferences(sessionId, selectedPreferences);
        const now = new Date().toISOString();
        const created = { id: sessionId, workspace, workspace_exists: true, created_at: now, updated_at: now, run_count: 0 };
        setSessions((previous) => [created, ...previous.filter(item => item.id !== created.id)]);
        setRuns((previous) => ({ ...previous, [created.id]: [] }));
        if (selectionVersion.current === originVersion) {
          setDrafts(previous => ({ ...previous, [created.id]: previous[''] ?? '', '': '' }));
          selectSession(sessionId);
          setLoadedPreferences({ sessionId, value: saved });
        }
        clearPending(draftKey);
        setPendingBySession(previous => ({ ...previous, [created.id]: { text } }));
      }
    } catch (reason) {
      clearPending(draftKey);
      mcpDraft.restore(draftKey, mcpInputs);
      if (!planRunId) { setSessionDraft(draftKey, text, true); setSessionContext(draftKey, context); }
      setSubmitError(draftKey, `新建对话失败：${createSessionError(reason)}`);
      return;
    }
    const target = sessionId;
    const known = new Set((runsRef.current[target] || []).map((run) => run.id));
    let adopted = false;
    let finished = false;
    const adopt = (run: RunView) => {
      adopted = true;
      upsertRun(run);
      setPendingBySession(current => current[target] ? { ...current, [target]: { text, runId: run.id } } : current);
    };
    setTitles((previous) => (previous[target] ? previous : { ...previous, [target]: text.slice(0, 80) }));
    if (activeSessionRef.current === target) stickToBottom.current = true;
    // Runs this browser has not loaded yet, such as child runs, are not the new one.
    await api.listRuns(target).then((rows) => rows.forEach((run) => known.add(run.id))).catch(() => undefined);
    // serve may answer the POST only when the run stops. Until then the new
    // run is found in the session's run list so its events can be followed.
    const finder = window.setInterval(() => {
      if (adopted) return;
      api.listRuns(target).then((rows) => {
        const fresh = rows.find((run) => !known.has(run.id) && !run.parent_id);
        if (fresh && !adopted && !finished) adopt(fresh);
      }).catch(() => undefined);
    }, 500);
    try {
      const skill = skillInvocation(text);
      adopt(await withUploadedImages(target, context.images, ids => api.createRun(target, skill?.task ?? text, {
        ...runPreferences, mcp_context: mcpInputs.length ? mcpInputs : undefined, skill: skill?.name, plan_run_id: planRunId,
        files: context.files.length ? context.files : undefined, image_ids: ids.length ? ids : undefined,
      })));
      setLastSubmitted(previous => ({ ...previous, [target]: text }));
      if (planRunId) {
        const saved = await api.getPreferences(target).catch(() => null);
        if (saved && activeSessionRef.current === target) setLoadedPreferences({ sessionId: target, value: saved });
      }
    } catch (reason) {
      if (adopted) {
        refreshRuns(target).catch(() => undefined);
      } else {
        mcpDraft.restore(target, mcpInputs);
        if (!planRunId) { setSessionDraft(target, text, true); setSessionContext(target, context); }
        setSubmitError(target, sendRunError(reason));
      }
    } finally {
      finished = true;
      window.clearInterval(finder);
      clearPending(target);
      history.refresh();
      void refreshSessions();
    }
  };

  const respond = async (runId: string, body: { decision?: string; answer?: string }) => {
    if (responding.current.has(runId)) return false;
    responding.current.add(runId);
    setError('');
    setSubmitError(draftKey, '');
    setActing((previous) => ({ ...previous, [runId]: true }));
    try {
      upsertRun(await api.respond(runId, body));
      return true;
    } catch (reason) {
      setSubmitError(draftKey, `提交失败：${errorText(reason)}`);
      return false;
    } finally {
      responding.current.delete(runId);
      setActing((previous) => ({ ...previous, [runId]: false }));
      history.refresh();
      refreshRun(runId).catch(() => undefined);
    }
  };

  const addBudget = async (runId: string, extension: BudgetExtension) => {
    setActing((previous) => ({ ...previous, [runId]: true }));
    try {
      upsertRun(await api.addBudget(runId, extension));
    } catch (reason) {
      setError(`补充预算失败：${errorText(reason)}`);
    } finally {
      setActing((previous) => ({ ...previous, [runId]: false }));
      history.refresh();
    }
  };

  const answer = async (run: RunView, text: string) => {
    setDraft('');
    stickToBottom.current = true;
    if (await respond(run.id, { answer: text })) {
      setAnswerRun(current => current === run.id ? null : current);
      return;
    }
    setSessionDraft(run.session_id, text, true);
  };

  const cancel = async (runId: string) => {
    setActing((previous) => ({ ...previous, [runId]: true }));
    try {
      upsertRun(await api.cancel(runId));
    } catch (reason) {
      setError(`取消失败：${errorText(reason)}`);
    } finally {
      setActing((previous) => ({ ...previous, [runId]: false }));
      history.refresh();
    }
  };

  const stop = async () => {
    if (latestRun && isActive(latestRun)) await cancel(latestRun.id);
  };

  const openInspector = (id: string, replace = false) => {
    const state = { ...window.history.state, inspectorRun: id, fromObservability: view === 'observability' };
    if (replace || window.history.state?.inspectorRun) window.history.replaceState(state, '');
    else window.history.pushState(state, '');
    setInspected(id);
  };

  const closeInspector = () => {
    if (window.history.state?.inspectorRun) window.history.back();
    else setInspected(null);
  };

  const openRun = async (runId: string) => {
    const revision = ++navRevision.current;
    try {
      const run = await api.getRun(runId);
      if (navRevision.current !== revision) return;
      const changingView = currentView() !== 'chat';
      openSession(run.session_id);
      // Held while the rest of the session loads around the turn.
      focusRun.current = run.id;
      writeLocation(run.session_id, 'chat', run.id, true);
      if (run.status === 'WAITING' && run.wait_reason === 'USER') setAnswerRun(run.id);
      upsertRun(run);
      openInspector(run.id, changingView);
    } catch (reason) {
      if (navRevision.current === revision) setError(`无法打开运行：${errorText(reason)}`);
    }
  };

  useEffect(() => {
    if (!linkedRun) return;
    let cancelled = false;
    api.getRun(linkedRun).then((run) => {
      if (cancelled || new URLSearchParams(window.location.search).get('run') !== linkedRun) return;
      selectSession(run.session_id, false);
      writeLocation(run.session_id, 'chat', run.id, true);
      setLinkedRun(null);
      setView('chat');
      setLinkFailure(null);
      setError('');
      focusRun.current = run.id;
      setAnswerRun(run.status === 'WAITING' && run.wait_reason === 'USER' ? run.id : null);
      upsertRun(run);
    }).catch((reason: unknown) => {
      if (!cancelled) setLinkFailure({ id: linkedRun, message: '无法打开运行：' + errorText(reason) });
    });
    return () => { cancelled = true; };
  }, [linkedRun, connectionRevision, linkRetry, selectSession, upsertRun, writeLocation]);

  const selectedModel = models.find((model) => model.id === preferences.model_id || model.legacy_id === preferences.model_id);
  const modelAvailable = Boolean(selectedModel);
  const modelBlocked = modelsLoading || Boolean(modelsError) || !modelAvailable;

  const actions: TurnActions = {
    implementPlan: busy || modelBlocked || answering ? undefined : run => {
      if (run.session_id === activeSession && run.plan_mode && run.status === 'COMPLETED') void send('开始实施', run.id);
    },
    respond: (runId, body) => void respond(runId, body),
    addBudget: (runId, extension) => void addBudget(runId, extension),
    cancel: (runId) => void cancel(runId),
    inspect: (runId) => {
      const run = activeRuns.find((item) => item.id === runId);
      if (run) {
        openInspector(runId);
      } else {
        void openRun(runId);
      }
    },
    focusAnswer: (runId) => {
      setAnswerRun(runId);
      composerInput.current?.focus();
    },
    loadEvents,
  };

  const groups = useMemo(() => {
    const query = sessionQuery.trim().toLowerCase();
    const sorted = [...sessions].sort((a, b) => (b.latest_run_at || b.updated_at).localeCompare(a.latest_run_at || a.updated_at));
    const out: { label: string; items: SessionView[] }[] = [];
    for (const session of sorted) {
      if (query && ![sessionTitle(session, titles[session.id]), session.id].some(value => value.toLowerCase().includes(query))) continue;
      const label = dayGroup(session.latest_run_at || session.updated_at);
      const group = out.find((item) => item.label === label);
      if (group) group.items.push(session);
      else out.push({ label, items: [session] });
    }
    return out;
  }, [sessions, titles, sessionQuery]);

  const refreshHistory = () => {
    history.refresh();
    if (preferenceError) setPreferenceRetry(value => value + 1);
    if (activeSession) void refreshRuns(activeSession).catch(() => undefined);
  };
  const empty = view === 'chat' && !activeSession && !optimistic;
  const followUpTargets = sending || linkedRun || (answerRun && !answering) || preferencesBusy ? [] :
    activeRuns.filter(run => !run.parent_id && isActive(run) && !acting[run.id]
      && (!answering || answering.id === run.id || answering.parent_id === run.id))
      .map(run => ({ id: run.id, running: run.status === 'RUNNING' }));
  const composer = (
    <>
    {!modelsLoading && (modelsError || !modelAvailable) && <div className="model-notice" role="status">
      <span>{modelsError || (models.length === 0 ? '还没有已配置模型。' : '当前模型不可用，请重新选择。')}</span>
      {modelsError && <button type="button" className="ghost-button" onClick={() => void refreshModels()}>重试</button>}
      <button type="button" className="ghost-button" onClick={() => showPage('settings')}>去配置模型服务</button>
    </div>}
    {workMode === 'goal' && !openGoal ? <GoalEditor draft={goalDraft} onChange={(value) => setGoalDraft(draftKey, value)} onSubmit={() => void startGoal()} onCancel={() => setGoalEditorMode(draftKey, false)} busy={goalStarting} error={submitError} /> : <Composer
      followUp={activeSession && activeRuns.length ? {
        session: activeSession,
        targets: followUpTargets,
        onDispatched: id => { if (!activeRuns.some(run => run.id === id)) void refreshRun(id).catch(() => undefined); },
        clearSentDraft: text => setDrafts(previous => previous[activeSession] === text ? { ...previous, [activeSession]: '' } : previous),
      } : undefined}
      key={draftKey}
      session={activeSession || undefined}
      context={draftContext}
      onContext={value => setSessionContext(draftKey, value)}
      inputRef={composerInput}
      hasMCPInput={!answering && mcpDraft.items.length > 0}
      mcpPicker={!answering && <MCPContextPicker key={draftKey} draft={draft} changeDraft={setDraft} items={mcpDraft.items}
        changeItems={mcpDraft.change} focus={() => composerInput.current?.focus()} />}
      previousPrompt={previousPrompt}
      value={draft}
      onChange={setDraft}
      onSubmit={() => {
        const text = draft.trim() || (!answering && mcpDraft.items.length ? '请参考附加的 MCP 内容。' : '');
        if ((!text && (answering || !hasReferences(draftContext))) || busy || (!answering && (modelBlocked || mcpTrigger(draft)))) return;
        if (answering) void answer(answering, text);
        else void send(text);
      }}
      onStop={latestRun && isActive(latestRun) ? () => void stop() : undefined}
      busy={Boolean(busy || (!answering && modelBlocked))}
      stopping={latestRun ? acting[latestRun.id] : false}
      placeholder={answering ? '回答问题…' : '发消息…'}
      skillsEnabled={!answering}
      hint={online === false ? '未连接' : answering ? '回复后继续本轮' : undefined}
      autoFocus={view === 'chat'}
      models={models}
      selectedModel={selectedModel}
      modelsLoading={modelsLoading}
      modelSelectionDisabled={preferencesBusy || modelsLoading || Boolean(modelsError)}
      onModelChange={(model_id) => { void changePreferences({ ...preferences, model_id }).catch(() => undefined); }}
      reasoningEffort={preferences.reasoning_effort}
      onReasoningChange={(reasoning_effort) => { void changePreferences({ ...preferences, reasoning_effort }).catch(() => undefined); }}
      approvalMode={preferences.approval_mode}
      onApprovalModeChange={(approval_mode) => { void changePreferences({ ...preferences, approval_mode }).catch(() => undefined); }}
      preferencesBusy={preferencesBusy || modelBlocked}
    />}
    </>
  );

  const sections: { label: string; title?: string; icon: IconName; current: boolean; open: () => void }[] = [
    { label: '对话', icon: 'terminal', current: view === 'chat', open: () => showPage('chat') },
    { label: '任务', icon: 'refresh', current: view === 'tasks', open: () => showPage('tasks') },
    { label: '扩展', title: '管理 Skills 和 MCP 服务', icon: 'extensions', current: inExtensions, open: () => showPage(view === 'mcp' ? 'mcp' : 'skills') },
    { label: '观测', icon: 'activity', current: view === 'observability', open: () => showPage('observability') },
  ];
  const Sidebar = narrow ? 'dialog' : 'aside';
  return (
    <EventReads.Provider value={eventReads}><div className={`app ${sidebarOpen ? 'with-sidebar' : 'collapsed'} ${inspectedRun && view === 'chat' ? 'with-inspector' : ''}`}>
      {!narrow && <nav className="rail" aria-label="工作区">
        {sections.map(item => <button type="button" key={item.label} className="rail-btn" aria-label={item.label} title={item.title || item.label}
          aria-current={item.current ? 'true' : undefined} onClick={item.open}><Icon name={item.icon} size={20} /></button>)}
        <span className="rail-space" />
        {appearanceControl}
        <button type="button" className="rail-btn" aria-label="设置" title={online === false ? '设置 · 未连接' : online ? '设置 · 已连接' : '设置 · 连接中…'}
          aria-current={view === 'settings' ? 'true' : undefined} onClick={() => showPage('settings')}>
          <Icon name="settings" size={20} /><span className={`badge ${online === false ? 'tone-fail' : online ? 'tone-ok' : 'tone-idle'}`} />
        </button>
      </nav>}
      <Sidebar id="workspace-sidebar" className="sidebar" aria-label="对话列表" hidden={!sidebarOpen}
        ref={node => { drawer.current = narrow ? node as HTMLDialogElement : null; }}
        onCancel={event => { event.preventDefault(); toggleSidebar(false); }}
        onClick={event => {
          if (!narrow || event.target !== event.currentTarget) return;
          const bounds = event.currentTarget.getBoundingClientRect();
          if (event.clientX < bounds.left || event.clientX >= bounds.right || event.clientY < bounds.top || event.clientY >= bounds.bottom) toggleSidebar(false);
        }}>
        <div className="side-inner">
        <div className="side-head sidebar-top">
          <button type="button" className="brand" onClick={() => openSession(null)}><Icon name="terminal" size={16} />Cloud Harness</button>
          <span className="grow" />
          <button type="button" className="icon-btn" aria-label="收起侧栏" title="收起侧栏" onClick={() => toggleSidebar(false)}><Icon name="sidebar" size={18} /></button>
        </div>
        <div className="side-scroll">
        <nav className="sidebar-nav" aria-label={narrow ? '工作区' : '新建'}>
          <button type="button" aria-current={view === 'chat' && !activeSession ? 'page' : undefined} className={`row new nav-item new-chat ${view === 'chat' && !activeSession ? 'current' : ''}`} onClick={() => openSession(null)}><Icon name="compose" size={18} /><span className="label">新对话</span></button>
          {narrow && sections.slice(1).map(item => <button type="button" key={item.label} className={`row nav-item ${item.current ? 'current' : ''}`}
            aria-current={item.current ? 'page' : undefined} title={item.title} onClick={item.open}><Icon name={item.icon} size={18} /><span className="label">{item.label}</span></button>)}
        </nav>
        <label className="session-search">
          <Icon name="search" size={16} />
          <input type="search" aria-label="搜索对话" placeholder="搜索对话" value={sessionQuery} onChange={event => setSessionQuery(event.target.value)} />
        </label>
        <div className="session-list">
          {listState === 'error' && <div className="sidebar-empty" role="alert">会话加载失败：{listError}
            <button type="button" className="ghost-button" onClick={() => { setListState('loading'); void refreshSessions(); }}>重试</button>
          </div>}
          {listState === 'loading' && <p className="sidebar-empty" role="status">正在加载对话…</p>}
          {listState === 'ready' && groups.length === 0 && <p className="sidebar-empty" role="status">{sessionQuery ? '没有匹配的对话' : '历史对话会显示在这里'}</p>}
          {groups.map((group) => (
            <section key={group.label}>
              <h2 className="sect">{group.label}</h2>
              {group.items.map((session) => (
                <button type="button" key={session.id} data-session-id={session.id} aria-current={view === 'chat' && session.id === activeSession ? 'page' : undefined} className={`row task session-item ${view === 'chat' && session.id === activeSession ? 'current' : ''}`} onClick={() => openSession(session.id)} title={sessionTitle(session, titles[session.id])}>
                  <span className="label session-title">{sessionTitle(session, titles[session.id])}</span>
                  {session.latest_run_status === 'RUNNING' && <Icon name="loading" label="运行中" />}
                  {session.latest_run_status === 'WAITING' && <span className="dot tone-wait" aria-label="等待处理" />}
                  {session.latest_run_status === 'FAILED' && <span className="dot tone-fail" aria-label="失败" />}
                </button>
              ))}
            </section>
          ))}
        </div>
        </div>
        {narrow && <div className="sidebar-foot">
          <button type="button" className={`row nav-item ${view === 'settings' ? 'current' : ''}`} aria-current={view === 'settings' ? 'page' : undefined} onClick={() => showPage('settings')}><Icon name="settings" size={18} /><span className="label">设置</span></button>
          <span className="connection" title={online === false ? '无法连接' : '连接状态'}>
            <span className={`dot ${online === false ? 'tone-fail' : online ? 'tone-ok' : 'tone-idle'}`} />
            {online === false ? '未连接' : online ? '已连接' : '连接中…'}
          </span>
          {appearanceControl}
        </div>}
        </div>
      </Sidebar>

      <main className="main" onClickCapture={event => {
        if (event.target instanceof window.Element && !inspectedRun) inspectorTrigger.current = event.target.closest('button');
      }}>
        <header className="topbar">
          {!sidebarOpen && <>
            <button type="button" ref={openSidebarButton} className="icon-btn" aria-controls="workspace-sidebar" aria-expanded={false} aria-label="展开侧栏" title="展开侧栏" onClick={() => toggleSidebar(true)}><Icon name="sidebar" /></button>
            <button type="button" className="icon-button" aria-label="新对话" title="新对话" onClick={() => openSession(null)}><Icon name="compose" /></button>
          </>}
          <h1>{view === 'tasks' ? '任务' : inExtensions ? '扩展' : view === 'settings' ? '设置' : view === 'observability' ? '观测' : activeSession ? sessionTitle(sessionSummary, titles[activeSession]) : '新对话'}</h1>
          {view === 'chat' && activeSession && sessionSummary?.workspace && <SessionDirectory path={sessionSummary.workspace} missing={sessionSummary.workspace_exists === false} />}
          {view === 'chat' && activeSession && <button type="button" className="icon-button" disabled={history.loading} onClick={refreshHistory} aria-label="刷新会话历史" title="刷新会话历史"><Icon name="refresh" /></button>}
          <BrowserEntry sessionId={activeSession || undefined} />
        </header>

        {(error || submitError) && <div className="flash" role="alert"><Icon name="alert" /><span>{error || submitError}</span><button type="button" className="icon-button" aria-label="关闭提示" onClick={() => error ? setError('') : setSubmitError(draftKey, '')}><Icon name="close" size={14} /></button></div>}
        {view === 'chat' && linkedRun && <div className="flash" role={linkFailure?.id === linkedRun ? 'alert' : 'status'}>
          <span>{linkFailure?.id === linkedRun ? linkFailure.message : '正在打开目标运行…'}</span>
          {linkFailure?.id === linkedRun && <button type="button" className="ghost-button" onClick={() => { setLinkFailure(null); setLinkRetry(value => value + 1); }}>重试</button>}
          <button type="button" className="ghost-button" onClick={() => openSession(activeSession)}>取消打开</button>
        </div>}
        {view === 'chat' && preferenceError && <div className="flash" role="alert"><span>{preferenceError}</span>
          <button type="button" className="ghost-button" onClick={() => setPreferenceRetry(value => value + 1)}>重试会话偏好</button>
        </div>}
        {view === 'chat' && answerRun && !asking && <div className="flash" role="status"><span>选中的问题已不再等待回答。</span>
          <button type="button" className="ghost-button" onClick={() => setAnswerRun(null)}>结束此次答复</button>
        </div>}

        {view === 'chat' && activeSession && <SessionWorkspace key={activeSession + connectionRevision} sessionId={activeSession} busy={sending || activeRuns.some(isActive)} onBlocked={onWorkspaceBlocked} />}

        {view === 'chat' && empty && (
          <div className="home welcome">
            <div className="hero">
              <Icon name="terminal" size={58} />
              <h2>今天想构建什么？</h2>
            </div>
            <div className="composer-wrap">
              <div className="suggs" role="group" aria-label="示例任务">
                {suggestions.map(({ label, icon, prompt }) => <button type="button" className="sugg" key={label} title={prompt} onClick={event => {
                  setDraft(prompt);
                  event.currentTarget.closest('.welcome')?.querySelector('textarea')?.focus();
                }}><span className="app-ic"><Icon name={icon} size={15} /></span><span>{label}</span></button>)}
              </div>
              <div className="tray">
                {!activeSession && <div className="tray-top session-context-row">
                  <WorkspacePicker value={workspaceSelection} onChange={setWorkspaceSelection} disabled={sending} perRun={perRunDefault} />
                  <WorkModeSelector value={workMode} onChange={changeWorkMode} disabled={sending || goalStarting} planDisabledReason={goalBlocksPlan ? '目标进行中，不能进入计划模式；请先暂停目标' : undefined} />
                </div>}
                {composer}
              </div>
            </div>
          </div>
        )}

        {view === 'chat' && !empty && <>
          <div className="thread" ref={threadRef} onScroll={(event) => {
            const node = event.currentTarget;
            stickToBottom.current = node.scrollHeight - node.scrollTop - node.clientHeight < 120;
            setAwayFromBottom(!stickToBottom.current);
          }}>
            <div className="thread-inner">
              <SessionHistory messages={history.messages} runs={activeRuns} goalRuns={sessionGoal.runs} events={events} live={live} acting={acting} actions={actions} approvalMode={preferencesBusy ? undefined : preferences.approval_mode} loading={history.loading} error={history.error} onRefresh={refreshHistory} onInspect={actions.inspect} />
              {optimistic && <PendingTurn text={optimistic.text} />}
            </div>
          </div>
          <div className="dock">
            {awayFromBottom && <button type="button" className="jump-latest" onClick={() => {
              const node = threadRef.current;
              if (node) node.scrollTop = node.scrollHeight;
              stickToBottom.current = true;
              setAwayFromBottom(false);
            }}><Icon name="down" size={14} />回到最新消息</button>}
            <div className="composer-wrap dock-inner">
              {sessionGoal.goal && <GoalCard goal={sessionGoal.goal} runs={sessionGoal.runs} error={sessionGoal.error} onRefresh={() => void sessionGoal.refresh()} onOpenRun={(id) => actions.inspect(id)} onNewGoal={startNewGoal} />}
              <div className="session-mode-row"><WorkModeSelector value={workMode} onChange={changeWorkMode} disabled={busy} planDisabledReason={goalBlocksPlan ? '目标进行中，不能进入计划模式；请先暂停目标' : undefined} /></div>
              {composer}
            </div>
          </div>
        </>}

        {(view === 'observability' || (inspected && window.history.state?.fromObservability)) &&
          <div className="page-scroll" hidden={view !== 'observability'}><Observability onOpenRun={(runId) => void openRun(runId)} /></div>}
        {view === 'settings' && <div className="page-scroll"><Settings onModelsChanged={refreshModels} onBack={() => showPage('chat')} onConnected={() => {
          setError('');
          setDraftContexts({});
          setConnectionRevision(value => value + 1);
          void refreshModels();
          void refreshSessions();
        }} /></div>}
        {view === 'tasks' && <Tasks />}
        {inExtensions && <div className="page-scroll"><div className="page-inner settings-page extensions-page">
          <div className="extension-bar">
            <nav aria-label="扩展类型">
              <SegmentedControl label="选择扩展类型" value={view} onChange={showPage}
                options={[{ value: 'skills', label: 'Skills' }, { value: 'mcp', label: 'MCP 服务' }]} />
            </nav>
            <button type="button" className="link-button" onClick={() => showPage('chat')}>返回会话</button>
          </div>
          <SettingsPanel active={view === 'skills'}><SkillSettings /></SettingsPanel>
          <SettingsPanel active={view === 'mcp'}><MCPSettings /></SettingsPanel>
        </div></div>}
      </main>

      {inspectedRun && view === 'chat' && (
        <RunInspector onClose={closeInspector} trigger={inspectorTrigger}>
          <div className="inspector-head">
            <div><h2>运行详情</h2><code>{inspectedRun.id}</code></div>
            <button type="button" className="icon-button" aria-label="关闭运行详情" onClick={closeInspector}><Icon name="close" /></button>
          </div>
          <div className="inspector-body">
            <div className="inspector-status">
              <span className={`chip tone-${statusTone(inspectedRun.status)}`}>{statusName(inspectedRun.status)}</span>
              {inspectedRun.wait_reason?.trim() && <span className="chip tone-wait">{waitLabels[inspectedRun.wait_reason] || inspectedRun.wait_reason}</span>}
            </div>
            <dl className="inspector-context">
              <dt>审批模式</dt><dd>{approvalModeLabel(inspectedRun.approval_mode)}</dd>
              {inspectedRun.workspace && <><dt>工作区</dt><dd>{inspectedRun.workspace}</dd></>}
            </dl>
            <RunChanges key={`${inspectedRun.id}:${inspectedRun.status}`} runId={inspectedRun.id}
              reviewBlocked={activeRuns.some(isActive) ? '当前运行结束后即可发起返修。'
                : busy || modelBlocked ? '请先确认模型和会话已就绪。' : undefined}
              onReview={async message => {
                const target = inspectedRun.session_id;
                if (target !== activeSessionRef.current || busy || modelBlocked || activeRuns.some(isActive)) {
                  throw new Error('当前会话尚未就绪，请稍后重试。');
                }
                setPendingBySession(previous => ({ ...previous, [target]: { text: message } }));
                try {
                  const next = await api.createRun(target, message, preferences);
                  upsertRun(next);
                  if (activeSessionRef.current === target && window.history.state?.inspectorRun === inspectedRun.id) {
                    openInspector(next.id, true);
                  }
                  void refreshSessions();
                } finally {
                  clearPending(target);
                }
              }} />
            <RunBudget budget={inspectedRun.budget} />
            <RuleSources events={events[inspectedRun.id] || []} />
            <div className="my-3 grid">
              <SegmentedControl<'trace' | 'events'> label="运行详情视图" value={panel} onChange={setPanel}
                options={[{ value: 'trace', label: '执行步骤' }, { value: 'events', label: <>事件 <span className="mono tabular-nums">{events[inspectedRun.id]?.length ?? (eventReads[inspectedRun.id]?.phase === 'complete' ? 0 : '…')}</span></> }]} />
            </div>
            {panel === 'trace'
              ? <TracePanel key={inspectedRun.id} runId={inspectedRun.id} version={inspectedRun.version} />
              : <><RunEventStatus run={inspectedRun} count={events[inspectedRun.id]?.length || 0} retry={() => loadEvents(inspectedRun)} />
                <EventPanel events={events[inspectedRun.id] || []} /></>}
          </div>
        </RunInspector>
      )}
    </div></EventReads.Provider>
  );
}

function TracePanel({ runId, version }: { runId: string; version: number }) {
  const [trace, setTrace] = useState<TraceView>();
  const [failed, setFailed] = useState<{ version: number; retry: number; message: string }>();
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    api.getTrace(runId, controller.signal).then(data => {
      if (data?.run?.id !== runId) throw new Error('运行轨迹不匹配');
      if (!controller.signal.aborted) setTrace(data);
    }).catch(reason => {
      if (!controller.signal.aborted) setFailed({ version, retry, message: errorText(reason) });
    });
    return () => controller.abort();
  }, [runId, version, retry]);
  const failure = failed?.version === version && failed?.retry === retry && <div className="audit-notice" role="alert">轨迹加载失败：{failed.message} {trace && '以下是上次读取的步骤。'}
    <button type="button" className="ghost-button" onClick={() => setRetry(value => value + 1)}>重试读取步骤</button></div>;
  if (!trace) return failure || <p className="panel-empty" role="status">正在加载执行步骤…</p>;
  const steps = trace.run.steps || [];
  const children = trace.run.children || [];
  if (!steps.length && !children.length && !trace.run.plan_mode && !trace.run.plan_source_run_id) return failure || <p className="panel-empty">还没有执行步骤。</p>;
  return (
    <>{failure}
      {trace.run.plan_mode && <p className="process-note">只读计划</p>}
      {trace.run.plan_source_run_id && <p className="process-note">实施已确认的计划 · <code>{shortId(trace.run.plan_source_run_id)}</code></p>}
      <ol className="trace">
      {steps.map((step, index) => {
        const action = step.action?.trim() || (step.batches || []).find((batch) => batch.action?.trim())?.action || '';
        return (
          <li key={step.id}>
            <div className="trace-title"><span className="trace-index">{index + 1}</span><strong>{actionLabels[action] || action || `步骤 ${index + 1}`}</strong></div>
            {(step.batches || []).flatMap((batch) => (batch.calls || []).map((call) => (
              <div className="trace-call" key={call.id}><code>{call.name || '未知工具'}</code><span className={`chip tone-${statusTone(call.status)}`}>{statusName(call.status)}</span></div>
            )))}
          </li>
        );
      })}
      {children.map((child) => (
        <li key={child.id}>
          <div className="trace-title"><span className="trace-index"><Icon name="branch" /></span><strong>子任务</strong><code>{shortId(child.id)}</code><span className={`chip tone-${statusTone(child.status)}`}>{statusName(child.status)}</span></div>
        </li>
      ))}
    </ol></>
  );
}

function prettyData(data: string) {
  try {
    return JSON.stringify(JSON.parse(data), null, 2);
  } catch {
    return data || '—';
  }
}

function EventPanel({ events }: { events: HarnessEvent[] }) {
  if (!events.length) return null;
  return (
    <ol className="events">
      {events.map((event) => (
        <li key={event.seq}>
          <details>
            <summary><span className="event-seq">#{event.seq}</span><strong>{event.type}</strong></summary>
            <pre>{prettyData(event.data)}</pre>
          </details>
        </li>
      ))}
    </ol>
  );
}
