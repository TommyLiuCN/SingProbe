import { useEffect, useId, useMemo, useRef, useState } from 'react'
import type { ECharts, EChartsCoreOption } from 'echarts/core'
import { ChartNoAxesCombined } from 'lucide-react'
import { bj, fmt, metrics, metricText, peakWindows } from './domain.ts'
import type { MetricKey } from './domain.ts'
import type { Analysis, Measure, NodeAnalysis } from './types.ts'
import { useConsole } from './state.tsx'
import { Empty, ErrorNotice, Loading } from './ui.tsx'

const light = ['#246df3', '#08b69d', '#8857ed', '#f69025', '#e14966', '#357cb3', '#bc56aa', '#65893a']
const darkMode = ['#5f99ff', '#27d6bc', '#ac8cff', '#ffb856', '#ff8299', '#63bce5', '#fa80dd', '#afd677']

function chartColors(dark: boolean) {
  return {
    colors: dark ? darkMode : light,
    text: dark ? '#a2b1c9' : '#74859e',
    line: dark ? '#2d425c' : '#e2e9f2',
    bg: dark ? '#15253b' : '#ffffff',
  }
}

export function nodeColor(id: number, dark: boolean) {
  const colors = chartColors(dark).colors
  return colors[(id - 1) % colors.length]
}

function Plot({ label, option, height }: { label: string; option: EChartsCoreOption; height?: number }) {
  const element = useRef<HTMLDivElement>(null)
  const chart = useRef<ECharts | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let stopped = false
    const container = element.current!
    const observer = new ResizeObserver(() => chart.current?.resize())
    void import('./engine.ts').then(({ init }) => {
      if (stopped) return
      chart.current = init(container, undefined, { renderer: 'canvas' })
      observer.observe(container)
      setLoading(false)
    }).catch(() => { if (!stopped) setError('图表组件加载失败') })

    return () => {
      stopped = true
      observer.disconnect()
      chart.current?.dispose()
      chart.current = null
    }
  }, [])

  useEffect(() => {
    if (chart.current) chart.current.setOption(option, { notMerge: true })
  }, [loading, option])

  return (
    <div className="plot-box">
      <div ref={element} className="plot" role="img" aria-label={label} style={{ height }} />
      {loading && !error && <Loading text="绘制趋势图" />}
      <ErrorNotice error={error} retry={() => location.reload()} />
    </div>
  )
}

function tooltip() {
  return {
    renderMode: 'richText',
    backgroundColor: '#112440',
    borderWidth: 0,
    textStyle: { color: '#f5f8fe', fontSize: 12, fontFamily: 'sans-serif', lineHeight: 21 },
    padding: [9, 14],
    confine: true,
    transitionDuration: 0,
  }
}

interface AxisItem {
  value: [number, Measure]
  seriesName: string
  marker: string
}

// The chart time axis uses Beijing wall time encoded in UTC coordinates so
// ticks stay aligned to hours on clients in any host timezone.
const shifted = (ts: number) => (ts + 8 * 3600) * 1000
const unshift = (ms: number) => ms / 1000 - 8 * 3600

