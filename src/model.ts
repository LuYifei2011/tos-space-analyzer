export interface MapNode {
  id: number
  name: string
  path: string
  dir: boolean
  size: number
  count: number
  kind: string
  parent: number
  children?: MapNode[]
  more?: boolean
  focus?: boolean
  modified?: number
  group?: number
}
export interface Filter {
  folder?: string
  name?: string
  kind?: string
  ext?: string
  min?: number
  max?: number
  before?: number
  after?: number
}
export const kinds: Record<string, [string, string, string]> = {
  video: ['视频', 'Video', '#4277ed'],
  photo: ['图像', 'Images', '#15ad9c'],
  audio: ['音频', 'Audio', '#a276e6'],
  archive: ['压缩包', 'Archives', '#ee9a39'],
  document: ['文档', 'Documents', '#ec6685'],
  disk: ['磁盘映像', 'Disk images', '#5961bf'],
  code: ['代码', 'Code', '#62a544'],
  other: ['其他', 'Other', '#8999b3'],
}
export function color(kind: string): string {
  return (kinds[kind] || kinds.other)[2]
}
export function formatSize(bytes: number): string {
  const unit = Math.max(0, Math.min(5, Math.floor(Math.log10(bytes || 1) / 3)))
  return Number((bytes / 1000 ** unit).toFixed(unit ? 2 : 0)) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB', 'PB'][unit]
}
export interface Bucket {
  key: string
  size: number
  count: number
}
export interface Progress {
  id: string
  phase: string
  files: number
  dirs: number
  total: number
  scanned: number
  errors: number
  skipped: string[]
  groups: number
  redundant: number
  compared: number
  candidates: number
  elapsed: number
  current: string
  reason: string
}
export interface View {
  status: Progress
  trail: MapNode[]
  tree: MapNode[]
  nodes: MapNode[]
  rows: MapNode[]
  total: number
  count: number
  rowCount: number
  offset: number
  focus?: MapNode
  stats: Record<string, Bucket[]>
  treeCount: number
}
