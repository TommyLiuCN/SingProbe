import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bj, bounds, inputTimestamp, intervalLabel, peakWindows, relativeTime } from '../src/domain.ts'

const hour = 3600
const day = 24 * hour
// 2024-03-01 00:00 in Beijing, independent of the host's local time zone.
const midnight = Date.UTC(2024, 1, 29, 16) / 1000

test('北京时间在 UTC 16 点换日，保留闰日和秒', () => {
  assert.equal(bj(0), '1970-01-01 08:00:00')
  assert.equal(bj(midnight - 1), '2024-02-29 23:59:59')
  assert.equal(bj(midnight, 'day'), '2024-03-01')
  assert.equal(bj(midnight + 61, 'clock'), '00:01:01')
  assert.equal(bj(midnight + 61, 'time'), '00:01')
  assert.equal(bj(midnight + 61, 'short'), '03-01 00:01')
})

test('自定义时间以北京时间解析，分钟输入可往返', () => {
  assert.equal(inputTimestamp('1970-01-01T08:00'), 0)
  assert.equal(inputTimestamp('2024-02-29T23:59'), midnight - 60)
  assert.equal(bj(midnight, 'input'), '2024-03-01T00:00')
  for (const ts of [midnight - 60, midnight, midnight + 155 * day + 19 * hour]) {
    assert.equal(inputTimestamp(bj(ts, 'input')), ts)
  }
})

test('拒绝自动进位的日期、越界时间和非分钟输入', () => {
  for (const value of [
    '', '2023-02-29T12:00', '2024-04-31T12:00', '2024-01-01T24:00',
    '2024-01-01T12:60', '2024-01-01T12:00Z', '2024-01-01T12:00:00', '2024-01-01 12:00',
  ]) assert.ok(Number.isNaN(inputTimestamp(value)), value)
})

test('心跳时间区分尚未接入、轻微时钟偏差及各单位边界', () => {
  assert.equal(relativeTime(0, midnight), '暂无心跳')
  assert.equal(relativeTime(midnight + 10, midnight), '刚刚')
  assert.equal(relativeTime(midnight - 10, midnight), '10 秒前')
  assert.equal(relativeTime(midnight - 60, midnight), '1 分钟前')
  assert.equal(relativeTime(midnight - hour, midnight), '1 小时前')
  assert.equal(relativeTime(midnight - day, midnight), '02-29 00:00')
})

test('高峰窗口按查询范围裁剪，端点相接不产生零长度区间', () => {
  const peak = { peak_start: '19:00', peak_end: '23:00' }
  const start = midnight + 19 * hour
  const end = midnight + 23 * hour
  assert.deepEqual(peakWindows(midnight, start, peak), [])
  assert.deepEqual(peakWindows(end, midnight + day, peak), [])
  assert.deepEqual(peakWindows(start + 1, end - 1, peak), [[start + 1, end - 1]])
  assert.deepEqual(peakWindows(midnight, midnight + day, peak), [[start, end]])
})

test('跨午夜高峰包含前一天的尾段，并截断最后一天', () => {
  const peak = { peak_start: '22:30', peak_end: '02:15' }
  const start = midnight + 22 * hour + 30 * 60
  const end = midnight + 2 * hour + 15 * 60
  const from = midnight + hour
  const to = midnight + 2 * day + hour
  assert.deepEqual(peakWindows(from, to, peak), [
    [from, end], [start, end + day], [start + day, to],
  ])
})

test('固定时段相对查询时刻滚动，自定义范围保持原端点', () => {
  for (const [period, span] of [
    ['1h', hour], ['6h', 6 * hour], ['24h', day], ['7d', 7 * day], ['30d', 30 * day],
  ] as const) {
    assert.deepEqual(bounds({ period }, midnight), { from: midnight - span, to: midnight })
  }
  assert.deepEqual(bounds({ period: 'custom', from: 0, to: 120 }, midnight), { from: 0, to: 120 })
})

test('采样间隔只换算为整单位', () => {
  assert.equal(intervalLabel(90), '90 秒')
  assert.equal(intervalLabel(300), '5 分钟')
  assert.equal(intervalLabel(hour), '1 小时')
  assert.equal(intervalLabel(2 * day), '2 天')
})
