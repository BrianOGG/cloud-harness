export const SHORTCUT_PLATFORMS = ['mac', 'windows', 'linux'] as const;
export type ShortcutPlatform = (typeof SHORTCUT_PLATFORMS)[number];

export const SHORTCUT_CONTEXTS = ['global', 'composer', 'terminal', 'browser', 'dialog'] as const;
export type ShortcutContext = (typeof SHORTCUT_CONTEXTS)[number];

export const SHORTCUT_CONTEXT_LABELS: Record<ShortcutContext, string> = {
  global: '全局',
  composer: '输入框',
  terminal: '终端',
  browser: '浏览器',
  dialog: '对话框',
};

/** The root app can use this binding when wiring the reference dialog entry point. */
export const SHORTCUT_REFERENCE_BINDING = 'mod+/' as const;

export interface ShortcutBindingSpec {
  /** A chord such as "mod+k", "shift+enter", or "ctrl+alt+left". */
  key: string;
  /** Omit to make the binding available on every platform. */
  platform?: ShortcutPlatform;
  /** Omit for a global binding. */
  context?: ShortcutContext;
}

export type ShortcutBindingInput = string | ShortcutBindingSpec;

export interface ShortcutCommand {
  id: string;
  label: string;
  description?: string;
  group: string;
  keywords?: string;
  /** Human-readable availability condition shown in the reference. */
  when?: string;
  bindings?: readonly ShortcutBindingInput[];
  /** Optional runtime action; the reference itself never invokes it. */
  action?: () => void;
}

export interface EffectiveShortcutBinding {
  commandId: string;
  /** Canonical, platform-resolved chord (for example "meta+k" or "ctrl+k"). */
  key: string;
  context: ShortcutContext;
  source: 'default' | 'override';
}

export interface ShortcutConflict {
  key: string;
  context: ShortcutContext;
  commandIds: readonly string[];
}

export interface EffectiveShortcut {
  command: ShortcutCommand;
  bindings: readonly EffectiveShortcutBinding[];
  defaultBindings: readonly EffectiveShortcutBinding[];
  overridden: boolean;
  conflicts: readonly ShortcutConflict[];
}

export type ShortcutOverrides = Readonly<Record<string, readonly ShortcutBindingInput[]>>;

export interface ShortcutCatalogOptions {
  platform?: ShortcutPlatform;
  /** An empty array disables a command's default bindings. Unknown ids are ignored. */
  overrides?: ShortcutOverrides;
}

export interface ShortcutKeyboardEvent {
  key: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
  isComposing?: boolean;
}

export interface ParsedShortcut {
  key: string;
  ctrl: boolean;
  meta: boolean;
  alt: boolean;
  shift: boolean;
  canonical: string;
}

export interface ShortcutMatch {
  command: ShortcutCommand;
  binding: EffectiveShortcutBinding;
}

const MODIFIER_KEYS = new Set(['alt', 'control', 'ctrl', 'meta', 'shift', 'super', 'cmd', 'command', 'option']);
const KEY_ALIASES: Record<string, string> = {
  esc: 'escape',
  return: 'enter',
  spacebar: 'space',
  ' ': 'space',
  del: 'delete',
  ins: 'insert',
  up: 'arrowup',
  down: 'arrowdown',
  left: 'arrowleft',
  right: 'arrowright',
  plus: '+',
};

const MODIFIER_ALIASES: Record<string, 'ctrl' | 'meta' | 'alt' | 'shift'> = {
  ctrl: 'ctrl',
  control: 'ctrl',
  meta: 'meta',
  cmd: 'meta',
  command: 'meta',
  super: 'meta',
  win: 'meta',
  alt: 'alt',
  option: 'alt',
  shift: 'shift',
};

function normalizeKey(key: string): string {
  const value = key.trim().toLowerCase();
  return KEY_ALIASES[value] ?? value;
}

function serializeShortcut(key: string, modifiers: Pick<ParsedShortcut, 'ctrl' | 'meta' | 'alt' | 'shift'>): string {
  return [
    modifiers.ctrl ? 'ctrl' : '',
    modifiers.meta ? 'meta' : '',
    modifiers.alt ? 'alt' : '',
    modifiers.shift ? 'shift' : '',
    key,
  ].filter(Boolean).join('+');
}

