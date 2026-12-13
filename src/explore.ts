import type { Filter } from './model.ts'

const kinds: Record<string, string> = {
  视频: 'video',
  影片: 'video',
  电影: 'video',
  video: 'video',
  图片: 'photo',
  图像: 'photo',
  照片: 'photo',
  image: 'photo',
  photo: 'photo',
  音频: 'audio',
  音乐: 'audio',
  audio: 'audio',
  music: 'audio',
  压缩包: 'archive',
  压缩文件: 'archive',
  归档: 'archive',
  archive: 'archive',
  文档: 'document',
  document: 'document',
  镜像: 'disk',
  磁盘镜像: 'disk',
  磁盘映像: 'disk',
  disk: 'disk',
  代码: 'code',
  源码: 'code',
  code: 'code',
  其他: 'other',
  other: 'other',
}

const categories = Object.keys(kinds)
  .filter((name) => !/^[a-z]/.test(name))
  .join('|')
const chineseKind = new RegExp('^(' + categories + ')')
const namePart = new RegExp('^([^“”"、，,\\s]+?)(?=并且|且|的(?:' + categories + '|文件))')

// Unknown extensions are always available through .suffix or ext:suffix.
const common = new Set(
  (
    'mkv mp4 avi mov m4v webm flv ts mpg mpeg wmv rmvb srt ass vob m2ts ' +
    'jpg jpeg png heic heif webp raw gif bmp tiff dng svg avif cr2 nef ' +
    'mp3 wav aac flac ogg m4a wma ape aiff zip rar 7z tar gz bz2 xz zst ' +
    'doc docx xls xlsx ppt pptx pdf txt csv md epub log json xml html js py go sql ' +
    'iso img dmg vhd vhdx vmdk qcow2 bak tmp psd db sqlite'
  ).split(' '),
)

// Match one clause from the start of the remaining sentence. The groups are
// direction, quantity, unit, time suffix, then the modification phrase.
const ageZh = new RegExp(
  [
    /^(?:(?:未|没有)(?:修改|更新|改动)\s*(?=超过|至少))?(?:(最近|过去|近|超过|至少)\s*)?/,
    /(\d+|[一二两三四五六七八九]?十[一二三四五六七八九]?|[一二两三四五六七八九])\s*(?:个)?(年|月|周|天|日)\s*/,
    /(以上|以来|[之以]?内|以?前|之前)?\s*/,
    /((?:没有|未曾?|没|不曾)(?:被|再)?\s*(?:修改|更新|改动|变更|动过|改过)|修改|更新|改动|变更)?过?/,
  ]
    .map((part) => part.source)
    .join(''),
)
const ageEn =
  /^(older\s+than|newer\s+than|(?:modified\s+)?in\s+the\s+(?:last|past)|not\s+modified\s+(?:in|for)(?:\s+the\s+(?:last|past))?)\s+(\d+)\s*(years?|months?|weeks?|days?)\b/i
const sizePrefix = new RegExp(
  [
    /^(?:(?:size|大小)\s*[:：]?\s*)?/,
    /(min|max|>=?|<=?|≥|≤|大于等于|小于等于|不小于|不大于|不超过|大于|超过|高于|小于|少于|低于|不到|至少|至多|at\s+least|at\s+most|(?:larger|bigger|greater|smaller|less)\s+than|over|under)/,
    /\s*[:：]?\s*(\d+(?:\.\d+)?)\s*([kmgtp](?:i?b)?|b)(?![a-z])/,
  ]
    .map((part) => part.source)
    .join(''),
  'i',
)

function invalid(): never {
  throw new Error('QUERY_INVALID')
}
function conflict(): never {
  throw new Error('QUERY_CONFLICT')
}

