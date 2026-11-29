import { useState } from 'react';
import { SegmentedControl } from '../components/ui/segmented-control';
import { GitHubTasks } from './GitHubTasks';
import { Schedules } from './Schedules';

export function Tasks() {
  const [tab, setTab] = useState<'schedules' | 'github'>('schedules');
  return <div className="page-scroll"><div className="page-inner task-page">
    <SegmentedControl label="任务类型" value={tab} onChange={setTab} options={[{ value: 'schedules', label: '周期任务' }, { value: 'github', label: 'GitHub 工作请求' }]} />
    {tab === 'schedules' ? <Schedules /> : <GitHubTasks />}
  </div></div>;
}
