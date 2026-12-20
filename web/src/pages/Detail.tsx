import { Cpu, HardDrive, MemoryStick } from 'lucide-react'
import { ChartPanel, DataNotes, Direction, Filters, SetupPrompt, useAnalysis } from '../analysis.tsx'
import { bj, fmt, monthly, relativeTime } from '../domain.ts'
import { LatestTable } from '../latest.tsx'
import { NodeActions } from '../node-management.tsx'
import type { VPS } from '../types.ts'
import { Meter, NodeStatus } from '../ui.tsx'
import { useConsole } from '../state.tsx'
import { RecentEvents } from './Overview.tsx'

export default function Detail({ node }: { node: VPS }) {
  const { events, session } = useConsole()
  const state = useAnalysis({ nodeId: node.id, includeBandwidth: true })
  const info = node.system
  const hardware = [
    { title: 'CPU', description: `${info.cores} 核 · 负载 ${fmt(info.load1, 2)}`, value: info.cpu_percent, icon: Cpu },
    { title: '内存', description: `${info.memory_mb} MiB`, value: info.memory_percent, icon: MemoryStick },
    { title: '磁盘', description: fmt(info.disk_gb, 1, ' GiB'), value: info.disk_percent, icon: HardDrive },
  ]
  const fields = [
    ['服务商', node.provider], ['地区', node.region], ['线路类型', node.line],
    ['配置', node.config], ['价格', `¥${fmt(node.price, 2)} / ${node.billing_months} 个月`],
    ['月均成本', `¥${fmt(monthly(node), 2)}`], ['到期日期', node.expires],
    ['探针版本', info.version], ['操作系统', info.os], ['处理器', info.cpu],
  ]
  const row = state.report?.nodes[0]

  return (
    <>
      <div className="toolbar">
        <div className="actions">
          <a href="#/nodes" className="link">返回列表</a>
          <NodeStatus node={node} />
          <span className="muted" title={node.last_seen ? bj(node.last_seen) : undefined}>
            {node.last_seen ? '上次心跳 ' : ''}{relativeTime(node.last_seen)}
          </span>
        </div>
        <NodeActions node={node} />
      </div>
      <div className="overview-bottom">
        <section className="panel">
          <header className="panel-header">
            <h2>节点信息</h2>
            <span className="muted">
              {session.demo ? '模拟节点，无探针密钥' : node.revoked ? '密钥已吊销' : '密钥有效'}
            </span>
          </header>
          <dl className="details">
            {fields.map(([key, value]) => (
              <div key={key}><dt>{key}</dt><dd>{value || '—'}</dd></div>
            ))}
          </dl>
        </section>
        <section className="panel">
          <header className="panel-header"><h2>资源使用</h2><span className="muted">末次心跳</span></header>
          <div className="resources">
            {hardware.map(({ title, icon: Icon, description, value }) => (
              <div key={title}>
                <div><Icon size={16} />{title}<span>{node.last_seen > 0 ? description : '暂无数据'}</span></div>
                {node.last_seen > 0 && <Meter value={value} />}
              </div>
            ))}
          </div>
        </section>
      </div>
      {state.target ? (
        <>
          <Filters state={state} bandwidth exporting />
          <Direction target={state.target} />
          <ChartPanel state={state} />
          {row && (
            <section className="panel metric-strip">
              {([
                ['平均延迟', fmt(row.summary.latency_ms, 1, ' ms')],
                ['平均抖动', fmt(row.summary.jitter_ms, 2, ' ms')],
                ['丢包率', fmt(row.summary.loss_pct, 2, '%')],
                ['可用率', fmt(row.summary.availability, 2, '%')],
                ['平均吞吐量', fmt(row.summary.avg_mbps, 1, ' Mbps')],
                ['缺测估算', String(row.summary.missing)],
              ]).map(([label, value]) => <div key={label}><span>{label}</span><strong>{value}</strong></div>)}
            </section>
          )}
          <LatestTable nodeId={node.id} />
          {state.report && <DataNotes data={state.report} />}
        </>
      ) : <SetupPrompt nodeId={node.id} />}
      <RecentEvents items={events.filter(item => item.node_id === node.id).slice(0, 5)} />
    </>
  )
}
