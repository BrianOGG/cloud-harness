// Doctor checks arrive as English diagnostics written for the CLI. The page
// shows a Chinese sentence and, when the user can act on it, where to fix it.
export interface DoctorText {
  text: string;
  fix?: { label: string; hash: string };
}

const providerFix = { label: '去添加模型服务', hash: '#settings' };
const mcpFix = { label: '检查 MCP 服务', hash: '#mcp' };

const rules: [RegExp, (match: RegExpMatchArray) => DoctorText][] = [
  [/^(\d+) (?:failures?|fail\(s\)), (\d+) (?:warnings?|warning\(s\))$/, m => ({ text: m[1] === '0' && m[2] === '0' ? '全部检查通过' : `${m[1]} 项失败，${m[2]} 项警告` })],
  [/^field provider: must be /, () => ({ text: '未配置模型服务', fix: providerFix })],
  [/^field provider: unsupported provider$/, () => ({ text: '模型服务类型不受支持', fix: providerFix })],
  [/^no provider configured/, () => ({ text: '未配置模型服务', fix: providerFix })],
  [/^custom provider (.+) is configured with model (.+)$/, m => ({ text: `已配置模型服务 ${m[1]}，默认模型 ${m[2]}` })],
  [/^(\w+_API_KEY) is not set/, m => ({ text: `未设置 ${m[1]}，已跳过连通性检查`, fix: providerFix })],
  [/^GET \/(?:v1\/)?models succeeded$/, () => ({ text: '模型服务连通正常' })],
  [/^GET \/(?:v1\/)?models failed: (.*)$/s, m => ({ text: `模型服务连接失败：${m[1]}`, fix: { label: '检查模型服务', hash: '#settings' } })],
  [/^configuration loaded and validated$/, () => ({ text: '配置已加载并通过校验' })],
  [/^skipped because configuration could not be validated$/, () => ({ text: '配置未通过校验，已跳过此项' })],
  [/^skipped because workspace is unavailable$/, () => ({ text: '工作区不可用，已跳过此项' })],
  [/^directory is enterable; mode=(\d+)$/, m => ({ text: `目录可访问（权限 ${m[1]}）` })],
  [/^git executable not found/, () => ({ text: '未找到 git，工作区快照不可用' })],
  [/^git executable available at (.+)$/, m => ({ text: `git 可用：${m[1]}` })],
  [/^not initialized$/, () => ({ text: '尚未初始化' })],
  [/^HEAD is readable$/, () => ({ text: '快照仓库可读' })],
  [/^AGENTS\.md: none$/, () => ({ text: '未发现 AGENTS.md' })],
  [/^schema version (\d+) \(current \d+\); WAL (\w+); foreign_key_check clean$/, m => ({ text: `数据库结构为最新版本 ${m[1]}，WAL ${m[2]}，外键检查通过` })],
  [/^schema version (\d+), expected (\d+)/, m => ({ text: `数据库结构版本为 ${m[1]}，需要 ${m[2]}；请重启服务完成迁移` })],
  [/^0 server\(s\) configured$/, () => ({ text: '未配置 MCP 服务' })],
  [/^(\d+) server\(s\) configured$/, m => ({ text: `已配置 ${m[1]} 个 MCP 服务` })],
  [/^(\d+) of (\d+) server\(s\) unavailable \(.+?\) - (.*)$/s, m => ({ text: `${m[2]} 个 MCP 服务中有 ${m[1]} 个不可用：${mcpServers(m[3])}`, fix: mcpFix })],
  [/^(\d+) server\(s\) .+? with skipped tools - (.*)$/s, m => ({ text: `${m[1]} 个 MCP 服务可用，部分工具已跳过：${mcpServers(m[2])}`, fix: mcpFix })],
  [/^(\d+) server\(s\) (?:running in this process|probed and stopped) - (.*)$/s, m => ({ text: `${m[1]} 个 MCP 服务可用：${mcpServers(m[2])}` })],
  [/^workspace trust could not be determined/, () => ({ text: '无法判断工作区信任状态，请检查 .cloud-harness/hooks.json、policy.json 和信任记录' })],
  [/^(\d+) worktree run\(s\); no orphans$/, m => ({ text: `${m[1]} 个隔离工作区运行，没有残留` })],
  [/^no retained worktrees$/, () => ({ text: '没有保留的隔离工作区' })],
  [/^no failed runs recorded$/, () => ({ text: '没有失败的运行记录' })],
  [/^(\d+) failed runs? recorded$/, m => ({ text: `有 ${m[1]} 次失败的运行记录` })],
  [/^failed run records could not be read$/, () => ({ text: '无法读取失败运行记录' })],
  [/^consultations=(\d+) estimated_cost_usd=(\S+) budget_failures=(\d+)$/, m => ({ text: `咨询 ${m[1]} 次，预估费用 $${m[2]}，预算失败 ${m[3]} 次` })],
];

function mcpServer(part: string): string {
  const label = (text: string) => text.replace(' (readonly)', '（只读）');
  const down = part.match(/^(.+?): unavailable: (.*)$/s);
  if (down) return `${label(down[1])} 不可用${down[2].trim() ? `（${down[2].trim()}）` : ''}`;
  const up = part.match(/^(.+?): (\d+) tool\(s\)(?:; (.*))?$/s);
  if (up) return `${label(up[1])} ${up[2]} 个工具${up[3] ? `（${up[3]}）` : ''}`;
  return part;
}

function mcpServers(list: string): string {
  return list.split(' | ').map(mcpServer).join('；');
}

// Each control file is reported as "<file>: <state> (<path>)…"; the path and hash stay in the CLI.
function trustText(raw: string): DoctorText | undefined {
  const files = [...raw.matchAll(/(?:^|; )([\w.-]+\.json): (\w+) \(/g)];
  if (!files.length) return undefined;
  const untrusted = files.some(([, , state]) => state !== 'missing' && state !== 'trusted');
  const text = files.map(([, file, state]) => `${file} ${state === 'missing' ? '不存在' : state === 'trusted' ? '已信任' : file === 'hooks.json' ? '未信任，其钩子不会运行' : '未信任，其允许和询问规则未生效（拒绝规则仍生效）'}`).join('；');
  return { text: untrusted ? `${text}。请检查文件后运行 cloud-harness trust approve` : text };
}

export function doctorText(name: string, detail: string): DoctorText {
  const raw = detail.trim();
  if (!raw) return { text: '无详细信息' };
  const trust = name === 'workspace_trust' ? trustText(raw) : undefined;
  if (trust) return trust;
  for (const [pattern, render] of rules) {
    const match = raw.match(pattern);
    if (match) return render(match);
  }
  // Unknown diagnostics stay verbatim: a wrong translation is worse than English.
  return name === 'mcp' && /fail|error|unavailable/i.test(raw) ? { text: raw, fix: mcpFix } : { text: raw };
}
