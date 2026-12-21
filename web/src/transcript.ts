import type { HarnessEvent, RunView, SessionMessage } from './api';
import { mergeSessionMessages } from './history';
import { eventPayload, messageResponseId, responseMessageId } from './timeline';
import type { LiveReply, LiveSegment } from './timeline';

export interface TranscriptTurn {
  id: string;
  root?: RunView;
  implementation?: RunView;
  runs: RunView[];
  messages: SessionMessage[];
  conversation: SessionMessage[];
  process: SessionMessage[];
  replyMessages: SessionMessage[];
  intermediateReplies: SessionMessage[];
  finalResponseId?: string;
  finalAnswer?: string;
  toolCalls: number;
  approvals: number;
}

function finalResponseId(root: RunView | undefined, replies: SessionMessage[], events: HarnessEvent[]): string | undefined {
  if (!root || root.status !== 'COMPLETED' || !root.final_answer?.trim()) return undefined;
  const ids = new Set(replies.map((message) => message.id));
  // msg_answer_<run> is the fallback written when finish_turn supplied the
  // canonical answer through arguments. It wins over any visible text stored
  // for that same model response.
  const fallback = 'msg_answer_' + root.id;
  if (ids.has(fallback)) return fallback;
  let correlated = '';
  for (const event of [...events].sort((a, b) => a.seq - b.seq)) {
    if (event.type !== 'model.completed') continue;
    const data = eventPayload(event.data);
    if (data.action !== 'ANSWER' || typeof data.response_id !== 'string') continue;
    const id = responseMessageId(data.response_id);
    if (ids.has(id)) correlated = id;
  }
  const finalText = root.final_answer;
  const matchesCanonical = (message: SessionMessage | undefined) => Boolean(
    message && (message.content === finalText || message.content.trim() === finalText.trim())
  );
  // A response_id identifies the final model response, but finish_turn can make
  // its visible prose differ from the canonical answer. Such prose is an
  // intermediate reply; only a canonical text-only response is the final copy.
  if (correlated && matchesCanonical(replies.find((message) => message.id === correlated))) return correlated;
  // Restored history may not have the event log yet. Only in that missing-
  // correlation case use the canonical answer text to recognize its durable copy.
  const exact = replies.filter((message) => message.content === finalText).at(-1);
  if (exact) return exact.id;
  return replies.filter((message) => message.content.trim() === finalText.trim()).at(-1)?.id;
}

