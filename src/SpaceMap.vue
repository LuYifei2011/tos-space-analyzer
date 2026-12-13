<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { color, formatSize, type MapNode } from './model.ts'
import { sideLabels, sum, sunburst, treemap } from './layout.ts'

const props = defineProps<{
  nodes: MapNode[]
  mode: 'treemap' | 'sunburst'
  selected: number
  en: boolean
  title: string
  dark: boolean
}>()
const emit = defineEmits<{ choose: [node: MapNode]; up: [] }>()
const host = ref<HTMLElement>()
const aggregateId = useId()
const width = ref(0),
  height = ref(0)
const hovered = shallowRef<MapNode>()
const tip = ref({ x: 0, y: 0 })
let resize: ResizeObserver
onMounted(() => {
  resize = new ResizeObserver(([entry]) => {
    width.value = entry.contentRect.width
    height.value = entry.contentRect.height
  })
  resize.observe(host.value!)
})
onBeforeUnmount(() => resize.disconnect())

const total = computed(() => sum(props.nodes))
const radial = computed(() => props.mode === 'sunburst')
watch([radial, () => props.nodes], () => {
  hovered.value = undefined
})
const font = document.createElement('canvas').getContext('2d')!
function measure(s: string, px: number) {
  font.font = '600 ' + px + 'px "PingFang SC","Microsoft YaHei",system-ui,sans-serif'
  return font.measureText(s).width
}
function fit(s: string, max: number, px: number) {
  if (max < px * 1.5) return ''
  if (measure(s, px) <= max) return s
  const chars = Array.from(s)
  let lo = 0,
    hi = chars.length
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2)
    if (measure(chars.slice(0, mid).join('') + '…', px) <= max) lo = mid
    else hi = mid - 1
  }
  return lo >= 2 ? chars.slice(0, lo).join('') + '…' : ''
}
function name(n: MapNode) {
  return n.more ? (props.en ? 'Other items' : '其余项目') : n.name
}
function percent(n: MapNode) {
  const p = (n.size / total.value) * 100
  return p < 0.1 ? '<0.1%' : Number(p.toFixed(1)) + '%'
}
function paint(n: MapNode, index: number, header = false) {
  if (n.more) return 'url(#' + aggregateId + ')'
  const saturation = header ? 17 : 60 + [11, 0, -10, 7, -4][index % 5]
  return 'color-mix(in srgb, ' + color(n.kind) + ' ' + saturation + '%, var(--canvas))'
}
const selected = (n: MapNode) => !!props.selected && n.id === props.selected && !n.more
const tiles = computed(() => {
  if (radial.value) return []
  return treemap(props.nodes, width.value, height.value).map((t) => {
    const { node, w, h, header, depth, order } = t
    const large = w > 135 && h > 76
    const px = header ? (depth === 0 ? 13 : 12) : large ? 14 : 12
    const pad = w > 120 ? 9 : 6
    const data = formatSize(node.size)
    const sizeWidth = w >= 50 && h >= 20 ? measure(data, 11) : Infinity
    const inlineSize = !!header && w > sizeWidth + pad * 2 + 82
    const below = !header && h > 42 && w >= sizeWidth + pad * 2
    const icon = !!header && w >= 110
    const textWidth = w - pad * 2 - (inlineSize ? sizeWidth + 12 : 0) - (icon ? 19 : 0)
    const title = h > 18 && (node.dir || textWidth > 44) ? fit(name(node), textWidth, px) : ''
    const x = t.x + pad + (icon ? 19 : 0),
      y = t.y + (header ? header / 2 : below ? (large ? 19 : 13) : h / 2)
    const detail =
      node.more && large ? data + ' · ' + node.count.toLocaleString() + (props.en ? ' files' : ' 个文件') : ''
    const subtitle = detail && measure(detail, 11) < textWidth ? detail : data
    return {
      ...t,
      px,
      title,
      icon,
      tx: x,
      ty: y,
      data: title && (inlineSize || below) ? subtitle : '',
      dx: inlineSize ? t.x + w - pad : x,
      dy: inlineSize ? y : y + (large ? 20 : 16),
      fill: paint(node, order, !!header),
    }
  })
})
const rings = computed(() => sunburst(radial.value ? props.nodes : [], width.value, height.value))
const labels = computed(() =>
  sideLabels(rings.value).map((s) => ({
    ...s,
    text: fit(name(s.node), s.room, 13),
  })),
)
const arcs = computed(() =>
  rings.value.sectors.map((s) => ({
    ...s,
    text:
      s.thickness >= 18 && s.labelWidth >= 40 && !labels.value.some((l) => l.node === s.node)
        ? fit(name(s.node), s.labelWidth, 11)
        : '',
    fill: paint(s.node, s.depth * 2 + s.order),
  })),
)
const marker = computed(() => {
  if (!props.selected) return
  const tile = tiles.value.find((t) => selected(t.node))
  if (tile && Math.min(tile.w, tile.h) < 9) {
    return {
      x: Math.max(8, Math.min(width.value - 8, tile.x + tile.w / 2)),
      y: Math.max(8, Math.min(height.value - 8, tile.y + tile.h / 2)),
    }
  }
  const arc = arcs.value.find((s) => selected(s.node))
  if (arc && arc.arcWidth < 9) return { x: arc.x, y: arc.y }
})
// A zero-byte file has no area. Identify it explicitly without distorting the
// proportion of its siblings.
const zero = computed(() => props.nodes.find((n) => selected(n) && n.size === 0))
const center = computed(() => {
  const { inner } = rings.value
  const px = inner > 56 ? 17 : 14
  return { px, title: fit(props.title, inner * 1.7, 12), data: fit(formatSize(total.value), inner * 1.8, px) }
})
function show(e: MouseEvent | FocusEvent, node: MapNode) {
  const { left, top } = host.value!.getBoundingClientRect()
  const box = (e.currentTarget as SVGElement).getBoundingClientRect()
  const x = (e instanceof MouseEvent ? e.clientX : box.left + box.width / 2) - left
  const y = (e instanceof MouseEvent ? e.clientY : box.top + box.height / 2) - top
  tip.value = {
    x: Math.max(4, Math.min(x + 14, width.value - 266)),
    y: Math.max(4, y > height.value - 108 ? y - 104 : y + 14),
  }
  hovered.value = node
}
function pick(n: MapNode) {
  hovered.value = undefined
  emit('choose', n)
}
function key(e: KeyboardEvent) {
  if (e.key === 'Escape' || e.key === 'Backspace') {
    e.preventDefault()
    hovered.value = undefined
    emit('up')
    return
  }
  if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return
  const list = Array.from(host.value!.querySelectorAll<SVGGElement>('.cell'))
  if (!list.length) return
  e.preventDefault()
  const delta = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1
  const idx = list.indexOf(e.target as SVGGElement)
  list[e.key === 'Home' ? 0 : e.key === 'End' ? list.length - 1 : (idx + delta + list.length) % list.length].focus()
}
</script>

