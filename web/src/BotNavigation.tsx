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

type TopicProps = {
  sessions: SessionView[];
  activeId: string;
  label: (session: SessionView) => string;
  open: (id: string) => void;
  create: () => void;
  busy: boolean;
};

function TopicRows({ sessions, activeId, label, open }: TopicProps) {
  return sessions.filter(item => item.bot).map(item => {
    const title = (item.archived_at ? '已归档 · ' : '') + maskUserText(label(item));
    const selected = activeId === item.id;
    return <button type="button" className="row topic-row" key={item.id} aria-current={selected ? 'page' : undefined}
      title={title} onClick={() => open(item.id)}>
      <span className="label">{title}</span>
      {selected && <Icon name="check" size={15} />}
    </button>;
  });
}

export function TopicSidebar({ back, ...props }: TopicProps & { back: () => void }) {
  return <>
    <div className="side-ctl">
      <button type="button" className="row nav-item" onClick={back}>
        <Icon name="left" size={16} />返回开发工作台
      </button>
      <button type="button" className="row new" disabled={props.busy} onClick={props.create}>
        <Icon name="compose" size={16} />新建话题
      </button>
      <div className="workspace-heading"><span>助手话题</span></div>
    </div>
    <nav className="side-scroll" aria-label="助手话题">
      <TopicRows {...props} />
    </nav>
  </>;
}

export function TopicMenu(props: TopicProps) {
  const [visible, setVisible] = useState(false);
  return <Popover open={visible} onOpenChange={setVisible}>
    <PopoverTrigger asChild>
      <Button variant="ghost" size="icon" title="助手话题" aria-label="助手话题"><Icon name="chat" /></Button>
    </PopoverTrigger>
    <PopoverContent aria-label="助手话题" align="end" className="max-h-80 overflow-y-auto">
      <button type="button" className="row" disabled={props.busy} onClick={() => { setVisible(false); props.create(); }}>
        <Icon name="compose" />新建话题
      </button>
      <TopicRows {...props} open={id => { setVisible(false); props.open(id); }} />
    </PopoverContent>
  </Popover>;
}
