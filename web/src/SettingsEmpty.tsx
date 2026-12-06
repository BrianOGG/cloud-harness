import type { ReactNode } from 'react';
import { Icon, type IconName } from './Icon';

// compact is a one-line notice for pages whose empty state sits above more content.
export function SettingsEmpty({ icon, title, description, children, compact }: {
  icon: IconName;
  title: string;
  description: string;
  children: ReactNode;
  compact?: boolean;
}) {
  return <div className={compact ? 'page-empty page-empty-compact' : 'page-empty'}>
    <span className="empty-symbol"><Icon name={icon} size={compact ? 16 : 22} /></span>
    <div className="page-empty-copy">
      <h3>{title}</h3>
      <p>{description}</p>
    </div>
    <div className="settings-actions">{children}</div>
  </div>;
}
