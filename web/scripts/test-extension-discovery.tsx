import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';

const dom = new JSDOM('<main></main>', { url: 'http://localhost/ui' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { SkillSettings } = await import('../src/SkillSettings');
const { MCPSettings } = await import('../src/MCPSettings');
const main = document.querySelector('main')!;
const buttons = () => Array.from(main.querySelectorAll('button'));
const click = async (label: string) => {
  const button = buttons().find(node => node.textContent === label || node.dataset.key === label);
  assert.ok(button && !button.disabled, label);
  await act(async () => button.click());
};

test('discover and import an exact skill version, preserving publisher, scope and original markdown', async () => {
  const root = createRoot(main);
  const content = '---\nname: clean\ndescription: Clean markup\n---\nKeep paragraphs.\n';
  let imported = false;
  const rows = ['first', 'second'].map(owner => ({ name: 'Clean', slug: 'clean', owner, version: '1.2', description: 'Clean markup', source_url: 'https://clawhub.ai/' + owner + '/skills/clean' }));
  globalThis.fetch = async (input, init) => {
    const path = new URL(String(input), dom.window.location.href);
    switch (path.pathname) {
      case '/v1/skill-definitions': return Response.json(imported ? [{ name: 'clean', scope: 'global', effective: true }] : []);
      case '/v1/catalog/skills': return Response.json({ items: rows });
      case '/v1/catalog/skills/preview': {
        assert.equal(path.searchParams.get('version'), '1.2');
        assert.equal(path.searchParams.get('slug'), 'clean');
        return Response.json(path.searchParams.get('owner') === 'second' ? { files: ['SKILL.md', 'refs/a.txt'], content, plan: { name: 'clean', digest: 'verified', changes: [{ kind: 'added', path: 'refs/a.txt', sha256: 'asset', after: 'text' }] } } :
          { files: ['SKILL.md', 'rules/item.md'], reason: '包含配套文件，需要手动安装。' });
      }
      case '/v1/catalog/skills/install':
        assert.equal(path.searchParams.get('scope'), 'global');
        assert.equal(path.searchParams.get('owner'), 'second');
        assert.equal(path.searchParams.get('version'), '1.2');
        assert.equal(init?.method, 'POST');
        assert.deepEqual(JSON.parse(String(init?.body)), { digest: 'verified' });
        imported = true;
        return Response.json({ name: 'clean', scope: 'global' });
      default: throw Error(path.pathname);
    }
  };
  try {
    await act(async () => root.render(<SkillSettings />));
    await click('发现技能');
    await click('first/clean');
    assert.match(main.textContent!, /配套文件/);
    assert.ok(!buttons().some(b => b.textContent === '导入技能'));
    await click('返回结果');
    assert.equal(document.activeElement?.getAttribute('data-key'), 'first/clean');
    await click('second/clean');
    assert.ok(Array.from(main.querySelectorAll('pre')).some(node => node.textContent === content));
    assert.match(main.textContent!, /新增 · refs\/a.txt/);
    assert.equal(imported, false);
    await act(async () => main.querySelector<HTMLButtonElement>('.select-trigger')!.click());
    await act(async () => document.querySelector<HTMLButtonElement>('.select-option[data-value="global"]')!.click());
    await click('导入技能');
    assert.ok(imported);
    assert.match(main.textContent!, /已保存全局技能 clean/);
  } finally { await act(async () => root.unmount()); }
});

test('MCP search retries and paginates; only explicit save persists an editable endpoint', async () => {
  const root = createRoot(main);
  const remote = { name: 'com.example/docs', title: 'Docs', description: '', version: '2', source_url: 'https://example.com/docs', remotes: ['https://example.com/mcp'], packages: [] };
  let searches = 0, writes = 0;
  globalThis.fetch = async (input, init) => {
    const path = new URL(String(input), dom.window.location.href);
    if (path.pathname === '/v1/mcp/management') return Response.json({ can_edit: true, can_edit_operator: false });
    if (path.pathname === '/v1/catalog/mcp') {
      if (!searches++) return Response.json({ error: { message: '目录繁忙' } }, { status: 429 });
      assert.equal(path.searchParams.get('q'), 'Context7');
      return Response.json(path.searchParams.get('cursor') === '2' ? { items: [remote] } :
        { items: [{ ...remote, name: 'com.example/local', remotes: [], packages: ['npm: local'] }], next_cursor: '2' });
    }
    assert.equal(path.pathname, '/v1/mcp/servers');
    if (init?.method === 'POST') {
      assert.deepEqual(JSON.parse(String(init.body)), { name: 'docs', readonly: false, url: 'https://example.com/mcp' });
      writes++;
      return new Response(null, { status: 204 });
    }
    return Response.json([]);
  };
  try {
    await act(async () => root.render(<MCPSettings />));
    await click('发现 MCP');
    assert.match(main.textContent!, /目录繁忙/);
    await click('重新搜索');
    await click('com.example/local');
    assert.ok(!buttons().some(b => b.textContent === '配置连接'));
    await click('返回结果');
    await click('下一页');
    await click('com.example/docs');
    await click('配置连接');
    assert.equal(main.querySelector<HTMLInputElement>('input[name=url]')?.value, remote.remotes[0]);
    assert.equal(writes, 0);
    await click('保存配置');
    assert.equal(writes, 1);
  } finally { await act(async () => root.unmount()); }
});

test('installed skill reviews the latest release diff before updating the pinned revision', async () => {
  const root = createRoot(main);
  const origin = { owner: 'team', slug: 'review', version: '1.0' };
  const row = { name: 'review', scope: 'project', effective: true, description: '检查' };
  let saved = false;
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), dom.window.location.href);
    const version = url.searchParams.get('version');
    switch (url.pathname) {
      case '/v1/skill-definitions': return Response.json([row]);
      case '/v1/skill-definitions/project/review': return Response.json({ ...row, origin, content: '---\nname: review\ndescription: 检查\n---\nx', revision: 'root-file' });
      case '/v1/catalog/skills/latest':
        assert.equal(url.searchParams.get('owner'), origin.owner);
        assert.equal(url.searchParams.get('slug'), origin.slug);
        return Response.json({ ...origin, version: '2.0' });
      case '/v1/catalog/skills/preview': return Response.json({ files: ['SKILL.md', 'refs/a.txt'], plan: {
        name: 'review', digest: version === '1.0' ? 'installed' : 'next', revision: 'installed', installed: origin,
        changes: version === '2.0' ? [{ path: 'refs/a.txt', kind: 'modified', old_sha256: 'a', sha256: 'b', before: 'old', after: 'new' }] : [],
      } });
      case '/v1/catalog/skills/install':
        assert.equal(version, '2.0');
        assert.deepEqual(JSON.parse(String(init?.body)), { digest: 'next', revision: 'installed' });
        saved = true;
        return Response.json({});
      default: throw Error(url.pathname);
    }
  };
  try {
    await act(async () => root.render(<SkillSettings />));
    await act(async () => main.querySelector<HTMLButtonElement>('[aria-label="打开项目技能 review"]')!.click());
    await click('查看版本与更新');
    await click('检查最新版本');
    assert.match(main.textContent!, /修改 · refs\/a.txt/);
    assert.deepEqual(Array.from(main.querySelectorAll('details pre')).map(el => el.textContent).slice(-2), ['old', 'new']);
    assert.equal(saved, false);
    await click('确认更新');
    assert.equal(saved, true);
  } finally { await act(async () => root.unmount()); }
});