/** Parse and validate a chord, resolving the portable "mod" modifier for the target platform. */
export function parseShortcut(value: string, platform: ShortcutPlatform): ParsedShortcut | null {
  const input = value.trim();
  if (!input || input.length > 80) return null;
  const parts = input.split('+').map(part => part.trim().toLowerCase());
  if (parts.some(part => !part)) return null;
  const key = normalizeKey(parts.at(-1)!);
  if (!key || MODIFIER_KEYS.has(key) || key === 'mod' || key === 'dead' || key === 'unidentified') return null;

  const modifiers = { ctrl: false, meta: false, alt: false, shift: false };
  for (const part of parts.slice(0, -1)) {
    const modifier = part === 'mod' ? (platform === 'mac' ? 'meta' : 'ctrl') : MODIFIER_ALIASES[part];
    if (!modifier) return null;
    modifiers[modifier] = true;
  }
  return { key, ...modifiers, canonical: serializeShortcut(key, modifiers) };
}

/** Convert a real keyboard event into a canonical chord. Pure modifiers and IME events are ignored. */
export function eventToShortcut(event: ShortcutKeyboardEvent, _platform: ShortcutPlatform): string | null {
  if (event.isComposing) return null;
  const key = normalizeKey(event.key);
  if (!key || MODIFIER_KEYS.has(key) || key === 'mod' || key === 'dead' || key === 'unidentified') return null;
  return serializeShortcut(key, {
    ctrl: Boolean(event.ctrlKey),
    meta: Boolean(event.metaKey),
    alt: Boolean(event.altKey),
    shift: Boolean(event.shiftKey),
  });
}

/** Compare an event with a configured chord, including an exact modifier match. */
export function matchesShortcut(event: ShortcutKeyboardEvent, binding: string, platform: ShortcutPlatform): boolean {
  const parsed = parseShortcut(binding, platform);
  const actual = eventToShortcut(event, platform);
  return Boolean(parsed && actual && parsed.canonical === actual);
}

/** Display tokens for a chord, using platform-native modifier symbols where appropriate. */
export function formatShortcut(binding: string, platform: ShortcutPlatform): string[] {
  const parsed = parseShortcut(binding, platform);
  if (!parsed) return [];
  const tokens: string[] = [];
  if (parsed.meta) tokens.push(platform === 'mac' ? '⌘' : 'Meta');
  if (parsed.ctrl) tokens.push(platform === 'mac' ? '⌃' : 'Ctrl');
  if (parsed.alt) tokens.push(platform === 'mac' ? '⌥' : 'Alt');
  if (parsed.shift) tokens.push(platform === 'mac' ? '⇧' : 'Shift');
  const keyLabels: Record<string, string> = {
    arrowup: '↑',
    arrowdown: '↓',
    arrowleft: '←',
    arrowright: '→',
    enter: '↵',
    escape: 'Esc',
    space: 'Space',
  };
  tokens.push(keyLabels[parsed.key] ?? (parsed.key.length === 1 ? parsed.key.toUpperCase() : parsed.key));
  return tokens;
}

/** Search text includes the configured spelling, canonical chord, and friendly modifier names. */
export function shortcutSearchText(binding: string, platform: ShortcutPlatform): string {
  const parsed = parseShortcut(binding, platform);
  if (!parsed) return binding.toLowerCase();
  return [
    binding,
    parsed.canonical,
    parsed.meta ? 'cmd command meta' : '',
    parsed.ctrl ? 'control ctrl' : '',
    parsed.alt ? 'option alt' : '',
    parsed.shift ? 'shift' : '',
    formatShortcut(binding, platform).join(' '),
  ].join(' ').toLowerCase();
}

export function detectShortcutPlatform(
  source?: { platform?: string; userAgent?: string },
): ShortcutPlatform {
  const value = source ?? (typeof navigator === 'undefined' ? undefined : navigator);
  const platform = value?.platform ?? '';
  const userAgent = value?.userAgent ?? '';
  if (/mac|iphone|ipad|ipod/i.test(platform + ' ' + userAgent)) return 'mac';
  if (/win/i.test(platform)) return 'windows';
  return 'linux';
}

