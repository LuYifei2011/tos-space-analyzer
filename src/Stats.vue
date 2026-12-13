<script setup lang="ts">
import { computed, ref } from 'vue'
import { color, formatSize, kinds, type Bucket, type Filter } from './model.ts'
const props = defineProps<{ en: boolean; stats: Record<string, Bucket[]>; total: number }>()
const emit = defineEmits<{ apply: [filter: Filter] }>()
const t = (zh: string, en: string) => (props.en ? en : zh)
const tab = ref('kind')
const names = computed<Record<string, string>>(() => ({
  kind: t('类型', 'Type'),
  ext: t('扩展名', 'Ext.'),
  age: t('修改时间', 'Age'),
  size: t('大小', 'Size'),
  day: t('24 小时内', 'Last 24 h'),
  week: t('1–7 天', '1–7 days'),
  month: t('7 天至 1 个月', '7 days–1 mo'),
  year: t('1 个月至 1 年', '1 mo–1 yr'),
  twoYears: t('1–2 年', '1–2 years'),
  older: t('2 年前', 'Over 2 years'),
  unknown: t('时间未知', 'Unknown'),
  tiny: '< 1 MB',
  small: '1–100 MB',
  medium: '100 MB–1 GB',
  large: '1–5 GB',
  huge: '≥ 5 GB',
}))
function label(key: string) {
  if (tab.value === 'kind') return kinds[key][props.en ? 1 : 0]
  if (tab.value === 'ext')
    return key ? (key === '…' ? t('其余扩展名', 'Other extensions') : '.' + key) : t('无扩展名', 'No extension')
  return names.value[key]
}
function actionable(key: string) {
  return (
    tab.value === 'kind' || tab.value === 'size' || (tab.value === 'ext' && key && key !== '…' && !key.includes(','))
  )
}
function apply(key: string) {
  if (tab.value === 'size') {
    const i = ['tiny', 'small', 'medium', 'large', 'huge'].indexOf(key)
    const bounds = [0, 1e6, 1e8, 1e9, 5e9]
    emit('apply', { min: bounds[i] ? bounds[i] - 1 : undefined, max: bounds[i + 1] })
  } else emit('apply', { [tab.value]: key })
}
</script>
<template>
  <section class="stats">
    <div class="tabs small">
      <button v-for="k in ['kind', 'ext', 'age', 'size']" :key="k" :class="{ active: tab === k }" @click="tab = k">
        {{ names[k] }}
      </button>
    </div>
    <div class="scroll">
      <div v-if="!stats[tab]?.length" class="blank">{{ t('暂无统计', 'No data') }}</div>
      <component
        v-for="b in stats[tab]"
        :is="actionable(b.key) ? 'button' : 'div'"
        class="stat"
        :key="b.key"
        :title="label(b.key) + ' · ' + b.count.toLocaleString() + ' · ' + b.size.toLocaleString() + ' B'"
        @click="actionable(b.key) && apply(b.key)"
      >
        <span class="stat-name"
          ><i :style="{ background: color(tab === 'kind' ? b.key : 'video') }" /><span class="cut">{{
            label(b.key)
          }}</span
          ><small>{{ b.count.toLocaleString() }}</small
          ><b>{{ formatSize(b.size) }}</b></span
        >
        <span class="bar"
          ><i
            :style="{
              background: color(tab === 'kind' ? b.key : 'video'),
              width: (100 * b.size) / (total || 1) + '%',
            }"
        /></span>
      </component>
    </div>
  </section>
</template>
