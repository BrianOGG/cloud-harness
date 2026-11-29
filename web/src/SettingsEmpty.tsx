import type { ReactNode } from 'react';
import { Icon, type IconName } from './Icon';

export function SettingsEmpty({ icon, title, description, children }: {
  icon: IconName;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return <div className="page-empty">
    <span className="empty-symbol"><Icon name={icon} size={22} /></span>
    <h3>{title}</h3>
    <p>{description}</p>
    <div className="settings-actions">{children}</div>
  </div>;
}
