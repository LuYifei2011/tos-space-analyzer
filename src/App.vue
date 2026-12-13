<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { useTosApp } from 'tos-app-core/vue'
import { TosApiError } from 'tos-app-core'
import { TosAppShell, TosPreferencesForm, TosConnectionReport } from 'tos-app-ui-kit'
import {
  ArrowUp,
  ChartPie,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Copy,
  CopyCheck,
  Download,
  File,
  Folder,
  FolderSearch,
  LayoutDashboard,
  List,
  LocateFixed,
  Maximize2,
  Minimize2,
  PanelLeft,
  RefreshCw,
  Search,
  Settings2,
  SlidersHorizontal,
  Square,
  Telescope,
  X,
} from '@lucide/vue'
import { metadata } from './app.ts'
import FolderTree from './FolderTree.vue'
import SpaceMap from './SpaceMap.vue'
import ScopePicker from './ScopePicker.vue'
import Stats from './Stats.vue'
import { formatSize as fmt, kinds, color, type Filter, type Progress, type MapNode, type View } from './model.ts'
import { parseQuery } from './explore.ts'
import { downloadReport } from './report.ts'
import icon from '../packaging/icon.svg'

const { core, language, theme, accessFailure } = useTosApp()
const en = computed(() => language.value === 'en-US')
const t = (zh: string, eng: string) => (en.value ? eng : zh)
const rootTitle = computed(() => t('全部目录', 'All folders'))
const status = shallowRef<Progress>(),
  data = shallowRef<View>()
const scanning = ref(false),
  comparing = ref(false),
  busy = computed(() => scanning.value || comparing.value)
const stopping = ref(false),
  starting = ref(false),
  exporting = ref(false),
  checked = ref(false)
const paths = ref<string[]>([])
const mode = ref<'treemap' | 'sunburst'>('treemap')
const rank = ref('files'),
  dir = ref(0),
  focus = ref(0),
  offset = ref(0)
const question = ref(''),
  filter = ref<Filter>({}),
  error = ref(''),
  modal = ref('')
const sidebar = ref(true),
  full = ref(''),
  help = ref(false),
  copied = ref(false)
const selection = ref(new Map<number, MapNode>())
const selected = computed(() => Array.from(selection.value.values()))
const simulated = ref(false)
const excluded = computed(() => (simulated.value ? Array.from(selection.value.keys()) : []))
const saving = computed(() => selected.value.reduce((s, x) => s + x.size, 0))
const list = ref<HTMLElement>(),
  desk = ref<HTMLElement>(),
  dialog = ref<HTMLDialogElement>()
const example = computed(() =>
  t(
    '影视目录下，超过两年没有修改、单个大于 5GB 的 MKV 文件，一共占用了多少空间？',
    'MKV files in 影视 larger than 5 GB older than 2 years',
  ),
)
const page = 80
const labels = computed<Record<string, string>>(() => ({
  files: t('最大文件', 'Largest files'),
  folders: t('最大目录', 'Largest folders'),
  empty: t('空目录', 'Empty folders'),
  duplicates: t('重复文件', 'Duplicates'),
  ready: t('准备中', 'Preparing'),
  scanning: t('扫描中', 'Scanning'),
  sizing: t('按大小分组', 'Matching sizes'),
  sample: t('内容采样', 'Sampling'),
  hash: t('全文比对', 'Full hashing'),
  done: t('已完成', 'Complete'),
  cancelled: t('扫描已取消 · 部分结果', 'Stopped · partial scan'),
  comparisonCancelled: t('查重已取消', 'Comparison stopped'),
}))
const messages = computed<Record<string, string>>(() => ({
  QUERY_UNKNOWN: t(
    '有条件未识别。可以试试“视频 大于 1GB”，或使用筛选面板。',
    'Unrecognized condition. Try “videos over 1 GB” or use Filters.',
  ),
  QUERY_INVALID: t('请检查日期、单位和查询格式。', 'Check the date, unit and query syntax.'),
  QUERY_CONFLICT: t('条件有冲突，请检查范围或重复字段。', 'Conflicting ranges or duplicate conditions.'),
  EXPIRED: t(
    '扫描结果已过期或已在其他窗口替换，请重新扫描。',
    'Results expired or were replaced in another window. Start a new scan.',
  ),
  INVALID_ROOTS: t('目录不再可用，请重新选择。', 'Folder unavailable. Select a folder again.'),
  BUSY: t('当前分析任务较多，请稍后再试。', 'Too many active scans. Try again later.'),
  BROWSE_LIMIT: t(
    '子目录超过 1 万个，请选择上级目录扫描后再筛选。',
    'More than 10,000 folders. Scan the parent and filter the results.',
  ),
}))
const active = computed(() => Object.entries(filter.value).filter(([_, v]) => v !== undefined && v !== ''))
function chip(key: string, v: any) {
  if (key === 'kind') return kinds[v]?.[en.value ? 1 : 0] || v
  if (key === 'ext')
    return v
      .split(',')
      .map((x: string) => '.' + x.replace(/^\./, ''))
      .join(' / ')
  if (key === 'folder') return t('目录 ', 'Folder ') + v
  if (key === 'name') return t('文件名含 ', 'Name contains ') + v
  if (key === 'min' || key === 'max') {
    // Preserve inclusive boundaries encoded as strict integer comparisons.
    if (key === 'min' && (v + 1) % 1000 === 0) return '≥ ' + fmt(v + 1)
    if (key === 'max' && (v - 1) % 1000 === 0) return '≤ ' + fmt(v - 1)
    return (key === 'min' ? '> ' : '< ') + fmt(v)
  }
  return (key === 'before' ? t('早于 ', 'Before ') : t('晚于 ', 'After ')) + new Date(v * 1000).toLocaleString()
}
function fail(e: unknown) {
  const code = e instanceof TosApiError ? e.code : e instanceof Error ? e.message : ''
  error.value =
    messages.value[code || ''] ||
    t('请求失败。请检查当前用户权限或连接后重试。', 'Request failed. Check permissions and connection, then retry.') +
      (code ? ' (' + code + ')' : '')
}
const post = <T,>(name: string, body: unknown, signal?: AbortSignal, timeoutMs = 60000) =>
  core.api.request<T>('/' + name, { body, signal, timeoutMs })
