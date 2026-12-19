import { getStored, persist } from './storage';
import { useEffect, useState } from 'react';
import { Icon } from './Icon';
import { Select } from './components/ui/select';

type Appearance = 'system' | 'light' | 'dark';
const storageKey = 'cloud-harness.web-theme';

declare global {
  interface Window {
    readonly __cloudHarnessTheme?: Appearance;
    readonly webkit?: { messageHandlers?: {
      workspaceTheme?: { postMessage: (value: Appearance) => void };
      workspaceBrowser?: { postMessage: (value: 'open') => void }; workspaceExecutable?: { postMessage: (current: string) => Promise<string | null> };
    } };
  }
}

export function useWorkspaceAppearance() {
  const [choice, setChoice] = useState<Appearance>(() => {
    const saved = window.__cloudHarnessTheme ?? getStored(storageKey);
    return saved === 'dark' || saved === 'light' ? saved : 'system';
  });
  const [darkSystem, setDarkSystem] = useState(() => window.matchMedia('(prefers-color-scheme: dark)').matches);
  const resolved = choice === 'system' ? (darkSystem ? 'dark' : 'light') : choice;
  useEffect(() => {
    const query = window.matchMedia('(prefers-color-scheme: dark)');
    const update = () => setDarkSystem(query.matches);
    update();
    query.addEventListener('change', update);
    return () => query.removeEventListener('change', update);
  }, []);
  useEffect(() => {
    document.documentElement.dataset.theme = resolved;
  }, [resolved]);
  useEffect(() => {
    persist(storageKey, choice);
    window.webkit?.messageHandlers?.workspaceTheme?.postMessage(choice);
  }, [choice]);
  const labels: Record<Appearance, string> = { system: '跟随系统', light: '浅色', dark: '深色' };
  return <Select ariaLabel={`外观：${labels[choice]}`} menuLabel="外观" title="外观" value={choice} compact hideChevron side="top"
    triggerClassName="icon-button theme-toggle" triggerContent={<Icon name={resolved === 'dark' ? 'moon' : 'sun'} />}
    options={[
      { value: 'system', label: '跟随系统' },
      { value: 'light', label: '浅色' },
      { value: 'dark', label: '深色' },
    ]}
    onChange={value => setChoice(value as Appearance)} />;
}
