import { useState } from 'react'
import { ChartPanel, DataNotes, Direction, Filters, SetupPrompt, useAnalysis } from '../analysis.tsx'
import { Heatmap } from '../charts.tsx'
import { PeakTable, SummaryTable } from '../statistics.tsx'
import { NodePicker, Select } from '../ui.tsx'

export default function Trends() {
  const state = useAnalysis({ initial: '7d', chooseNodes: true, includeBandwidth: true })
  const [nodeId, setNodeId] = useState<number>()
  const { target, report, bandwidth } = state
  const row = report?.nodes.find(r => r.node.id === nodeId) ?? report?.nodes[0]
  if (!target) return <SetupPrompt />

  return (
    <>
      <Filters state={state} bandwidth exporting />
      <section className="panel scope">
        <NodePicker nodes={state.eligible} ids={state.nodeIds} change={state.chooseNodes} label="历史节点" />
        <Direction target={target} />
        {bandwidth && <Direction target={bandwidth} />}
      </section>
      <ChartPanel state={state} title="历史网络趋势" />
      {report && (
        <>
          {row && target.kind !== 'throughput' && (
            <section className="panel heatmap">
              <header className="panel-header">
                <h2>延迟热力图</h2>
                <Select aria-label="热力图节点" value={row.node.id} onChange={event => setNodeId(Number(event.target.value))}>
                  {report.nodes.map(r => <option key={r.node.id} value={r.node.id}>{r.node.name}</option>)}
                </Select>
              </header>
              <Heatmap row={row} step={report.step} />
              <p className="muted">横轴为北京时间的小时，纵轴为日期。颜色代表该小时有值样本的平均延迟，空白表示未测得延迟。</p>
            </section>
          )}
          <PeakTable data={report} />
          <SummaryTable data={report} />
          <DataNotes data={report} />
        </>
      )}
    </>
  )
}