function movePage(delta: number) {
  offset.value = Math.max(0,offset.value+delta)
  void refresh(false,true)
}
function dismissFocus() {
  focus.value = 0
  void refresh()
}
function resetFilters() {
  close()
  updateFilter({})
}
function show(name: string) {
  error.value = ''
  help.value = false
  modal.value = name
  if (!dialog.value?.open) dialog.value?.showModal()
}
function close() {
  dialog.value?.close()
  modal.value = ''
  error.value = ''
}
let viewRequest: AbortController | undefined, work: AbortController | undefined
let timer: number | undefined
let updating = false
function query() {
  return {
    dir: dir.value,
    focus: focus.value,
    mode: rank.value,
    filter: filter.value,
    limit: page,
    offset: offset.value,
    exclude: excluded.value,
  }
}
async function refresh(locate = false, resetScroll = false) {
  if (!status.value) return
  viewRequest?.abort()
  const controller = (viewRequest = new AbortController())
  updating = true
  try {
    const v = await post<View>('view', { id: status.value.id, query: { ...query(), locate } }, controller.signal)
    if (controller.signal.aborted) return
    data.value = v
    status.value = v.status
    offset.value = v.offset
    await nextTick()
    if (resetScroll && desk.value) {
      const nav = desk.value.querySelector('nav')
      if (nav) nav.scrollLeft = nav.scrollWidth
    }
    if (resetScroll && list.value) list.value.scrollTop = 0
    if (locate) list.value?.querySelector('.focused')?.scrollIntoView({ block: 'nearest' })
  } catch (e) {
    if (!controller.signal.aborted) fail(e)
  } finally {
    if (viewRequest === controller) updating = false
  }
}
let polling = false
async function tick() {
  const id = status.value?.id
  if (!busy.value || !id || updating || polling) return
  polling = true
  try {
    const p = await post<Progress>('status', { id })
    if (!busy.value || id !== status.value?.id) return
    status.value = p
    if (scanning.value && !updating && (p.files !== data.value?.status.files || p.dirs !== data.value?.status.dirs))
      await refresh()
  } catch (e) {
    if (busy.value) fail(e)
  } finally {
    polling = false
  }
}
function resetView() {
  dir.value = focus.value = offset.value = 0
  rank.value = 'files'
  simulated.value = false
  question.value = ''
  filter.value = {}
  full.value = ''
}
async function run(duplicate: boolean) {
  if (!status.value || busy.value) return
  const id = status.value.id
  const controller = (work = new AbortController())
  if (duplicate) {
    comparing.value = true
    checked.value = false
    resetView()
    rank.value = 'duplicates'
    void refresh()
  } else scanning.value = true
  stopping.value = false
  error.value = ''
  timer = window.setInterval(tick, 950)
  try {
    const p = await post<Progress>(duplicate ? 'compare' : 'run', { id }, controller.signal, 86400000)
    status.value = p
    if (duplicate) checked.value = p.phase === 'done'
  } catch (e) {
    if (!controller.signal.aborted) fail(e)
  } finally {
    clearInterval(timer)
    scanning.value = comparing.value = stopping.value = false
    if (!controller.signal.aborted) await refresh(false, !data.value)
  }
}
async function scan(roots: string[]) {
  if (starting.value || busy.value) return
  starting.value = true
  error.value = ''
  try {
    const p = await post<Progress>('start', { paths: roots })
    viewRequest?.abort()
    status.value = p
    data.value = undefined
    paths.value = roots.slice()
    resetView()
    selection.value.clear()
    checked.value = false
    close()
    void run(false)
  } catch (e) {
    fail(e)
  } finally {
    starting.value = false
  }
}
async function stop() {
  if (!status.value || stopping.value) return
  stopping.value = true
  try {
    await post('stop', { id: status.value.id })
  } catch (e) {
    fail(e)
    stopping.value = false
  }
}
function navigate(id: number, file = 0) {
  if (file && full.value === 'list') full.value = ''
  error.value = ''
  dir.value = id
  focus.value = file
  offset.value = 0
  if (file || rank.value === 'empty' || rank.value === 'duplicates') rank.value = 'files'
  if (window.innerWidth < 800) sidebar.value = false
  void refresh(!!file, true)
}
function up() {
  navigate(data.value?.trail.at(-1)?.parent || 0)
}
function choose(n: MapNode, fromMap = false) {
  if (n.more) {
    full.value = ''
    rank.value = 'files'
    navigate(n.parent)
    return
  }
  if (n.dir) {
    navigate(n.id)
    return
  }
  if (!fromMap) {
    navigate(n.parent, n.id)
    return
  }
  focus.value = n.id
  rank.value = 'files'
  void refresh(true)
}
function switchRank(k: string) {
  rank.value = k
  offset.value = focus.value = 0
  if (k === 'empty' || k === 'duplicates') {
    simulated.value = false
    filter.value = {}
    question.value = ''
    dir.value = 0
  }
  void refresh(false, true)
}
function updateFilter(f: Filter, preserveText = false, all = false) {
  error.value = ''
  help.value = false
  if (!preserveText) question.value = ''
  filter.value = f
  offset.value = focus.value = 0
  if (all) dir.value = 0
  rank.value = 'files'
  void refresh(false, true)
}
function removeKey(key: string) {
  const next = { ...filter.value }
  delete next[key as keyof Filter]
  updateFilter(next)
}
function explore(text = question.value) {
  question.value = text
  help.value = false
  try {
    updateFilter(parseQuery(text), true, true)
  } catch (e) {
    fail(e)
  }
}
const form = ref({ folder: '', name: '', ext: '', kind: '', min: '', max: '', before: '', after: '' })
function dateField(n?: number) {
  if (!n) return ''
  const d = new Date(n * 1000)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 19)
}
function filters() {
  const f = filter.value
  form.value = {
    folder: f.folder || '',
    name: f.name || '',
    ext: f.ext || '',
    kind: f.kind || '',
    min: f.min === undefined ? '' : String(f.min / 1e6),
    max: f.max === undefined ? '' : String(f.max / 1e6),
    before: dateField(f.before),
    after: dateField(f.after),
  }
  show('filters')
}
function applyForm() {
  const f = form.value
  const out: Filter = {
    folder: f.folder.trim() || undefined,
    name: f.name.trim() || undefined,
    kind: f.kind || undefined,
    ext:
      f.ext
        .trim()
        .replace(/[，、 ]+/g, ',')
        .toLowerCase() || undefined,
  }
  if (f.min !== '') out.min = Math.floor(Number(f.min) * 1e6)
  if (f.max !== '') out.max = Math.ceil(Number(f.max) * 1e6)
  if (f.before) out.before = new Date(f.before).getTime() / 1000
  if (f.after) out.after = new Date(f.after).getTime() / 1000
  if ((out.min ?? -1) + 1 >= (out.max ?? Infinity) || (out.after ?? 0) + 1 >= (out.before ?? Infinity)) {
    fail(new Error('QUERY_CONFLICT'))
    return
  }
  close()
  updateFilter(out)
}
function preview(on: boolean) {
  simulated.value = on
  if (on) rank.value = 'files'
  offset.value = 0
  if (selection.value.has(focus.value)) focus.value = 0
  void refresh(false, true)
}
function clearSelection() {
  selection.value.clear()
  if (simulated.value) preview(false)
}
function toggle(n: MapNode) {
  if (n.dir || n.more) return
  if (selection.value.has(n.id)) selection.value.delete(n.id)
  else selection.value.set(n.id, { ...n, children: undefined })
  if (simulated.value) preview(selection.value.size > 0 && selection.value.size <= 10000)
}
function togglePage() {
  const rows = data.value?.rows || []
  const remove = rows.every((n) => selection.value.has(n.id))
  for (const n of rows) {
    if (remove) selection.value.delete(n.id)
    else selection.value.set(n.id, n)
  }
  if (simulated.value) preview(selection.value.size > 0 && selection.value.size <= 10000)
}
async function copyPath(path: string) {
  try {
    await navigator.clipboard.writeText(path)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    error.value = t('请选中路径手动复制。', 'Select the path to copy it manually.')
  }
}
async function report() {
  if (!status.value) return
  exporting.value = true
  try {
    const view = await post<View>('view', {
      id: status.value.id,
      query: { ...query(), exclude: [], offset: 0, mode: 'files', limit: 500 },
    })
    downloadReport(view, filter.value, en.value, selected.value)
    close()
  } catch (e) {
    fail(e)
  } finally {
    exporting.value = false
  }
}
function autoCollapse() {
  if (window.innerWidth < 800) sidebar.value = false
}
function resize(e: PointerEvent) {
  if (!desk.value) return
  const el = desk.value,
    rect = el.getBoundingClientRect()
  const move = (event: PointerEvent) =>
    el.style.setProperty(
      '--split',
      Math.min(78, Math.max(25, ((event.clientY - rect.top) / rect.height) * 100)) + '%',
    )
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', () => window.removeEventListener('pointermove', move), { once: true })
}
function jump(n: MapNode) {
  close()
  simulated.value = false
  filter.value = {}
  question.value = ''
  full.value = ''
  navigate(n.parent, n.id)
}
onMounted(() => {
  autoCollapse()
  window.addEventListener('resize', autoCollapse)
})
onUnmounted(() => {
  window.removeEventListener('resize', autoCollapse)
  clearInterval(timer)
  viewRequest?.abort()
  work?.abort()
})
</script>

