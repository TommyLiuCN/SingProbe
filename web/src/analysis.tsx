import { useState } from 'react'
import type { ReactNode } from 'react'
import { CalendarDays, Download, FileChartColumn, FileJson2, FileSpreadsheet, Plus, Server, Target as TargetIcon } from 'lucide-react'
import { download, get } from './api.ts'
import {
  analysisQuery, bj, bounds, defaultTarget, endpoint, inputTimestamp, intervalLabel,
  kinds, metricOptions, metrics, now, periods, targetLabel,
} from './domain.ts'
import type { MetricKey, Period, TimeRange } from './domain.ts'
import { TrendChart } from './charts.tsx'
import { useConsole, useMutation, useQuery } from './state.tsx'
import type { Analysis, Target } from './types.ts'
import { Dialog, DialogActions, Empty, ErrorNotice, Loading, Segments, Select } from './ui.tsx'

type Options = {
  initial?: Exclude<Period, 'custom'>
  nodeId?: number
  includeBandwidth?: boolean
  chooseNodes?: boolean
}

export function useAnalysis({ initial = '24h', nodeId, includeBandwidth = false, chooseNodes = false }: Options = {}) {
  const { nodes, targets, revision } = useConsole()
  const [range, setRange] = useState<TimeRange>({ period: initial })
  const [chosenTarget, setTarget] = useState<number>()
  const [chosenBandwidth, setBandwidth] = useState<number>()
  const [chosenNodes, setNodes] = useState<number[]>()
  const choices = targets.filter(t => !nodeId || t.node_ids.includes(nodeId))
  const target = choices.find(t => t.id === chosenTarget) ?? defaultTarget(choices)
  const eligible = nodes.filter(n => target?.node_ids.includes(n.id) && (!nodeId || n.id === nodeId))
  const selected = eligible.filter(node => !chooseNodes || !chosenNodes || chosenNodes.includes(node.id))
  const bandwidthChoices = (!includeBandwidth || target?.kind === 'throughput' ? [] : choices)
    .filter(t => t.kind === 'throughput' && selected.every(node => t.node_ids.includes(node.id)))
  const bandwidth = chosenBandwidth === 0 ? undefined :
    bandwidthChoices.find(t => t.id === chosenBandwidth) ?? bandwidthChoices.find(t => t.enabled)
  const { from, to } = bounds(range)
  // Do not create artificial gaps between results of infrequent tasks.
  const span = to - from
  const automaticStep = span <= 3600 ? 15 : span <= 21600 ? 60 : span <= 86400 ? 300
    : span <= 604800 ? 1800 : span <= 2592000 ? 3600 : Infinity
  const selection = target && selected.length ? {
    targetId: target.id,
    nodeIds: selected.map(n => n.id),
    bandwidthTargetId: bandwidth?.id,
    step: target.interval_sec > automaticStep ? target.interval_sec : undefined,
  } : null
  const key = selection ? JSON.stringify([selection, range]) : null
  const result = useQuery(key, revision, async signal => {
    const query = analysisQuery(selection!, range)
    const report = await get<Analysis>('/analysis?' + query, signal)
    return { report, query }
  })
  function chooseTarget(id: number) {
    setTarget(id)
    setBandwidth(undefined)
    setNodes(undefined)
  }
  return {
    ...result,
    report: result.data?.report,
    query: result.data?.query,
    eligible,
    nodeIds: selected.map(n => n.id),
    chooseNodes: setNodes,
    choices, target, chooseTarget, range, setRange, bandwidth, bandwidthChoices, setBandwidth,
  }
}

export type AnalysisState = ReturnType<typeof useAnalysis>

