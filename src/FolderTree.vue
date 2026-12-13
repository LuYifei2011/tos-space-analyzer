<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Folder,
  FolderOpen,
  HardDrive,
  PanelLeft,
  RefreshCw,
} from '@lucide/vue'
import { core } from './app.ts'
import { formatSize, type Filter, type MapNode, type View } from './model.ts'

const props = defineProps<{ data: View; en: boolean; dir: number; filter: Filter; exclude?: number[] }>()
const emit = defineEmits<{ navigate: [id: number]; collapse: [] }>()
const t = (zh: string, en: string) => (props.en ? en : zh)
interface Branch {
  id: number
  offset: number
  count: number
  rows: MapNode[]
}
interface Row {
  node: MapNode
  depth: number
  pager?: Branch
}
const page = 40,
  maxOpen = 20,
  rowHeight = 32
const open = ref(new Map<number, number>())
const pages = shallowRef(new Map<number, Branch>())
const pane = ref<HTMLElement>()
const failed = ref(false),
  loading = ref(false)
const filterKey = computed(() => JSON.stringify([props.filter, props.exclude]))
const viewDir = computed(() => props.data.trail.at(-1)?.id ?? 0)
const root = computed<MapNode>(() => ({
  id: 0,
  parent: 0,
  dir: true,
  name: t('全部目录', 'All folders'),
  path: '',
  count: props.data.status.files,
  size: props.data.status.total,
  kind: 'other',
}))

// A chart click can select a file several levels below the open directory.
// Pin its ancestors even if their ranks are outside the displayed page.
const chain = computed(() => {
  const path = [...props.data.trail]
  let nodes = props.data.nodes
  while (nodes?.length) {
    const parent = nodes.find((n) => n.dir && n.focus)
    if (!parent) break
    path.push(parent)
    nodes = parent.children ?? []
  }
  // Very deep paths keep the nearest ancestors. The full trail stays in the toolbar.
  return path.slice(1 - maxOpen)
})
const current = computed(() => chain.value.at(-1)?.id ?? viewDir.value)
const ancestors = computed(() => new Set(chain.value.map((n) => n.parent)))
function leaf(id: number) {
  return !ancestors.value.has(id) && pages.value.get(id)?.count === 0
}
const rows = computed(() => {
  const output: Row[] = []
  const seen = new Set<number>()
  const pinned = new Map(chain.value.map((n, i) => [chain.value[i - 1]?.id ?? 0, n]))
  function visit(node: MapNode, depth: number) {
    if (seen.has(node.id)) return
    seen.add(node.id)
    output.push({ node, depth })
    if (!open.value.has(node.id)) return
    const data = pages.value.get(node.id)
    const pin = pinned.get(node.id)
    if (pin && !data?.rows.some((n) => n.id === pin.id)) visit(pin, depth + 1)
    for (const child of data?.rows ?? []) visit(child, depth + 1)
    if (data && data.count > page) output.push({ node, depth, pager: data })
  }
  visit(root.value, 0)
  return output
})

// Keep the DOM proportional to the visible pane even for 20 populated branches.
const top = ref(0),
  visible = ref(30)
const first = computed(() =>
  Math.max(0, Math.min(rows.value.length - visible.value, Math.floor(top.value / rowHeight) - 8)),
)
const windowRows = computed(() => rows.value.slice(first.value, first.value + visible.value))
let observer: ResizeObserver
function track() {
  top.value = pane.value?.scrollTop ?? 0
}
function reveal(id: number, focus = false) {
  const index = rows.value.findIndex((r) => r.node.id === id)
  const box = pane.value
  if (index < 0 || !box) return
  const y = index * rowHeight
  if (y < box.scrollTop || y + rowHeight > box.scrollTop + box.clientHeight) {
    box.scrollTop = Math.max(0, y - Math.floor(box.clientHeight / 3))
    track()
  }
  if (focus)
    void nextTick(() =>
      box.querySelector<HTMLButtonElement>('[data-folder="' + id + '"]')?.focus({ preventScroll: true }),
    )
}
onMounted(() => {
  observer = new ResizeObserver(([e]) => {
    visible.value = Math.ceil(e.contentRect.height / rowHeight) + 16
  })
  observer.observe(pane.value!)
  reveal(current.value)
})
let request: AbortController | undefined
function invalidate() {
  request?.abort()
  loading.value = false
}
onBeforeUnmount(() => {
  invalidate()
  observer.disconnect()
})
watch([() => props.dir, filterKey], invalidate, { flush: 'sync' })

