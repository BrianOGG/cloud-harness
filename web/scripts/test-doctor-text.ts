import assert from 'node:assert/strict';
import test from 'node:test';
import { doctorText } from '../src/doctorText';

test('workspace trust lines are translated without paths or hashes', () => {
  assert.equal(doctorText('workspace_trust', 'hooks.json: missing (/w/.cloud-harness/hooks.json); policy.json: missing (/w/.cloud-harness/policy.json)').text,
    'hooks.json 不存在；policy.json 不存在');
  const changed = doctorText('workspace_trust', 'hooks.json: changed (/w/hooks.json) sha256=ab; its hooks are not run; policy.json: trusted (/w/policy.json) sha256=cd; review the files, then run `cloud-harness trust approve`');
  assert.equal(changed.text, 'hooks.json 未信任，其钩子不会运行；policy.json 已信任。请检查文件后运行 cloud-harness trust approve');
  assert.match(doctorText('workspace_trust', 'policy.json: untrusted (/w/policy.json) sha256=cd; its allow and ask rules are not applied').text, /^policy\.json 未信任，其允许和询问规则未生效（拒绝规则仍生效）/);
});

test('MCP server summaries are translated per server', () => {
  const failed = doctorText('mcp', '1 of 2 server(s) unavailable (probed and stopped) - docs (readonly): unavailable: exec: "nope": not found | files: 3 tool(s)');
  assert.equal(failed.text, '2 个 MCP 服务中有 1 个不可用：docs（只读） 不可用（exec: "nope": not found）；files 3 个工具');
  assert.equal(failed.fix?.hash, '#mcp');
  assert.equal(doctorText('mcp', '1 server(s) running in this process - files: 3 tool(s)').text, '1 个 MCP 服务可用：files 3 个工具');
});
