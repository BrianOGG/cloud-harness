import { useEffect, useState } from 'react';
import { Icon } from './Icon';

type Appearance = 'system' | 'light' | 'dark';
const storageKey = 'cloud-harness.web-theme';

declare global {
  interface Window {
    readonly __cloudHarnessTheme?: Appearance;
    readonly webkit?: { messageHandlers?: {
      workspaceTheme?: { postMessage: (value: Appearance) => void };
      workspaceBrowser?: { postMessage: (value: 'open') => void };
    } };
  }
}

export function useWorkspaceAppearance() {
  const [choice, setChoice] = useState<Appearance>(() => {
    const saved = window.__cloudHarnessTheme ?? localStorage.getItem(storageKey);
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
    localStorage.setItem(storageKey, choice);
    window.webkit?.messageHandlers?.workspaceTheme?.postMessage(choice);
  }, [choice]);
  return <label className="icon-button theme-toggle" title="外观">
    <Icon name={resolved === 'dark' ? 'moon' : 'sun'} />
    <select aria-label="外观" value={choice} onChange={event => setChoice(event.target.value as Appearance)}>
      <option value="system">跟随系统</option>
      <option value="light">浅色</option>
      <option value="dark">深色</option>
    </select>
  </label>;
}