<template>
  <div ref="host" class="space-map" :class="{ dark }" @keydown="key" @pointerleave="hovered = undefined">
    <div v-if="!total" class="nothing">{{ en ? 'No file data to plot' : '暂无可绘制的文件数据' }}</div>
    <svg
      v-else-if="width && height"
      :key="mode + title"
      width="100%"
      height="100%"
      role="group"
      :aria-label="title + ' · ' + formatSize(total)"
      class="plot"
    >
      <defs>
        <pattern :id="aggregateId" width="9" height="9" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
          <rect width="9" height="9" fill="color-mix(in srgb, #8b99ae 44%, var(--canvas))" />
          <path d="M1 0V9" stroke="var(--canvas)" stroke-width="2" opacity=".22" />
        </pattern>
      </defs>
      <g
        v-for="(t, i) in tiles"
        :key="t.node.id + ':' + t.node.parent + ':' + !!t.node.more"
        v-memo="[t, selected(t.node)]"
        class="cell"
        :class="{ active: selected(t.node), branch: t.node.focus }"
        role="button"
        :tabindex="i ? -1 : 0"
        :aria-pressed="selected(t.node)"
        :aria-label="name(t.node) + ' ' + formatSize(t.node.size)"
        @pointerenter="show($event, t.node)"
        @pointerleave="hovered = undefined"
        @focus="show($event, t.node)"
        @blur="hovered = undefined"
        @click="pick(t.node)"
        @keydown.enter.space.prevent="pick(t.node)"
      >
        <rect
          :x="t.x"
          :y="t.y"
          :width="t.w"
          :height="t.h"
          :rx="Math.min(t.depth ? 2.5 : 5, t.w / 4, t.h / 4)"
          :fill="t.fill"
          :stroke-width="Math.min(t.depth ? 1.4 : 2, t.w / 5, t.h / 5)"
        />
        <path
          v-if="t.icon"
          d="M0 1Q0 0 1 0H5L7 2H12Q13 2 13 3V10Q13 11 12 11H1Q0 11 0 10Z"
          :transform="'translate(' + (t.tx - 19) + ',' + (t.ty - 5.5) + ')'"
          :fill="color(t.node.kind)"
        />
        <text v-if="t.title" :x="t.tx" :y="t.ty" :font-size="t.px">{{ t.title }}</text>
        <text
          v-if="t.data"
          :x="t.dx"
          :y="t.dy"
          font-size="11"
          :text-anchor="t.header ? 'end' : 'start'"
          class="bytes"
        >
          {{ t.data }}
        </text>
      </g>
      <g
        v-for="(s, i) in arcs"
        :key="s.node.id + ':' + s.node.parent + ':' + !!s.node.more"
        v-memo="[s, selected(s.node)]"
        class="cell"
        :class="{ active: selected(s.node), branch: s.node.focus }"
        role="button"
        :tabindex="i ? -1 : 0"
        :aria-pressed="selected(s.node)"
        :aria-label="name(s.node) + ' ' + formatSize(s.node.size)"
        @pointerenter="show($event, s.node)"
        @pointerleave="hovered = undefined"
        @focus="show($event, s.node)"
        @blur="hovered = undefined"
        @click="pick(s.node)"
        @keydown.enter.space.prevent="pick(s.node)"
      >
        <path :d="s.path" :fill="s.fill" :stroke-width="Math.min(1.4, s.arcWidth / 5)" />
        <text
          v-if="s.text"
          font-size="11"
          text-anchor="middle"
          :transform="'translate(' + s.x + ',' + s.y + ') rotate(' + s.angle + ')'"
        >
          {{ s.text }}
        </text>
      </g>
      <g
        v-for="l in labels"
        :key="'label' + l.node.id + ':' + l.node.parent"
        class="label"
        :text-anchor="l.side > 0 ? 'start' : 'end'"
        aria-hidden="true"
        @click="pick(l.node)"
        @pointerenter="show($event, l.node)"
        @pointerleave="hovered = undefined"
      >
        <path :d="l.line" fill="none" stroke="var(--border)" />
        <circle :cx="l.ax" :cy="l.ay" r="3" :fill="color(l.node.kind)" stroke="var(--canvas)" />
        <rect :x="l.x - (l.side < 0 ? l.room : 0)" :y="l.y - 19" :width="l.room" height="38" fill="transparent" />
        <text :x="l.x" :y="l.y - 8" font-size="13">{{ l.text }}</text>
        <text :x="l.x" :y="l.y + 9" font-size="11" class="bytes">
          {{ formatSize(l.node.size) }} · {{ percent(l.node) }}
        </text>
      </g>
      <circle
        v-if="marker"
        :cx="marker.x"
        :cy="marker.y"
        r="6"
        fill="var(--text)"
        stroke="var(--canvas)"
        stroke-width="2"
        pointer-events="none"
      />
      <g
        v-if="radial"
        role="button"
        class="hub"
        tabindex="0"
        :aria-label="en ? 'Go up' : '返回上级'"
        :transform="'translate(' + rings.cx + ',' + rings.cy + ')'"
        text-anchor="middle"
        @click="emit('up')"
        @keydown.enter.space.prevent="emit('up')"
      >
        <circle :r="Math.max(0, rings.inner - 2)" />
        <text y="-10" font-size="12" class="bytes">{{ center.title }}</text>
        <text y="11" :font-size="center.px">{{ center.data }}</text>
      </g>
    </svg>
    <div v-if="hovered" class="tip" :style="{ left: tip.x + 'px', top: tip.y + 'px' }">
      <b>{{ name(hovered) }}</b>
      <div>
        {{ formatSize(hovered.size) }} · {{ percent(hovered) }}
        <span v-if="hovered.dir || hovered.more">
          · {{ hovered.count.toLocaleString() }} {{ en ? 'files' : '个文件' }}</span
        >
      </div>
      <span v-if="!hovered.more"
        ><bdi dir="ltr">{{ hovered.path }}</bdi></span
      >
    </div>
    <div v-else-if="zero" class="tip zero-file" role="status">
      <b>0 B · {{ zero.name }}</b>
    </div>
  </div>