<template>
  <TosAppShell :title="metadata.name[language]" scroll="hidden">
    <template #icon><img :src="icon" width="22" height="22" alt="" /></template>
    <template #header-extra
      ><button class="icon" :aria-label="t('设置与帮助', 'Settings and help')" @click="show('settings')">
        <Settings2 /></button
    ></template>
    <div v-if="accessFailure" class="blank">
      {{
        t('请从 TOS 桌面重新打开应用，并检查会话与权限。', 'Reopen from TOS and check your session and permissions.')
      }}
    </div>
    <div v-else-if="!status" class="welcome">
      <div v-if="error && !modal" role="alert" class="alert">{{ error }}</div>
      <ScopePicker :en="en" :previous="paths" :busy="starting" @scan="scan" @error="fail" @close="close" />
    </div>
    <div v-else class="work" @keydown.esc="help = false">
      <div class="toolbar">
        <button v-if="busy" class="btn stop" :disabled="stopping" @click="stop">
          <Square />{{ stopping ? t('停止中', 'Stopping') : t('停止', 'Stop') }}
        </button>
        <button v-else class="btn primary" :disabled="starting" @click="show('scope')">
          <FolderSearch />{{ t('新扫描', 'New scan') }}
        </button>
        <button
          v-if="!busy"
          class="icon rescan"
          :aria-label="t('重新扫描', 'Rescan')"
          :title="t('重新扫描', 'Rescan')"
          :disabled="starting"
          @click="scan(paths)"
        >
          <RefreshCw />
        </button>
        <div class="explore">
          <form @submit.prevent="explore()">
            <button type="button" class="explore-title" :aria-expanded="help" @click="help = !help">
              <Telescope /><b>{{ t('空间探索', 'Explore') }}</b
              ><ChevronDown :size="13" />
            </button>
            <input
              v-model="question"
              :aria-label="t('空间探索', 'Explore storage')"
              :placeholder="
                t(
                  '试试“超过两年没有修改、大于 5GB 的 MKV 文件”',
                  'Try “MKV files larger than 5 GB older than 2 years”',
                )
              "
              maxlength="512"
              @focus="help = false"
            />
            <button
              v-if="question"
              type="button"
              class="icon"
              :aria-label="t('清除', 'Clear')"
              @click="updateFilter({}, false, true)"
            >
              <X />
            </button>
            <button class="icon blue" :aria-label="t('查询', 'Search')"><Search /></button>
          </form>
          <div v-if="help" class="suggest">
            <b>{{ t('在全部扫描目录中查询', 'Search all scanned folders') }}</b>
            <button
              v-for="s in [
                example,
                t('最近 30 天修改的照片', 'photos newer than 30 days'),
                t('大于 1GB 的压缩包', 'archives over 1GB'),
                'ext:pdf,docx min:10MB',
              ]"
              :key="s"
              @click="explore(s)"
            >
              {{ s }}
            </button>
          </div>
        </div>
        <button class="btn" :class="{ on: active.length }" @click="filters">
          <SlidersHorizontal />{{ t('筛选', 'Filters') }}
        </button>
        <button class="btn" :disabled="!data" @click="show('report')">
          <Download />{{ t('导出报告', 'Export') }}
        </button>
      </div>
      <div v-if="error && !modal" class="alert" role="alert">
        <CircleAlert :size="15" />{{ error }}<button class="icon" @click="error = ''"><X /></button>
      </div>
      <div v-if="active.length" class="conditions">
        <button v-for="[k, v] in active" :key="k" :title="chip(k, v)" @click="removeKey(k)">
          <span class="cut">{{ chip(k, v) }}</span
          ><X :size="13" />
        </button>
        <button class="link" @click="updateFilter({}, false, true)">{{ t('清除全部', 'Clear all') }}</button>
      </div>
      <div v-if="data" class="workspace" @click="help = false">
        <aside v-if="sidebar">
          <FolderTree
            :data="data"
            :dir="dir"
            :filter="filter"
            :exclude="excluded"
            :en="en"
            @navigate="navigate"
            @collapse="sidebar = false"
          />
          <Stats :en="en" :stats="data.stats" :total="data.total" @apply="updateFilter({ ...filter, ...$event })" />
        </aside>
        <div ref="desk" class="desk" :class="{ onlyMap: full === 'map', onlyList: full === 'list' }">
          <section v-show="full !== 'list'" class="visual">
            <div class="visual-top">
              <button
                class="icon"
                v-if="!sidebar"
                :title="t('目录与统计', 'Folders and statistics')"
                @click="sidebar = true"
              >
                <PanelLeft />
              </button>
              <button class="icon" :aria-label="t('返回上级', 'Go up')" :disabled="!dir" @click="up">
                <ArrowUp />
              </button>
              <nav>
                <button @click="navigate(0)">{{ rootTitle }}</button
                ><template v-for="n in data.trail" :key="n.id"
                  ><ChevronRight :size="13" /><button class="cut" :title="n.path" @click="navigate(n.id)">
                    {{ n.name }}
                  </button></template
                >
              </nav>
              <div class="switch">
                <button :class="{ active: mode === 'treemap' }" @click="mode = 'treemap'">
                  <LayoutDashboard />{{ t('矩形树图', 'Treemap') }}
                </button>
                <button :class="{ active: mode === 'sunburst' }" @click="mode = 'sunburst'">
                  <ChartPie />{{ t('旭日图', 'Sunburst') }}
                </button>
              </div>
              <button
                class="icon expand"
                :aria-label="t('切换图表大小', 'Toggle map size')"
                @click="full = full ? '' : 'map'"
              >
                <component :is="full ? Minimize2 : Maximize2" />
              </button>
            </div>
            <div class="summary" role="status">
              <b v-if="simulated" class="blue">{{ t('预演后', 'Preview') }}</b>
              <strong :title="data.total.toLocaleString() + ' B'">{{ fmt(data.total) }}</strong>
              <span
                >{{ data.count.toLocaleString() }}
                {{ active.length ? t('个匹配文件', 'matches') : t('个文件', 'files') }}</span
              >
              <span v-if="dir || active.length"
                >{{ ((100 * data.total) / (status.total || 1)).toFixed(1) }}% {{ t('占全部', 'of scan') }}</span
              >
              <button
                v-if="active.length && data.rows.length && !focus && rank === 'files'"
                class="link"
                @click="choose(data.rows[0])"
              >
                <LocateFixed :size="14" />{{ t('定位首项', 'Locate first') }}
              </button>
            </div>
            <div class="chart">
              <SpaceMap
                :nodes="data.nodes"
                :mode="mode"
                :selected="focus"
                :title="data.trail.at(-1)?.name || rootTitle"
                :dark="theme === 'dark'"
                :en="en"
                @choose="choose($event, true)"
                @up="up"
              />
            </div>
          </section>
          <div v-if="!full" class="divider" @pointerdown.prevent="resize"></div>
          <section v-show="full !== 'map'" class="results">
            <div class="row-head">
              <button v-if="full === 'list' && !sidebar" class="icon" @click="sidebar = true"><PanelLeft /></button>
              <div class="tabs">
                <button
                  v-for="k in ['files', 'folders', 'empty', 'duplicates']"
                  :key="k"
                  :class="{ active: rank === k }"
                  @click="switchRank(k)"
                >
                  {{ labels[k] }}
                </button>
              </div>
              <div class="pager">
                <span v-if="data.rowCount"
                  >{{ data.offset + 1 }}–{{ data.offset + data.rows.length }} /
                  {{ data.rowCount.toLocaleString() }}</span
                >
                <template v-if="data.rowCount > page">
                  <button
                    class="icon"
                    :disabled="offset === 0"
                    @click="movePage(-page)"
                  >
                    <ChevronLeft />
                  </button>
                  <button
                    class="icon"
                    :disabled="offset + page >= data.rowCount"
                    @click="movePage(page)"
                  >
                    <ChevronRight />
                  </button>
                </template>
              </div>
              <button
                class="icon expand"
                :aria-label="t('切换列表大小', 'Toggle list size')"
                @click="full = full ? '' : 'list'"
              >
                <component :is="full ? Minimize2 : Maximize2" />
              </button>
            </div>
            <div v-if="rank === 'duplicates'" class="dupes">
              <span v-if="checked"
                >{{ status.groups }} {{ t('组重复文件 · 每组保留一份可减少', 'groups · redundant') }}
                <b>{{ fmt(status.redundant) }}</b></span
              >
              <span v-else>{{
                t('全部目录 · 同大小 → 内容采样 → 全文 SHA-256', 'All folders · Size → Sample → Full SHA-256')
              }}</span>
              <button class="link" :disabled="busy || status.phase === 'cancelled'" @click="run(true)">
                <CopyCheck :size="15" />{{ checked ? t('重新比对', 'Recheck') : t('开始查重', 'Compare') }}
              </button>
            </div>
            <div ref="list" class="scroll list">
              <table v-if="data.rows.length && !(rank === 'duplicates' && comparing)">
                <thead>
                  <tr>
                    <th class="check">
                      <input
                        v-if="!data.rows[0].dir"
                        type="checkbox"
                        :aria-label="t('勾选本页', 'Select page')"
                        :checked="data.rows.every((n) => selection.has(n.id))"
                        @change="togglePage"
                      />
                    </th>
                    <th>{{ t('名称', 'Name') }}</th>
                    <th class="number">{{ t('大小', 'Size') }} ↓</th>
                    <th class="path">{{ t('所在目录', 'Location') }}</th>
                    <th class="date">{{ data.rows[0].dir ? t('文件数', 'Files') : t('修改时间', 'Modified') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="n in data.rows"
                    :key="n.id"
                    :class="{ focused: n.id === focus, marked: selection.has(n.id) }"
                    @click="choose(n)"
                  >
                    <td class="check" @click.stop>
                      <input
                        v-if="!n.dir"
                        type="checkbox"
                        :aria-label="t('预演 ', 'Simulate ') + n.name"
                        :checked="selection.has(n.id)"
                        @change="toggle(n)"
                      />
                    </td>
                    <td>
                      <button class="filename" :title="n.path">
                        <span v-if="rank === 'duplicates'" class="group">#{{ n.group }}</span
                        ><component :is="n.dir ? Folder : File" :style="{ color: color(n.kind) }" /><span
                          class="cut"
                          >{{ n.name }}</span
                        >
                      </button>
                    </td>
                    <td class="number" :title="n.size.toLocaleString() + ' B'">{{ fmt(n.size) }}</td>
                    <td class="path cut rtl" :title="n.path">
                      <bdi dir="ltr">{{ n.path.slice(0, n.path.lastIndexOf('/')) || '/' }}</bdi>
                    </td>
                    <td class="date">
                      {{
                        n.dir
                          ? n.count.toLocaleString()
                          : n.modified
                            ? new Date(n.modified * 1000).toLocaleDateString()
                            : '—'
                      }}
                    </td>
                  </tr>
                </tbody>
              </table>
              <div v-else class="blank">
                {{
                  comparing
                    ? labels[status.phase]
                    : rank === 'duplicates' && !checked
                      ? t(
                          '查重会读取候选文件内容，可随时停止。',
                          'Comparison reads candidate content. Stop at any time.',
                        )
                      : t('当前范围内没有结果', 'No results in this scope')
                }}
              </div>
            </div>
          </section>
        </div>
      </div>
      <div v-else class="blank">{{ t('正在读取首批目录…', 'Reading folders…') }}</div>
      <div v-if="data?.focus" class="detail" aria-live="polite">
        <LocateFixed :size="16" /><span class="cut rtl" :title="data.focus.path"
          ><bdi dir="ltr">{{ data.focus.path }}</bdi></span
        >
        <b>{{ fmt(data.focus.size) }}</b>
        <button class="icon" :title="t('复制路径', 'Copy path')" @click="copyPath(data.focus.path)">
          <component :is="copied ? Check : Copy" />
        </button>
        <button class="link" @click="toggle(data.focus)">
          {{ selection.has(data.focus.id) ? t('移出预演', 'Deselect') : t('加入预演', 'Simulate') }}
        </button>
        <button
          class="icon"
          :title="t('取消定位', 'Dismiss')"
          @click="dismissFocus"
        >
          <X />
        </button>
      </div>
      <div v-if="selection.size" class="simulation">
        <button class="link" @click="show('selection')">
          <List :size="15" />{{ t('空间预演', 'Simulation') }} · {{ selection.size }}
        </button>
        <span
          >{{ fmt(status.total) }} − {{ fmt(saving) }} = <b>{{ fmt(status.total - saving) }}</b></span
        >
        <label v-if="selection.size <= 10000"
          ><input type="checkbox" :checked="simulated" @change="preview(!simulated)" />{{
            t('预览移除后分布', 'Preview removal')
          }}</label
        >
        <span class="sim-bar"><i :style="{ width: 100 * (1 - saving / (status.total || 1)) + '%' }" /></span>
        <small>{{ t('逻辑大小，不删除文件', 'Logical size only') }}</small>
        <button class="link" @click="clearSelection">{{ t('清空', 'Clear') }}</button>
      </div>
      <footer>
        <i :class="{ busy, warning: status.reason || status.errors || status.phase === 'cancelled' }"></i>
        <b>{{
          status.reason === 'LIMIT'
            ? t('达到内存预算 · 部分结果', 'Index limit · partial results')
            : status.reason === 'SESSION'
              ? t('会话失效', 'Session expired')
              : labels[status.phase]
        }}</b>
        <span v-if="comparing">{{ status.compared }} / {{ status.candidates }}</span>
        <span v-else
          >{{ status.files.toLocaleString() }} {{ t('文件', 'files') }} · {{ status.scanned.toLocaleString() }} /
          {{ status.dirs.toLocaleString() }} {{ t('目录', 'folders') }}</span
        >
        <span class="cut rtl" :title="status.current"
          ><bdi dir="ltr">{{ status.current }}</bdi></span
        >
        <button v-if="status.errors" class="link warn" @click="show('skipped')">
          {{ status.errors }} {{ t('项未完成', 'incomplete') }}
        </button>
        <span>{{ (status.elapsed / 1000).toFixed(1) }} s</span>
        <b>{{ t('总计', 'Total') }} {{ fmt(status.total) }}</b>
      </footer>
    </div>
    <dialog ref="dialog" @cancel="close" :class="{ wide: modal === 'scope' }">
      <div v-if="error" class="alert" role="alert">{{ error }}</div>
      <ScopePicker
        v-if="modal === 'scope'"
        :en="en"
        :previous="paths"
        :busy="starting"
        @scan="scan"
        @error="fail"
        @close="close"
      />
      <section v-else class="popup">
        <button class="icon dismiss" :aria-label="t('关闭', 'Close')" @click="close"><X /></button>
        <template v-if="modal === 'settings'">
          <h2>{{ t('设置与帮助', 'Settings and help') }}</h2>
          <TosPreferencesForm />
          <p>
            {{
              t(
                '单击目录进入下一级，单击文件定位。图表按逻辑字节计量，硬链接、压缩、稀疏文件和快照会影响实际可用容量。',
                'Click folders to drill down and files to locate. Logical size may differ from physical usage due to hard links, compression, sparse files or snapshots.',
              )
            }}
          </p>
          <p>
            {{
              t(
                '扫描跳过链接、@ 系统项和 #recycle。仅在内存中保留索引，空闲 30 分钟后清理。',
                'Links, @ system items and #recycle are skipped. In-memory results expire after 30 minutes of inactivity.',
              )
            }}
          </p>
          <TosConnectionReport />
        </template>
        <form v-if="modal === 'filters'" @submit.prevent="applyForm">
          <h2>{{ t('组合筛选', 'Combine filters') }}</h2>
          <div class="fields">
            <label>{{ t('目录名或路径', 'Folder or path') }}<input v-model="form.folder" placeholder="影视" /></label>
            <label>{{ t('文件名包含', 'Name contains') }}<input v-model="form.name" /></label>
            <label
              >{{ t('文件类型', 'File type')
              }}<select v-model="form.kind">
                <option value="">{{ t('全部', 'All') }}</option>
                <option v-for="(v, k) in kinds" :key="k" :value="k">{{ v[en ? 1 : 0] }}</option>
              </select></label
            >
            <label>{{ t('扩展名', 'Extension') }}<input v-model="form.ext" placeholder="mkv, mp4" /></label>
            <label
              >{{ t('大于 (MB)', 'Over (MB)')
              }}<input v-model="form.min" type="number" min="0" max="9007199254" step="any"
            /></label>
            <label
              >{{ t('小于 (MB)', 'Under (MB)')
              }}<input v-model="form.max" type="number" min="0" max="9007199254" step="any"
            /></label>
            <label
              >{{ t('修改时间晚于', 'Modified after') }}<input v-model="form.after" type="datetime-local" step="1"
            /></label>
            <label
              >{{ t('修改时间早于', 'Modified before') }}<input v-model="form.before" type="datetime-local" step="1"
            /></label>
          </div>
          <div class="actions">
            <button
              class="btn"
              type="button"
              @click="resetFilters"
            >
              {{ t('重置', 'Reset') }}</button
            ><button class="btn primary">{{ t('应用筛选', 'Apply filters') }}</button>
          </div>
        </form>
        <template v-if="modal === 'report'">
          <h2>{{ t('导出交互式 HTML 报告', 'Export interactive HTML') }}</h2>
          <p v-if="simulated">
            {{
              t(
                '报告会同时保留原始分布与预演选择。',
                'The report retains the original distribution and simulated selection.',
              )
            }}
          </p>
          <p>
            {{
              t(
                '报告包含当前目录与筛选范围的汇总统计、分层图表、前 500 个最大文件的路径和预演结果。离线打开即可检索与下钻。请妥善保管文件名和路径。',
                'Includes statistics, charts, up to 500 largest file paths and simulation results for this scope. Search and drill down offline. Treat file names and paths as private.',
              )
            }}
          </p>
          <div class="actions">
            <button class="btn primary" :disabled="exporting" @click="report">
              <Download />{{ t('下载 HTML', 'Download HTML') }}
            </button>
          </div>
        </template>
        <template v-if="modal === 'selection'">
          <h2>{{ t('空间预演', 'Simulation') }} · {{ fmt(saving) }}</h2>
          <p>
            {{
              t(
                '以下文件仅用于估算逻辑大小，不会改动 NAS。点击名称可定位。',
                'Logical size estimate only. Files on the NAS stay untouched. Click to locate.',
              )
            }}
          </p>
          <div class="scroll selected">
            <div class="pick-row" v-for="n in selected.slice(0, 500)" :key="n.id">
              <button class="cut rtl" :title="n.path" @click="jump(n)">
                <bdi dir="ltr">{{ n.path }}</bdi></button
              ><b>{{ fmt(n.size) }}</b
              ><button class="icon" @click="toggle(n)"><X /></button>
            </div>
            <p v-if="selection.size > 500">
              {{ t('仅列出前 500 项，所有已选项均参与计算。', 'Showing 500 items. Totals include every selection.') }}
            </p>
          </div>
        </template>
        <template v-if="modal === 'skipped'">
          <h2>{{ t('未能完整读取的项目', 'Incomplete reads') }}</h2>
          <p>
            {{
              t(
                '显示前 30 项。请检查访问权限、文件变更或连接后重试。',
                'First 30 items. Check permissions, file changes or connectivity.',
              )
            }}
          </p>
          <p v-for="(p, i) in status?.skipped" :key="i">{{ p }}</p>
        </template>
      </section>
    </dialog>
  </TosAppShell>
</template>