test('limited platforms offer explicit manual import only for a new single-file skill', async () => {
  const { ClawHubReview } = await import('../src/ClawHubReview');
  const root = createRoot(main);
  const content = '---\nname: example\ndescription: test\n---\n说明';
  const origin = { owner: 'team', slug: 'example', version: '1.0' };
  let updating = false, writes = 0;
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), dom.window.location.href);
    if (url.pathname === '/v1/catalog/skills/preview') return Response.json({
      files: ['SKILL.md'], content, plan: { name: 'example', digest: 'hash', changes: [],
        manual_import: !updating, installed: updating ? origin : undefined,
        reason: updating ? '此平台不支持原子更新已有技能包。' : '此平台不支持技能包的原子安装。' },
    });
    assert.equal(url.pathname, '/v1/skill-definitions/project');
    assert.deepEqual(JSON.parse(String(init?.body)), { content });
    writes++;
    return Response.json({});
  };
  try {
    await act(async () => root.render(<ClawHubReview origin={origin} onDone={() => {}} />));
    assert.equal(writes, 0);
    await click('作为手动技能导入');
    assert.equal(writes, 1);
    updating = true;
    await act(async () => root.render(<ClawHubReview key="update" origin={origin} installedName="example" lockedScope="project" onDone={() => {}} />));
    assert.match(main.textContent!, /不支持原子更新/);
    assert.ok(!buttons().some(b => ['作为手动技能导入', '确认更新', '导入技能'].includes(b.textContent || '')));
  } finally { await act(async () => root.unmount()); }
});
