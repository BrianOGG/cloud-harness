import { useEffect, useState } from 'react';
import { errorText } from './format';
import { fetchWithToken } from './api';
import { Icon } from './Icon';
import { toolImagePath, type ToolImageArtifact } from './toolImageArtifacts';

export function ToolImage({ runId, artifact, toolName }: { runId: string; artifact: ToolImageArtifact; toolName: string }) {
  const [url, setUrl] = useState('');
  const [error, setError] = useState('');
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    let active = true;
    let objectUrl = '';
    fetchWithToken(toolImagePath(runId, artifact.id)).then(async (response) => {
      if (!response.ok) throw new Error(response.status === 401 ? '需要有效的 HTTP token' : `${response.status} ${response.statusText || '请求失败'}`);
      return response.blob();
    }).then((blob) => {
      const next = URL.createObjectURL(blob);
      if (!active) {
        URL.revokeObjectURL(next);
        return;
      }
      objectUrl = next;
      setUrl(next);
    }).catch((reason: unknown) => {
      if (active) setError(errorText(reason));
    });
    return () => {
      active = false;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [runId, artifact.id]);
  useEffect(() => {
    if (!expanded) return;
    const close = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setExpanded(false);
    };
    document.addEventListener('keydown', close);
    return () => document.removeEventListener('keydown', close);
  }, [expanded]);
  if (error) return <p className="tool-image-error" role="alert">截图不可用：{error}</p>;
  const label = (toolName || '工具') + '截图';
  const size = artifact.width && artifact.height ? `${artifact.width} × ${artifact.height}` : '';
  return <div className="tool-image" data-artifact-id={artifact.id}>
    <button type="button" className="tool-image-thumb" aria-label={'放大' + label} disabled={!url} onClick={() => setExpanded(true)}>
      {url ? <img src={url} alt={label} /> : <span className="tool-image-loading"><Icon name="loading" size={14} />正在加载截图…</span>}
    </button>
    {size && <span className="tool-image-meta">{size}</span>}
    {expanded && url && <div className="tool-image-overlay" onClick={() => setExpanded(false)}>
      <div className="tool-image-dialog" role="dialog" aria-modal="true" aria-label={label} onClick={(event) => event.stopPropagation()}>
        <div className="tool-image-dialog-head"><strong>{label}</strong><button type="button" className="icon-button" aria-label="关闭截图" onClick={() => setExpanded(false)}><Icon name="close" /></button></div>
        <img className="tool-image-full" src={url} alt={label} />
      </div>
    </div>}
  </div>;
}