// Convert exact decimal units to integer comparisons. For example 1.1 KiB is
// 1126.4 bytes, so < 1.1 KiB includes files of exactly 1126 bytes.
function sizeLimit(op: string, number: string, unit: string): ['min' | 'max', number] {
  const power = 'bkmgtp'.indexOf(unit[0].toLowerCase())
  const [integer, fraction = ''] = number.split('.')
  const scale = 10n ** BigInt(fraction.length)
  const bytes = BigInt(integer + fraction) * (/i/i.test(unit) ? 1024n : 1000n) ** BigInt(power)
  const floor = Number(bytes / scale)
  const ceil = Number((bytes + scale - 1n) / scale)
  if (!Number.isSafeInteger(ceil + 1)) invalid()
  if (/^(?:>=|≥|至少|不小于|大于等于|以上|at\s+least)$/i.test(op)) {
    if (!ceil) invalid()
    return ['min', ceil - 1]
  }
  if (/^(?:<=|≤|至多|不大于|不超过|小于等于|以下|at\s+most)$/i.test(op)) return ['max', floor + 1]
  if (/^(?:<|max|小于|低于|少于|不到|smaller\s+than|less\s+than|under)$/i.test(op)) return ['max', ceil]
  return ['min', floor]
}

function amount(s: string): number {
  if (/^\d+$/.test(s)) return Number(s)
  const digits = '零一二三四五六七八九'
  const [left, right] = s.replace('两', '二').split('十')
  if (right === undefined) return digits.indexOf(left)
  return (left ? digits.indexOf(left) : 1) * 10 + (right ? digits.indexOf(right) : 0)
}

function cutoff(now: Date, value: string, unit: string): number {
  const n = amount(value)
  if (!Number.isSafeInteger(n) || n < 1) invalid()
  const date = new Date(now)
  // A month before March 31 is the last day of February, not early March.
  if (/^(年|years?|月|months?)$/i.test(unit)) {
    const day = date.getDate()
    date.setMonth(date.getMonth() - n * (/^(年|years?)$/i.test(unit) ? 12 : 1), 1)
    const end = new Date(date.getFullYear(), date.getMonth() + 1, 0).getDate()
    date.setDate(Math.min(day, end))
  } else {
    date.setDate(date.getDate() - n * (/^(周|weeks?)$/i.test(unit) ? 7 : 1))
  }
  if (!(date.getTime() > 0)) invalid()
  return Math.floor(date.getTime() / 1000)
}

function midnight(s: string): number {
  const [year, month, day] = s.split('-').map(Number)
  const d = new Date(year, month - 1, day)
  if (!(d.getTime() > 0) || d.getFullYear() !== year || d.getMonth() + 1 !== month || d.getDate() !== day) invalid()
  return d.getTime() / 1000
}

