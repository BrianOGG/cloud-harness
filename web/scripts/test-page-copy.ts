import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { SessionView } from '../src/api';
import { doctorText } from '../src/doctorText';
import { callSummary } from '../src/format';
import { welcomeContent } from '../src/welcome';

test('doctor diagnostics are shown in Chinese with a way to fix them', () => {
  assert.deepEqual(doctorText('config', 'field provider: must be openai, openai-responses, or anthropic'), { text: '未配置模型服务', fix: { label: '去添加模型服务', hash: '#settings' } });
  assert.equal(doctorText('overall', '1 fail(s), 2 warning(s)').text, '1 项失败，2 项警告');
  assert.equal(doctorText('overall', '0 fail(s), 0 warning(s)').text, '全部检查通过');
  assert.equal(doctorText('mcp', '0 server(s) configured').text, '未配置 MCP 服务');
  assert.equal(doctorText('worktrees', 'no retained worktrees').text, '没有保留的隔离工作区');
  assert.equal(doctorText('failed_runs', 'no failed runs recorded').text, '没有失败的运行记录');
  assert.equal(doctorText('failed_runs', '2 failed runs recorded').text, '有 2 次失败的运行记录');
  assert.equal(doctorText('overall', '1 failure, 2 warnings').text, '1 项失败，2 项警告');
  assert.equal(doctorText('overall', '0 failures, 0 warnings').text, '全部检查通过');
  assert.equal(doctorText('provider', 'OPENAI_API_KEY is not set; OpenAI connectivity probe skipped').text, '未设置 OPENAI_API_KEY，已跳过连通性检查');
  assert.equal(doctorText('git', 'git executable available at /usr/bin/git').text, 'git 可用：/usr/bin/git');
  assert.equal(doctorText('database', '').text, '无详细信息');
});

test('an unknown diagnostic is kept verbatim rather than mistranslated', () => {
  assert.deepEqual(doctorText('workspace', 'stat /nope: no such file or directory'), { text: 'stat /nope: no such file or directory' });
});

test('a trace call reads as verb plus object', () => {
  assert.equal(callSummary('read_file', { path: 'src/App.tsx' }), '读取 src/App.tsx');
  assert.equal(callSummary('run_command', '{"command":"go test\\n  ./..."}'), '执行 go test ./...');
  assert.equal(callSummary('custom_tool', { anything: 1 }), 'custom_tool');
  assert.equal(callSummary('', undefined), '未知工具');
  assert.equal(callSummary('grep', { pattern: 'x'.repeat(100) }).length, '搜索 '.length + 72);
});

test('the welcome page follows the workspace a new conversation starts in', () => {
  const session = (id: string, workspace: string, at: string, extra: Partial<SessionView> = {}): SessionView => ({ id, workspace, title: `标题 ${id}`, created_at: at, updated_at: at, run_count: 1, ...extra });
  const sessions = [
    session('a', '/work/cloud-harness', '2026-12-01T00:00:00Z'),
    session('b', '/work/cloud-harness', '2026-12-03T00:00:00Z'),
    session('c', '/work/other', '2026-12-04T00:00:00Z'),
    session('d', '/work/cloud-harness', '2026-12-05T00:00:00Z', { archived_at: '2026-12-05T01:00:00Z' }),
    session('e', '/work/cloud-harness', '2026-12-05T00:00:00Z', { run_count: 0 }),
  ];
  const label = (item: SessionView) => item.title || '';
  const none = welcomeContent('', sessions, label);
  assert.equal(none.title, '今天想构建什么？');
  assert.equal(none.suggestions.length, 4);
  const scoped = welcomeContent('/work/cloud-harness', sessions, label);
  assert.equal(scoped.title, '想在 cloud-harness 里做什么？');
  assert.deepEqual(scoped.suggestions.map(item => item.sessionId || item.label), ['b', 'a', '查看最近改动', '梳理项目结构']);
  const fresh = welcomeContent('/work/new/', [], label);
  assert.equal(fresh.title, '想在 new 里做什么？');
  assert.match(fresh.suggestions[1].prompt, /梳理 new /);
  assert.ok(fresh.suggestions.every(item => !item.sessionId && item.prompt));
});
