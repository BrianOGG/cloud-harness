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
  [/^no retained worktrees$/, () => ({ text: '没有保留的隔离工作区' })],
  [/^no failed runs recorded$/, () => ({ text: '没有失败的运行记录' })],
  [/^(\d+) failed runs? recorded$/, m => ({ text: `有 ${m[1]} 次失败的运行记录` })],
  [/^failed run records could not be read$/, () => ({ text: '无法读取失败运行记录' })],
  [/^consultations=(\d+) estimated_cost_usd=(\S+) budget_failures=(\d+)$/, m => ({ text: `咨询 ${m[1]} 次，预估费用 $${m[2]}，预算失败 ${m[3]} 次` })],
];

export function doctorText(name: string, detail: string): DoctorText {
  const raw = detail.trim();
  if (!raw) return { text: '无详细信息' };
  for (const [pattern, render] of rules) {
    const match = raw.match(pattern);
    if (match) return render(match);
  }
  // Unknown diagnostics stay verbatim: a wrong translation is worse than English.
  return name === 'mcp' && /fail|error|unavailable/i.test(raw) ? { text: raw, fix: mcpFix } : { text: raw };
}