// One projection for live, refreshed and restored sessions. Identity comes from
// durable run/turn links, never text equality, timestamps or the last response.
export function projectTranscript(messages: readonly SessionMessage[], runs: readonly RunView[], events: Record<string, HarnessEvent[]> = {}): TranscriptTurn[] {
  const parents = new Map<string, string>();
  const find = (id: string): string => {
    const parent = parents.get(id);
    if (!parent) { parents.set(id, id); return id; }
    if (parent === id) return id;
    const root = find(parent);
    parents.set(id, root);
    return root;
  };
  const join = (a: string, b: string) => {
    const first = find(a), second = find(b);
    if (first !== second) parents.set(second, first);
  };
  const byRun = new Map(runs.map((run) => [run.id, run]));
  const implementations = new Map<string, RunView>();
  for (const run of runs) {
    if (run.plan_source_run_id && !run.parent_id && !run.plan_mode) {
      // Session runs arrive oldest first, including any later retries.
      implementations.set(run.plan_source_run_id, run);
    }
    find(`run:${run.id}`);
    if (run.turn_id) join(`run:${run.id}`, `turn:${run.turn_id}`);
    if (run.parent_id) join(`run:${run.parent_id}`, `run:${run.id}`);
  }
  for (const message of messages) {
    if (message.run_id && message.turn_id) join(`run:${message.run_id}`, `turn:${message.turn_id}`);
  }
  const groups = new Map<string, TranscriptTurn>();
  const group = (key: string) => {
    const id = find(key);
    let turn = groups.get(id);
    if (!turn) {
      turn = { id, runs: [], messages: [], conversation: [], process: [], replyMessages: [], intermediateReplies: [], toolCalls: 0, approvals: 0 };
      groups.set(id, turn);
    }
    return turn;
  };
  // The API history order is preserved within each turn, including audit facts.
  for (const message of mergeSessionMessages([], messages)) {
    group(message.run_id ? `run:${message.run_id}` : message.turn_id ? `turn:${message.turn_id}` : `message:${message.id}`).messages.push(message);
  }
  for (const run of runs) group(`run:${run.id}`).runs.push(run);
  return [...groups.values()].map((turn) => {
    const roots = turn.runs.filter((run) => !run.parent_id);
    // A missing parent is not permission to promote a child to root.
    turn.root = roots.length === 1 ? roots[0] : undefined;
    if (turn.root?.plan_mode) turn.implementation = implementations.get(turn.root.id);
    // Prefer the root's stable turn identity, including when children have
    // their own turn IDs. No refresh/version key may remount an expanded turn.
    turn.id = turn.root ? `run:${turn.root.id}` : turn.id;
    turn.conversation = turn.messages.filter((message) => (
      message.kind === 'question' || message.kind === 'answer' || message.kind === 'steer'
      || (message.kind === 'input' && !(message.run_id && byRun.get(message.run_id)?.parent_id))
    ));
    if (turn.root?.status === 'COMPLETED' && turn.root.final_answer?.trim()) turn.finalAnswer = turn.root.final_answer;
    turn.replyMessages = turn.root ? turn.messages.filter((message) => (
      message.kind === 'response' && message.role === 'assistant' && message.run_id === turn.root?.id
    )) : [];
    turn.finalResponseId = finalResponseId(turn.root, turn.replyMessages, turn.root ? events[turn.root.id] || [] : []);
    turn.intermediateReplies = turn.replyMessages.filter((message) => message.id !== turn.finalResponseId);
    const visible = new Set(turn.conversation.map((message) => message.id));
    const replies = new Set(turn.replyMessages.map((message) => message.id));
    turn.process = turn.messages.filter((message) => !visible.has(message.id) && !replies.has(message.id));
    // Charges propagate to ancestors. Sum only the highest available runs.
    turn.toolCalls = turn.runs.filter(run => !run.parent_id || !byRun.has(run.parent_id))
      .reduce((total, run) => total + run.budget.used_tool_calls, 0);
    turn.approvals = turn.messages.filter((message) => message.kind === 'approval_requested').length;
    return turn;
  });
}

export interface ReplySegment {
  key: string;
  text: string;
  streaming: boolean;
  awaitingCommit: boolean;
  final: boolean;
  messageId?: string;
  responseId?: string;
  action?: string;
}

const terminalStatuses = new Set(['COMPLETED', 'FAILED', 'CANCELLED']);
const rootTerminal = (turn: TranscriptTurn) => Boolean(turn.root && terminalStatuses.has(turn.root.status));

function finalLiveSegment(live: LiveReply | undefined, finalAnswer: string): LiveSegment | undefined {
  const segments = (live?.segments || []).filter((segment) => segment.text);
  const last = segments.at(-1);
  return segments.findLast((segment) => segment.action === 'ANSWER')
    || segments.findLast((segment) => segment.text === finalAnswer)
    || (last && !last.action ? last : undefined);
}

function liveView(segment: LiveSegment): ReplySegment {
  return {
    key: segment.key,
    text: segment.text,
    streaming: segment.state === 'streaming',
    awaitingCommit: segment.state === 'awaiting-commit',
    final: false,
    ...(segment.responseId ? { responseId: segment.responseId } : {}),
    ...(segment.action ? { action: segment.action } : {}),
  };
}

