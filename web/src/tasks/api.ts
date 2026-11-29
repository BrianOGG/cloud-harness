import { req } from '../api';

export interface Schedule {
  id: string; session_id: string; skill: string; prompt: string;
  minutes: number; paused: boolean; last_at: number; next_at: number;
}
export interface Occurrence { schedule_id: string; skill: string; started_at: number; status: string; run_id?: string }
export interface Work { id: string; repo: string; issue: number; session_id?: string; run_id?: string; run_status?: string; pr?: number; publishing: boolean }
export interface Issue { title: string; body: string; state: string }
export interface Pull {
  title: string; state: string; merged: boolean; draft: boolean;
  checks: { name: string; status: string; conclusion: string }[]; check_count: number;
  reviews: { state: string; user: { login: string } }[];
  checks_unavailable: boolean; reviews_unavailable: boolean;
}
export interface Publication { title: string; head: string; base: string }

const schedules = '/v1/tasks/schedules';
const gh = '/v1/tasks/github';
const work = gh + '/work';
const item = (id: string) => work + '/' + encodeURIComponent(id);
const send = (method: string, data: unknown) => ({ method, body: JSON.stringify(data) });
export const tasks = {
  schedules: (signal?: AbortSignal) => req<Schedule[]>(schedules, { signal }),
  inbox: (signal?: AbortSignal) => req<Occurrence[]>('/v1/tasks/inbox', { signal }),
  schedule: (skill: string, prompt: string, minutes: number) => req<Schedule>(schedules, send('POST', { skill, prompt, minutes })),
  configure: (id: string, skill: string, prompt: string, minutes: number) => req<void>(schedules + '/' + encodeURIComponent(id) + '/configure', send('POST', { skill, prompt, minutes })),
  pause: (id: string, paused: boolean) => req<void>(schedules + '/' + encodeURIComponent(id), send('PUT', { paused })),
  remove: (id: string) => req<void>(schedules + '/' + encodeURIComponent(id), { method: 'DELETE' }),
  work: (signal?: AbortSignal) => req<{ items: Work[]; can_publish: boolean }>(work, { signal }),
  preview: (repo: string, issue: number) => req<Issue>(gh + '/issue?' + new URLSearchParams({ repo, issue: String(issue) })),
  import: (repo: string, issue: number) => req<Work>(work, send('POST', { repo, issue })),
  run: (id: string, message: string) => req<Work>(item(id) + '/run', send('POST', { approved: true, message })),
  publish: (id: string, draft: Publication) => req<{ pr: number }>(item(id) + '/publish', send('POST', { ...draft, approved: true })),
  link: (id: string, pr: number, previous_pr: number) => req<void>(item(id) + '/pr', send('PUT', { pr, previous_pr })),
  pull: (id: string) => req<Pull>(item(id) + '/pr'),
};

export const runLink = (id: string) => '?run=' + encodeURIComponent(id);
