import type { RunView, SessionMessage, SessionView } from './api';
import type { FeedMessage } from './botApi';
import { projectTranscript } from './transcript';

export function oldestTopic(sessions: SessionView[]) {
  return sessions.filter(row => row.bot && !row.archived_at)
    .sort(compareTime)[0];
}

export interface BotItem {
  id: string;
  created_at: string;
  message?: SessionMessage;
  feed?: FeedMessage;
  answer?: string;
  failure?: string;
  run?: RunView;
}

function compareTime(a: BotItem, b: BotItem) {
  // Session history has nanosecond precision; the feed may use an offset
  // and a shorter fractional part. Keep the existing order for exact ties.
  const delta = Date.parse(a.created_at) - Date.parse(b.created_at);
  if (delta) return delta;
  const fraction = (s: string) => Number((s.match(/\.(\d+)/)?.[1] || '').padEnd(9, '0'));
  return fraction(a.created_at) - fraction(b.created_at);
}

export function botTimeline(messages: readonly SessionMessage[], runs: readonly RunView[], feed: FeedMessage[]) {
  const items: BotItem[] = [];
  for (const turn of projectTranscript(messages, runs)) {
    const root = turn.root;
    const dialogue = new Set(turn.conversation);
    for (const message of turn.messages) {
      const conversation = (message.role === 'user' && dialogue.has(message))
        || ['question', 'approval_requested', 'approval_decision'].includes(message.kind)
        || (message.kind === 'run_status' && message.status === 'failed');
      if (!conversation) continue;
      items.push({ id: message.id, created_at: message.created_at, message });
    }
    if (!root) continue;
    const last = turn.messages.at(-1)?.created_at || '';
    if (turn.finalAnswer) {
      const reply = turn.replyMessages.find(row => row.id === turn.finalResponseId);
      items.push({ id: 'answer:' + root.id, created_at: reply?.created_at || root.updated_at || last, answer: turn.finalAnswer, run: root });
    }
    if (root.status === 'FAILED' && !turn.messages.some(row => row.run_id === root.id && row.kind === 'run_status' && row.status === 'failed')) {
      items.push({ id: 'error:' + root.id, created_at: root.updated_at || last, failure: root.error?.message || '运行失败，请查看工作台。', run: root });
    }
  }
  // Feed identities are independent of run and history message IDs. Later
  // observations update a task/file without collapsing replies with equal text.
  for (const row of new Map(feed.map(item => [item.id, item])).values()) {
    items.push({ id: 'feed:' + row.id, created_at: row.created_at, feed: row });
  }
  return items.sort(compareTime);
}
