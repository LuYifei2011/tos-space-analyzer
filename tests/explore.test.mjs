import test from 'node:test'
import assert from 'node:assert/strict'
import { parseQuery } from '../src/explore.ts'

test('the space-explorer question preserves every condition and uses decimal GB', () => {
  const now = new Date(2026, 11, 13, 10, 20, 30)
  const result = parseQuery('影视目录下，超过两年没有修改、单个大于 5GB 的 MKV 文件，一共占用了多少空间？', now)
  assert.deepEqual(result, {
    folder: '影视', before: new Date(2024, 11, 13, 10, 20, 30).getTime() / 1000,
    min: 5_000_000_000, ext: 'mkv',
  })
})

test('relative calendar periods clamp to month end and distinguish changed from unchanged', () => {
  const now = new Date(2024, 2, 31, 18)
  const feb = new Date(2024, 1, 29, 18).getTime() / 1000
  assert.deepEqual(parseQuery('查找“家庭 相册”文件夹内最近一个月更新的照片', now), {
    folder: '家庭 相册', after: feb, kind: 'photo',
  })
  assert.deepEqual(parseQuery('最近一个月没有改动的压缩包', now), { before: feb, kind: 'archive' })
  assert.deepEqual(parseQuery('videos older than 1 year in "Home Movies"', new Date(2024, 1, 29, 15)), {
    kind: 'video', before: new Date(2023, 1, 28, 15).getTime() / 1000, folder: 'Home Movies',
  })
})

test('quoted names stay literal even if they contain syntax, with an explicit date and several extensions', () => {
  const result = parseQuery('folder:"/Media 1" name:"新年, 4K" ext:.JPG, jpeg, min:1.5MiB before:2025-1-1')
  assert.deepEqual(result, {
    folder: '/Media 1', name: '新年, 4K', ext: 'jpg,jpeg', min: 1_572_864,
    before: new Date(2025, 0, 1).getTime() / 1000,
  })
})

test('adjacent Chinese terms do not become part of the filename, and extension alternatives stay grouped', () => {
  assert.deepEqual(parseQuery('文件名包含工作且小于1MB的文档'), { name: '工作', max: 1_000_000, kind: 'document' })
  assert.deepEqual(parseQuery('在影视文件夹下，2021年之前修改的 MP4、MKV 文件共占了多少空间？'), {
    folder: '影视', before: new Date(2021, 0, 1).getTime() / 1000, ext: 'mp4,mkv',
  })
})

test('strict byte limits handle inclusivity and fractional units', () => {
  assert.deepEqual(parseQuery('至少1.001GB 且不超过2GiB的磁盘映像'), {
    min: 1_000_999_999, max: 2_147_483_649, kind: 'disk',
  })
  assert.deepEqual(parseQuery('log files > 0B and smaller than 1.1 KiB'), {
    min: 0, max: 1127, ext: 'log',
  })
})

test('reject unknown conditions, invalid dates and impossible intersections instead of widening the query', () => {
  assert.throws(() => parseQuery('大于 2GB 且没有打开过的文件'), { message: 'QUERY_UNKNOWN' })
  assert.throws(() => parseQuery('videos older than 2 years or music'), { message: 'QUERY_UNKNOWN' })
  assert.throws(() => parseQuery('ext:mkv after:2025-02-29'), { message: 'QUERY_INVALID' })
  assert.throws(() => parseQuery('ext:mkv min:1GB max:900MB'), { message: 'QUERY_CONFLICT' })
  assert.throws(() => parseQuery('目录:照片 folder:影视'), { message: 'QUERY_CONFLICT' })
})
