import { MCPContextPicker } from './MCPContextPicker';
import { useMCPDraft, mcpTrigger } from './mcpDraft';
import { lazy, Suspense, useCallback, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react';
import { ApiError, api, isNotFound } from './api';
import type { ModelOption, SessionPreferences, BudgetExtension, HarnessEvent, RunView, SessionView } from './api';
import { emptyContext, hasReferences, withUploadedImages, type DraftContext } from './composerAttachments';
import { CompactionControl, Composer, PendingTurn } from './Chat';
import { RewindDialog, type RewindModalState } from './RewindDialog';
import { skillInvocation } from './skills';
import type { TurnActions } from './Chat';
import { errorText, isActive, shortId, statusName, statusTone, waitLabels } from './format';
import { Icon, type IconName } from './Icon';
import { Select } from './components/ui/select';
import { BrowserEntry, BrowserPanel, PhoneFiles, type DockIntent } from './BrowserEntry';
import { extractLocalPortTarget } from './browserInput';
import { workspaceFileApi, workspaceFileLookup } from './workspaceFileApi';
import { WorkspaceLinkContext, type WorkspaceLinkActions } from './workspaceLinkContext';
import { useWorkspaceAppearance } from './WorkspaceAppearance';
import { RuleSources } from './RuleSources';
import { SessionWorkspace } from './SessionWorkspace';
import { WorkspaceBrowseDialog, WorkspacePicker } from './WorkspacePicker';
import { WorkModeSelector } from './WorkModeSelector';
import { welcomeContent } from './welcome';
import { GoalEditor } from './GoalEditor';
import { GoalCard } from './GoalCard';
import { emptyGoalDraft, goalPayload, openGoalStatus, useSessionGoal, type GoalDraft, type WorkMode } from './goalUtils';
import { preferredWorkspace, workspaceDisplay } from './workspacePaths';
import { RunBudget } from './RunBudget';
import { RunEventStatus } from './RunEventStatus';
import { EventReads, type EventRead } from './eventReads';
import { RunInspector } from './RunInspector'
import { SubagentBoard } from './SubagentBoard';
import { BotHistory } from './BotHistory';
import { botApi, botError } from './botApi';
import { useHosts, navigateHost } from './useHosts';
import { HostPicker, TopicMenu, TopicSidebar } from './BotNavigation';
import { oldestTopic } from './botTimeline';
import { SessionHistory } from './SessionHistory';
import type { SettingsSection } from './Settings';
import { SegmentedControl } from './components/ui/segmented-control';
import { CommandDialog, type CommandItem } from './components/ui/command';
import { SessionDialogs } from './SessionDialogs';
import { setPortalRoot } from './portalRoot';
import { SessionRow, type SessionMeta } from './SessionRow';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { approvalModeLabel, findPendingApproval } from './approval';
import { mergeEvents, prepareLiveReconnect, updateLiveReply } from './timeline';
import { startVisiblePolling } from './polling';
import { ShortcutReference } from './ShortcutReference';
import { registerContextMenuProvider } from './contextMenu';
import { SecretText } from './SecretText';
import { maskUserText } from './secretFormats';
import { DRAFTS_KEY, loadDraftContexts, saveDraftContexts } from './draftStore';
import { SHORTCUT_REFERENCE_BINDING, detectShortcutPlatform, matchesShortcut } from './shortcuts';
import type { LiveReply } from './timeline';

const Settings = lazy(() => import('./Settings').then(module => ({ default: module.Settings })));
const RunChanges = lazy(() => import('./RunChanges').then(module => ({ default: module.RunChanges })));

type View = 'chat' | 'settings';
const HASH_TO_SECTION: Record<string, SettingsSection> = {
  settings: '模型服务',
  usage: '模型用量',
  memory: '项目记忆',
  connection: '服务连接',
  remote: '远程连接',
  skills: 'Skills',
  mcp: 'MCP 服务',
  tasks: '任务中心',
  observability: '观测',
};
const SECTION_TO_HASH: Record<SettingsSection, string> = {
  '模型服务': 'settings',
  '模型用量': 'usage',
  '项目记忆': 'memory',
  '服务连接': 'connection',
  '远程连接': 'remote',
  Skills: 'skills',
  'MCP 服务': 'mcp',
  '任务中心': 'tasks',
  '观测': 'observability',
};
function currentRoute(): { view: View; settingsSection: SettingsSection } {
  const hash = window.location.hash.slice(1);
  const section = HASH_TO_SECTION[hash];
  return section ? { view: 'settings', settingsSection: section } : { view: 'chat', settingsSection: '模型服务' };
}
const TITLES_KEY = 'cloud-harness.web-titles';
const SESSION_META_KEY = 'cloud-harness.web-session-meta';
const SESSION_KEY = 'cloud-harness.web-session';
// ids chosen from server-backed UI during this page lifetime are already known
// to exist. External URL targets still require the session-list preflight.
const trustedSessionIds = new Set<string>();
const SIDEBAR_KEY = 'cloud-harness.web-sidebar';
const BROWSER_WIDTH_KEY = 'cloud-harness.web-browser-width';
// A zero stored width follows the native workbench's proportional default.
const DEFAULT_BROWSER_WIDTH = 0;
const DRAFT_PREFERENCES_KEY = 'cloud-harness.web-draft-preferences';
const DEFAULT_PREFERENCES: SessionPreferences = { model_id: '', approval_mode: 'ask', work_mode: 'normal' };
function runPreferences({ model_id, approval_mode, reasoning_effort }: SessionPreferences) {
  return { model_id, approval_mode, reasoning_effort };
}
const NARROW = '(max-width: 860px)';

import { EventPanel, TracePanel } from './RunDrawerPanels';
import { getStored, persist } from './storage';
import { useStoredTable, createSessionError, sendRunError, sessionTitle, sleep, useSessionMessages, useStored } from './sessionState';

export default function App() {
  // Some touch browsers send a desktop user agent. Use the device's short edge
  // so rotating a phone or resizing a tablet window doesn't change the tools.
  const shortEdge = Math.min(window.screen.width, window.screen.height);
  const phone = /iPhone|iPod|Android.*Mobile/i.test(window.navigator.userAgent)
    || (shortEdge > 0 && shortEdge <= 540 && window.matchMedia('(pointer: coarse)').matches);
  const appearanceControl = useWorkspaceAppearance();
  const toast = useToast();
  const [commandOpen, setCommandOpen] = useState(false)
  const [shortcutOpen, setShortcutOpen] = useState(false);
  const [view, setView] = useState<View>(() => currentRoute().view);
  const [settingsSection, setSettingsSection] = useState<SettingsSection>(() => currentRoute().settingsSection);
  const [inspected, setInspected] = useState<string | null>(() => window.history.state?.inspectorRun || null);
  const [inspectorTab, setInspectorTab] = useState<'changes' | 'trace' | 'subagents'>('trace');
  const [browserOpen, setBrowserOpen] = useState(() => phone && Boolean(window.history.state?.phoneFiles));
  const [browserActive, setBrowserActive] = useState(false);
  const [dockIntent, setDockIntent] = useState<DockIntent>();
  const dockIntentSeq = useRef(0);
  const [browserWidth, setBrowserWidth] = useStored<number>(BROWSER_WIDTH_KEY, DEFAULT_BROWSER_WIDTH);
  const [browserResizing, setBrowserResizing] = useState(false);
  const browserTrigger = useRef<HTMLButtonElement>(null);
  const sidebarBreakpoint = browserOpen || inspected ? '(max-width: 1279px)' : NARROW;
  const [narrow, setNarrow] = useState(() => window.matchMedia(NARROW).matches);
  const drawer = useRef<HTMLDialogElement>(null);
  const openSidebarButton = useRef<HTMLButtonElement>(null);
  const [sidebarOpen, setSidebarOpen] = useState(() => getStored(SIDEBAR_KEY) !== 'closed' && !window.matchMedia(NARROW).matches);
  const [sessions, setSessions] = useState<SessionView[]>([]);
  const sessionsRef = useRef<SessionView[]>([]);
  useEffect(() => { sessionsRef.current = sessions; }, [sessions]);
  const [missingSession, setMissingSession] = useState<string | null>(null);
  const sessionValidationRequest = useRef<string | null>(null);
  const [listState, setListState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [listError, setListError] = useState('');
  const listRequest = useRef(0);
  const [searchOpen, setSearchOpen] = useState(false);
  const [browseRoots, setBrowseRoots] = useState<Awaited<ReturnType<typeof api.workspaceRoots>>>();
  const [sessionQuery, setSessionQuery] = useState('');
  const [workspaceFilter, setWorkspaceFilter] = useState('all');
  const [showArchived, setShowArchived] = useState(false);
  const [sessionBusy, setSessionBusy] = useState<Record<string, boolean>>({});
  const [pendingDelete, setPendingDelete] = useState<SessionView | null>(null)
  const [pendingArchive, setPendingArchive] = useState<SessionView | null>(null)
  const [rewindModal, setRewindModal] = useState<RewindModalState | null>(null);
  const [rewindPreviewing, setRewindPreviewing] = useState(false);
  const [runs, setRuns] = useState<Record<string, RunView[]>>({});
  const [titles, setTitles] = useStoredTable<string>(TITLES_KEY, item => typeof item === 'string');
  const [renaming, setRenaming] = useState<{ id: string; draft: string } | null>(null);
  const [sessionMeta, setSessionMeta] = useStoredTable<SessionMeta>(SESSION_META_KEY, item => Boolean(item && typeof item === 'object' && (item.title == null || typeof item.title === 'string')));
  const sessionLabel = useCallback((session: SessionView | undefined) => sessionMeta[session?.id || '']?.title || sessionTitle(session, session ? titles[session.id] : undefined), [sessionMeta, titles]);
  const [linkedRun, setLinkedRun] = useState(() => new URLSearchParams(window.location.search).get('run'));
  const [linkFailure, setLinkFailure] = useState<{ id: string; message: string } | null>(null);
  const [linkRetry, setLinkRetry] = useState(0);
  const [botTarget, setBotTarget] = useState(() => new URLSearchParams(window.location.hash.slice(1)).get('bot'));
  const [creatingTopic, setCreatingTopic] = useState(false);
  const [detailTopic, setDetailTopic] = useState('');
  const [activeSession, setActiveSession] = useState<string | null>(() => new URLSearchParams(window.location.search).get('session') || (linkedRun || botTarget ? null : getStored(SESSION_KEY)));
  const [sessionLinkId, setSessionLinkId] = useState<string | null>(() => {
    const id = new URLSearchParams(window.location.search).get('session');
    return id && !trustedSessionIds.has(id) ? id : null;
  });
  // A new URL target is only a request until the session list confirms it.
  // Keeping dependent effects on the confirmed id prevents missing deep links from
  // fanning out into session-scoped 404s before we can show a controlled state.
  // A session selected earlier in this page lifetime is already validated.
  const loadedSession = activeSession && (sessionLinkId !== activeSession || sessions.some((session) => session.id === activeSession)) ? activeSession : null;
  // The empty key belongs to the new-conversation composer until a session exists.
  const [workspaceOverride, setWorkspaceOverride] = useState('');
  const draftKey = loadedSession ?? (workspaceOverride ? `new:${workspaceOverride}` : '');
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
  const hosts = useHosts(connectionRevision);
  const [workspaceSelection, setWorkspaceSelection] = useState('');
  const [isolatedDraft, setIsolatedDraft] = useState(false);
  const [workspaceBlocked, setWorkspaceBlocked] = useState('');
  const onWorkspaceBlocked = useCallback((id: string, blocked: boolean) => {
    setWorkspaceBlocked(current => blocked ? id : current === id ? '' : current);
  }, []);
  const [draftPreferences, setDraftPreferences] = useStored<SessionPreferences>(DRAFT_PREFERENCES_KEY, DEFAULT_PREFERENCES);
  const [loadedPreferences, setLoadedPreferences] = useState<{ sessionId: string; value: SessionPreferences } | null>(null);
  // A successful create owns this session even if its initial preference write fails.
  const initialPreferences = useRef(new Map<string, SessionPreferences>());
  const [savingPreferences, setSavingPreferences] = useState(false);
  const preferenceRequest = useRef(false);
  const [preferenceError, setPreferenceError] = useState('');
  const [preferenceRetry, setPreferenceRetry] = useState(0);
  const preferences = loadedSession ? (loadedPreferences?.sessionId === loadedSession ? loadedPreferences.value : DEFAULT_PREFERENCES) : draftPreferences;
  const preferencesBusy = savingPreferences || Boolean(loadedSession && loadedPreferences?.sessionId !== loadedSession);
  const effectiveModelId = (() => {
    if (preferences.model_id && models.some((model) => model.id === preferences.model_id || model.legacy_id === preferences.model_id)) {
      return preferences.model_id;
    }
    if ((!preferences.model_id || preferences.model_id === 'default') && models.length > 0) {
      return models[0].id;
    }
    return preferences.model_id;
  })();
  const selectedModel = models.find((model) => model.id === effectiveModelId || model.legacy_id === effectiveModelId);
  const effectivePreferences = selectedModel && effectiveModelId !== preferences.model_id
    ? { ...preferences, model_id: selectedModel.id }
    : preferences;
  const modelAvailable = Boolean(selectedModel);
  const modelBlocked = modelsLoading || Boolean(modelsError) || !modelAvailable;
  const inspectorTrigger = useRef<HTMLElement | null>(null);
  const [panel, setPanel] = useState<'trace' | 'events'>('trace');
  const [perRunDefault, setPerRunDefault] = useState(false);
  const [online, setOnline] = useState<boolean | null>(null);
  const wasOffline = useRef(false);
  const [error, setError] = useState('');
  const [drafts, setDrafts] = useStoredTable<string>(DRAFTS_KEY, item => typeof item === 'string');
  const [draftContexts, setDraftContexts] = useState<Record<string, DraftContext>>(loadDraftContexts);
  const previousContexts = useRef(draftContexts);
  useEffect(() => {
    saveDraftContexts(draftContexts, previousContexts.current);
    previousContexts.current = draftContexts;
  }, [draftContexts]);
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
  const clearDraftIfText = (key: string, text: string) => setDrafts(previous => previous[key]?.trim() === text.trim() ? { ...previous, [key]: '' } : previous);
  const clearContextIf = (key: string, context: DraftContext) => setDraftContexts(previous => previous[key] === context ? { ...previous, [key]: emptyContext } : previous);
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
  const writeLocation = useCallback((session: string | null, page: View, run: string | null, replace = false, section?: SettingsSection) => {
    const url = new URL(window.location.href);
    for (const [key, value] of [['session', session], ['run', run]] as const) {
      if (value) url.searchParams.set(key, value);
      else url.searchParams.delete(key);
    }
    url.hash = page === 'chat' ? '' : SECTION_TO_HASH[section ?? '模型服务'];
    if (url.href !== window.location.href) {
      if (replace) window.history.replaceState(null, '', url);
      else window.history.pushState(null, '', url);
    }
    routeURL.current = url.href;
  }, []);
  const activeSessionRef = useRef(activeSession);
  const selectionVersion = useRef(0);
  const navRevision = useRef(0);
  const selectSession = useCallback((sessionId: string | null, updateURL = true, trusted = true) => {
    const selected = sessionId ? sessionsRef.current.find(session => session.id === sessionId) : undefined;
    const project = selected?.project_workspace || (!selected?.isolated && selected?.workspace);
    if (project && !selected?.bot) setWorkspaceSelection(project);
    if (trusted && sessionId) trustedSessionIds.add(sessionId);
    setMissingSession(null);
    setSessionLinkId(null);
    sessionValidationRequest.current = null;
    // Save inside the selection action: a reload must not beat a passive
    // effect, and an old effect must not overwrite a newer selection.
    if (!selected?.bot) persist(SESSION_KEY, sessionId);
    if (activeSessionRef.current !== sessionId) {
      selectionVersion.current++;
      setLoadedPreferences(null);
      setPreferenceError('');
      setAnswerRun(null);
      setRewindModal(null);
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
    const route = currentRoute();
    writeLocation(null, route.view, new URLSearchParams(window.location.search).get('run'), true, route.settingsSection);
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
      if (phone) {
        setBrowserOpen(Boolean(window.history.state?.phoneFiles));
        setDockIntent(undefined);
      }
      // Overlay entries share the URL and preserve the current answer target.
      if (window.location.href === routeURL.current) return;
      routeURL.current = window.location.href;
      navRevision.current++;
      const params = new URLSearchParams(window.location.search);
      const route = currentRoute();
      setBotTarget(new URLSearchParams(window.location.hash.slice(1)).get('bot'));
      setView(route.view);
      setSettingsSection(route.settingsSection);
      setError('');
      setAnswerRun(null);
      focusRun.current = null;
      setLinkedRun(params.get('run'));
      setLinkFailure(null);
      const linkedSession = params.get('session');
      const sessionLink = linkedSession && !trustedSessionIds.has(linkedSession) ? linkedSession : null;
      selectSession(linkedSession, false, false);
      setSessionLinkId(sessionLink);
      if (drawer.current) setSidebarOpen(false);
    };
    const params = new URLSearchParams(window.location.search);
    if (!params.has('run') && !params.has('session') && activeSessionRef.current) {
      const route = currentRoute();
      writeLocation(activeSessionRef.current, route.view, null, true, route.settingsSection);
    }
    window.addEventListener('popstate', sync);
    window.addEventListener('hashchange', sync);
    return () => {
      window.removeEventListener('popstate', sync);
      window.removeEventListener('hashchange', sync);
    };
  }, [phone, selectSession, writeLocation]);
  const runsRef = useRef(runs);
  const runRequests = useRef<Record<string, number>>({});

  // History is never filtered by a root run; children retain their own facts
  // and current waits. Prefer the newest root for the main stop/status control.
  const activeRuns = useMemo(() => loadedSession ? (runs[loadedSession] || []) : [], [loadedSession, runs]);
  const pendingApproval = useMemo(() => findPendingApproval(activeRuns), [activeRuns]);
  const sessionSummary = sessions.find((session) => session.id === loadedSession);
  const botTopic = Boolean(sessionSummary?.bot);
  const assistant = botTopic && detailTopic !== loadedSession;
  const devSessions = useMemo(() => sessions.filter(session => !session.bot), [sessions]);
  const sessionRevision = sessionSummary ? `${sessionSummary.updated_at}:${sessionSummary.run_count}:${sessionSummary.latest_run_at}:${sessionSummary.latest_run_status}` : '';
  const latestRun = [...activeRuns].reverse().find((run) => !run.parent_id) || activeRuns[activeRuns.length - 1] || null;
  const followKey = useMemo(() => activeRuns.filter(isActive).map((run) => run.id).join(','), [activeRuns]);
  const historyRevision = `${connectionRevision}|${sessionRevision}|${activeRuns.map((run) => `${run.id}:${run.version}:${run.status}:${events[run.id]?.at(-1)?.seq || 0}`).join('|')}`;
  const history = useSessionMessages(loadedSession, historyRevision, forgetMissingSession);
  const goalActivityKey = activeRuns.map((run) => `${run.id}:${run.version}:${run.status}:${events[run.id]?.at(-1)?.seq || 0}`).join('|');
  const [goalRevision, setGoalRevision] = useState(0);
  const sessionGoal = useSessionGoal(assistant ? null : loadedSession, goalActivityKey, goalRevision);
  const openGoal = Boolean(sessionGoal.goal && openGoalStatus(sessionGoal.goal.status));
  const goalBlocksPlan = sessionGoal.goal?.status === 'active' || sessionGoal.goal?.status === 'waiting';
  const previousPrompt = useMemo(() => {
    if (lastSubmitted[draftKey]) return lastSubmitted[draftKey];
    const roots = new Set(activeRuns.filter(run => !run.parent_id).map(run => run.id));
    return history.messages.findLast(message => message.kind === 'input' && message.role === 'user'
      && (!message.run_id || roots.has(message.run_id)))?.content;
  }, [lastSubmitted, draftKey, history.messages, activeRuns]);
  const sending = Boolean(pending);
  const optimistic = loadedSession && pending && !history.messages.some((message) => message.kind === 'input' && message.run_id === pending.runId) ? pending : null;
  // A question can also wait on a run that is no longer the newest of the session.
  const routedRunId = new URLSearchParams(window.location.search).get('run');
  const asking = useMemo(() => {
    const waiting = activeRuns.filter((run) => run.status === 'WAITING' && run.wait_reason === 'USER');
    if (answerRun) return waiting.find((run) => run.id === answerRun) ?? null;
    if (routedRunId) return waiting.find((run) => run.id === routedRunId) ?? null;
    return waiting.length === 1 ? waiting[0] : null;
  }, [activeRuns, answerRun, routedRunId]);
  const answering = sending ? null : asking;
  const busy = Boolean(loadedSession && loadedSession === workspaceBlocked) || Boolean(linkedRun || (answerRun && !asking)) || preferencesBusy || sending || goalStarting || (answering ? Boolean(acting[answering.id]) : activeRuns.some(isActive));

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
    const selection = selectionVersion.current;
    return api.listSessions().then(rows => {
      if (request !== listRequest.current) return;
      setSessions(rows);
      setListState('ready');
      setListError('');
      // The initial list request also validates URL/stored session ids. Do not
      // let an older list response invalidate a session selected while it flew.
      if (selection === selectionVersion.current) {
        const current = activeSessionRef.current;
        setMissingSession(current && !rows.some((row) => row.id === current) ? current : null);
      }
    }, reason => {
      if (request !== listRequest.current) return;
      setListState('error');
      setListError(errorText(reason));
    });
  }, []);

  useEffect(() => {
    if (!activeSession || sessionLinkId !== activeSession || sessions.some((session) => session.id === activeSession)) {
      sessionValidationRequest.current = null;
      return;
    }
    if (missingSession === activeSession || listState !== 'ready' || sessionValidationRequest.current === activeSession) return;
    sessionValidationRequest.current = activeSession;
    void refreshSessions().finally(() => {
      if (sessionValidationRequest.current === activeSession) sessionValidationRequest.current = null;
    });
  }, [activeSession, sessionLinkId, sessions, listState, missingSession, refreshSessions]);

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
    if (!loadedSession) return;
    const sessionId = loadedSession;
    const unsaved = initialPreferences.current.get(sessionId);
    if (unsaved) {
      setLoadedPreferences({ sessionId, value: unsaved });
      return;
    }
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
  }, [loadedSession, forgetMissingSession, connectionRevision, preferenceRetry]);

  const changePreferences = async (value: SessionPreferences) => {
    const sessionId = loadedSession;
    if (!sessionId) { setDraftPreferences(value); return; }
    if (preferenceRequest.current) return;
    preferenceRequest.current = true;
    setSavingPreferences(true);
    try {
      const saved = await api.savePreferences(sessionId, value);
      initialPreferences.current.delete(sessionId);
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
    const query = window.matchMedia(sidebarBreakpoint);
    const onChange = () => {
      setNarrow(query.matches);
      setSidebarOpen(!query.matches && getStored(SIDEBAR_KEY) !== 'closed');
    };
    onChange();
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, [sidebarBreakpoint]);

  const toggleSidebar = useCallback((open: boolean) => {
    setSidebarOpen(open);
    if (!narrow) persist(SIDEBAR_KEY, open ? 'open' : 'closed');
  }, [narrow]);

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
    setPortalRoot(dialog.open ? dialog : null);
    return () => setPortalRoot(null);
  }, [narrow, sidebarOpen]);

  // Connection state and the session list. Hidden tabs do no network work;
  // returning to the page catches up once before the normal eight-second cadence.
  useEffect(() => {
    let stopped = false;
    const check = () => {
      return api.health().then(health => {
        if (stopped) return;
        setPerRunDefault(health?.workspace_mode === 'per_run');
        setOnline(true);
        if (wasOffline.current) {
          wasOffline.current = false;
          const entry = document.querySelector<HTMLScriptElement>('script[type="module"][src^="/ui/assets/index-"]');
          if (entry) void fetch('/ui/', { cache: 'no-store', redirect: 'error' })
            .then(response => response.ok ? response.text() : '')
            .then(html => {
              const next = html.match(/src="(\/ui\/assets\/index-[\w-]+\.js)"/)?.[1];
              if (!stopped && next && next !== entry.getAttribute('src')) {
                toast.show('服务已更新，保存草稿后刷新页面即可使用新版。', {
                  durationMs: 0, action: { label: '刷新', onPress: () => window.location.reload() },
                });
              }
            }).catch(() => {});
        }
      }).catch(() => {
        if (!stopped) {
          wasOffline.current = true;
          setOnline(false);
        }
      });
    };
    // Serialize requests within each poller, but a hung health check must not
    // stop the independently useful session list (and vice versa).
    const stopHealth = startVisiblePolling(check, 8000, { immediate: true });
    const stopSessions = startVisiblePolling(refreshSessions, 8000, { immediate: true });
    return () => {
      stopped = true;
      stopHealth();
      stopSessions();
    };
  }, [refreshSessions, toast]);

  useEffect(() => {
    if (!loadedSession) return;
    const sessionId = loadedSession;
    let stopped = false;
    refreshRuns(sessionId).catch((reason: unknown) => {
      if (stopped || activeSessionRef.current !== sessionId) return;
      // A session id saved by an earlier serve database no longer exists.
      if (isNotFound(reason)) forgetMissingSession(sessionId);
      else setError(`运行状态加载失败：${errorText(reason)}`);
    });
    return () => { stopped = true; };
  }, [loadedSession, sessionRevision, refreshRuns, forgetMissingSession, connectionRevision]);

  // Follow every run of the open session that has not finished: one event
  // stream each, with a poll when the stream is quiet or buffered.
  useEffect(() => {
    if (!followKey || online === false) return;
    const disconnected = new Set<string>();
    const terminal = (reason: unknown) => reason instanceof ApiError && [401, 403, 404].includes(reason.status);
    const ids = followKey.split(',');
    const controller = new AbortController();
    const follow = async (runId: string) => {
      let failures = 0;
      while (!controller.signal.aborted) {
        // A new connection starts with the text so far of the response in
        // progress. Keep its segment identity and replace, rather than append,
        // the first replayed delta.
        setLiveReply(runId, prepareLiveReconnect(liveNow.current[runId]));
        try {
          await api.streamEvents(runId, lastSeq.current[runId] || 0, (event) => {
            failures = 0;
            disconnected.delete(runId);
            onEvent(runId, event);
          }, controller.signal, {
            onOpen: () => {
              disconnected.delete(runId);
              if (!controller.signal.aborted) setEventRead(runId, { phase: 'live' });
            },
          });
          if (controller.signal.aborted) return;
          const run = await refreshRun(runId);
          if (!isActive(run)) return;
        } catch (reason) {
          if (controller.signal.aborted) return;
          setEventRead(runId, { phase: 'failed', error: errorText(reason) });
          disconnected.add(runId);
          if (terminal(reason)) return;
        }
        await sleep(Math.min(30000, 1000 * 2 ** failures++));
      }
    };
    for (const runId of ids) void follow(runId);
    const pollers = ids.map(runId => startVisiblePolling(async () => {
      if (disconnected.has(runId) || Date.now() - (streamedAt.current[runId] || 0) < 2000) return;
      const run = await refreshRun(runId);
      if (controller.signal.aborted) return;
      const changed = seenVersion.current[runId] !== run.version;
      seenVersion.current[runId] = run.version;
      // A proxy that buffers the stream would hide events until the run ends.
      if (changed && Date.now() - (streamedAt.current[runId] || 0) > 2000) await pullEvents(runId);
    }, 1000));
    return () => {
      controller.abort();
      for (const stop of pollers) stop();
      void refreshSessions();
    };
  }, [followKey, online, connectionRevision, onEvent, pullEvents, refreshRun, refreshSessions, setLiveReply, setEventRead]);

  // Titles are a UI preference; turn output uses the authoritative root run final_answer.
  useEffect(() => {
    if (!loadedSession || titles[loadedSession]) return;
    const text = history.messages.find((message) => message.kind === 'input')?.content;
    if (text) setTitles((previous) => ({ ...previous, [loadedSession]: text.slice(0, 80) }));
  }, [loadedSession, history.messages, setTitles, titles]);

  const inspectedRun = activeRuns.find(row => row.id === inspected);
  const inspectedStatus = inspectedRun?.status;
  useEffect(() => {
    if (!inspected || !inspectedStatus) return;
    loadEvents({ id: inspected, status: inspectedStatus });
  }, [inspected, inspectedStatus, loadEvents]);

  useEffect(() => {
    const node = threadRef.current;
    if (!node || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      if (stickToBottom.current && !focusRun.current) node.scrollTop = node.scrollHeight;
    });
    observer.observe(node);
    if (node.firstElementChild) observer.observe(node.firstElementChild);
    return () => observer.disconnect();
  }, [loadedSession, view]);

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
    setBotTarget(null);
    setDetailTopic('');
    if (drawer.current) setSidebarOpen(false);
    if (window.history.state?.inspectorRun) window.history.replaceState(null, '');
    setInspected(null);
    setAnswerRun(null);
    selectSession(sessionId);
    if (sessionId) setSessionMeta(previous => ({ ...previous, [sessionId]: { ...previous[sessionId], readAt: new Date().toISOString() } }));
  }, [selectSession, setSessionMeta]);

  const showPage = useCallback((page: View, section?: SettingsSection) => {
    navRevision.current++;
    const nextSection = section ?? '模型服务';
    // Keep a notification while the user supplies its missing credential.
    const pendingLink = page === 'settings' ? linkedRun : null;
    writeLocation(activeSessionRef.current, page, pendingLink, false, nextSection);
    setLinkedRun(pendingLink);
    setInspected(null);
    setView(page);
    if (page === 'settings') setSettingsSection(nextSection);
    if (drawer.current) setSidebarOpen(false);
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
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        if (document.querySelector('dialog:modal:not(.sidebar)')) return;
        event.preventDefault();
        setCommandOpen((open) => !open);
        return;
      }
      if (matchesShortcut(event, SHORTCUT_REFERENCE_BINDING, detectShortcutPlatform())) {
        if (document.querySelector('dialog:modal:not(.sidebar)')) return;
        event.preventDefault();
        setShortcutOpen((open) => !open);
      }
    };
    window.addEventListener('workspace-command', onCommand);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('workspace-command', onCommand);
      window.removeEventListener('keydown', onKeyDown);
    };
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
  const createSessionForDraft = async (preferences: SessionPreferences, originVersion: number, pendingText?: string) => {
    let workspace = workspaceOverride || sessionSummary?.workspace || workspaceSelection || undefined;
    if (!workspace && !perRunDefault) {
      const roots = await api.workspaceRoots().catch(() => undefined);
      workspace = roots ? preferredWorkspace(roots) || undefined : undefined;
    }
    const { id } = await api.createSession(workspace, isolatedDraft);
    initialPreferences.current.set(id, preferences);
    const now = new Date().toISOString();
    const row = { id, workspace, isolated: isolatedDraft, workspace_exists: true, created_at: now, updated_at: now, run_count: 0 };
    listRequest.current++; // Ignore a list response captured before this create.
    sessionsRef.current = [row, ...sessionsRef.current.filter(item => item.id !== id)];
    setSessions(previous => [row, ...previous.filter(item => item.id !== id)]);
    setRuns(previous => ({ ...previous, [id]: previous[id] ?? [] }));

    // Move the draft only if this is still the compose surface that initiated creation.
    // A background create must not take over the user's current conversation.
    if (selectionVersion.current === originVersion) {
      setDrafts(previous => ({ ...previous, [id]: previous[draftKey] ?? '', [draftKey]: '' }));
      setDraftContexts(previous => ({ ...previous, [id]: previous[draftKey] ?? emptyContext, [draftKey]: emptyContext }));
      setGoalDrafts(previous => ({ ...previous, [id]: previous[draftKey] ?? emptyGoalDraft, [draftKey]: emptyGoalDraft }));
      setGoalEditorModes(previous => ({ ...previous, [id]: Boolean(previous[draftKey]), [draftKey]: false }));
      if (workspace) setWorkspaceSelection(workspace);
      setWorkspaceOverride('');
      setIsolatedDraft(false);
      selectSession(id);
      setLoadedPreferences({ sessionId: id, value: preferences });
    }
    if (pendingText !== undefined) {
      setPendingBySession(previous => {
        const next = { ...previous, [id]: { text: pendingText } };
        delete next[draftKey];
        return next;
      });
    }
    return id;
  };

  const saveInitialPreferences = async (sessionId: string) => {
    const preferences = initialPreferences.current.get(sessionId);
    if (!preferences) return;
    const saved = await api.savePreferences(sessionId, preferences);
    initialPreferences.current.delete(sessionId);
    if (activeSessionRef.current === sessionId) setLoadedPreferences({ sessionId, value: saved });
  };

  const startGoal = async () => {
    const sourceKey = draftKey;
    const draftForGoal = goalDraft;
    setError('');
    setSubmitError(sourceKey, '');
    setGoalStarting(true);
    const originVersion = selectionVersion.current;
    let target = loadedSession;
    let phase: 'session' | 'preferences' | 'goal' = 'session';
    try {
      if (!target) target = await createSessionForDraft({ ...effectivePreferences }, originVersion);
      phase = 'preferences';
      await saveInitialPreferences(target);
      phase = 'goal';
      await api.createGoal(target, goalPayload(draftForGoal));
      const completedSession = target;
      setGoalDrafts(previous => ({ ...previous, [completedSession]: emptyGoalDraft }));
      setGoalEditorMode(completedSession, false);
      setTitles(previous => (previous[completedSession] ? previous : { ...previous, [completedSession]: draftForGoal.objective.slice(0, 80) }));
      toast.show('已启动持久目标');
      if (activeSessionRef.current === target) {
        setGoalRevision(revision => revision + 1);
        void refreshRuns(target).catch(() => undefined);
      }
    } catch (reason) {
      const key = target ?? sourceKey;
      if (target && target !== sourceKey) {
        setGoalDrafts(previous => ({ ...previous, [key]: draftForGoal }));
        setGoalEditorMode(key, true);
      }
      setSubmitError(key, phase === 'session' ? `新建对话失败：${createSessionError(reason)}`
        : phase === 'preferences' ? `对话已创建，但保存会话偏好失败，请重试：${errorText(reason)}`
          : goalCreateError(reason));
    } finally {
      if (target) void refreshSessions();
      setGoalStarting(false);
    }
  };

  const send = async (text: string, planRunId?: string, retryOptions?: { keepDraft?: boolean; planMode?: boolean }) => {
    setError('');
    setSubmitError(draftKey, '');
    const preserveDraft = Boolean(planRunId || retryOptions?.keepDraft);
    const context = preserveDraft
      ? { ...emptyContext, plan: Boolean(retryOptions?.planMode) }
      : draftContext;
    const mcpInputs = preserveDraft || assistant ? [] : mcpDraft.take();
    const selectedPreferences = { ...effectivePreferences };
    const originVersion = selectionVersion.current;
    setPendingBySession(previous => ({ ...previous, [draftKey]: { text } }));
    let target = loadedSession;
    try {
      if (!target) target = await createSessionForDraft(selectedPreferences, originVersion, text);
    } catch (reason) {
      clearPending(draftKey);
      mcpDraft.restore(draftKey, mcpInputs);
      setSubmitError(draftKey, `新建对话失败：${createSessionError(reason)}`);
      return;
    }
    const sessionId = target;
    setTitles(previous => (previous[sessionId] ? previous : { ...previous, [sessionId]: text.slice(0, 80) }));
    if (activeSessionRef.current === target) stickToBottom.current = true;
    let savingInitial = true;
    try {
      await saveInitialPreferences(target);
      savingInitial = false;
      const skill = assistant ? null : skillInvocation(text);
      const run = await withUploadedImages(target, context.images, ids => api.createRun(sessionId, skill?.task ?? text, {
        ...runPreferences(selectedPreferences), mcp_context: mcpInputs.length ? mcpInputs : undefined, skill: skill?.name, plan: context.plan || undefined,
        // A revision is a new read-only planning turn; only an approval carries the plan to implement.
        plan_run_id: retryOptions?.planMode ? undefined : planRunId,
        files: context.files.length ? context.files : undefined, image_ids: ids.length ? ids : undefined,
      }));
      // The non-blocking POST returns the only run we can associate with this send.
      upsertRun(run);
      setPendingBySession(previous => ({ ...previous, [sessionId]: { text, runId: run.id } }));
      if (!preserveDraft) {
        clearDraftIfText(target, text);
        clearContextIf(target, context);
      }
      setLastSubmitted(previous => ({ ...previous, [sessionId]: text }));
      if (planRunId) {
        const saved = await api.getPreferences(target).catch(() => null);
        if (saved && activeSessionRef.current === target) setLoadedPreferences({ sessionId, value: saved });
      }
    } catch (reason) {
      mcpDraft.restore(target, mcpInputs);
      if (!planRunId) { setSessionDraft(target, text, true); if (!preserveDraft) setSessionContext(target, context); }
      setSubmitError(target, savingInitial
        ? `对话已创建，但保存会话偏好失败，请重试：${errorText(reason)}`
        : sendRunError(reason));
      // A request can disconnect after acceptance, so refresh without treating
      // unrelated runs as receipts or silently clearing this draft.
      void refreshRuns(target).catch(() => undefined);
    } finally {
      clearPending(target);
      history.refresh();
      void refreshSessions();
    }
  };

  const executeRewind = async (
    sessionId: string,
    run: RunView,
    mode: 'chat' | 'all',
    intent: 'rewind' | 'retry',
    fallbackPrompt: string,
  ) => {
    const previousRuns = runsRef.current[sessionId] || [];
    const result = await api.rewindSession(sessionId, { run_id: run.id, mode });
    const remaining = await refreshRuns(sessionId);
    runsRef.current = { ...runsRef.current, [sessionId]: remaining };
    const keepIds = new Set(remaining.map((item) => item.id));
    const droppedIds = previousRuns.map((item) => item.id).filter((id) => !keepIds.has(id));
    if (droppedIds.length > 0) {
      const dropped = new Set(droppedIds);
      for (const id of droppedIds) {
        delete lastSeq.current[id];
        delete streamedAt.current[id];
        delete seenVersion.current[id];
        delete liveNow.current[id];
        replayRequests.current.get(id)?.abort();
        replayRequests.current.delete(id);
      }
      setEvents((previous) => {
        let changed = false;
        const next = { ...previous };
        for (const id of droppedIds) if (id in next) { delete next[id]; changed = true; }
        return changed ? next : previous;
      });
      setEventReads((previous) => {
        let changed = false;
        const next = { ...previous };
        for (const id of droppedIds) if (id in next) { delete next[id]; changed = true; }
        return changed ? next : previous;
      });
      setLive((previous) => {
        let changed = false;
        const next = { ...previous };
        for (const id of droppedIds) if (id in next) { delete next[id]; changed = true; }
        return changed ? next : previous;
      });
      if (inspected && dropped.has(inspected)) {
        if (window.history.state?.inspectorRun) window.history.replaceState(null, '');
        setInspected(null);
      }
      if (answerRun && dropped.has(answerRun)) setAnswerRun(null);
    }
    await history.refresh();
    void refreshSessions();
    const prompt = result.prompt || fallbackPrompt;
    if (intent === 'rewind') {
      if (prompt) setSessionDraft(sessionId, prompt, false);
      window.setTimeout(() => composerInput.current?.focus(), 0);
      toast.show(result.restored_files > 0
        ? `已回滚并还原 ${result.restored_files} 个文件，原消息已放回输入框`
        : '已回滚到此轮，原消息已放回输入框');
      return;
    }
    toast.show(result.restored_files > 0
      ? `已还原 ${result.restored_files} 个文件并重新生成`
      : '正在重试本轮');
    if (prompt && activeSessionRef.current === sessionId) {
      await send(prompt, undefined, { keepDraft: true, planMode: run.plan_mode });
    }
  };

  const openRewind = async (run: RunView, intent: 'rewind' | 'retry') => {
    const sessionId = activeSessionRef.current;
    if (!sessionId || run.session_id !== sessionId || rewindPreviewing || rewindModal?.busy) return;
    setError('');
    setRewindPreviewing(true);
    try {
      const preview = await api.previewSessionRewind(sessionId, run.id);
      if (activeSessionRef.current !== sessionId) return;
      // Codex fast path: 1-click retry on the latest turn when no workspace files changed.
      if (intent === 'retry' && preview.is_latest_turn && !preview.has_code_changes) {
        await executeRewind(sessionId, run, 'chat', 'retry', preview.prompt);
        return;
      }
      setRewindModal({
        sessionId,
        run,
        intent,
        preview,
        mode: preview.has_code_changes ? 'all' : 'chat',
        busy: false,
        error: '',
      });
    } catch (reason) {
      setError(`${intent === 'retry' ? '重试' : '回滚'}准备失败：${errorText(reason)}`);
    } finally {
      setRewindPreviewing(false);
    }
  };

  const confirmRewind = async () => {
    const modal = rewindModal;
    if (!modal || modal.busy) return;
    setRewindModal((current) => current ? { ...current, busy: true, error: '' } : null);
    try {
      const mode = modal.preview.has_code_changes ? modal.mode : 'chat';
      await executeRewind(modal.sessionId, modal.run, mode, modal.intent, modal.preview.prompt);
      setRewindModal(null);
    } catch (reason) {
      setRewindModal((current) => current ? { ...current, busy: false, error: errorText(reason) } : null);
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

  const openInspector = (id: string, replace = false, tab: 'changes' | 'trace' = 'trace', fromObservability?: boolean) => {
    setBrowserOpen(false);
    const state = {
      ...window.history.state,
      inspectorRun: id,
      fromObservability: fromObservability ?? (view === 'settings' && settingsSection === '观测'),
    };
    if (replace || window.history.state?.inspectorRun) window.history.replaceState(state, '');
    else window.history.pushState(state, '');
    setInspectorTab(tab);
    setInspected(id);
  };

  const closeInspector = () => {
    if (window.history.state?.inspectorRun) window.history.back();
    else setInspected(null);
  };

  const toggleBrowser = useCallback((next: boolean, intent?: Omit<DockIntent, 'id'>) => {
    if (phone && !next && window.history.state?.phoneFiles) {
      window.history.back();
      return;
    }
    if (next) {
      if (window.history.state?.inspectorRun) {
        const nextState = { ...window.history.state };
        delete nextState.inspectorRun;
        delete nextState.fromObservability;
        window.history.replaceState(nextState, '');
      }
      setInspected(null);
      if (phone && !window.history.state?.phoneFiles) {
        window.history.pushState({ ...window.history.state, phoneFiles: true }, '');
      }
      if (intent) {
        setDockIntent({ ...intent, id: ++dockIntentSeq.current });
      }
    }
    setBrowserOpen(next);
  }, [phone]);

  const openDockIntent = useCallback((intent: Omit<DockIntent, 'id'>) => {
    if (assistant && loadedSession) setDetailTopic(loadedSession);
    if (view !== 'chat') showPage('chat');
    toggleBrowser(true, intent);
  }, [assistant, loadedSession, showPage, toggleBrowser, view]);

  const startBrowserResize = useCallback((event: ReactPointerEvent<HTMLDivElement>) => {
    event.preventDefault();
    const startX = event.clientX;
    const startWidth = event.currentTarget.parentElement?.getBoundingClientRect().width || browserWidth || window.innerWidth * 0.45;
    setBrowserResizing(true);
    const onMove = (moveEvent: PointerEvent) => {
      const maxWidth = Math.max(460, Math.floor(window.innerWidth * 0.68));
      const next = Math.min(maxWidth, Math.max(380, Math.round(startWidth + (startX - moveEvent.clientX))));
      setBrowserWidth(next);
    };
    const onUp = () => {
      setBrowserResizing(false);
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }, [browserWidth, setBrowserWidth]);

  const openRun = async (runId: string, tab: 'changes' | 'trace' = 'trace') => {
    const revision = ++navRevision.current;
    try {
      const run = await api.getRun(runId);
      if (navRevision.current !== revision) return;
      const changingView = currentRoute().view !== 'chat';
      const fromObservability = view === 'settings' && settingsSection === '观测';
      openSession(run.session_id);
      // Held while the rest of the session loads around the turn.
      focusRun.current = run.id;
      writeLocation(run.session_id, 'chat', run.id, true);
      if (run.status === 'WAITING' && run.wait_reason === 'USER') setAnswerRun(run.id);
      upsertRun(run);
      openInspector(run.id, changingView, tab, fromObservability);
    } catch (reason) {
      if (navRevision.current === revision) setError(`无法打开运行：${errorText(reason)}`);
    }
  };

  const openHandoff = useEffectEvent((id: string, target: string) => {
    if (botTarget === target && view === 'chat') openSession(id);
  });
  useEffect(() => {
    // A cross-origin handoff carries just the expected service ID. Never
    // create a session or follow another host automatically from a URL.
    if (view !== 'chat' || !botTarget || listState !== 'ready' || hosts.config?.id !== botTarget || !hosts.config.enabled) return;
    const topic = oldestTopic(sessions);
    if (topic) queueMicrotask(() => openHandoff(topic.id, botTarget));
  }, [view, botTarget, listState, hosts.config, sessions]);

  const connectionSettings = () => showPage('settings', '服务连接');
  const enterBot = async (newTopic = false) => {
    if (creatingTopic) return;
    if (!newTopic && !botTarget && hosts.main && hosts.main.url !== window.location.origin) {
      navigateHost(hosts.main, true);
      return;
    }
    if (!hosts.config?.enabled || (botTarget && hosts.config.id !== botTarget)
        || (!newTopic && !botTarget && !hosts.main) || listState !== 'ready') {
      connectionSettings();
      return;
    }
    const topic = !newTopic && oldestTopic(sessions);
    if (topic) { openSession(topic.id); return; }
    const revision = navRevision.current;
    setCreatingTopic(true);
    try {
      const created = await botApi.createTopic();
      const { id } = created;
      listRequest.current++;
      sessionsRef.current = [created, ...sessionsRef.current];
      setSessions(previous => [created, ...previous.filter(row => row.id !== id)]);
      if (navRevision.current === revision) openSession(id);
    } catch (reason) {
      toast.show(botError(reason), { tone: 'error', action: { label: '重试', onPress: () => enterBot(newTopic) } });
    } finally { setCreatingTopic(false); }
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

  const canRewindSession = Boolean(loadedSession && !busy && !activeRuns.some(isActive) && !goalBlocksPlan && !rewindPreviewing && !rewindModal?.busy);
  // Keep the action object stable across stream frames. The proxy always reads
  // the latest handlers, while primitive capability props tell memoized turns
  // when their available actions actually change.
  const turnActionHandlers = useRef<TurnActions | null>(null);
  useLayoutEffect(() => {
    turnActionHandlers.current = {
      implementPlan: busy || modelBlocked || answering ? undefined : run => {
        if (run.session_id === activeSession && run.plan_mode && run.status === 'COMPLETED') void send('开始实施', run.id);
      },
      revisePlan: busy || modelBlocked || answering ? undefined : (run, feedback) => {
        if (run.session_id !== activeSession || !run.plan_mode || run.status !== 'COMPLETED') return;
        // The planner reads recent history, so feedback on an older plan must quote the plan it means.
        const latest = activeRuns.filter(item => !item.parent_id).at(-1)?.id === run.id;
        const message = latest || !run.final_answer ? feedback : `请修改下面这份较早的计划，而不是最近一份。\n\n修改意见：${feedback}\n\n原计划：\n${run.final_answer}`;
        void send(message, run.id, { keepDraft: true, planMode: true });
      },
      rewind: canRewindSession ? (run) => { void openRewind(run, 'rewind'); } : undefined,
      retry: canRewindSession && !modelBlocked ? (run) => { void openRewind(run, 'retry'); } : undefined,
      respond: (runId, body) => void respond(runId, body),
      addBudget: (runId, extension) => void addBudget(runId, extension),
      cancel: (runId) => void cancel(runId),
      inspect: (runId, tab = 'trace') => {
        const run = activeRuns.find((item) => item.id === runId);
        if (run) {
          openInspector(runId, false, tab);
        } else {
          void openRun(runId, tab);
        }
      },
      focusAnswer: (runId) => {
        setAnswerRun(runId);
        composerInput.current?.focus();
      },
      loadEvents,
    };
  });
  const actions = useMemo<TurnActions>(() => ({
    implementPlan: run => turnActionHandlers.current?.implementPlan?.(run),
    revisePlan: (run, feedback) => turnActionHandlers.current?.revisePlan?.(run, feedback),
    rewind: run => turnActionHandlers.current?.rewind?.(run),
    retry: run => turnActionHandlers.current?.retry?.(run),
    respond: (runId, body) => turnActionHandlers.current?.respond(runId, body),
    addBudget: (runId, extension) => turnActionHandlers.current?.addBudget(runId, extension),
    cancel: runId => turnActionHandlers.current?.cancel(runId),
    inspect: (runId, tab) => turnActionHandlers.current?.inspect(runId, tab),
    focusAnswer: runId => turnActionHandlers.current?.focusAnswer(runId),
    loadEvents: run => turnActionHandlers.current?.loadEvents(run),
  }), []);

  const workspaceOptions = useMemo(() => [...new Set(devSessions.filter(session => !session.archived_at).map(session => session.project_workspace || session.workspace).filter((workspace): workspace is string => Boolean(workspace)))].sort(), [devSessions]);
  const welcomeWorkspace = workspaceOverride || sessionSummary?.project_workspace || sessionSummary?.workspace || workspaceSelection;
  const draftWorkspace = loadedSession ? undefined : welcomeWorkspace || undefined;
  const chooseWorkspace = (path: string, isolated = false) => {
    setWorkspaceOverride(path);
    setWorkspaceSelection(path);
    setIsolatedDraft(isolated);
  };
  const openWorkspaceBrowser = async () => {
    try {
      const roots = await api.workspaceRoots();
      if (drawer.current) setSidebarOpen(false);
      setBrowseRoots(roots);
    } catch (reason) {
      setError(errorText(reason));
    }
  };
  const welcome = useMemo(() => welcomeContent(welcomeWorkspace, devSessions, session => maskUserText(sessionLabel(session))), [welcomeWorkspace, devSessions, sessionLabel]);
  const { groups, archivedSessions } = useMemo(() => {
    const query = sessionQuery.trim().toLowerCase();
    const sorted = [...devSessions].sort((a, b) => Number(Boolean(sessionMeta[b.id]?.pinned)) - Number(Boolean(sessionMeta[a.id]?.pinned))
      || (b.latest_run_at || b.updated_at).localeCompare(a.latest_run_at || a.updated_at));
    const activeGroups: { label: string; items: SessionView[] }[] = [];
    const archived: SessionView[] = [];
    for (const session of sorted) {
      const label = session.project_workspace || session.workspace || '';
      if (workspaceFilter !== 'all' && label !== workspaceFilter) continue;
      if (query && ![sessionLabel(session), session.id].some(value => value.toLowerCase().includes(query))) continue;
      if (session.archived_at) {
        archived.push(session);
        continue;
      }
      const group = activeGroups.find((item) => item.label === label);
      if (group) group.items.push(session);
      else activeGroups.push({ label, items: [session] });
    }
    if (draftWorkspace && !query && workspaceFilter === 'all' && !activeGroups.some(group => group.label === draftWorkspace)) {
      activeGroups.unshift({ label: draftWorkspace, items: [] });
    }
    return { groups: activeGroups, archivedSessions: archived };
  }, [devSessions, sessionLabel, sessionMeta, sessionQuery, workspaceFilter, draftWorkspace]);
  const archivedExpanded = showArchived || Boolean(sessionQuery.trim() && archivedSessions.length > 0);

  const archiveSessionRef = useRef<(session: SessionView, archived: boolean, force?: boolean) => Promise<void>>(async () => {})
  const archiveSession = useCallback(async (session: SessionView, archived: boolean, force = false) => {
    if (sessionBusy[session.id]) return;
    if (archived && !force && (session.latest_run_status === 'RUNNING' || session.latest_run_status === 'WAITING' || (runs[session.id] || []).some(isActive))) {
      setPendingArchive(session);
      return;
    }
    setError('');
    setSessionBusy(previous => ({ ...previous, [session.id]: true }));
    try {
      const updated = await api.setSessionArchived(session.id, archived, archived ? (force ? 'stop_active' : 'require_idle') : undefined);
      setSessions(previous => previous.map(item => (
        item.id === session.id ? { ...item, archived_at: updated.archived ? (updated.archived_at || new Date().toISOString()) : undefined } : item
      )));
      if (archived && activeSessionRef.current === session.id && !showArchived) {
        openSession(null);
      }
      toast.show(archived ? '已归档对话' : '已取消归档', archived
        ? { tone: 'success', durationMs: 0, anchor: 'archive:' + session.id, action: { label: '撤销', onPress: () => archiveSessionRef.current(session, false) } }
        : { tone: 'success' });
    } catch (reason) {
      if (archived && !force && reason instanceof ApiError && reason.status === 409) {
        setPendingArchive(session);
      } else {
        const detail = archived && reason instanceof ApiError && reason.status === 400 && reason.message.includes('run_policy')
          ? '此服务版本不支持安全归档，请先更新服务。'
          : errorText(reason);
        setError(`${force ? '未能确认停止并归档' : archived ? '归档对话失败' : '取消归档对话失败'}：${detail}`);
      }
    } finally {
      setSessionBusy(previous => {
        const next = { ...previous };
        delete next[session.id];
        return next;
      });
    }
  }, [sessionBusy, runs, openSession, showArchived, toast]);

  useEffect(() => { archiveSessionRef.current = archiveSession }, [archiveSession])

  useEffect(() => registerContextMenuProvider('session', target => {
    const session = sessions.find(item => item.id === target.data.sessionId)
    if (!session) return []
    return [
      { id: 'open', label: '打开对话', icon: 'chat', onSelect: () => openSession(session.id) },
      { id: 'rename', label: '重命名…', icon: 'edit', onSelect: () => setRenaming({ id: session.id, draft: sessionLabel(session) }) },
      { id: 'pin', label: sessionMeta[session.id]?.pinned ? '取消置顶' : '置顶对话', icon: 'bookmark', onSelect: () => setSessionMeta(previous => ({ ...previous, [session.id]: { ...previous[session.id], pinned: !previous[session.id]?.pinned } })) },
      { id: 'unread', label: '标记为未读', icon: 'eye', onSelect: () => setSessionMeta(previous => ({ ...previous, [session.id]: { ...previous[session.id], readAt: '' } })) },
      { id: 'archive', label: session.archived_at ? '取消归档' : '归档对话', icon: session.archived_at ? 'archive-restore' : 'archive', onSelect: () => archiveSessionRef.current(session, !session.archived_at) },
      { id: 'copy-id', label: '复制会话 ID', icon: 'copy', onSelect: () => navigator.clipboard?.writeText(session.id) },
      { type: 'separator', id: 'danger' },
      { id: 'delete', label: '永久删除…', icon: 'trash', danger: true, onSelect: () => setPendingDelete(session) },
    ]
  }), [sessions, openSession, sessionMeta, setSessionMeta, sessionLabel])

  useEffect(() => registerContextMenuProvider('file', target => {
    const path = typeof target.data.fileId === 'string' ? target.data.fileId : ''
    if (!path) return []
    return [
      { id: 'open', label: '在右侧预览', icon: 'folder', onSelect: () => openDockIntent({ tab: 'files', filePath: path }) },
      { id: 'download', label: '下载文件', icon: 'down', onSelect: () => workspaceFileApi.downloadFile({ sessionId: loadedSession || undefined, draftWorkspace, path }) },
      { id: 'copy-path', label: '复制路径', icon: 'copy', onSelect: () => navigator.clipboard?.writeText(path) },
    ]
  }), [loadedSession, draftWorkspace, openDockIntent])

  const stopAndArchiveSession = async () => {
    const target = pendingArchive;
    if (!target) return;
    setPendingArchive(null);
    await archiveSession(target, true, true);
  };

  const confirmDeleteSession = async () => {
    const target = pendingDelete;
    if (!target || sessionBusy[target.id]) return;
    setError('');
    setSessionBusy(previous => ({ ...previous, [target.id]: true }));
    try {
      await api.deleteSession(target.id);
      setPendingDelete(null);
      setSessions(previous => previous.filter(item => item.id !== target.id));
      setSessionMeta(previous => {
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setTitles(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setRuns(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setDrafts(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setDraftContexts(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setGoalEditorModes(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      setGoalDrafts(previous => {
        if (!(target.id in previous)) return previous;
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
      if (activeSessionRef.current === target.id) {
        openSession(null);
      }
      toast.show('已永久删除对话');
    } catch (reason) {
      setPendingDelete(null);
      setError(`删除对话失败：${errorText(reason)}`);
    } finally {
      setSessionBusy(previous => {
        const next = { ...previous };
        delete next[target.id];
        return next;
      });
    }
  };

  const renderSessionRow = (session: SessionView) => (
    <SessionRow key={session.id} session={session} title={sessionLabel(session)} meta={sessionMeta[session.id]} sidebarOpen={sidebarOpen}
      isCurrent={view === 'chat' && session.id === activeSession} busy={Boolean(sessionBusy[session.id])}
      renameDraft={renaming?.id === session.id ? renaming.draft : undefined} onRenameDraft={draft => setRenaming(draft === undefined ? null : { id: session.id, draft })}
      onOpen={() => openSession(session.id)}
      onRename={title => setSessionMeta(previous => ({ ...previous, [session.id]: { ...previous[session.id], title } }))}
      onTogglePin={() => setSessionMeta(previous => ({ ...previous, [session.id]: { ...previous[session.id], pinned: !previous[session.id]?.pinned } }))}
      onArchive={archived => void archiveSession(session, archived)}
      onDelete={() => setPendingDelete(session)} />
  );

  const refreshHistory = () => {
    history.refresh();
    if (preferenceError) setPreferenceRetry(value => value + 1);
    if (loadedSession) void refreshRuns(loadedSession).catch(() => undefined);
  };
  const empty = view === 'chat' && !activeSession && !optimistic;
  const followUpTargets = sending || linkedRun || (answerRun && !answering) || preferencesBusy ? [] :
    activeRuns.filter(run => !run.parent_id && isActive(run) && !acting[run.id]
      && (!answering || answering.id === run.id || answering.parent_id === run.id))
      .map(run => ({ id: run.id, running: run.status === 'RUNNING' }));
  const planDisabledReason = goalBlocksPlan ? '目标进行中，不能进入计划模式；请先暂停目标' : undefined;
  const workModeControl = !answering && workMode !== 'normal' ? (
    <WorkModeSelector
      value={workMode}
      onChange={changeWorkMode}
      disabled={empty ? (sending || goalStarting) : busy}
      planDisabledReason={planDisabledReason}
    />
  ) : undefined;
  const composer = (
    <>
    {!modelsLoading && (modelsError || !modelAvailable) && <div className="model-notice" role="status">
      <span>{modelsError || (models.length === 0 ? '还没有已配置模型。' : '当前模型不可用，请重新选择。')}</span>
      {modelsError && <button type="button" className="ghost-button" onClick={() => void refreshModels()}>重试</button>}
      <button type="button" className="ghost-button" onClick={() => showPage('settings', '模型服务')}>去配置模型服务</button>
    </div>}
    {!assistant && workMode === 'goal' && !openGoal ? <GoalEditor draft={goalDraft} onChange={(value) => setGoalDraft(draftKey, value)} onSubmit={() => void startGoal()} onCancel={() => setGoalEditorMode(draftKey, false)} busy={goalStarting} error={submitError} headerControl={workModeControl} /> : <Composer
      assistant={assistant}
      workModeControl={assistant ? undefined : workModeControl}
      modeActions={!assistant && !answering && workMode === 'normal' ? { select: changeWorkMode, planDisabledReason } : undefined}
      suggestions={empty && !draft.trim() && !answering ? welcome.suggestions : undefined}
      onResume={openSession}
      followUp={loadedSession && activeRuns.length ? {
        session: loadedSession,
        targets: followUpTargets,
        onDispatched: id => { if (!activeRuns.some(run => run.id === id)) void refreshRun(id).catch(() => undefined); },
        clearSentDraft: text => setDrafts(previous => previous[loadedSession] === text ? { ...previous, [loadedSession]: '' } : previous),
      } : undefined}
      key={draftKey}
      session={loadedSession || undefined}
      draftWorkspace={draftWorkspace}
      context={draftContext}
      onContext={value => setSessionContext(draftKey, value)}
      inputRef={composerInput}
      hasMCPInput={!assistant && !answering && mcpDraft.items.length > 0}
      mcpPicker={!assistant && !answering && <MCPContextPicker key={draftKey} draft={draft} changeDraft={setDraft} items={mcpDraft.items}
        changeItems={mcpDraft.change} focus={() => composerInput.current?.focus()} />}
      previousPrompt={previousPrompt}
      value={draft}
      onChange={setDraft}
      onSubmit={() => {
        const text = draft.trim() || (!assistant && !answering && mcpDraft.items.length ? '请参考附加的 MCP 内容。' : '');
        if ((!text && (answering || !hasReferences(draftContext))) || busy || (!answering && (modelBlocked || (!assistant && mcpTrigger(draft))))) return;
        if (answering) void answer(answering, text);
        else void send(text);
      }}
      onStop={latestRun && isActive(latestRun) ? () => void stop() : undefined}
      busy={Boolean(busy || (!answering && modelBlocked))}
      stopping={latestRun ? acting[latestRun.id] : false}
      placeholder={answering ? '回答问题…' : loadedSession ? '发消息…' : '输入任务或问题'}
      skillsEnabled={!answering}
      hint={online === false ? '未连接' : answering ? '回复后继续本轮' : undefined}
      autoFocus={view === 'chat'}
      models={models}
      selectedModel={selectedModel}
      modelsLoading={modelsLoading}
      modelSelectionDisabled={preferencesBusy || modelsLoading || Boolean(modelsError)}
      onModelChange={(model_id) => { void changePreferences({ ...effectivePreferences, model_id }).catch(() => undefined); }}
      reasoningEffort={effectivePreferences.reasoning_effort}
      onReasoningChange={(reasoning_effort) => { void changePreferences({ ...effectivePreferences, reasoning_effort }).catch(() => undefined); }}
      approvalMode={effectivePreferences.approval_mode}
      onApprovalModeChange={(approval_mode) => { void changePreferences({ ...effectivePreferences, approval_mode }).catch(() => undefined); }}
      preferencesBusy={preferencesBusy || modelBlocked}
      approval={assistant ? undefined : pendingApproval}
      onApprovalDecision={(runId, decision) => respond(runId, { decision })}
    />}
    </>
  );

  const latestGoalLink = latestRun ? sessionGoal.runs.find((item) => item.run_id === latestRun.id) : undefined;
  const latestCanRewind = Boolean(
    canRewindSession && view === 'chat' && latestRun && !isActive(latestRun)
    && !(latestGoalLink && ['start', 'continue', 'wrap_up'].includes(latestGoalLink.trigger)),
  );
  const commandItems: CommandItem[] = [
    { id: 'new-chat', group: '快速操作', label: '新建对话', hint: 'New', icon: 'compose', keywords: 'new chat session', onSelect: () => openSession(null) },
    { id: 'start-goal', group: '快速操作', label: '启动持久目标模式 (Goal)', hint: 'Goal', icon: 'goal', keywords: 'goal target objective', onSelect: () => { showPage('chat'); changeWorkMode('goal'); } },
    { id: 'toggle-sidebar', group: '快速操作', label: sidebarOpen ? '收起侧栏' : '展开侧栏', hint: 'Layout', icon: 'sidebar', keywords: 'sidebar zen focus', onSelect: () => toggleSidebar(!sidebarOpen) },
    ...(!assistant && !phone ? [{
      id: 'toggle-browser-sidebar',
      group: '快速操作',
      label: browserOpen ? '收起右侧边栏' : '展开右侧边栏',
      hint: 'Preview',
      icon: 'globe' as const,
      keywords: 'browser preview port localhost 浏览器 预览 端口 侧边栏',
      onSelect: () => {
        if (view !== 'chat') showPage('chat');
        toggleBrowser(!browserOpen, !browserOpen ? { tab: 'port' } : undefined);
      },
    }] : []),
    ...(!assistant ? [{
      id: 'open-workspace-files',
      group: '快速操作',
      label: phone ? '打开工作区文件' : '打开右侧工作区文件（浏览 / 预览 / 下载）',
      hint: 'Files',
      icon: 'folder' as const,
      keywords: 'files workspace folder html download upload 文件 预览 下载 管理',
      onSelect: () => openDockIntent({ tab: 'files' }),
    }] : []),
    ...(!assistant && !phone ? [{
      id: 'open-workspace-terminal',
      group: '快速操作',
      label: '打开右侧工作区终端（Shell）',
      hint: 'Terminal',
      icon: 'terminal' as const,
      keywords: 'terminal shell bash pty console 终端 命令行',
      onSelect: () => openDockIntent({ tab: 'terminal' }),
    }] : []),
    ...(loadedSession && view === 'chat' ? [{
      id: 'refresh-session-history',
      group: '快速操作',
      label: '刷新当前会话历史',
      hint: 'Refresh',
      icon: 'refresh' as IconName,
      keywords: 'refresh reload history 刷新 历史',
      onSelect: () => refreshHistory(),
    }] : []),
    ...(latestCanRewind && latestRun && !modelBlocked ? [{
      id: 'retry-latest-turn', group: '快速操作', label: '重试上一轮对话', hint: 'Retry', icon: 'retry' as IconName, keywords: 'retry regenerate 重试 重新生成',
      onSelect: () => { void openRewind(latestRun, 'retry'); },
    }] : []),
    ...(latestCanRewind && latestRun ? [{
      id: 'rewind-latest-turn', group: '快速操作', label: '回滚上一轮对话', hint: 'Rewind', icon: 'undo' as IconName, keywords: 'rewind undo edit 回滚 撤销',
      onSelect: () => { void openRewind(latestRun, 'rewind'); },
    }] : []),
    ...(latestRun && view === 'chat' ? [{
      id: 'toggle-inspector', group: '快速操作', label: inspectedRun ? '关闭运行详情分屏' : '打开运行详情分屏（变更 / 轨迹）', hint: 'Inspector', icon: 'panel' as IconName, keywords: 'diff trace budget inspector',
      onSelect: () => { if (inspectedRun) closeInspector(); else openInspector(latestRun.id); },
    }] : []),
    ...(activeSession && sessionSummary ? [{
      id: 'archive-current-session',
      group: '快速操作',
      label: sessionSummary.archived_at ? '取消归档当前对话' : '归档当前对话',
      hint: 'Archive',
      icon: (sessionSummary.archived_at ? 'archive-restore' : 'archive') as IconName,
      keywords: 'archive unarchive session 归档',
      onSelect: () => { void archiveSession(sessionSummary, !sessionSummary.archived_at); },
    }, {
      id: 'delete-current-session',
      group: '快速操作',
      label: '删除当前对话',
      hint: 'Delete',
      icon: 'trash' as IconName,
      keywords: 'delete remove session 删除',
      onSelect: () => setPendingDelete(sessionSummary),
    }] : []),
    { id: 'shortcut-reference', group: '设置', label: '键盘快捷键', hint: 'Mod+/', icon: 'command', keywords: 'shortcuts keybindings keyboard 快捷键', onSelect: () => setShortcutOpen(true) },
    { id: 'nav-settings', group: '设置', label: '模型服务', hint: '#settings', icon: 'provider', keywords: 'settings providers models api', onSelect: () => showPage('settings', '模型服务') },
    { id: 'nav-usage', group: '设置', label: '模型用量统计与热力图', hint: '#usage', icon: 'chart', keywords: 'usage tokens heatmap cache speed 用量 热力图', onSelect: () => showPage('settings', '模型用量') },
    { id: 'nav-memory', group: '设置', label: '记忆中心', hint: '#memory', icon: 'bookmark', keywords: 'memory center global project preference habit auto 记忆 偏好', onSelect: () => showPage('settings', '项目记忆') },
    { id: 'nav-skills', group: '设置', label: 'Skills 技能与 ClawHub 发现', hint: '#skills', icon: 'skill', keywords: 'skills clawhub extension', onSelect: () => showPage('settings', 'Skills') },
    { id: 'nav-mcp', group: '设置', label: 'MCP 服务连接器', hint: '#mcp', icon: 'plug', keywords: 'mcp server connector', onSelect: () => showPage('settings', 'MCP 服务') },
    { id: 'nav-remote', group: '设置', label: '远程连接', hint: '#remote', icon: 'globe', keywords: 'tailscale https 手机 iPad', onSelect: () => showPage('settings', '远程连接') },
    { id: 'nav-tasks', group: '设置', label: '任务中心：定时 Skill 与运行收件箱', hint: '#tasks', icon: 'goal', keywords: 'tasks schedules skill inbox cron 任务 定时 收件箱', onSelect: () => showPage('settings', '任务中心') },
    { id: 'nav-obs', group: '设置', label: '观测：统计指标与 Doctor 体检', hint: '#observability', icon: 'activity', keywords: 'stats doctor observability', onSelect: () => showPage('settings', '观测') },
    ...devSessions.filter((session) => !session.archived_at).slice(0, 8).map((session) => ({
      id: `session-${session.id}`,
      group: '最近会话',
      label: maskUserText(sessionLabel(session)),
      hint: session.latest_run_status ? statusName(session.latest_run_status) : undefined,
      icon: 'chat' as IconName,
      keywords: session.id,
      onSelect: () => openSession(session.id),
    })),
  ];
  const showBrowserDock = browserOpen && !assistant && view === 'chat' && !inspectedRun && (!activeSession || Boolean(loadedSession));
  const sessionHasBrowserActivity = browserActive || activeRuns.some(run =>
    (events[run.id] || []).some(ev => ev.type === 'tool.result' && ev.data.includes('browser_navigate')),
  );
  const fileExists = useMemo(() => workspaceFileLookup({
    sessionId: loadedSession || undefined, draftWorkspace, sessionRevision, connectionRevision,
  }), [loadedSession, draftWorkspace, sessionRevision, connectionRevision]);
  const workspaceLinks = useMemo<WorkspaceLinkActions>(() => ({
    fileExists,
    workspace: sessionSummary?.workspace || draftWorkspace,
    openFile: (relPath: string) => openDockIntent({ tab: 'files', filePath: relPath }),
    downloadFile: (relPath: string) => {
      const name = relPath.split('/').filter(Boolean).at(-1) || relPath;
      void workspaceFileApi.downloadFile({ sessionId: loadedSession || undefined, draftWorkspace, path: relPath })
        .then(() => toast.show(`开始下载 ${name}`))
        .catch(reason => toast.show(reason instanceof Error ? reason.message : '文件下载失败'));
    },
    openUrl: phone ? undefined : (rawUrl: string) => {
      const localTarget = extractLocalPortTarget(rawUrl);
      if (localTarget) {
        openDockIntent({ tab: 'port', portTarget: localTarget, browserUrl: rawUrl });
      } else {
        openDockIntent({ tab: 'agent', browserUrl: rawUrl });
      }
    },
  }), [fileExists, loadedSession, openDockIntent, sessionSummary?.workspace, toast, draftWorkspace, phone]);
  const showTopics = botTopic && loadedSession !== null;
  const topicNavigation = {
    sessions, activeId: loadedSession ?? '', label: sessionLabel, open: openSession,
    create: () => void enterBot(true), busy: creatingTopic,
  };
  const returnToDevelopment = () => {
    const last = getStored(SESSION_KEY);
    openSession(devSessions.find(session => session.id === last)?.id ?? null);
  };
  const Sidebar = narrow ? 'dialog' : 'aside';
  return (
    <EventReads.Provider value={eventReads}><WorkspaceLinkContext.Provider value={workspaceLinks}><div className={`app ${view === 'settings' ? 'show-settings' : ''} ${sidebarOpen ? 'with-sidebar' : 'collapsed'} ${inspectedRun && view === 'chat' ? 'with-inspector' : ''} ${showBrowserDock ? 'with-browser' : ''} ${browserResizing ? 'resizing-browser' : ''}`}>
      <Sidebar id="workspace-sidebar" className="sidebar" aria-label="对话列表" hidden={narrow && !sidebarOpen} inert={!sidebarOpen} aria-hidden={!sidebarOpen}
        ref={node => { drawer.current = narrow ? node as HTMLDialogElement : null; }}
        onCancel={event => { event.preventDefault(); toggleSidebar(false); }}
        onClick={event => {
          if (!narrow || event.target !== event.currentTarget) return;
          const bounds = event.currentTarget.getBoundingClientRect();
          if (event.clientX < bounds.left || event.clientX >= bounds.right || event.clientY < bounds.top || event.clientY >= bounds.bottom) toggleSidebar(false);
        }}>
        <div className="side-inner">
        <div className="side-head sidebar-top">
          <button type="button" className="brand" onClick={() => openSession(null)}><img className="brand-logo brand-logo-light" src="/ui/logo.svg" alt="" /><img className="brand-logo brand-logo-dark" src="/ui/logo-light.svg" alt="" />Cloud Harness</button>
          <span className="grow" />
          <button type="button" className="icon-btn" aria-label="收起侧栏" title="收起侧栏" onClick={() => toggleSidebar(false)}><Icon name="sidebar-close" size={16} /></button>
        </div>
        <div className="side-ctl">
          <HostPicker state={hosts} settings={connectionSettings} />
        </div>
        {showTopics ? <TopicSidebar {...topicNavigation} back={returnToDevelopment} /> : <>
        <div className="side-ctl">
          <nav className="sidebar-nav" aria-label="新建">
            <button type="button" className="row nav-item"
              disabled={creatingTopic || hosts.loading} onClick={() => void enterBot()} title={hosts.main?.name || '配置日常助手'}>
              <Icon name={creatingTopic ? 'loading' : 'spark'} size={16} /><span className="label">日常助手</span>
            </button>
            <button type="button" aria-current={view === 'chat' && !activeSession ? 'page' : undefined} className={`row new nav-item new-chat ${view === 'chat' && !activeSession ? 'current' : ''}`} onClick={() => openSession(null)}><Icon name="compose" size={16} /><span className="label">新对话</span></button>
          </nav>
          <div className="workspace-heading">
            <span>工作区</span>
            <button type="button" className="icon-btn" title="搜索对话" aria-label="切换对话搜索" aria-expanded={searchOpen} onClick={() => {
              setSearchOpen(!searchOpen);
              if (searchOpen) setSessionQuery('');
              else requestAnimationFrame(() => document.querySelector<HTMLInputElement>('.session-search input')?.focus());
            }}><Icon name="search" size={14} /></button>
            {!perRunDefault && <button type="button" className="icon-btn" title="打开工作区" aria-label="打开工作区" disabled={sending || goalStarting} onClick={() => void openWorkspaceBrowser()}><Icon name="folder-open" size={15} /></button>}
            <Select value={workspaceFilter} onChange={setWorkspaceFilter} title="按工作区筛选对话" ariaLabel="按工作区筛选对话"
              triggerContent={<Icon name="sliders" size={14} />} hideChevron align="end"
              options={[{ value: 'all', label: '全部工作区' }, ...workspaceOptions.map(path => ({
                value: path, label: workspaceDisplay(path, workspaceOptions).name, title: path,
              }))]} />
          </div>
          <label className="session-search" hidden={!narrow && !searchOpen && !sessionQuery}>
            <Icon name="search" size={14} />
            <input type="search" aria-label="搜索对话" placeholder="搜索对话" value={sessionQuery} onChange={event => setSessionQuery(event.target.value)}
              onKeyDown={event => { if (event.key === 'Escape') { setSessionQuery(''); setSearchOpen(false); } }} />
          </label>
          {workspaceFilter !== 'all' && <button className="workspace-filter-reset" type="button" title="清除工作区筛选"
            aria-label={`清除工作区筛选：${workspaceFilter}`} onClick={() => setWorkspaceFilter('all')}>
            <span>{workspaceDisplay(workspaceFilter, workspaceOptions).name}</span><Icon name="close" size={14} />
          </button>}
        </div>
        <div className="side-scroll">
        <div className="session-list">
          {online !== false && listState === 'error' && <div className="sidebar-empty" role="alert">会话加载失败：{listError}
            <button type="button" className="ghost-button" onClick={() => { setListState('loading'); void refreshSessions(); }}>重试</button>
          </div>}
          {listState === 'loading' && <div className="sidebar-empty" role="status">
            <span className="sr-only">正在加载对话…</span>
            <div className="sidebar-skeleton">
              <Skeleton className="h-8 w-full rounded-md" />
              <Skeleton className="h-8 w-5/6 rounded-md" />
              <Skeleton className="h-8 w-4/5 rounded-md" />
            </div>
          </div>}
          {listState === 'ready' && groups.length === 0 && archivedSessions.length === 0 && <p className="sidebar-empty" role="status">{sessionQuery ? '没有匹配的对话' : '暂无对话'}</p>}
          {listState === 'ready' && groups.length === 0 && archivedSessions.length > 0 && !sessionQuery && <p className="sidebar-empty" role="status">暂无活跃对话</p>}
          {groups.map((group) => (
            <details key={group.label} className="workspace-group" open>
              <summary title={group.label}>
                <Icon name="right" size={13} />
                <span>{group.label ? workspaceDisplay(group.label, workspaceOptions).name : '默认工作区'}</span>
              </summary>
              {group.items.map(renderSessionRow)}
              {!group.items.length && <p className="sidebar-empty">暂无对话</p>}
            </details>
          ))}
          {archivedSessions.length > 0 && (
            <div className="archived-section" role="region" aria-label="已归档对话">
              <button
                type="button"
                className="archived-toggle"
                aria-expanded={archivedExpanded}
                onClick={() => setShowArchived((value) => !value)}
              >
                <Icon name="archive" size={14} />
                <span>已归档</span>
                <span className="archived-count">{archivedSessions.length}</span>
                <Icon name={archivedExpanded ? 'down' : 'right'} size={14} />
              </button>
              {archivedExpanded && <div className="archived-list">{archivedSessions.map(renderSessionRow)}</div>}
            </div>
          )}
        </div>
        </div>
        </>}
        <div className="side-foot">
          <button type="button" className={`conn-btn nav-item ${view === 'settings' ? 'current' : ''}`}
            aria-label="设置" aria-current={view === 'settings' ? 'page' : undefined} title="设置"
            onClick={() => showPage('settings', settingsSection)}>
            <Icon name="settings" size={15} />
            <span>设置</span>
          </button>
          <span className={`conn-state${online ? '' : ' conn-state-alert'}`} role="status" title={online === false ? '与服务的连接已断开' : online ? '已连接服务' : '正在连接服务…'}>
            <span className={`dot ${online === false ? 'tone-fail' : online ? 'tone-ok' : 'tone-idle'}`} />
            <span className="conn-status">{online === false ? '未连接' : online ? '已连接' : '连接中…'}</span>
          </span>
          {appearanceControl}
        </div>
        </div>
      </Sidebar>

      {browseRoots && <WorkspaceBrowseDialog roots={browseRoots.roots} initialPath={welcomeWorkspace || browseRoots.default}
        onSelect={path => {
          setBrowseRoots(undefined);
          chooseWorkspace(path);
          setWorkspaceFilter('all');
          openSession(null);
        }}
        onClose={() => setBrowseRoots(undefined)} />}
      <main className="main" onClickCapture={event => {
        if (event.target instanceof window.Element && !inspectedRun) inspectorTrigger.current = event.target.closest('button');
      }}>
        <header className="topbar">
          {!sidebarOpen && <>
            <button type="button" ref={openSidebarButton} className="icon-btn" aria-controls="workspace-sidebar" aria-expanded={false} aria-label="展开侧栏" title="展开侧栏" onClick={() => toggleSidebar(true)}><Icon name="sidebar-open" size={16} /></button>
            {!narrow && !showTopics && <button type="button" className="icon-button" aria-label="新对话" title="新对话" onClick={() => openSession(null)}><Icon name="compose" size={16} /></button>}
          </>}
          <h1>{view === 'settings' ? '设置' : activeSession && missingSession === activeSession ? '对话不存在' : activeSession ? <SecretText text={sessionSummary ? sessionLabel(sessionSummary) : sessionMeta[activeSession]?.title || titles[activeSession] || "正在打开对话…"} /> : '新对话'}</h1>
          {showTopics && view === 'chat' && <>
            {!narrow && !sidebarOpen && <TopicMenu {...topicNavigation} />}
            <button className="icon-button" type="button" title={assistant ? '查看工作台' : '返回助手'} aria-label={assistant ? '查看工作台' : '返回助手'}
              onClick={() => { setDetailTopic(assistant ? topicNavigation.activeId : ''); setInspected(null); setBrowserOpen(false); }}>
              <Icon name={assistant ? 'panel' : 'spark'} />
            </button>
          </>}
          {view === 'chat' && !assistant && loadedSession && <CompactionControl key={loadedSession} sessionId={loadedSession} onCompleted={refreshHistory} />}
          {view === 'chat' && !assistant && (!activeSession || loadedSession) && (phone ?
            <button type="button" ref={browserTrigger} className="icon-button" aria-label="工作区文件"
              aria-pressed={showBrowserDock} disabled={!loadedSession && !draftWorkspace && !showBrowserDock}
              onClick={() => toggleBrowser(!showBrowserDock, { tab: 'files' })}>
              <Icon name="folder" />
            </button> : <BrowserEntry
            disabled={!loadedSession && !draftWorkspace && !showBrowserDock}
            sessionId={loadedSession || undefined}
            open={showBrowserDock}
            onOpenChange={(next) => toggleBrowser(next)}
            active={sessionHasBrowserActivity}
            buttonRef={browserTrigger}
          />)}
        </header>

        {online === false && <div className="flash" role="status">与服务的连接已断开，正在尝试重新连接…</div>}
        {online !== false && (error || submitError) && <div className="flash" role="alert"><Icon name="alert" /><span>{error || submitError}</span><button type="button" className="icon-button" aria-label="关闭提示" onClick={() => error ? setError('') : setSubmitError(draftKey, '')}><Icon name="close" size={14} /></button></div>}
        {online !== false && view === 'chat' && activeSession && !loadedSession && <div className="flash" role={missingSession === activeSession || listState === 'error' ? 'alert' : 'status'} data-session-link-state={missingSession === activeSession ? 'missing' : listState === 'error' ? 'error' : 'loading'}>
          <Icon name={missingSession === activeSession || listState === 'error' ? 'alert' : 'refresh'} />
          <span>{missingSession === activeSession ? '对话不存在或已被删除。' : listState === 'error' ? `无法验证对话：${listError}` : '正在打开对话…'}</span>
          {missingSession === activeSession
            ? <button type="button" className="ghost-button" onClick={() => openSession(null)}>新建对话</button>
            : listState === 'error' && <button type="button" className="ghost-button" onClick={() => { setListState('loading'); void refreshSessions(); }}>重试</button>}
        </div>}
        {view === 'chat' && loadedSession && sessionSummary?.archived_at && <div className="archived-banner" role="status">
          <Icon name="archive" size={14} />
          <span>此对话已归档</span>
          <button type="button" className="ghost-button" disabled={Boolean(sessionBusy[loadedSession])} onClick={() => void archiveSession(sessionSummary, false)}>取消归档</button>
          <button type="button" className="ghost-button danger" disabled={Boolean(sessionBusy[loadedSession]) || activeRuns.some(isActive)} onClick={() => setPendingDelete(sessionSummary)}>删除</button>
        </div>}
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

        {view === 'chat' && !assistant && loadedSession && <SessionWorkspace
          key={loadedSession + connectionRevision}
          sessionId={loadedSession}
          missingPath={sessionSummary?.workspace_exists === false ? sessionSummary.workspace : undefined}
          busy={sending || activeRuns.some(isActive)}
          onBlocked={onWorkspaceBlocked}
        />}

        {view === 'chat' && botTarget && <div className="flash" role="status">
          {hosts.loading || listState === 'loading' ? <Skeleton className="h-10 w-56" /> :
            hosts.config?.id === botTarget && hosts.config.enabled && listState === 'ready' ?
              <button className="button" disabled={creatingTopic} onClick={() => void enterBot(true)}>新建助手话题</button> :
              <><span>{hosts.error || '请核对主机 ID、登录凭据和助手启用状态。'}</span>
              <button className="button" onClick={connectionSettings}>服务连接</button></>}
        </div>}
        {view === 'chat' && !botTarget && empty && (
          <div className="home welcome">
            <div className="hero">
              <img className="brand-logo brand-logo-light" src="/ui/logo.svg" alt="" />
              <img className="brand-logo brand-logo-dark" src="/ui/logo-light.svg" alt="" />
              <h2>{welcomeWorkspace ? '今天想构建什么？' : welcome.title}</h2>
            </div>
            <div className="composer-wrap">
              <div className="tray">
                {!activeSession && <div className="tray-top session-context-row">
                  <WorkspacePicker value={welcomeWorkspace} isolated={isolatedDraft}
                    onChange={chooseWorkspace} disabled={sending || goalStarting} perRun={perRunDefault} />
                </div>}
                {composer}
              </div>
            </div>
          </div>
        )}

        {view === 'chat' && loadedSession && !empty && <>
          <div className="thread" ref={threadRef} onScroll={(event) => {
            const node = event.currentTarget;
            stickToBottom.current = node.scrollHeight - node.scrollTop - node.clientHeight < 120;
            setAwayFromBottom(!stickToBottom.current);
          }}>
            <div className="thread-inner">
              {assistant ? <BotHistory key={loadedSession} session={loadedSession} messages={history.messages} runs={activeRuns}
                actions={actions} acting={acting} loading={history.loading} error={history.error} onRefresh={refreshHistory} /> :
              <SessionHistory messages={history.messages} runs={activeRuns} goalRuns={sessionGoal.runs} events={events} live={live} acting={acting} actions={actions} approvalMode={preferencesBusy ? undefined : preferences.approval_mode} canRewind={canRewindSession} canRetry={canRewindSession && !modelBlocked} canImplementPlan={!busy && !modelBlocked && !answering} dockedApprovalRunId={workMode === 'goal' && !openGoal ? undefined : pendingApproval?.run.id} loading={history.loading} error={online === false ? '' : history.error} onRefresh={refreshHistory} onInspect={actions.inspect} />}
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
              {!assistant && sessionGoal.goal && <GoalCard goal={sessionGoal.goal} runs={sessionGoal.runs} error={sessionGoal.error} onRefresh={() => void sessionGoal.refresh()} onOpenRun={(id) => actions.inspect(id)} onNewGoal={startNewGoal} />}
              {assistant && !hosts.config?.enabled ?
                <div className="model-notice" role="status">{hosts.error || (hosts.loading ? '正在连接助手…' : '此主机已停用助手。')}
                  <button type="button" className="ghost-button" onClick={connectionSettings}>服务连接</button>
                </div> : composer}
            </div>
          </div>
        </>}

        {(view === 'settings' || (inspected && window.history.state?.fromObservability)) && (
          <div className="page-scroll settings-scroll" hidden={view !== 'settings'}>
            <Suspense fallback={<div className="settings-shell settings-page" role="status" aria-label="正在加载设置">
              <span className="sr-only">正在加载设置…</span>
              <Skeleton className="h-8 w-40" />
              <Skeleton className="h-64 w-full rounded-lg" />
            </div>}>
              <Settings
                hosts={hosts}
                sessionId={loadedSession || undefined}
                workspace={sessionSummary?.workspace || draftWorkspace}
                connectionRevision={connectionRevision}
                section={settingsSection}
                onSectionChange={(next) => showPage('settings', next)}
                onModelsChanged={refreshModels}
                onOpenRun={(runId) => void openRun(runId)}
                onBack={() => showPage('chat')}
                onConnected={() => {
                  setError('');
                  setDraftContexts({});
                  setConnectionRevision(value => value + 1);
                  void refreshModels();
                  void refreshSessions();
                }}
              />
            </Suspense>
          </div>
        )}
      </main>

      {showBrowserDock && <>
        {phone ? <PhoneFiles
          key={loadedSession || 'new-session'}
          opener={browserTrigger}
          sessionId={loadedSession || undefined}
          draftWorkspace={draftWorkspace}
          intent={dockIntent}
          onClose={() => toggleBrowser(false)}
        /> : <BrowserPanel
          key={loadedSession || 'new-session'}
          docked
          sessionId={loadedSession || undefined}
          draftWorkspace={draftWorkspace}
          width={browserWidth}
          resizing={browserResizing}
          onResizeStart={startBrowserResize}
          onResizeReset={() => setBrowserWidth(DEFAULT_BROWSER_WIDTH)}
          opener={browserTrigger}
          onClose={() => toggleBrowser(false)}
          onActivityChange={setBrowserActive}
          intent={dockIntent}
        />}
      </>}

      {inspectedRun && view === 'chat' && (
        <RunInspector onClose={closeInspector} trigger={inspectorTrigger} width={browserWidth}>
          <div className="browser-resize-handle" onPointerDown={startBrowserResize} onDoubleClick={() => setBrowserWidth(DEFAULT_BROWSER_WIDTH)} />
          <div className="inspector-head">
            <div className="inspector-tabs" role="tablist" aria-label="运行详情分屏">
              <button
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'changes'}
                className={`inspector-tab${inspectorTab === 'changes' ? ' active' : ''}`}
                onClick={() => setInspectorTab('changes')}
              >
                <Icon name="file" size={14} /><span>代码变更</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'trace'}
                className={`inspector-tab${inspectorTab === 'trace' ? ' active' : ''}`}
                onClick={() => setInspectorTab('trace')}
              >
                <Icon name="activity" size={14} /><span>运行轨迹</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={inspectorTab === 'subagents'}
                className={`inspector-tab${inspectorTab === 'subagents' ? ' active' : ''}`}
                onClick={() => setInspectorTab('subagents')}
              >
                <Icon name="branch" size={14} /><span>子代理</span>
              </button>
            </div>
            <button type="button" className="icon-button" aria-label="关闭运行详情" onClick={closeInspector}><Icon name="close" size={16} /></button>
          </div>
          <div className="inspector-body">
            {inspectorTab === 'changes' ? (
              <Suspense fallback={<div className="space-y-2 py-2" role="status">
                <span className="sr-only">正在加载代码变更…</span>
                <Skeleton className="h-7 w-full rounded-md" />
                <Skeleton className="h-7 w-3/4 rounded-md" />
              </div>}>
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
                      const next = await api.createRun(target, message, runPreferences(effectivePreferences));
                      upsertRun(next);
                      if (activeSessionRef.current === target && window.history.state?.inspectorRun === inspectedRun.id) {
                        openInspector(next.id, true, 'changes');
                      }
                      void refreshSessions();
                    } finally {
                      clearPending(target);
                    }
                  }} />
              </Suspense>
            ) : inspectorTab === 'subagents' ? (
              <SubagentBoard key={inspectedRun.id} runId={inspectedRun.id} onInspect={id => openInspector(id, false, 'trace')}
                onAnswer={id => { setAnswerRun(id); closeInspector(); window.setTimeout(() => composerInput.current?.focus(), 0); }}
                onChanged={() => void refreshRun(inspectedRun.id)} />
            ) : (
              <>
                <div className="inspector-meta-bar">
                  <div className="inspector-meta-row">
                    <span className={`chip tone-${statusTone(inspectedRun.status)}`}>{statusName(inspectedRun.status)}</span>
                    {inspectedRun.wait_reason?.trim() && <span className="chip tone-wait">{waitLabels[inspectedRun.wait_reason] || inspectedRun.wait_reason}</span>}
                    <span className="inspector-meta-pill">{approvalModeLabel(inspectedRun.approval_mode)}</span>
                    <code className="inspector-run-id" title={inspectedRun.id}>{shortId(inspectedRun.id)}</code>
                  </div>
                  {inspectedRun.workspace && <div className="inspector-workspace" title={inspectedRun.workspace}><Icon name="folder" size={14} /><span>{sessionSummary?.project_workspace ? `隔离工作树 · ${sessionSummary.project_workspace}` : inspectedRun.workspace}</span></div>}
                </div>
                <RunBudget budget={inspectedRun.budget} />
                <RuleSources events={events[inspectedRun.id] || []} />
                <div className="my-1 grid">
                  <SegmentedControl<'trace' | 'events'> label="运行详情视图" value={panel} onChange={setPanel}
                    options={[{ value: 'trace', label: '执行步骤' }, { value: 'events', label: <>事件 <span className="mono tabular-nums">{events[inspectedRun.id]?.length ?? (eventReads[inspectedRun.id]?.phase === 'complete' ? 0 : '…')}</span></> }]} />
                </div>
                {panel === 'trace'
                  ? <TracePanel key={inspectedRun.id} runId={inspectedRun.id} version={inspectedRun.version} />
                  : <><RunEventStatus run={inspectedRun} count={events[inspectedRun.id]?.length || 0} retry={() => loadEvents(inspectedRun)} />
                    <EventPanel events={events[inspectedRun.id] || []} /></>}
              </>
            )}
          </div>
        </RunInspector>
      )}
      <CommandDialog open={commandOpen} onOpenChange={setCommandOpen} items={commandItems} />
      <ShortcutReference open={shortcutOpen} onOpenChange={setShortcutOpen} />
      <RewindDialog
        state={rewindModal}
        onModeChange={(mode) => setRewindModal((current) => current ? { ...current, mode } : null)}
        onClose={() => setRewindModal(null)}
        onConfirm={() => void confirmRewind()}
      />
      <SessionDialogs
        archiveOpen={Boolean(pendingArchive)}
        onArchiveClose={() => setPendingArchive(null)}
        onArchiveConfirm={() => void stopAndArchiveSession()}
        deleteOpen={Boolean(pendingDelete)}
        deleteTitle={pendingDelete ? maskUserText(sessionLabel(pendingDelete)) : ''}
        deleting={Boolean(pendingDelete && sessionBusy[pendingDelete.id])}
        onDeleteClose={() => setPendingDelete(null)}
        onDeleteConfirm={() => void confirmDeleteSession()} />
    </div></WorkspaceLinkContext.Provider></EventReads.Provider>
  );
}