function resolveBindings(
  commandId: string,
  inputs: readonly ShortcutBindingInput[],
  platform: ShortcutPlatform,
  source: EffectiveShortcutBinding['source'],
): EffectiveShortcutBinding[] {
  const bindings: EffectiveShortcutBinding[] = [];
  const seen = new Set<string>();
  for (const input of inputs) {
    const spec = typeof input === 'string' ? { key: input } : input;
    if (spec.platform && spec.platform !== platform) continue;
    const context = spec.context ?? 'global';
    if (!SHORTCUT_CONTEXTS.includes(context)) continue;
    const parsed = parseShortcut(spec.key, platform);
    if (!parsed) continue;
    const identity = context + ':' + parsed.canonical;
    if (seen.has(identity)) continue;
    seen.add(identity);
    bindings.push({ commandId, key: parsed.canonical, context, source });
  }
  return bindings;
}

/** Detect exact chord collisions. Different contexts and different modifier sets do not conflict. */
export function findShortcutConflicts(bindings: readonly EffectiveShortcutBinding[]): ShortcutConflict[] {
  const groups = new Map<string, Map<string, EffectiveShortcutBinding>>();
  for (const binding of bindings) {
    const identity = binding.context + ':' + binding.key;
    let group = groups.get(identity);
    if (!group) {
      group = new Map();
      groups.set(identity, group);
    }
    if (!group.has(binding.commandId)) group.set(binding.commandId, binding);
  }
  return [...groups.entries()]
    .filter(([, group]) => group.size > 1)
    .map(([identity, group]) => {
      const separator = identity.indexOf(':');
      return {
        context: identity.slice(0, separator) as ShortcutContext,
        key: identity.slice(separator + 1),
        commandIds: [...group.keys()],
      };
    });
}

/** Resize the catalog to the current platform and apply per-command overrides. */
export function resolveEffectiveShortcuts(
  commands: readonly ShortcutCommand[],
  options: ShortcutCatalogOptions = {},
): EffectiveShortcut[] {
  const platform = options.platform ?? detectShortcutPlatform();
  const overrides = options.overrides ?? {};
  const entries = commands.map(command => {
    const defaultBindings = resolveBindings(command.id, command.bindings ?? [], platform, 'default');
    const overridden = Object.prototype.hasOwnProperty.call(overrides, command.id);
    const bindings = overridden
      ? resolveBindings(command.id, overrides[command.id] ?? [], platform, 'override')
      : defaultBindings;
    return { command, bindings, defaultBindings, overridden, conflicts: [] as ShortcutConflict[] };
  });
  const conflicts = findShortcutConflicts(entries.flatMap(entry => entry.bindings));
  return entries.map(entry => ({
    ...entry,
    conflicts: conflicts.filter(conflict => conflict.commandIds.includes(entry.command.id)),
  }));
}

/** Find every effective binding matched by an event, optionally restricted to one context. */
export function findShortcutMatches(
  commands: readonly ShortcutCommand[],
  event: ShortcutKeyboardEvent,
  options: ShortcutCatalogOptions & { context?: ShortcutContext } = {},
): ShortcutMatch[] {
  const platform = options.platform ?? detectShortcutPlatform();
  const actual = eventToShortcut(event, platform);
  if (!actual) return [];
  return resolveEffectiveShortcuts(commands, { ...options, platform }).flatMap(entry =>
    entry.bindings
      .filter(binding => binding.key === actual && (!options.context || binding.context === options.context))
      .map(binding => ({ command: entry.command, binding })),
  );
}

/** Immutable command registry with lookup, execution, resolution, and event matching. */
export class ShortcutCommandRegistry {
  readonly commands: readonly ShortcutCommand[];
  private readonly byId: Map<string, ShortcutCommand>;

  constructor(commands: readonly ShortcutCommand[]) {
    const byId = new Map<string, ShortcutCommand>();
    for (const command of commands) {
      if (!command.id.trim() || !command.label.trim() || !command.group.trim()) {
        throw new Error('Shortcut commands require a non-empty id, label, and group.');
      }
      if (byId.has(command.id)) throw new Error('Duplicate shortcut command id: ' + command.id);
      byId.set(command.id, command);
    }
    this.byId = byId;
    this.commands = Object.freeze([...commands]);
  }

