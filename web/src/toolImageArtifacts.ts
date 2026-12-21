export interface ToolImageArtifact {
  id: string;
  sha256?: string;
  media_type?: string;
  width?: number;
  height?: number;
  size_bytes?: number;
}

export function toolImageArtifacts(data: unknown): ToolImageArtifact[] {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return [];
  const value = (data as { image_artifacts?: unknown }).image_artifacts;
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is ToolImageArtifact => (
    Boolean(item && typeof item === 'object' && !Array.isArray(item)
      && typeof (item as { id?: unknown }).id === 'string' && (item as { id: string }).id)
  ));
}

export function toolImagePath(runId: string, artifactId: string): string {
  return `/v1/runs/${encodeURIComponent(runId)}/tool-images/${encodeURIComponent(artifactId)}`;
}