</template>

<style scoped>
.space-map {
  width: 100%;
  height: 100%;
  position: relative;
  min-height: 0;
  min-width: 0;
  overflow: hidden;
  user-select: none;
}
.nothing {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  color: var(--muted);
}
.plot {
  display: block;
  position: absolute;
  inset: 0;
  font-variant-numeric: tabular-nums;
}
.cell,
.hub,
.label {
  cursor: pointer;
  outline: 0;
}
.cell > :first-child {
  stroke: var(--canvas);
  stroke-linejoin: round;
  transition: filter 100ms ease;
}
.cell.branch > :first-child {
  stroke: var(--accent);
  stroke-width: 2;
}
.cell:is(.active, :hover, :focus-visible) > :first-child {
  stroke: var(--text);
  stroke-width: 3.5;
  filter: saturate(1.2) brightness(1.05);
}
.label path,
.label circle {
  pointer-events: none;
}
text {
  fill: #112441;
  dominant-baseline: central;
  pointer-events: none;
  font-weight: 600;
}
.dark text {
  fill: #fff;
}
.bytes {
  opacity: 0.82;
  font-weight: 500;
}
.hub circle {
  fill: var(--canvas);
}
.hub text,
.label text {
  fill: var(--text);
}
.label:hover text {
  fill: var(--accent);
}
.hub:hover circle,
.hub:focus-visible circle {
  fill: var(--hover);
  stroke: var(--accent);
}
.tip {
  position: absolute;
  pointer-events: none;
  max-width: min(262px, calc(100% - 8px));
  border-radius: 7px;
  padding: 9px 12px;
  font-size: 12px;
  line-height: 19px;
  font-variant-numeric: tabular-nums;
  background: #13243bf5;
  color: #fff;
  box-shadow: 0 3px 15px #04173826;
}
.tip b,
.tip > span {
  display: block;
  text-overflow: ellipsis;
  white-space: nowrap;
  overflow: hidden;
}
.tip > span {
  color: #cad5e5;
  direction: rtl;
  text-align: left;
}
.zero-file {
  left: 8px;
  bottom: 8px;
}
@media (prefers-reduced-motion: no-preference) {
  .plot {
    animation: enter-plot 150ms ease-out;
  }
  @keyframes enter-plot {
    from {
      opacity: 0.5;
      transform: scale(0.988);
    }
  }
}
</style>
