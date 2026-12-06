import { useEffect, useState } from 'react';
import { api } from './api';
import type { HarnessEvent, TraceView } from './api';
import { Skeleton } from './components/ui/skeleton';
import { actionLabels, callSummary, errorText, shortId, statusName, statusTone } from './format';
import { Icon } from './Icon';

export function TracePanel({ runId, version }: { runId: string; version: number }) {
  const [trace, setTrace] = useState<TraceView>();
  const [failed, setFailed] = useState<{ version: number; retry: number; message: string }>();
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    api.getTrace(runId, controller.signal).then(data => {
      if (data?.run?.id !== runId) throw new Error('运行轨迹不匹配');
      if (!controller.signal.aborted) setTrace(data);
    }).catch(reason => {
      if (!controller.signal.aborted) setFailed({ version, retry, message: errorText(reason) });
    });
    return () => controller.abort();
  }, [runId, version, retry]);
  const failure = failed?.version === version && failed?.retry === retry && <div className="audit-notice" role="alert">轨迹加载失败：{failed.message} {trace && '以下是上次读取的步骤。'}
    <button type="button" className="ghost-button" onClick={() => setRetry(value => value + 1)}>重试读取步骤</button></div>;
  if (!trace) return failure || <div className="space-y-2 py-2" role="status">
    <span className="sr-only">正在加载执行步骤…</span>
    <Skeleton className="h-7 w-full rounded-md" />
    <Skeleton className="h-7 w-4/5 rounded-md" />
    <Skeleton className="h-7 w-3/5 rounded-md" />
  </div>;
  const steps = trace.run.steps || [];
  const children = trace.run.children || [];
  if (!steps.length && !children.length && !trace.run.plan_mode && !trace.run.plan_source_run_id) return failure || <p className="panel-empty">还没有执行步骤。</p>;
  return (
    <>{failure}
      {trace.run.plan_mode && <p className="process-note">只读计划</p>}
      {trace.run.plan_source_run_id && <p className="process-note">实施已确认的计划 · <code>{shortId(trace.run.plan_source_run_id)}</code></p>}
      <ol className="trace">
      {steps.map((step, index) => {
        const action = step.action?.trim() || (step.batches || []).find((batch) => batch.action?.trim())?.action || '';
        return (
          <li key={step.id}>
            <div className="trace-title"><span className="trace-index">{index + 1}</span><strong>{actionLabels[action] || action || ((step.batches || []).length ? '工具调用' : '模型回复')}</strong></div>
            {(step.batches || []).flatMap((batch) => (batch.calls || []).map((call) => (
              <div className="trace-call" key={call.id}><span className="trace-call-summary" title={call.name}>{callSummary(call.name, call.arguments)}</span><span className={`chip tone-${statusTone(call.status)}`}>{statusName(call.status)}</span></div>
            )))}
          </li>
        );
      })}
      {children.map((child) => (
        <li key={child.id}>
          <div className="trace-title"><span className="trace-index"><Icon name="branch" /></span><strong>子任务</strong><code>{shortId(child.id)}</code><span className={`chip tone-${statusTone(child.status)}`}>{statusName(child.status)}</span></div>
        </li>
      ))}
    </ol></>
  );
}

function prettyData(data: string) {
  try {
    return JSON.stringify(JSON.parse(data), null, 2);
  } catch {
    return data || '—';
  }
}

export function EventPanel({ events }: { events: HarnessEvent[] }) {
  if (!events.length) return null;
  return (
    <ol className="events">
      {events.map((event) => (
        <li key={event.seq}>
          <details>
            <summary><span className="event-seq">#{event.seq}</span><strong>{event.type}</strong></summary>
            <pre>{prettyData(event.data)}</pre>
          </details>
        </li>
      ))}
    </ol>
  );
}