  get(id: string): ShortcutCommand | undefined {
    return this.byId.get(id);
  }

  list(): readonly ShortcutCommand[] {
    return this.commands;
  }

  resolve(options: ShortcutCatalogOptions = {}): EffectiveShortcut[] {
    return resolveEffectiveShortcuts(this.commands, options);
  }

  match(event: ShortcutKeyboardEvent, options: ShortcutCatalogOptions & { context?: ShortcutContext } = {}): ShortcutMatch[] {
    return findShortcutMatches(this.commands, event, options);
  }

  execute(id: string): boolean {
    const action = this.byId.get(id)?.action;
    if (!action) return false;
    action();
    return true;
  }
}

/** Small framework-agnostic recorder used by future binding editors. */
export class ShortcutRecorder {
  private recording = false;
  private value: string | null = null;

  get active(): boolean {
    return this.recording;
  }

  get shortcut(): string | null {
    return this.value;
  }

  start(): this {
    this.recording = true;
    this.value = null;
    return this;
  }

  record(event: ShortcutKeyboardEvent, platform: ShortcutPlatform): string | null {
    if (!this.recording) return null;
    const shortcut = eventToShortcut(event, platform);
    if (!shortcut) return null;
    this.value = shortcut;
    this.recording = false;
    return shortcut;
  }

  cancel(): void {
    this.recording = false;
    this.value = null;
  }
}

/**
 * Built-in catalog. It mirrors the command ids already used by the app command
 * palette and records only shortcuts that are actually handled by the UI.
 * Commands without a binding remain discoverable and show as "未绑定".
 */