export function SetupPrompt({ nodeId }: { nodeId?: number }) {
  const { nodes, session } = useConsole()
  const exists = nodes.length > 0
  return (
    <section className="panel">
      <Empty
        icon={exists ? TargetIcon : Server}
        title={exists ? (nodeId ? '此节点尚未关联监测目标' : '尚未设置监测目标') : '尚未接入 VPS'}
        note={exists ? '添加已授权的单个服务，并在探针允许列表中配置对应主机。' : '添加节点后，使用独立密钥连接第一台 Linux 探针。'}
        action={!session.demo && (
          <a className="btn primary" href={exists ? '#/monitor?tab=targets' : '#/nodes'}>
            <Plus size={16} />{exists ? '管理目标' : '添加节点'}
          </a>
        )}
      />
    </section>
  )
}

export function RangePicker({ state, custom = false, live = false }: {
  state: AnalysisState
  custom?: boolean
  live?: boolean
}) {
  const { range, setRange } = state
  const [dialog, setDialog] = useState(false)
  const [message, setMessage] = useState('')
  const { from, to } = bounds(range)
  const presets: Period[] = live ? ['1h', '6h', '24h'] : ['1h', '6h', '24h', '7d', '30d']
  if (custom) presets.push('custom')

  return (
    <>
      <Select
        icon={CalendarDays}
        aria-label="时间范围"
        className="range-select"
        value={range.period}
        onChange={event => {
          const period = event.target.value as Period
          if (period === 'custom') {
            setMessage('')
            setDialog(true)
          } else setRange({ period })
        }}
      >
        {presets.map(key => <option key={key} value={key}>{key === 'custom' ? '自定义' : '最近 ' + periods[key]}</option>)}
      </Select>
      {range.period === 'custom' && (
        <button type="button" className="btn" onClick={() => { setMessage(''); setDialog(true) }}>
          {bj(from, 'short')} – {bj(to, 'short')}
        </button>
      )}
      {dialog && (
        <Dialog title="自定义时间范围" close={() => setDialog(false)}>
          <form
            className="form"
            onSubmit={event => {
              event.preventDefault()
              const fields = new FormData(event.currentTarget)
              const start = inputTimestamp(String(fields.get('start')))
              const end = inputTimestamp(String(fields.get('end')))
              if (!(start >= 0 && end > start)) return setMessage('请选择有效时间，结束时间应晚于开始时间')
              if (end > now() + 60) return setMessage('结束时间不能晚于当前时间')
              if (end - start > 730 * 86400) return setMessage('单次查询最长 730 天')
              setRange({ period: 'custom', from: start, to: end })
              setDialog(false)
            }}
          >
            <p>北京时间（UTC+8），包含开始时间，不包含结束时间。</p>
            <label>开始时间<input required name="start" type="datetime-local" defaultValue={bj(from, 'input')} /></label>
            <label>结束时间<input required name="end" type="datetime-local" defaultValue={bj(to, 'input')} /></label>
            <ErrorNotice error={message} />
            <DialogActions cancel={() => setDialog(false)} submit="应用范围" busy={false} />
          </form>
        </Dialog>
      )}
    </>
  )
}

export function TargetSelect({ state }: { state: AnalysisState }) {
  return (
    <Select
      icon={TargetIcon}
      aria-label="监测目标"
      className="target-select"
      value={state.target?.id}
      onChange={event => state.chooseTarget(Number(event.target.value))}
    >
      {state.choices.map(t => <option value={t.id} key={t.id}>{targetLabel(t)}</option>)}
    </Select>
  )
}

export function Filters({ state, bandwidth = false, exporting = false, live = false }: {
  state: AnalysisState
  bandwidth?: boolean
  exporting?: boolean
  live?: boolean
}) {
  return (
    <div className="filters">
      <TargetSelect state={state} />
      {bandwidth && state.target.kind !== 'throughput' && (
        <Select
          aria-label="下载目标"
          value={state.bandwidth?.id ?? 0}
          onChange={event => state.setBandwidth(Number(event.target.value))}
        >
          <option value={0}>不计下载速率</option>
          {state.bandwidthChoices.map(t => <option key={t.id} value={t.id}>下载 · {targetLabel(t)}</option>)}
        </Select>
      )}
      <RangePicker state={state} custom={!live} live={live} />
      {exporting && <ExportButton state={state} />}
    </div>
  )
}

