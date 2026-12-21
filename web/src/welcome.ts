import type { SessionView } from './api';
import type { IconName } from './Icon';

export interface WelcomeSuggestion {
  label: string;
  icon: IconName;
  // Fills the composer; a suggestion with a session opens it instead.
  prompt: string;
  sessionId?: string;
}

const generic: WelcomeSuggestion[] = [
  { label: '了解助手能力', icon: 'spark', prompt: '介绍一下你能做什么' },
  { label: '创建工作区文件', icon: 'folder-edit', prompt: '在工作区写一个 hello.txt，然后列出文件' },
  { label: '规划一次部署', icon: 'question', prompt: '部署前先问我要用哪个区域' },
  { label: '委派文件检查', icon: 'branch', prompt: '派一个子任务检查工作区里的文件' },
];

const short = (text: string, max: number) => (text.length > max ? `${text.slice(0, max - 1)}…` : text);

// The welcome page for the workspace a new conversation would start in:
// its unfinished conversations first, then tasks that read that workspace.
export function welcomeContent(workspace: string | undefined, sessions: SessionView[], label: (session: SessionView) => string): { title: string; suggestions: WelcomeSuggestion[] } {
  const path = workspace?.trim().replace(/[\\/]+$/, '');
  const name = path?.split(/[\\/]/).pop();
  if (!path || !name) return { title: '今天想构建什么？', suggestions: generic };
  const resumable = sessions
    .filter(session => (session.project_workspace || session.workspace) === workspace && !session.archived_at && session.run_count > 0)
    .sort((a, b) => (b.latest_run_at || b.updated_at).localeCompare(a.latest_run_at || a.updated_at))
    .slice(0, 2)
    .map((session): WelcomeSuggestion => ({ label: `继续：${short(label(session), 18)}`, icon: 'arrow-right', prompt: '', sessionId: session.id }));
  const tasks: WelcomeSuggestion[] = [
    { label: '查看最近改动', icon: 'branch', prompt: '查看这个工作区的 git 状态和最近 5 次提交，总结最近在改什么、有哪些未提交的改动' },
    { label: '梳理项目结构', icon: 'folder', prompt: `梳理 ${name} 的目录结构、技术栈和入口，说明如何运行与测试` },
    { label: '找出未完成事项', icon: 'plan', prompt: '在这个工作区里查找 TODO、FIXME 和未完成的计划或路线图条目，按优先级列出' },
    { label: '规划下一步', icon: 'question', prompt: '先了解这个工作区，再问我接下来想做什么，然后给出实施计划' },
  ];
  return { title: `想在 ${short(name, 24)} 里做什么？`, suggestions: [...resumable, ...tasks].slice(0, 4) };
}
