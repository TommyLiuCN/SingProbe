import { Activity, ArrowDownToLine, ArrowUpDown, Gauge, Server, ShieldCheck, WifiOff } from 'lucide-react'
import { ChartPanel, SetupPrompt, useAnalysis } from '../analysis.tsx'
import { Spark } from '../charts.tsx'
import { bj, combined, fmt, incidentLabels, metricText, metrics, relativeTime, sparkValues } from '../domain.ts'
import type { MetricKey } from '../domain.ts'
import { useConsole } from '../state.tsx'
import type { Incident, NodeAnalysis } from '../types.ts'
import { Empty, EventIcon, More, NodeName, NodeStatus } from '../ui.tsx'

const cards = {
  latency_ms: { title: '平均延迟', icon: Activity, color: 'green' },
  jitter_ms: { title: '平均抖动', icon: ArrowUpDown, color: 'orange' },
  loss_pct: { title: '平均丢包率', icon: WifiOff, color: 'orange' },
  availability: { title: '网络可用率', icon: ShieldCheck, color: 'purple' },
  avg_mbps: { title: '平均吞吐量', icon: ArrowDownToLine, color: 'green' },
  peak_mbps: { title: '峰值吞吐量', icon: Gauge, color: 'orange' },
}

function Summary({ rows, keys }: { rows: NodeAnalysis[]; keys: (keyof typeof cards)[] }) {
  const { nodes } = useConsole()
  const online = nodes.filter(node => node.online).length
  return (
    <section className="summaries" aria-label="关键指标">
      <div className="panel summary blue">
        <div><span><Server size={18} /></span>在线节点</div>
        <div className="stat">
          <strong>{online}</strong><span>/ {nodes.length}</span>
          <svg className="ring" viewBox="0 0 52 52" aria-hidden="true">
            <circle cx="26" cy="26" r="21" className="ring-track" />
            <circle
              cx="26" cy="26" r="21" pathLength="100"
              transform="rotate(-90 26 26)" strokeDasharray={100 * online / (nodes.length || 1) + ' 100'}
            />
          </svg>
        </div>
      </div>
      {keys.map(key => {
        const { title, icon: Icon, color } = cards[key]
        const value = combined(rows.map(r => r.summary), key)
        return (
          <div key={key} className={'panel summary ' + color} title={key === 'availability' ? '所选目标各节点的总成功数 ÷ 总测试次数，排除缺测' : '所选目标各节点有效统计值的算术平均'}>
            <div><span><Icon size={18} /></span>{title}</div>
            <div className="stat">
              <strong>{fmt(value, metrics[key].digits)}</strong>
              {value != null && <span>{metrics[key].unit}</span>}
              <Spark points={sparkValues(rows, key)} />
            </div>
          </div>
        )
      })}
    </section>
  )
}

export function RecentEvents({ items }: { items: Incident[] }) {
  const { nodes } = useConsole()
  return (
    <section className="panel recent-events">
      <header className="panel-header"><h2>近期事件</h2><More to="/events" /></header>
      {!items.length && <Empty title="暂无事件" />}
      <ul>
        {items.map(item => {
          const node = nodes.find(n => n.id === item.node_id)
          return (
            <li key={item.id}>
              <EventIcon event={item} />
              <div>
                <strong>{incidentLabels[item.kind] ?? item.kind}{item.resolved_at > 0 && <small>已恢复</small>}</strong>
                <span>{node?.name || '已删除节点'}</span>
              </div>
              <time title={bj(item.started_at)}>{relativeTime(item.started_at)}</time>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

export function Overview() {
  const { nodes, events } = useConsole()
  const state = useAnalysis()
  const { target, report } = state
  if (!target) return <SetupPrompt />
  const throughput = target.kind === 'throughput'
  const second = target.kind === 'icmp' ? 'loss_pct' : 'jitter_ms'
  const keys: (keyof typeof cards)[] = throughput
    ? ['avg_mbps', 'peak_mbps', 'availability']
    : ['latency_ms', second, 'availability']
  const columns: MetricKey[] = throughput ? keys : ['latency_ms', 'jitter_ms', 'loss_pct', 'availability']
  const rows = report?.nodes ?? []

  return (
    <>
      <Summary rows={rows} keys={keys} />
      <ChartPanel state={state} overview />
      <div className="overview-bottom">
        <section className="panel node-overview">
          <header className="panel-header">
            <h2>节点状态</h2>
            <More to="/nodes">全部节点</More>
          </header>
          <div className="table-wrap">
            <table className="responsive" aria-label="节点网络状态">
              <thead><tr>
                <th>节点名称</th><th>状态</th>
                {columns.map(key => <th key={key}>{metrics[key].label}</th>)}
              </tr></thead>
              <tbody>
                {nodes.slice(0, 5).map(node => {
                  const r = rows.find(row => row.node.id === node.id)
                  return (
                    <tr key={node.id}>
                      <td><NodeName node={node} byline={node.line || node.provider} /></td>
                      <td data-label="状态"><NodeStatus node={node} /></td>
                      {columns.map(key => (
                        <td key={key} data-label={metrics[key].label} title={target.node_ids.includes(node.id) ? undefined : '未关联此目标'}>
                          {metricText(key, r?.summary[key])}
                        </td>
                      ))}
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </section>
        <RecentEvents items={events.slice(0, 3)} />
      </div>
    </>
  )
}