// Rendering rule: while the root run is nonterminal, every visible root-run
// assistant text segment stays in the reply lane outside the work disclosure.
// When the root reaches a terminal state, non-final segments belong to the
// collapsed process summary and only the canonical final answer remains in the
// same keyed reply segment that streamed it. response_id correlation is the
// durable identity; exact text is only a transient/restored-history fallback.
export function replyLaneSegments(turn: TranscriptTurn, live: LiveReply | undefined): ReplySegment[] {
  if (rootTerminal(turn)) {
    if (!turn.finalAnswer || !turn.root) return [];
    const streamed = finalLiveSegment(live, turn.finalAnswer);
    return [{
      key: streamed?.key || 'final:' + turn.root.id,
      text: turn.finalAnswer,
      streaming: false,
      awaitingCommit: false,
      final: true,
      ...(turn.finalResponseId ? { messageId: turn.finalResponseId } : {}),
      ...(streamed?.responseId ? { responseId: streamed.responseId } : {}),
      ...(streamed?.action ? { action: streamed.action } : {}),
    }];
  }

  const liveSegments = (live?.segments || []).filter((segment) => segment.text);
  const used = new Set<string>();
  const claim = (message: SessionMessage) => {
    const responseId = messageResponseId(message.id);
    let match = responseId
      ? liveSegments.find((segment) => !used.has(segment.key) && segment.responseId === responseId)
      : undefined;
    // History sync can win the race with the model.completed frame that carries
    // response_id. Treat exact equality as a transient correlation fallback only.
    if (!match) match = liveSegments.find((segment) => !used.has(segment.key) && !segment.responseId && segment.text === message.content);
    if (match) used.add(match.key);
    return match;
  };
  const segments: ReplySegment[] = turn.replyMessages.map((message) => {
    const match = claim(message);
    const responseId = messageResponseId(message.id);
    return {
      key: match?.key || message.id,
      text: message.content,
      streaming: false,
      awaitingCommit: false,
      final: false,
      messageId: message.id,
      ...(responseId ? { responseId } : {}),
      ...(match?.action ? { action: match.action } : {}),
    };
  });
  for (const segment of liveSegments) {
    if (!used.has(segment.key)) segments.push(liveView(segment));
  }
  return segments;
}

export function processReplySegments(turn: TranscriptTurn, live: LiveReply | undefined): ReplySegment[] {
  if (!rootTerminal(turn)) return [];
  const finalKey = replyLaneSegments(turn, live)[0]?.key;
  const durableIds = new Set(turn.replyMessages.map((message) => message.id));
  const hasFallback = turn.root && turn.finalResponseId === 'msg_answer_' + turn.root.id;
  const segments: ReplySegment[] = turn.intermediateReplies.filter(message =>
    !hasFallback || message.content !== turn.finalAnswer
  ).map((message) => ({
    key: message.id,
    text: message.content,
    streaming: false,
    awaitingCommit: false,
    final: false,
    messageId: message.id,
    ...(messageResponseId(message.id) ? { responseId: messageResponseId(message.id) } : {}),
  }));
  for (const segment of live?.segments || []) {
    if (!segment.text || segment.state !== 'awaiting-commit' || segment.key === finalKey) continue;
    const messageId = segment.responseId ? responseMessageId(segment.responseId) : '';
    if (messageId && durableIds.has(messageId)) continue;
    if (turn.intermediateReplies.some((message) => message.content === segment.text)) continue;
    segments.push(liveView(segment));
  }
  return segments;
}

export function turnSummary(turn: TranscriptTurn): string {
  const root = turn.root;
  let state = '历史过程 · 运行状态未确认';
  if (root?.status === 'COMPLETED') state = turn.finalAnswer ? '工作已完成' : '运行已完成 · 无最终答复';
  else if (root?.status === 'FAILED') state = '运行失败';
  else if (root?.status === 'CANCELLED') state = '运行已取消';
  else if (root?.status === 'WAITING') state = root.wait_reason === 'APPROVAL' ? '等待批准' : '等待处理';
  else if (root?.status === 'RUNNING') state = '正在运行';
  const pendingApprovals = turn.runs.filter((run) => run.status === 'WAITING' && run.wait_reason === 'APPROVAL').length;
  const tools = turn.toolCalls ? (root ? '' : '已载入运行 ') + turn.toolCalls + ' 次工具调用' : '';
  return [state, tools, pendingApprovals ? pendingApprovals + ' 项待批准' : ''].filter(Boolean).join(' · ');
}

const duration = (ms: number) => {
  const seconds = Math.max(1, Math.round(ms / 1000));
  return seconds >= 60 ? Math.floor(seconds / 60) + 'm ' + (seconds % 60) + 's' : seconds + 's';
};

// The collapsed line above an answer: elapsed time once a turn finished with
// an answer, the full status summary in every other state.
export function workedLabel(turn: TranscriptTurn): string {
  if (turn.root?.status !== 'COMPLETED' || !turn.finalAnswer) return turnSummary(turn);
  const times = turn.messages.map((message) => Date.parse(message.created_at)).filter(Number.isFinite);
  if (times.length < 2) return '工作已完成';
  return '已工作 ' + duration(Math.max(...times) - Math.min(...times));
}
