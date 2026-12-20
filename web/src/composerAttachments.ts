import { req } from './api';

export interface DraftContext {
  files: string[];
  images: File[];
  plan: boolean;
}
export const emptyContext: DraftContext = { files: [], images: [], plan: false };
export const hasReferences = (context: DraftContext) => context.files.length > 0 || context.images.length > 0;

export async function findProjectFiles(query: string, signal: AbortSignal, session?: string, draftWorkspace?: string) {
  const params = new URLSearchParams({ q: query });
  if (session) params.set('session_id', session);
  else if (draftWorkspace) params.set('workspace', draftWorkspace);
  return req<{ files: string[]; truncated: boolean }>(`/v1/project-files?${params}`, { signal });
}

const imageTypes = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
export const imageAccept = imageTypes.join(',');
export function checkImages(images: File[]): string {
  if (images.length > 10) return '每轮最多可附加 10 张图片';
  if (images.some(file => !imageTypes.includes(file.type))) return '请选择 PNG、JPEG、WebP 或 GIF 图片';
  if (images.some(file => !file.size || file.size > 10 * 1024 * 1024)) return '图片不能为空，单张最多 10 MiB';
  return images.reduce((sum, file) => sum + file.size, 0) > 20 * 1024 * 1024 ? '本轮图片合计最多 20 MiB' : '';
}

function encodeChunk(chunk: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(',')[1]);
    reader.onerror = () => reject(new Error('图片读取失败，请重新选择'));
    reader.readAsDataURL(chunk);
  });
}

export async function withUploadedImages<T>(session: string, images: File[], submit: (ids: string[]) => Promise<T>): Promise<T> {
  const base = `/v1/sessions/${encodeURIComponent(session)}/images`;
  const ids: string[] = [];
  try {
    for (const file of images) {
      let id: string | undefined;
      // The server's JSON limit also applies to base64 and the envelope.
      for (let offset = 0; offset < file.size; offset += 512 * 1024) {
        const data = await encodeChunk(file.slice(offset, offset + 512 * 1024));
        const chunk = await req<{ id: string }>(base, { method: 'POST', body: JSON.stringify({ id, size: file.size, offset, data }) });
        if (!id) ids.push(chunk.id);
        id = chunk.id;
      }
    }
    return await submit(ids);
  } catch (error) {
    await Promise.allSettled(ids.map(id => req(`${base}/${encodeURIComponent(id)}`, { method: 'DELETE' })));
    throw error;
  }
}
