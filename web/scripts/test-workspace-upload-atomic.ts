import assert from 'node:assert/strict';
import { test } from 'node:test';
import { workspaceFileApi } from '../src/workspaceFileApi';

type Upload = { atomic: boolean; write_id: string; offset: number; total_size: number; data: string; path: string };

await test('workspace file upload stages all blocks under one write id and publishes only on completion', async (t) => {
  const size = 512 * 1024 + 7;
  const posted: Upload[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.match(url, /^\/v1\/workspace-files\/upload/);
    assert.equal(init.method, 'POST');
    const body = JSON.parse(String(init.body)) as Upload;
    posted.push(body);
    const bytes = Buffer.from(body.data, 'base64').byteLength;
    return body.offset + bytes === body.total_size
      ? Response.json({ name: 'sample.txt', path: 'notes/sample.txt', size })
      : Response.json({ received: bytes, total_size: size }, { status: 202 });
  });
  const result = await workspaceFileApi.uploadFile({ dir: 'notes', file: new File([new Uint8Array(size)], 'sample.txt') });
  assert.equal(result.size, size);
  assert.equal(posted.length, 2);
  assert.deepEqual(posted.map(chunk => chunk.offset), [0, 512 * 1024]);
  assert.ok(posted.every(chunk => chunk.atomic && chunk.path === 'notes/sample.txt' && chunk.total_size === size));
  assert.match(posted[0].write_id, /^[a-z0-9]{32}$/i);
  assert.equal(posted[0].write_id, posted[1].write_id);
});

await test('cancel after the first acknowledged block sends no final publishing request', async (t) => {
  const controller = new AbortController();
  const size = 512 * 1024 + 1;
  let requests = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    requests++;
    assert.equal(init.signal, controller.signal);
    const body = JSON.parse(String(init.body)) as Upload;
    assert.equal(body.atomic, true);
    assert.equal(body.offset, 0);
    return Response.json({ received: 512 * 1024, total_size: size }, { status: 202 });
  });
  await assert.rejects(workspaceFileApi.uploadFile({
    file: new File([new Uint8Array(size)], 'sample.txt'),
    signal: controller.signal,
    onProgress: () => controller.abort(),
  }), { name: 'AbortError' });
  assert.equal(requests, 1);
});

await test('a zero byte file sends one atomic commit and reports progress only afterwards', async (t) => {
  let posted = false;
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body)) as Upload;
    assert.deepEqual([body.atomic, body.offset, body.total_size, body.data], [true, 0, 0, '']);
    posted = true;
    return Response.json({ name: 'empty.txt', size: 0 });
  });
  await workspaceFileApi.uploadFile({
    file: new File([], 'empty.txt'),
    onProgress: progress => assert.deepEqual([posted, progress], [true, 1]),
  });
});
