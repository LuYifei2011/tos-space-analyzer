import type { MapNode } from './model.ts'

interface Rect {
  x: number
  y: number
  w: number
  h: number
}
export interface Tile extends Rect {
  node: MapNode
  depth: number
  header: number
  order: number
}

function bySize(nodes: MapNode[]) {
  return nodes.filter((n) => n.size > 0).sort((a, b) => b.size - a.size)
}
export function sum(nodes: MapNode[]) {
  return nodes.reduce((s, n) => s + n.size, 0)
}

// Each strip occupies the short side. Stop adding nodes once the most
// elongated rectangle in the strip would get worse (squarified treemap).
export function treemap(nodes: MapNode[], width: number, height: number) {
  const result: Tile[] = []
  function place(input: MapNode[], { x, y, w, h }: Rect, depth: number) {
    const items = bySize(input)
    let total = sum(items)
    for (let start = 0; start < items.length && w > 0 && h > 0; ) {
      const left = w >= h
      const scale = total * (left ? h / w : w / h)
      let score = Infinity,
        end = start,
        size = 0
      while (end < items.length) {
        const next = size + items[end].size
        const aspect = Math.max(
          (scale * items[start].size) / (next * next),
          (next * next) / (scale * items[end].size),
        )
        if (aspect > score) break
        score = aspect
        size = next
        end++
      }
      const strip = ((left ? w : h) * size) / total
      let offset = 0
      for (let i = start; i < end; i++) {
        const node = items[i]
        const span = ((left ? h : w) * node.size) / size
        const box = left ? { x, y: y + offset, w: strip, h: span } : { x: x + offset, y, w: span, h: strip }
        const nested = node.children?.some((n) => n.size > 0) && box.w >= 54 && box.h >= 48
        const header = nested ? (depth ? 21 : 25) : 0
        result.push({ ...box, node, header, depth, order: i })
        if (header && node.children) {
          const pad = depth ? 2 : 3
          place(
            node.children,
            { x: box.x + pad, y: box.y + header, w: box.w - pad * 2, h: box.h - header - pad },
            depth + 1,
          )
        }
        offset += span
      }
      if (left) {
        x += strip
        w -= strip
      } else {
        y += strip
        h -= strip
      }
      total -= size
      start = end
    }
  }
  place(nodes, { x: 0, y: 0, w: width, h: height }, 0)
  return result
}

export interface Sector {
  node: MapNode
  depth: number
  order: number
  path: string
  x: number
  y: number
  angle: number
  mid: number
  span: number
  arcWidth: number
  labelWidth: number
  thickness: number
}

const tau = Math.PI * 2
function levels(nodes: MapNode[]): number {
  return nodes.reduce(
    (n, item) => (item.size <= 0 ? n : Math.max(n, 1 + (item.children ? levels(item.children) : 0))),
    0,
  )
}

export function sunburst(nodes: MapNode[], width: number, height: number) {
  const sectors: Sector[] = []
  const radius = Math.max(1, Math.min(width, height) / 2 - 3)
  const inner = Math.min(radius * 0.5, Math.max(46, radius * 0.31))
  const band = (radius - inner) / Math.max(1, levels(nodes))
  const cx = width / 2,
    cy = height / 2
  function point(r: number, a: number) {
    return cx + r * Math.cos(a) + ' ' + (cy + r * Math.sin(a))
  }
  function place(input: MapNode[], start: number, span: number, depth: number) {
    const items = bySize(input)
    const total = sum(items)
    const r = inner + band * depth
    items.forEach((node, order) => {
      const arc = (span * node.size) / total
      const mid = start + arc / 2,
        end = start + arc
      const outer = r + band
      const a = 'A' + outer + ' ' + outer + ' 0 0 1 '
      const b = 'A' + r + ' ' + r + ' 0 0 0 '
      // Two half-arcs also handle folders that occupy the entire circle.
      const path =
        'M' +
        point(outer, start) +
        a +
        point(outer, mid) +
        a +
        point(outer, end) +
        'L' +
        point(r, end) +
        b +
        point(r, mid) +
        b +
        point(r, start) +
        'Z'
      const center = (outer + r) / 2
      const angle = (((mid * 180) / Math.PI + 360) % 180) - 90
      // A tangent label must stay inside both the radial and angular bounds.
      const labelWidth =
        2 *
          Math.min(
            Math.sqrt(Math.max(0, outer ** 2 - (center + 9) ** 2)),
            (center - 9) * Math.tan(Math.min(1.5, arc / 2)),
          ) -
        8
      sectors.push({
        node,
        depth,
        order,
        path,
        mid,
        span: arc,
        arcWidth: arc * center,
        x: cx + center * Math.cos(mid),
        y: cy + center * Math.sin(mid),
        angle,
        labelWidth,
        thickness: band,
      })
      if (node.children) place(node.children, start, arc, depth + 1)
      start = end
    })
  }
  place(nodes, -Math.PI / 2, tau, 0)
  return { sectors, inner, cx, cy, radius }
}

// Collapse single-child ancestors for labels only. On wide screens the first
// branching level can then be read even when its arcs cannot hold text.
export function sideLabels({ sectors, radius, inner, cx, cy }: ReturnType<typeof sunburst>) {
  const room = cx - radius - 44
  if (room < 95 || cy < 70) return []
  const level = sectors.reduce((d, s) => (s.order ? Math.min(d, s.depth) : d), Infinity)
  const labels = []
  for (const side of [-1, 1]) {
    const step = 44
    const group = sectors
      .filter((s) => s.depth === level && Math.cos(s.mid) * side > 0 && s.arcWidth > 4)
      .slice(0, Math.min(6, Math.floor((2 * cy - 12) / step)))
      .sort((a, b) => a.y - b.y)
    let last = 22 - step
    for (const [i, s] of group.entries()) {
      // Branches can end at different radii. Place the dot on the actual
      // outermost arc along this ray, then route the line outside the disk.
      const depth = sectors.reduce(
        (d, arc) => (Math.abs(arc.mid - s.mid) <= arc.span / 2 ? Math.max(d, arc.depth) : d),
        s.depth,
      )
      const edge = inner + s.thickness * (depth + 1)
      const ax = cx + Math.cos(s.mid) * (edge - 3),
        ay = cy + Math.sin(s.mid) * (edge - 3)
      const x = cx + side * (radius + 32)
      const y = Math.min(
        2 * cy - 22 - (group.length - 1 - i) * step,
        Math.max(last + step, cy + Math.sin(s.mid) * (radius - 12)),
      )
      const joint = x - side * 24
      const line =
        'M' + ax + ' ' + ay + 'C' + joint + ' ' + ay + ' ' + joint + ' ' + y + ' ' + (x - side * 6) + ' ' + y
      labels.push({ node: s.node, side, ax, ay, x, y, room, line })
      last = y
    }
  }
  return labels
}
