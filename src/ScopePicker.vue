<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  ArrowLeft,
  Check,
  ChevronRight,
  Folder,
  FolderSearch,
  HardDrive,
  RefreshCw,
  ScanSearch,
  ShieldCheck,
  X,
} from '@lucide/vue'
import { core } from './app.ts'
interface Root {
  name: string
  path: string
}
const props = defineProps<{ en: boolean; previous: string[]; busy: boolean }>()
const emit = defineEmits<{ scan: [paths: string[]]; close: []; error: [error: unknown] }>()
const t = (zh: string, en: string) => (props.en ? en : zh)
const selected = ref([...props.previous]),
  list = ref<Root[]>([]),
  trail = ref<Root[]>([])
const current = computed(() => trail.value.at(-1))
const loading = ref(false),
  failed = ref(false),
  find = ref(''),
  limit = ref(80)
const matches = computed(() => list.value.filter((x) => x.name.toLowerCase().includes(find.value.toLowerCase())))
let request: AbortController
async function browse(next: Root[]) {
  request?.abort()
  const controller = (request = new AbortController())
  loading.value = true
  failed.value = false
  find.value = ''
  limit.value = 80
  try {
    const rows = await core.api.request<Root[]>('/browse', {
      body: { path: next.at(-1)?.path || '' },
      signal: controller.signal,
      timeoutMs: 120000,
    })
    if (!controller.signal.aborted) {
      list.value = rows
      trail.value = next
      if (!next.length && !props.previous.length && !selected.value.length && rows.length === 1)
        selected.value = [rows[0].path]
    }
  } catch (e) {
    if (!controller.signal.aborted) {
      failed.value = true
      emit('error', e)
    }
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
function covered(p: string) {
  return selected.value.some((x) => p.startsWith(x + '/'))
}
function toggle(p: string) {
  if (covered(p)) return
  const has = selected.value.includes(p)
  selected.value = selected.value.filter((x) => x !== p && !x.startsWith(p + '/'))
  if (!has) selected.value.push(p)
}
onMounted(() => browse([]))
onUnmounted(() => request?.abort())
</script>
<template>
  <section class="scope">
    <div class="scope-top">
      <div class="symbol"><FolderSearch :size="27" /></div>
      <div>
        <h2>{{ t('选择扫描范围', 'Choose folders to scan') }}</h2>
        <p>
          {{
            t(
              '可跨共享选择多个目录，重叠路径只统计一次。',
              'Combine shared folders or subfolders. Overlapping paths count once.',
            )
          }}
        </p>
      </div>
      <button v-if="previous.length" class="icon" :aria-label="t('关闭', 'Close')" @click="emit('close')">
        <X />
      </button>
    </div>
    <div class="pick-grid">
      <div class="source">
        <div class="pick-bar">
          <button
            class="icon"
            :disabled="!current && !loading"
            :title="t('上级', 'Back')"
            @click="browse(trail.slice(0, -1))"
          >
            <ArrowLeft />
          </button>
          <b class="cut" :title="current?.path">{{ current?.name || t('共享文件夹', 'Shared folders') }}</b>
          <input
            v-model="find"
            type="search"
            :placeholder="t('筛选目录', 'Find a folder')"
            :aria-label="t('筛选目录', 'Find a folder')"
            @input="limit = 80"
          />
          <button class="icon" :title="t('刷新', 'Refresh')" @click="browse(trail)"><RefreshCw /></button>
        </div>
        <div class="scroll">
          <div v-if="loading" class="blank">{{ t('读取目录中…', 'Reading folders…') }}</div>
          <button v-else-if="failed" class="btn" @click="browse(trail)">{{ t('重新读取', 'Retry') }}</button>
          <div v-else-if="!matches.length" class="blank">{{ t('没有可选的目录', 'No available folders') }}</div>
          <template v-else>
            <div v-for="row in matches.slice(0, limit)" :key="row.path" class="pick-row">
              <label :title="row.path">
                <input
                  type="checkbox"
                  :disabled="covered(row.path)"
                  :checked="covered(row.path) || selected.includes(row.path)"
                  @change="toggle(row.path)"
                />
                <component :is="current ? Folder : HardDrive" class="blue" :size="18" /><span class="cut">{{
                  row.name
                }}</span>
              </label>
              <button class="icon" :aria-label="t('进入 ', 'Open ') + row.name" @click="browse([...trail, row])">
                <ChevronRight />
              </button>
            </div>
            <button v-if="limit < matches.length" class="link" @click="limit += 80">
              {{ t('显示更多', 'More') }}
            </button>
          </template>
        </div>
      </div>
      <div class="chosen">
        <div class="pick-bar">
          <b>{{ t('已选目录', 'Selected') }} · {{ selected.length }}</b
          ><button class="link" :disabled="!selected.length" @click="selected = []">{{ t('清空', 'Clear') }}</button>
        </div>
        <div class="scroll">
          <div v-if="!selected.length" class="blank">
            <ScanSearch :size="36" />{{ t('勾选要分析的目录', 'Select a folder to analyze') }}
          </div>
          <div v-for="p in selected" :key="p" class="pick-row">
            <Check class="blue" :size="15" /><span class="cut rtl" :title="p"
              ><bdi dir="ltr">{{ p }}</bdi></span
            ><button class="icon" :aria-label="t('移除 ', 'Remove ') + p" @click="toggle(p)"><X /></button>
          </div>
        </div>
      </div>
    </div>
    <div class="pick-actions">
      <span
        ><ShieldCheck :size="16" />{{
          t('只读扫描，仅查重时读取文件内容', 'Read only. File contents are read only for duplicate checks.')
        }}</span
      >
      <button
        class="btn primary"
        :disabled="!selected.length || busy || selected.length > 128"
        @click="emit('scan', selected)"
      >
        <ScanSearch />{{
          selected.length > 128 ? t('最多 128 个目录', '128 folders max') : t('开始扫描', 'Scan folders')
        }}
      </button>
    </div>
  </section>
</template>