function ExportButton({ state }: { state: AnalysisState }) {
  const [current, setCurrent] = useState(state.data)
  const [open, setOpen] = useState(false)
  const { error, busy, run } = useMutation()
  const { notify } = useConsole()
  const formats = [
    { kind: 'csv', icon: FileSpreadsheet, label: 'CSV 数据' },
    { kind: 'json', icon: FileJson2, label: 'JSON 数据' },
    { kind: 'html', icon: FileChartColumn, label: 'HTML 评测报告' },
  ] as const
  return (
    <>
      <button
        type="button"
        className="btn primary"
        disabled={!state.data}
        onClick={() => { setCurrent(state.data); setOpen(true) }}
      ><Download size={16} />导出</button>
      {open && current && (
        <Dialog title="导出评测数据" close={() => setOpen(false)} busy={busy}>
          <p>{current.report.demo && '模拟数据 · '}{targetLabel(current.report.target)} · {current.report.nodes.length} 个节点</p>
          <p className="muted">{bj(current.report.from)} – {bj(current.report.to)}（北京）</p>
          <div className="download-options">
            {formats.map(({ kind, icon: Icon, label }) => (
              <button
                className="btn"
                type="button"
                key={kind}
                disabled={busy}
                onClick={() => void run(async () => {
                  const prefix = current.report.demo ? 'SingProbe-demo-' : 'SingProbe-'
                  await download(current.query, kind, prefix + bj(current.report.to, 'day'))
                  notify(label + '已生成')
                  setOpen(false)
                })}
              ><Icon size={20} />{label}</button>
            ))}
          </div>
          <ErrorNotice error={error} />
        </Dialog>
      )}
    </>
  )
}

export function Direction({ target }: { target: Target }) {
  const peer = <code>{endpoint(target)}</code>
  return (
    <span className="direction">
      <strong>{kinds[target.kind]} · IPv{target.family}</strong>
      {target.kind === 'throughput' ? <>{peer} → VPS（下载）</> : <>VPS → {peer}</>}
      <span>每 {intervalLabel(target.interval_sec)} 一次</span>
      {!target.enabled && <span className="badge amber">已停用</span>}
    </span>
  )
}

export function ChartPanel({ state, title = '网络质量趋势', overview = false, extra }: {
  state: AnalysisState
  title?: string
  overview?: boolean
  extra?: ReactNode
}) {
  const [metric, setMetric] = useState<MetricKey>()
  const { target, report, bandwidth } = state
  const options = metricOptions(target, Boolean(bandwidth))
  const active = metric && options.includes(metric) ? metric : options[0]
  return (
    <section className="panel chart-panel">
      <header className="panel-header">
        <h2>{title}</h2>
        <div className="chart-tools">
          <Segments
            label="图表指标"
            options={options.map(value => ({ value, label: metrics[value].label }))}
            value={active}
            onChange={setMetric}
          />
          {overview && <><TargetSelect state={state} /><RangePicker state={state} /></>}
          {extra}
        </div>
      </header>
      <ErrorNotice error={state.error} retry={state.reload} />
      {state.loading && <Loading />}
      {report && (
        <TrendChart
          key={report.nodes.map(n => n.node.id).join(',') + ':' + report.target.id}
          data={report}
          metric={active}
        />
      )}
      {!report && !state.error && !state.loading && <Empty title="请选择至少一个节点" />}
    </section>
  )
}

export function DataNotes({ data }: { data: Analysis }) {
  return (
    <p className="data-notes">
      北京时间 {bj(data.from)} – {bj(data.to)}，每 {intervalLabel(data.step)} 汇总。
      成功数 ÷（成功数 + 失败数）为可用率，缺测按采样计划估算并从分母排除。
      “—” 表示无有效样本或该服务不提供此指标。
      {data.retained_from != null && data.retained_from > data.from && '较早记录已按保留策略清理，已清理时段不计入缺测估算。'}
      {data.archived && '此区间包含归档数据，延迟分位数使用 0.1 ms 分箱近似。'}
    </p>
  )
}