// Keep the entire input accounted for. Silently skipping an unsupported condition
// would make the resulting byte total look correct for a different question.
export function parseQuery(text: string, now = new Date()): Filter {
  let query = text.trim()
  if (!query) return {}
  if (query.length > 512) invalid()
  const result: Filter = {}

  function put<K extends keyof Filter>(key: K, value: NonNullable<Filter[K]>) {
    if (result[key] !== undefined && result[key] !== value) conflict()
    result[key] = value
  }
  function extension(value: string) {
    const list = value
      .toLowerCase()
      .split(/[,，、]/)
      .map((e) => e.trim().replace(/^\./, ''))
    if (!list.every((e) => /^[a-z0-9_+-]{1,32}$/.test(e))) invalid()
    put('ext', [...new Set(list)].join(','))
  }
  function kind(word: string) {
    const key = word.toLowerCase().replace(/s$/, '')
    if (!Object.hasOwn(kinds, key)) invalid()
    put('kind', kinds[key])
  }
  function literal() {
    const match = query.match(/^(?:"([^"]+)"|“([^”]+)”|'([^']+)'|([^\s,，、。?!？！”“"']+))/)
    if (!match) invalid()
    query = query.slice(match[0].length)
    return match[1] ?? match[2] ?? match[3] ?? match[4]
  }

  function take(pattern: RegExp) {
    const m = query.match(pattern)
    if (m) query = query.slice(m[0].length)
    return m
  }

  while (query) {
    if (take(/^[\s，、,。?？!！]+/) || take(/^(?:请帮我|帮我|查找|找出|查一下|查询|所有|统计|请)/)) continue
    let m
    if ((m = take(/^(folder|path|目录|路径|文件夹|name|文件名|名称)\s*[:：]\s*/i))) {
      put(/^(name|文件名|名称)$/i.test(m[1]) ? 'name' : 'folder', literal())
    } else if (take(/^(?:(?:文件名|名称)(?:中)?包含|named\b|name\s+contains\b)\s*/i)) {
      put('name', take(namePart)?.[1] ?? literal())
    } else if (
      (m = take(
        /^(?:ext|扩展名|后缀名?|格式)\s*(?:为|[:：])\s*(\.?[\w+-]+(?:\s*[,，、]\s*\.?[\w+-]+(?![\w+:：-]))*)/i,
      ))
    ) {
      extension(m[1])
    } else if (take(/^(?:type|kind|类型)\s*(?:为|[:：])\s*/i)) {
      kind(take(chineseKind)?.[1] ?? literal())
    } else if ((m = take(/^(before|after|早于|晚于)\s*[:：]?\s*(\d{4}-\d{1,2}-\d{1,2})/i))) {
      put(/^(before|早于)$/i.test(m[1]) ? 'before' : 'after', midnight(m[2]))
    } else if ((m = take(/^(\d{4}-\d{1,2}-\d{1,2})\s*(?:以|之)?(前|后)(?:修改|更新)?/))) {
      put(m[2] === '前' ? 'before' : 'after', midnight(m[1]))
    } else if ((m = take(/^(\d{4})年(?:以|之)?前(?:修改|更新)?/))) {
      put('before', midnight(m[1] + '-01-01'))
    } else if ((m = take(ageZh))) {
      const recent = /^(最近|过去|近)$/.test(m[1]) || /^(以来|[之以]?内)$/.test(m[4])
      const stale = /^(超过|至少)$/.test(m[1]) || /^(以上|以?前|之前)$/.test(m[4])
      const unchanged = /^[未没不]/.test(m[5])
      if ((recent && stale) || (!recent && !stale && !unchanged)) invalid()
      const inclusive = m[1] === '至少' || m[4] === '以上'
      put(recent && !unchanged ? 'after' : 'before', cutoff(now, m[2], m[3]) + Number(inclusive))
    } else if ((m = take(ageEn))) {
      put(/^(older|not)/i.test(m[1]) ? 'before' : 'after', cutoff(now, m[2], m[3]))
    } else if ((m = take(sizePrefix))) {
      put(...sizeLimit(m[1], m[2], m[3]))
    } else if ((m = take(/^(\d+(?:\.\d+)?)\s*([kmgtp](?:i?b)?|b)\s*(以上|以下)/i))) {
      put(...sizeLimit(m[3], m[1], m[2]))
    } else if (take(/^(?:in|under)\s+(?:folder\s+)?/i)) {
      put('folder', literal())
    } else if ((m = take(/^(?:在|位于)?(?:"([^"]+)"|“([^”]+)”)\s*下/))) {
      put('folder', m[1] ?? m[2])
    } else if (
      (m = take(
        /^(?:在|位于)?(?:"([^"]+)"|“([^”]+)”|([^\s“”"、,，?？<>]+?))\s*(?:目录|文件夹目录|文件夹)(?:之?下|中|里|内)?/,
      ))
    ) {
      put('folder', m[1] ?? m[2] ?? m[3])
    } else if ((m = take(chineseKind))) {
      kind(m[1])
    } else if (take(filler)) {
      continue
    } else if ((m = take(/^(\.?[\w+-]+)/))) {
      const token = m[1].toLowerCase()
      if (Object.hasOwn(kinds, token.replace(/s$/, ''))) kind(token)
      else {
        const values = [token]
        while ((m = take(/^\s*(?:、|或者?|or\b)\s*(\.?[\w+-]+)/i))) values.push(m[1].toLowerCase())
        if (!values.every((e) => e.startsWith('.') || common.has(e))) throw new Error('QUERY_UNKNOWN')
        extension(values.join(','))
      }
    } else throw new Error('QUERY_UNKNOWN')
  }
  if (Object.keys(result).length === 0) throw new Error('QUERY_UNKNOWN')
  if ((result.min ?? -1) + 1 >= (result.max ?? Infinity) || (result.after ?? 0) + 1 >= (result.before ?? Infinity))
    conflict()
  return result
}

const filler =
  /^(?:单个|每个|文件大小|大小|修改时间|最后修改于|一共|总共|合计|总计|共|占用?了?|显示|多少|空间|容量|文件|格式|类型|并且|且|以及|的|有|是|了|在|(?:show|find|me|all|the|files?|and|with|how\s+much\s+space|do|use|occupy)\b)/i
