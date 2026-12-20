import { ChartPanel, DataNotes, Direction, Filters, SetupPrompt, useAnalysis } from '../analysis.tsx'
import { PeakTable, ScoreTable, SummaryTable } from '../statistics.tsx'
import { Empty, NodePicker } from '../ui.tsx'

export default function Compare() {
  const state = useAnalysis({ includeBandwidth: true, chooseNodes: true })
  const { report, target, eligible, nodeIds, chooseNodes } = state
  if (!target) return <SetupPrompt />

  return (
    <>
      <Filters state={state} bandwidth exporting />
      <section className="panel scope">
        <NodePicker nodes={eligible} ids={nodeIds} change={chooseNodes} label="选择对比节点" />
        <Direction target={target} />
        {state.bandwidth && <Direction target={state.bandwidth} />}
        {!state.bandwidth && target.kind !== 'throughput' && (
          <p className="muted">可选择一个所有对比节点均已授权的下载目标。未选择时，吞吐量不参与评分。</p>
        )}
      </section>
      {!nodeIds.length ? (
        <section className="panel"><Empty title="请选择对比节点" note="只列出已分配同一目标的节点。" /></section>
      ) : (
        <>
          <ChartPanel state={state} title="多节点趋势" />
          {report && (
            <>
              <SummaryTable data={report} compare />
              <PeakTable data={report} />
              <ScoreTable data={report} />
              <DataNotes data={report} />
            </>
          )}
        </>
      )}
    </>
  )
}