function trendOption(data: Analysis, metric: MetricKey, dark: boolean, hidden: number[], small: boolean) {
  const { text, line, bg } = chartColors(dark)
  const { from, to, settings } = data
  const key = metrics[metric]
  const duration = to - from
  const windows = duration <= 7 * 86400 ? peakWindows(from, to, settings) : []
  const formatTime = duration > 86400 ? 'day' : duration <= 1800 ? 'clock' : 'time'
  const selected = data.nodes.filter(row => !hidden.includes(row.node.id))
  const unit = key.unit === '%' ? '%' : ' ' + key.unit
  return {
    animation: false,
    useUTC: true,
    grid: {
      left: small ? 4 : 0, right: small ? 10 : 20, top: 16, bottom: 4,
      outerBoundsMode: 'same', outerBoundsContain: 'axisLabel',
    },
    textStyle: { fontFamily: 'Inter Variable, sans-serif' },
    tooltip: {
      ...tooltip(),
      trigger: 'axis',
      axisPointer: { type: 'line', lineStyle: { color: '#889bb8', type: 'dashed' } },
      formatter: (items: AxisItem[]) => {
        if (!items.length) return ''
        const top = bj(unshift(items[0].value[0]), 'full')
        const lines = items.map(p => {
          const safe = p.seriesName.replace(/[{}\r\n]/g, '').slice(0, 32)
          return `${p.marker} ${safe}    ${metricText(metric, p.value[1])}`
        })
        return [top, ...lines].join('\n')
      },
    },
    xAxis: {
      type: 'time',
      min: shifted(from), max: shifted(to),
      splitNumber: small ? 4 : 10,
      axisTick: { show: false },
      axisLine: { lineStyle: { color: line } },
      axisLabel: {
        hideOverlap: true, color: text, fontSize: 11.5, margin: 15,
        formatter: (v: number) => {
          const date = bj(unshift(v), formatTime)
          return formatTime === 'day' ? date.slice(5) : date
        },
      },
    },
    yAxis: {
      type: 'value',
      min: metric === 'availability' ? (values: { min: number }) => Math.max(0, Math.floor(values.min) - 1) : 0,
      max: metric === 'availability' ? 100 : undefined,
      splitNumber: 5,
      axisLabel: { color: text, fontSize: 11.5, margin: small ? 8 : 14, formatter: '{value}' + unit },
      splitLine: { lineStyle: { type: 'dashed', color: line } },
    },
    series: selected.map((row, index) => {
      const color = nodeColor(row.node.id, dark)
      const points = row.series.map(p => [shifted(p.at), p[metric]])
      const populated = points.filter(p => p[1] != null).length
      return {
        type: 'line',
        name: row.node.name,
        data: points,
        showSymbol: populated < 40 || populated * 2 < points.length,
        showAllSymbol: true,
        symbol: 'circle',
        symbolSize: 5,
        smooth: 0.12,
        connectNulls: false,
        lineStyle: { width: small ? 1.8 : 2.2, color, type: index >= 8 ? 'dashed' : 'solid', cap: 'round' },
        itemStyle: { color, borderColor: bg, borderWidth: 1 },
        areaStyle: selected.length === 1 ? { color, opacity: 0.075 } : undefined,
        emphasis: { focus: 'series' },
        markArea: index === 0 && windows.length ? {
          silent: true,
          itemStyle: { color: dark ? 'rgba(250,181,69,.066)' : 'rgba(243,164,44,.067)' },
          label: { show: false },
          data: windows.map(([a, b]) => [{ xAxis: shifted(a) }, { xAxis: shifted(b) }]),
        } : undefined,
      }
    }),
  }
}

export function TrendChart({ data, metric }: { data: Analysis; metric: MetricKey }) {
  const { dark } = useConsole()
  const [hidden, setHidden] = useState<number[]>([])
  const [small, setSmall] = useState(() => window.innerWidth < 700)
  useEffect(() => {
    const query = matchMedia('(max-width: 699px)')
    const check = () => setSmall(query.matches)
    query.addEventListener('change', check)
    return () => query.removeEventListener('change', check)
  }, [])
  const visible = data.nodes.filter(row => !hidden.includes(row.node.id)).length
  const option = useMemo(() => trendOption(data, metric, dark, hidden, small), [data, metric, dark, hidden, small])
  const any = data.nodes.some(row => row.series.some(p => p[metric] != null))
  const hasPeak = data.to - data.from <= 7 * 86400 && peakWindows(data.from, data.to, data.settings).length > 0
  if (!any) {
    return (
      <Empty
        icon={ChartNoAxesCombined}
        title={`该时段暂无${metrics[metric].label}数据`}
        note="检查目标与探针状态，或选择其他时段。缺测不会按零值绘制。"
      />
    )
  }
  return (
    <div className="trend">
      <div className="legend">
        {data.nodes.map((row, index) => {
          const { id, name } = row.node
          const enabled = !hidden.includes(id)
          return (
            <button
              key={id}
              type="button"
              aria-pressed={enabled}
              disabled={enabled && visible <= 1}
              onClick={() => setHidden(enabled ? [...hidden, id] : hidden.filter(v => v !== id))}
            >
              <i style={{ color: nodeColor(id, dark) }} className={index >= 8 ? 'dashed' : ''} />
              {name}
            </button>
          )
        })}
        {hasPeak && (
          <span className="peak-key" title={data.settings.peak_start + ' – ' + data.settings.peak_end}>
            <i />晚高峰
          </span>
        )}
      </div>
      <Plot label={`网络${metrics[metric].label}趋势`} option={option} />
    </div>
  )
}

