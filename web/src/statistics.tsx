import type { ReactNode } from 'react'
import { ArrowUpRight } from 'lucide-react'
import { criteria, criterionKeys, fmt, metricText } from './domain.ts'
import type { Analysis, NodeAnalysis, Weights } from './types.ts'
import { NodeName } from './ui.tsx'

type Row = {
  label: string
  read: (row: NodeAnalysis) => ReactNode
  prominent?: boolean
}

const stats: Row[] = [
  { label: '平均延迟', read: r => metricText('latency_ms', r.summary.latency_ms) },
  { label: '抖动', read: r => metricText('jitter_ms', r.summary.jitter_ms) },
  { label: '丢包率', read: r => metricText('loss_pct', r.summary.loss_pct) },
  { label: '可用率', read: r => metricText('availability', r.summary.availability) },
  { label: 'P50 延迟', read: r => metricText('p50', r.summary.p50) },
  { label: 'P95 延迟', read: r => metricText('p95', r.summary.p95) },
  { label: 'P99 延迟', read: r => metricText('p99', r.summary.p99) },
  { label: '平均吞吐量', read: r => metricText('avg_mbps', r.summary.avg_mbps) },
  { label: '峰值吞吐量', read: r => metricText('peak_mbps', r.summary.peak_mbps) },
  { label: '成功次数', read: r => r.summary.ok.toLocaleString() },
  { label: '失败次数', read: r => r.summary.failed.toLocaleString() },
  { label: '缺测估算', read: r => r.summary.missing.toLocaleString() },
]

const price: Row[] = [
  { label: '综合性价比（满分 100）', read: r => fmt(r.score, 2), prominent: true },
  { label: '月均成本', read: r => '¥' + fmt(r.monthly_cost, 2) },
]

function Matrix({ data, rows, label }: { data: Analysis; rows: Row[]; label: string }) {
  return (
    <div className="table-wrap">
      <table aria-label={label} className="matrix">
        <thead><tr>
          <th>指标</th>
          {data.nodes.map(r => <th key={r.node.id}><NodeName node={r.node} byline={r.node.line} /></th>)}
        </tr></thead>
        <tbody>
          {rows.map(row => (
            <tr key={row.label} className={row.prominent ? 'strong-row' : undefined}>
              <th scope="row">{row.label}</th>
              {data.nodes.map(r => <td key={r.node.id}>{row.read(r)}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function SummaryTable({ data, compare = false }: { data: Analysis; compare?: boolean }) {
  const title = compare ? '网络表现与性价比' : '区间统计'
  return (
    <section className="panel">
      <header className="panel-header">
        <h2>{title}</h2>
        {compare && <a className="link" href="#/settings">调整权重<ArrowUpRight size={15} /></a>}
      </header>
      <Matrix data={data} rows={compare ? [...price, ...stats] : stats} label={title} />
    </section>
  )
}

export function PeakTable({ data }: { data: Analysis }) {
  const { peak_start, peak_end } = data.settings
  return (
    <section className="panel">
      <header className="panel-header">
        <h2>高峰与非高峰</h2>
        <a className="link" href="#/settings" title="调整晚高峰时段">
          {peak_start} – {peak_end <= peak_start ? '次日 ' : ''}{peak_end}（北京）<ArrowUpRight size={15} />
        </a>
      </header>
      <div className="table-wrap">
        <table aria-label="高峰与非高峰对比" className="responsive">
          <thead><tr>
            <th>节点</th><th>时段</th><th>延迟</th><th>抖动</th><th>丢包率</th><th>可用率</th>
            <th>平均吞吐量</th><th>失败 / 缺测</th>
          </tr></thead>
          <tbody>
            {data.nodes.flatMap(r => (['peak', 'off_peak'] as const).map(key => {
              const m = r[key]
              return (
                <tr key={r.node.id + key}>
                  <td><NodeName node={r.node} /></td>
                  <td data-label="时段">{key === 'peak' ? <span className="badge amber">晚高峰</span> : '非高峰'}</td>
                  <td data-label="延迟">{metricText('latency_ms', m.latency_ms)}</td>
                  <td data-label="抖动">{metricText('jitter_ms', m.jitter_ms)}</td>
                  <td data-label="丢包率">{metricText('loss_pct', m.loss_pct)}</td>
                  <td data-label="可用率">{metricText('availability', m.availability)}</td>
                  <td data-label="平均吞吐量">{metricText('avg_mbps', m.avg_mbps)}</td>
                  <td data-label="失败 / 缺测">{m.failed} / {m.missing}</td>
                </tr>
              )
            }))}
          </tbody>
        </table>
      </div>
    </section>
  )
}

export function ScoreExplanation({ weights }: { weights: Weights }) {
  return (
    <div className="score-notes">
      <p>综合分 = Σ（有效分项 × 权重）÷ Σ 有效权重。每项限制在 0–100 分。无可用值及零权重的项不参与计算。主目标没有成功或失败样本时不评分。</p>
      <p>价格按付费周期折算为月均成本。可用率已是百分数。不同节点的缺项可能不同，对比时请结合样本数量与缺测情况。</p>
      <ul>
        {criterionKeys.map(key => (
          <li key={key}><strong>{criteria[key].label} · 权重 {weights[key]}</strong><span>{criteria[key].formula}</span></li>
        ))}
      </ul>
    </div>
  )
}

export function ScoreTable({ data }: { data: Analysis }) {
  const { weights } = data.settings
  const rows: Row[] = criterionKeys.map(key => ({
    label: criteria[key].label + ' × ' + weights[key],
    read: r => fmt(r.components[key], 2),
  }))
  return (
    <section className="panel">
      <header className="panel-header">
        <h2>评分明细</h2>
        <span className="muted">各列为分项原始得分</span>
      </header>
      <Matrix label="评分明细" data={data} rows={rows} />
      <ScoreExplanation weights={weights} />
    </section>
  )
}
