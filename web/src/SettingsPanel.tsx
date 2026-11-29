import { Activity, useState, type ReactNode } from 'react';

// Open sections on demand. Activity retains drafts and disconnects effects
// when the user moves to another segment.
export function SettingsPanel({ active, children }: { active: boolean; children: ReactNode }) {
  const [visited, setVisited] = useState(active);
  if (active && !visited) setVisited(true);
  if (!active && !visited) return null;
  return <Activity mode={active ? 'visible' : 'hidden'}>{children}</Activity>;
}