function heatData(row: NodeAnalysis) {
  const days: string[] = []
  const cells = new Map<number, { n: number; sum: number }>()
  for (const p of row.series) {
    const day = bj(p.at, 'day')
    if (days[days.length - 1] !== day) days.push(day)
    if (p.latency_ms == null || !p.ok) continue
    const key = 24 * (days.length - 1) + Math.floor((p.at + 8 * 3600) / 3600) % 24
    const cell = cells.get(key) ?? { n: 0, sum: 0 }
    cell.n += p.ok
    cell.sum += p.latency_ms * p.ok
    cells.set(key, cell)
  }
  const values = Array.from(cells, ([key, val]) => [key % 24, Math.floor(key / 24), val.sum / val.n])
  return { days, values }
}

export function Heatmap({ row, step }: { row: NodeAnalysis; step: number }) {
  const { dark } = useConsole()
  const { bg, text, line } = chartColors(dark)
  const { days, values } = useMemo(() => heatData(row), [row])
  if (step > 3600) return <Empty title="采样粒度超过一小时" note="选择 30 天以内的时段，查看按小时汇总的延迟。" />
  if (!values.length) return <Empty title="当前时段没有有效延迟" />
  const max = Math.max(1, Math.ceil(Math.max(...values.map(v => v[2]))))
  const min = Math.floor(Math.min(...values.map(v => v[2]), max - 1))
  const option = {
    animation: false,
    tooltip: {
      ...tooltip(),
      formatter: ({ value }: { value: number[] }) =>
        `${days[value[1]]}  ${String(value[0]).padStart(2, '0')}:00\n平均延迟    ${fmt(value[2], 1, ' ms')}`,
    },
    grid: { top: 6, bottom: 82, left: 49, right: 9 },
    xAxis: {
      type: 'category',
      data: Array.from({ length: 24 }, (_, i) => String(i).padStart(2, '0')),
      axisLabel: { color: text, fontSize: 11 },
      axisLine: { show: false }, axisTick: { show: false },
    },
    yAxis: {
      type: 'category', inverse: true, data: days.map(day => day.slice(5)),
      axisLabel: { color: text, fontSize: 11 },
      axisLine: { show: false }, axisTick: { show: false },
      splitArea: { show: true, areaStyle: { color: [line] } },
    },
    visualMap: {
      min, max, orient: 'horizontal', left: 'center', bottom: 8,
      itemWidth: 10, itemHeight: 125, text: [max + ' ms', min + ' ms'],
      textStyle: { color: text }, inRange: { color: ['#417df3', '#55cddc', '#f9d980', '#f06d52'] },
    },
    series: [{
      type: 'heatmap', data: values,
      itemStyle: { borderColor: bg, borderWidth: 2, borderRadius: 3 },
      emphasis: { itemStyle: { borderColor: text, borderWidth: 2 } },
    }],
  }
  return <Plot option={option} label={row.node.name + '延迟热力图'} height={Math.max(175, 90 + days.length * 20)} />
}

export function Spark({ points }: { points: Measure[] }) {
  const id = useId()
  const valid = points.filter(v => v != null)
  if (valid.length < 2) return null
  const low = Math.min(...valid)
  const high = Math.max(...valid)
  const lines: string[][] = [[]]
  points.forEach((v, i) => {
    if (v == null) {
      if (lines[lines.length - 1].length) lines.push([])
      return
    }
    const x = 100 * i / (points.length - 1)
    const y = low === high ? 16 : 27 - (v - low) / (high - low) * 22
    lines[lines.length - 1].push(x.toFixed(1) + ',' + y.toFixed(1))
  })
  return (
    <svg className="spark" viewBox="0 0 100 36" preserveAspectRatio="none" aria-hidden="true">
      <defs>
        <linearGradient id={id} x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stopColor="currentColor" stopOpacity=".22" />
          <stop offset="100%" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
      </defs>
      {lines.filter(line => line.length > 1).map((line, index) => (
        <g key={index}>
          <polygon
            points={line[0].split(',')[0] + ',36 ' + line.join(' ') + ' ' + line[line.length - 1].split(',')[0] + ',36'}
            fill={`url(#${id})`}
          />
          <polyline points={line.join(' ')} fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" />
        </g>
      ))}
    </svg>
  )
}
