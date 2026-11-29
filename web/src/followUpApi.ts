import { req } from './api';

export type FollowUpMode = 'steer' | 'next';
export interface FollowUpItem {
  id: string;
  run_id: string;
  session_id: string;
  mode: FollowUpMode;
  content: string;
  status: 'pending' | 'starting' | 'applied' | 'dispatched' | 'cancelled' | 'missed' | 'failed';
  revision: number;
  dispatched_run_id?: string;
  detail?: string;
}

const sessionPath = (session: string) => '/v1/sessions/' + encodeURIComponent(session);
const path = (session: string, run: string) => sessionPath(session) + '/runs/' + encodeURIComponent(run) + '/follow-ups';

export const followUps = {
  list: (session: string, signal?: AbortSignal) => req<FollowUpItem[]>(sessionPath(session) + '/follow-ups', { signal }),
  send: (session: string, run: string, id: string, mode: FollowUpMode, content: string) =>
    req<FollowUpItem>(path(session, run), { method: 'POST', body: JSON.stringify({ id, mode, content }) }),
  change: (item: FollowUpItem, content?: string) => req<FollowUpItem>(path(item.session_id, item.run_id) + '/' + encodeURIComponent(item.id), {
    method: content === undefined ? 'DELETE' : 'PUT',
    body: JSON.stringify({ revision: item.revision, content }),
  }),
};