function expand(id: number, offset = 0) {
  if (!open.value.has(id) && open.value.size >= maxOpen) {
    const parents = new Set(rows.value.filter((r) => open.value.has(r.node.id)).map((r) => r.node.parent))
    const leaf = Array.from(open.value.keys()).find((k) => k !== 0 && !parents.has(k) && k !== current.value)
    if (leaf === undefined) return false
    open.value.delete(leaf)
  }
  open.value.set(id, offset)
  return true
}

async function load(refresh = false, locate = false) {
  invalidate()
  if (viewDir.value !== props.dir) return
  failed.value = false
  const saved = new Map<number, Branch>()
  const branches: { id: number; offset: number }[] = []
  const { tree, treeCount, status } = props.data
  for (const [id, offset] of open.value) {
    // The initial view contains up to 80 children. No extra round-trip is
    // needed for its first two pages.
    if (id === props.dir && (offset < tree.length || !treeCount)) {
      saved.set(id, { id, offset, count: treeCount, rows: tree.slice(offset, offset + page) })
      continue
    }
    const previous = pages.value.get(id)
    if (previous?.offset === offset) saved.set(id, previous)
    if (refresh || !saved.has(id)) branches.push({ id, offset })
  }
  pages.value = saved
  if (locate) void nextTick(() => reveal(current.value))
  if (!branches.length) return
  const controller = (request = new AbortController())
  loading.value = true
  try {
    const reply = await core.api.request<{ branches: Branch[] }>('/tree', {
      body: { id: status.id, query: { dir: props.dir, filter: props.filter, exclude: props.exclude, branches } },
      signal: controller.signal,
      timeoutMs: 60000,
    })
    if (controller.signal.aborted) return
    const next = new Map(saved)
    for (const b of reply.branches) {
      if (open.value.has(b.id)) {
        open.value.set(b.id, b.offset)
        next.set(b.id, b)
      }
    }
    pages.value = next
    if (locate) await nextTick(() => reveal(current.value))
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

let appliedFilter = ''
watch(
  () => props.data,
  (data, old) => {
    if (props.dir !== viewDir.value) return
    const reset = data.status.id !== old?.status.id || appliedFilter !== filterKey.value
    const onlyRoot = !current.value && data.treeCount === 1 && data.tree.length > 0 && (reset || !old?.treeCount)
    const locate =
      reset || onlyRoot || viewDir.value !== (old?.trail.at(-1)?.id ?? 0) || data.focus?.id !== old?.focus?.id
    const scanChanged = data.status.files !== old?.status.files || data.status.dirs !== old?.status.dirs
    if (reset) {
      open.value.clear()
      pages.value = new Map()
      appliedFilter = filterKey.value
    }
    if (locate) {
      const path = [0, ...chain.value.map((n) => n.id)]
      if (onlyRoot) path.push(data.tree[0].id)
      // Keep independently expanded sibling folders unless space is needed
      // for the selected path.
      const next = new Map(path.map((id) => [id, open.value.get(id) ?? 0]))
      for (const [id, offset] of open.value) if (next.size < maxOpen) next.set(id, offset)
      open.value = next
    }
    if (locate || scanChanged) void load(scanChanged, locate)
  },
  { immediate: true },
)

function toggle(id: number) {
  if (open.value.has(id)) {
    const before = rows.value
    const i = before.findIndex((row) => row.node.id === id)
    for (let j = i + 1; i >= 0 && j < before.length && before[j].depth > before[i].depth; j++) {
      open.value.delete(before[j].node.id)
    }
    open.value.delete(id)
  } else if (!expand(id)) {
    emit('navigate', id)
    return
  }
  void load()
}
async function changePage(id: number, offset: number) {
  open.value.set(id, offset)
  await load()
  await nextTick()
  reveal(id, true)
}
function key(event: KeyboardEvent, n: MapNode) {
  if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const list = rows.value.filter((r) => !r.pager)
  const i = list.findIndex((r) => r.node.id === n.id)
  if (event.key === 'ArrowLeft') {
    if (open.value.has(n.id) && !leaf(n.id)) toggle(n.id)
    else reveal(n.parent, true)
  } else if (event.key === 'ArrowRight') {
    if (!open.value.has(n.id)) toggle(n.id)
    else if (list[i + 1]?.depth > list[i].depth) reveal(list[i + 1].node.id, true)
  } else {
    const pos =
      event.key === 'Home' ? 0 : event.key === 'End' ? list.length - 1 : i + (event.key === 'ArrowUp' ? -1 : 1)
    if (list[pos]) reveal(list[pos].node.id, true)
  }
}
</script>

<template>
  <section class="tree">
    <div class="side-title">
      <b>{{ t('目录树', 'Folders') }}</b>
      <button v-if="failed" class="link" @click="load(true)"><RefreshCw :size="13" />{{ t('重试', 'Retry') }}</button>
      <small v-else-if="loading">{{ t('读取中…', 'Loading…') }}</small>
      <button class="icon" :aria-label="t('收起侧栏', 'Hide sidebar')" @click="emit('collapse')">
        <PanelLeft />
      </button>
    </div>
    <div ref="pane" class="scroll" :aria-busy="loading" @scroll="track">
      <div :style="{ height: rows.length * rowHeight + 'px' }">
        <div :style="{ transform: 'translateY(' + first * rowHeight + 'px)' }">
          <template v-for="{ node: n, depth, pager } in windowRows" :key="(pager ? 'p' : 'd') + n.id">
            <div v-if="pager" class="pager">
              <button
                class="icon"
                :disabled="!pager.offset"
                :aria-label="t('上一页', 'Previous page')"
                @click="changePage(n.id, pager.offset - page)"
              >
                <ChevronLeft />
              </button>
              {{ pager.offset + 1 }}–{{ pager.offset + pager.rows.length }} / {{ pager.count }}
              <button
                class="icon"
                :disabled="pager.offset + page >= pager.count"
                :aria-label="t('下一页', 'Next page')"
                @click="changePage(n.id, pager.offset + page)"
              >
                <ChevronRight />
              </button>
            </div>
            <div
              v-else
              class="folder-row"
              :class="{ chosen: current === n.id }"
              :style="{ paddingLeft: Math.min(depth, 5) * 10 + 'px' }"
            >
              <span v-if="leaf(n.id)" class="toggle" aria-hidden="true" />
              <button
                v-else
                class="toggle"
                :aria-expanded="open.has(n.id)"
                :aria-label="(open.has(n.id) ? t('折叠 ', 'Collapse ') : t('展开 ', 'Expand ')) + n.name"
                @click="toggle(n.id)"
              >
                <component :is="open.has(n.id) ? ChevronDown : ChevronRight" :size="13" />
              </button>
              <button
                class="branch"
                :data-folder="n.id"
                :aria-current="current === n.id ? 'location' : undefined"
                :title="n.path || n.name"
                @click="emit('navigate', n.id)"
                @keydown="key($event, n)"
              >
                <component :is="!n.id ? HardDrive : open.has(n.id) && !leaf(n.id) ? FolderOpen : Folder" />
                <span class="cut">{{ n.name }}</span>
                <small v-if="n.id">{{ formatSize(n.size) }}</small>
              </button>
            </div>
          </template>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.scroll {
  overflow-anchor: none;
}
.side-title small,
.side-title .link {
  margin-left: auto;
  margin-right: 5px;
}
.folder-row,
.pager {
  display: flex;
  align-items: center;
  height: 32px;
  border-radius: 5px;
}
.folder-row:hover {
  background: var(--hover);
}
.folder-row.chosen {
  background: var(--selected);
  color: var(--accent);
  font-weight: 550;
}
.branch {
  min-width: 0;
  flex: 1;
  padding-left: 1px;
}
.branch:hover:not(:disabled) {
  background: transparent;
}
.toggle {
  flex: none;
  width: 23px;
  padding: 0;
  color: var(--muted);
  height: 30px;
}
.toggle:hover:not(:disabled) {
  color: var(--accent);
  background: var(--row-line);
}
.branch small {
  flex: none;
}
</style>
