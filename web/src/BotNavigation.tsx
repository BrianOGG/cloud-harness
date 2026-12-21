import { useState } from 'react';
import type { SessionView } from './api';
import { Icon } from './Icon';
import { Select } from './components/ui/select';
import { Button } from './components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { maskUserText } from './secretFormats';
import { navigateHost, type Hosts } from './useHosts';

export function HostPicker({ state, settings }: { state: Hosts; settings: () => void }) {
  return <Select compact value={window.location.origin} title="切换开发主机" ariaLabel="开发主机"
    options={[...state.hosts.map(host => ({ value: host.url, label: host.name, title: host.url })),
      { value: 'manage', label: '管理主机与助手…' }]}
    onChange={value => {
      const target = state.hosts.find(host => host.url === value);
      if (target) {
        const paired = state.config?.peers.some(peer => peer.id === target.id);
        const main = state.main?.id;
        const knownMain = main === state.config?.id || state.config?.peers.some(peer => peer.id === main);
        navigateHost(target, false, paired && knownMain ? main : undefined);
      }
      else settings();
    }} />;
}

export function TopicMenu({ sessions, label, open, create, busy }: {
  sessions: SessionView[]; label: (session: SessionView) => string; open: (id: string) => void;
  create: () => void; busy: boolean;
}) {
  const [visible, setVisible] = useState(false);
  return <Popover open={visible} onOpenChange={setVisible}>
    <PopoverTrigger asChild>
      <Button variant="ghost" size="icon" title="助手话题" aria-label="助手话题"><Icon name="chat" /></Button>
    </PopoverTrigger>
    <PopoverContent aria-label="助手话题" align="end" className="max-h-80 overflow-y-auto">
      <button type="button" className="row" disabled={busy} onClick={() => { setVisible(false); create(); }}>
        <Icon name="compose" />新建话题
      </button>
      {sessions.filter(item => item.bot).map(item => {
        const title = (item.archived_at ? '已归档 · ' : '') + maskUserText(label(item));
        return <button type="button" className="row" key={item.id} onClick={() => { setVisible(false); open(item.id); }}>
          <span className="truncate" title={title}>{title}</span>
        </button>;
      })}
    </PopoverContent>
  </Popover>;
}