export const SHORTCUT_COMMANDS = [
  {
    id: 'command-palette',
    label: '打开命令中心',
    description: '搜索会话、视图、设置与工作区操作。',
    group: '全局',
    keywords: 'command palette search 命令 搜索',
    bindings: ['mod+k'],
  },
  {
    id: 'shortcut-reference',
    label: '查看快捷键参考',
    description: '浏览当前平台实际生效的组合键。',
    group: '全局',
    keywords: 'shortcut keymap key bindings help 快捷键 帮助',
    bindings: [SHORTCUT_REFERENCE_BINDING],
  },
  {
    id: 'close-overlay',
    label: '关闭对话框或浮层',
    description: '退出当前覆盖层，将焦点交还页面。',
    group: '全局',
    keywords: 'escape close dismiss cancel 关闭 取消',
    when: '对话框或浮层打开时',
    bindings: [{ key: 'escape', context: 'dialog' }],
  },
  {
    id: 'new-chat',
    label: '新建对话',
    description: '开始一个空白会话。',
    group: '全局',
    keywords: 'new chat session 新对话',
  },
  {
    id: 'toggle-sidebar',
    label: '切换左侧会话栏',
    description: '展开或收起左侧悬浮会话栏。',
    group: '全局',
    keywords: 'sidebar zen focus 侧边栏',
  },
  {
    id: 'send-message',
    label: '发送消息',
    description: '提交当前输入；运行中时排入下一轮。',
    group: '对话',
    keywords: 'send submit enter message 发送 提交',
    when: '输入框有内容时',
    bindings: [{ key: 'enter', context: 'composer' }],
  },
  {
    id: 'insert-newline',
    label: '插入换行',
    description: '在消息输入框中另起一行。',
    group: '对话',
    keywords: 'newline line break shift enter 换行',
    bindings: [{ key: 'shift+enter', context: 'composer' }],
  },
  {
    id: 'steer-running-turn',
    label: '转向当前运行',
    description: '在本轮运行中提交补充指令。',
    group: '对话',
    keywords: 'steer interrupt running turn 转向 插话',
    when: '本轮运行中且输入框有内容时',
    bindings: [{ key: 'mod+enter', context: 'composer' }],
  },
  {
    id: 'recall-previous-prompt',
    label: '召回上一条输入',
    description: '把上一次提交的内容放回输入框。',
    group: '对话',
    keywords: 'history previous prompt arrowup 上一条 历史',
    when: '输入框为空且启用 Skills 时',
    bindings: [{ key: 'arrowup', context: 'composer' }],
  },
  {
    id: 'toggle-browser-sidebar',
    label: '切换右侧预览',
    description: '打开端口映射或内置浏览器预览。',
    group: '工作区',
    keywords: 'browser preview port localhost 浏览器 预览 端口',
  },
  {
    id: 'open-workspace-files',
    label: '打开工作区文件',
    description: '浏览、预览、下载或上传工作区文件。',
    group: '工作区',
    keywords: 'files workspace folder download upload 文件',
  },
  {
    id: 'open-workspace-terminal',
    label: '打开工作区终端',
    description: '在工作区中运行 Shell 命令。',
    group: '工作区',
    keywords: 'terminal shell bash console 终端 命令行',
  },
  {
    id: 'refresh-session-history',
    label: '刷新当前会话历史',
    description: '重新同步当前会话的消息与运行记录。',
    group: '工作区',
    keywords: 'refresh reload history 刷新 历史',
    when: '已打开会话时',
  },
  {
    id: 'retry-latest-turn',
    label: '重试上一轮对话',
    description: '基于上一轮输入重新运行。',
    group: '工作区',
    keywords: 'retry regenerate 重试 重新生成',
    when: '上一轮可重试时',
  },
  {
    id: 'rewind-latest-turn',
    label: '回滚上一轮对话',
    description: '撤销上一轮对话与相关变更。',
    group: '工作区',
    keywords: 'rewind undo 回滚 撤销',
    when: '上一轮可回滚时',
  },
  {
    id: 'toggle-inspector',
    label: '切换运行详情',
    description: '查看运行的变更、轨迹与预算。',
    group: '工作区',
    keywords: 'inspector diff trace budget 运行详情',
    when: '当前会话有运行记录时',
  },
  {
    id: 'terminal-paste',
    label: '粘贴到终端',
    description: '将剪贴板内容粘贴到终端输入。',
    group: '终端',
    keywords: 'paste clipboard terminal 粘贴 剪贴板',
    bindings: [{ key: 'mod+v', context: 'terminal' }],
  },
  {
    id: 'terminal-copy-selection',
    label: '复制终端选区',
    description: '复制终端中选中的文字。',
    group: '终端',
    keywords: 'copy selection clipboard terminal 复制 选区',
    when: '终端中存在文字选区时',
    bindings: [{ key: 'mod+c', context: 'terminal' }],
  },
  {
    id: 'nav-settings',
    label: '模型服务',
    description: '管理自定义服务、模型与模型角色。',
    group: '设置',
    keywords: 'settings providers models api 模型服务',
  },
  {
    id: 'nav-usage',
    label: '模型用量',
    description: '查看 Token、缓存、成本与延迟统计。',
    group: '设置',
    keywords: 'usage tokens heatmap cache cost 用量 统计',
  },
  {
    id: 'nav-memory',
    label: '记忆中心',
    description: '管理项目、全局与偏好记忆。',
    group: '设置',
    keywords: 'memory center preference 记忆 偏好',
  },
  {
    id: 'nav-skills',
    label: 'Skills 技能',
    description: '管理技能与 ClawHub 扩展。',
    group: '设置',
    keywords: 'skills clawhub extension 技能',
  },
  {
    id: 'nav-mcp',
    label: 'MCP 服务',
    description: '管理 MCP 服务连接器。',
    group: '设置',
    keywords: 'mcp server connector 连接器',
  },
  {
    id: 'nav-tasks',
    label: '任务中心',
    description: '管理定时任务与运行收件箱。',
    group: '设置',
    keywords: 'tasks schedules cron inbox 任务 定时',
  },
  {
    id: 'nav-obs',
    label: '观测与 Doctor',
    description: '查看指标、诊断与健康检查。',
    group: '设置',
    keywords: 'observability doctor health stats 观测 体检',
  },
] as const satisfies readonly ShortcutCommand[];

export const shortcutCommandRegistry = new ShortcutCommandRegistry(SHORTCUT_COMMANDS);
