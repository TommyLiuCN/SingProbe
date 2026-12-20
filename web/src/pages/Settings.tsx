import { useEffect, useState } from 'react'
import { write } from '../api.ts'
import { criteria, criterionKeys } from '../domain.ts'
import { useConsole, useMutation } from '../state.tsx'
import { ScoreExplanation } from '../statistics.tsx'
import type { Settings as Config, Weights } from '../types.ts'
import { ErrorNotice, Submit } from '../ui.tsx'

type Edits = Partial<Omit<Config, 'weights'>> & { weights?: Partial<Weights> }

export default function Settings({ tab }: { tab: string | null }) {
  const { settings, session, notify, refresh } = useConsole()
  const { busy, error, run } = useMutation()
  const retention = tab === 'retention'
  const [edits, setEdits] = useState<Edits>({})
  const [saved, setSaved] = useState<Config>()

  // Use the PUT response until the console receives its next settings snapshot.
  useEffect(() => setSaved(undefined), [settings])
  const base = saved ?? settings
  // PUT replaces all settings. Merge only the edited fields over the latest snapshot.
  const weights = { ...base.weights, ...edits.weights }
  const values: Config = { ...base, ...edits, weights }
  const { peak_start, peak_end, raw_days, aggregate_days } = values
  const total = criterionKeys.reduce((sum, key) => sum + weights[key], 0)
  const dirty = peak_start !== base.peak_start || peak_end !== base.peak_end ||
    raw_days !== base.raw_days || aggregate_days !== base.aggregate_days ||
    criterionKeys.some(key => weights[key] !== base.weights[key])
  const shorter = raw_days < base.raw_days || aggregate_days < base.aggregate_days
  let validation = ''
  if (peak_start && peak_start === peak_end) validation = '高峰起止时间不能相同'
  else if (total === 0) validation = '权重总和必须大于 0'
  else if (aggregate_days < raw_days) validation = '汇总数据保留期不能短于原始数据保留期'

  async function save() {
    if (!dirty || validation) return
    const updated = await write<Config>('PUT', '/settings', values)
    setSaved(updated)
    setEdits({})
    notify(retention ? '数据保留设置已保存' : '分析与评分设置已保存')
    refresh()
  }

  return (
    <>
      <nav className="tabs" aria-label="系统设置视图">
        <a href="#/settings" aria-current={!retention ? 'page' : undefined}>分析与评分</a>
        <a href="#/settings?tab=retention" aria-current={retention ? 'page' : undefined}>数据保留</a>
      </nav>
      {session.demo && <p className="muted">演示模式下的设置仅作用于模拟数据。</p>}
      <form className="form" onSubmit={event => {
        event.preventDefault()
        void run(save)
      }}>
        {retention ? (
          <section className="panel">
            <header className="panel-header"><h2>数据保留</h2></header>
            <div className="form-grid">
              <label>原始数据保留天数
                <input type="number" name="raw_days" required min={1} max={90} step={1} disabled={busy}
                  value={Number.isNaN(raw_days) ? '' : raw_days}
                  onChange={e => setEdits({ ...edits, raw_days: e.target.valueAsNumber })} />
              </label>
              <label>汇总数据保留天数
                <input type="number" name="aggregate_days" required min={1} max={730} step={1} disabled={busy}
                  value={Number.isNaN(aggregate_days) ? '' : aggregate_days}
                  onChange={e => setEdits({ ...edits, aggregate_days: e.target.valueAsNumber })} />
              </label>
            </div>
            <p className="muted">原始数据保留 1–90 天，超过期限的样本按小时汇总。汇总数据保留 1–730 天，不能短于原始数据保留期。</p>
            <p className="muted">控制端每小时执行维护，清理超过汇总保留期的历史数据和已结束事件。</p>
            {shorter && <p className="notice" role="status">
              缩短保留期后，下次维护可能永久清除部分历史记录。再延长保留期也无法恢复已清理的数据。
            </p>}
          </section>
        ) : (
          <>
            <section className="panel">
              <header className="panel-header"><h2>高峰时段</h2><span className="muted">北京时间（UTC+8）</span></header>
              <div className="form-grid">
                <label>开始时间
                  <input type="time" name="peak_start" required step={60} disabled={busy} value={peak_start}
                    onChange={e => setEdits({ ...edits, peak_start: e.target.value })} />
                </label>
                <label>结束时间
                  <input type="time" name="peak_end" required step={60} disabled={busy} value={peak_end}
                    onChange={e => setEdits({ ...edits, peak_end: e.target.value })} />
                </label>
              </div>
              {peak_start && peak_end && peak_start !== peak_end && (
                <p className="muted">每天 {peak_start} 至 {peak_end < peak_start ? '次日 ' : ''}{peak_end} 计入高峰，其他时间计入非高峰。</p>
              )}
            </section>
            <section className="panel">
              <header className="panel-header">
                <h2>评分权重</h2>
                <span className="muted">权重总和 {Number.isFinite(total) ? total.toLocaleString('zh-CN', { maximumSignificantDigits: 12 }) : '—'}</span>
              </header>
              <p className="muted">每项可填 0–100，允许小数，总和须大于 0。评分时按有效权重归一化，缺测项和零权重项不参与计算。</p>
              <div className="form-grid">
                {criterionKeys.map(key => (
                  <label key={key}>{criteria[key].label}
                    <input type="number" name={key} required min={0} max={100} step="any" disabled={busy}
                      value={Number.isNaN(weights[key]) ? '' : weights[key]}
                      onChange={e => setEdits({ ...edits, weights: { ...edits.weights, [key]: e.target.valueAsNumber } })} />
                  </label>
                ))}
              </div>
              {Number.isFinite(total) && (
                <details>
                  <summary>查看评分公式</summary>
                  <ScoreExplanation weights={weights} />
                </details>
              )}
            </section>
          </>
        )}
        <ErrorNotice error={validation || (dirty ? error : '')} />
        <footer className="dialog-actions">
          <button className="btn" type="button" disabled={!dirty || busy} onClick={() => setEdits({})}>放弃修改</button>
          <Submit busy={busy} disabled={!dirty || !!validation}>保存设置</Submit>
        </footer>
      </form>
    </>
  )
}
