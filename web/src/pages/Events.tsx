import { useState } from 'react'
import { Archive } from 'lucide-react'
import { get, write } from '../api.ts'
import { bj, incidentLabels } from '../domain.ts'
import { useConsole, useMutation, useQuery } from '../state.tsx'
import type { Channels, Incident, Rule, RuleKind } from '../types.ts'
import { Empty, ErrorNotice, EventIcon, Loading, Segments, Select, Submit, Toggle } from '../ui.tsx'

function EventRow({ item }: { item: Incident }) {
  // v1 marks deactivation in the message. A closing timestamp alone does not imply recovery.
  const closed = item.resolved_at > 0
  const archived = closed && item.message.endsWith('（监控已停用，未确认恢复）')
  const status = archived ? '已归档' : closed ? '已恢复' : '进行中'
  return (
    <li>
      {archived ? <span className="event-icon neutral"><Archive size={18} /></span> : <EventIcon event={item} />}
      <div>
        <strong>{incidentLabels[item.kind] ?? item.kind} <small>{status}</small></strong>
        <span>{item.message}</span>
        <small>
          触发 <time>{bj(item.started_at)}</time>
          {closed && <> · {archived ? '归档' : '恢复'} <time>{bj(item.resolved_at)}</time></>}
          {item.kind === 'failure' && ' · 仅记录，不发送通知'}
        </small>
      </div>
      <a className="link" href={'#/nodes/' + item.node_id}>节点详情</a>
    </li>
  )
}

function Timeline() {
  const { nodes, events, active, revision } = useConsole()
  const [selected, setSelected] = useState('')
  const [status, setStatus] = useState('all')
  const [limit, setLimit] = useState('100')
  const node = nodes.some(n => String(n.id) === selected) ? selected : ''
  const activeOnly = status === 'active'
  const params = new URLSearchParams({ limit })
  if (node) params.set('node_id', node)
  if (activeOnly) params.set('active', 'true')
  // Filter on the server so older incidents outside the console snapshot are included.
  const path = '/events?' + params
  const useSnapshot = !node && limit === '100'
  const query = useQuery(useSnapshot ? null : path, revision, signal => get<Incident[]>(path, signal))
  const items = useSnapshot ? (activeOnly ? active : events) : query.data
  return (
    <>
      <div className="toolbar">
        <div className="filters">
          <Select aria-label="事件节点" value={node} onChange={e => setSelected(e.target.value)}>
            <option value="">全部节点</option>
            {nodes.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
          </Select>
          <Select aria-label="事件条数" value={limit} onChange={e => setLimit(e.target.value)}>
            <option value="100">最近 100 条</option>
            <option value="500">最近 500 条</option>
          </Select>
        </div>
        <Segments label="事件状态" value={status} onChange={setStatus} options={[
          { value: 'all', label: '全部事件' }, { value: 'active', label: '仅进行中' },
        ]} />
      </div>
      <section className="panel recent-events">
        <header className="panel-header">
          <h2>事件时间线 {items && <small>{items.length} 条</small>}</h2>
          <span className="muted">北京时间 · 读数为触发时的值</span>
        </header>
        <ErrorNotice error={query.error} retry={query.reload} />
        {query.loading && <Loading />}
        {items?.length === 0 && <Empty title={activeOnly ? '暂无进行中的事件' : '暂无事件'} />}
        <ul>{items?.map(item => <EventRow key={item.id} item={item} />)}</ul>
      </section>
    </>
  )
}

function useAlertConfig<T>(path: '/rules' | '/channels') {
  const { revision, refresh } = useConsole()
  const [version, setVersion] = useState(0)
  const query = useQuery(path + version, revision, signal => get<T>(path, signal))

  async function save(body: object) {
    await write<T>('PUT', path, body)
    // Invalidate pre-save reads so the old values cannot be submitted again during refresh.
    setVersion(v => v + 1)
    refresh()
  }
  return { ...query, save }
}

const percent = { unit: '%', min: 0, max: 100, step: 'any' }
const thresholds: Record<RuleKind, typeof percent> = {
  latency: { unit: 'ms', min: 0, max: 60000, step: 'any' },
  loss: percent,
  offline: { unit: '秒', min: 60, max: 86400, step: '1' },
  cpu: percent,
  memory: percent,
  disk: percent,
  expiry: { unit: '天', min: 0, max: 365, step: '1' },
}

function Rules() {
  const { notify, session } = useConsole()
  const query = useAlertConfig<Rule[]>('/rules')
  const { busy, error, run } = useMutation()
  // Keep in-progress edits intact when a heartbeat refreshes the console.
  const [draft, setDraft] = useState<Rule[] | null>(null)
  const rules = draft ?? query.data

  function change(kind: RuleKind, patch: Partial<Rule>) {
    if (rules && !busy) setDraft(rules.map(rule => rule.kind === kind ? { ...rule, ...patch } : rule))
  }

  async function save() {
    if (!draft) return
    for (const rule of draft) {
      if (rule.kind !== 'expiry' && rule.threshold <= 0) {
        throw new Error(incidentLabels[rule.kind] + '的阈值必须大于 0')
      }
    }
    await query.save(draft)
    setDraft(null)
    notify('告警规则已保存')
  }

  return (
    <section className="panel">
      <header className="panel-header"><h2>告警规则</h2></header>
      <p className="muted">冷却时间为 0 至 604800 整秒。持续异常只通知一次，恢复通知不受冷却限制。</p>
      {session.demo && <p className="muted">演示模式下只影响模拟事件，不发送通知。</p>}
      <ErrorNotice error={query.error} retry={query.reload} />
      {query.loading && <Loading />}
      {rules && (
        <form className="form" onSubmit={e => {
          e.preventDefault()
          void run(save)
        }}>
          <div className="table-wrap">
            <table className="responsive" aria-label="告警规则">
              <thead><tr><th>规则</th><th>启用</th><th>触发条件</th><th>冷却时间（秒）</th></tr></thead>
              <tbody>
                {rules.map(({ kind, enabled, threshold, cooldown_sec }) => {
                  const label = incidentLabels[kind]
                  const { unit, min, max, step } = thresholds[kind]
                  return (
                    <tr key={kind}>
                      <td>{label}</td>
                      <td data-label="启用">
                        <Toggle label={'启用' + label} checked={enabled} onChange={value => change(kind, { enabled: value })} />
                      </td>
                      <td data-label="触发条件">
                        <label>{kind === 'expiry' ? '剩余 ≤ ' : '≥ '}
                          <input type="number" required disabled={busy} aria-label={label + '阈值（' + unit + '）'}
                            min={min} max={max} step={step} value={Number.isNaN(threshold) ? '' : threshold}
                            onChange={e => change(kind, { threshold: e.target.valueAsNumber })} /> {unit}
                        </label>
                      </td>
                      <td data-label="冷却时间（秒）">
                        <input type="number" required disabled={busy} aria-label={label + '冷却时间（秒）'}
                          min={0} max={604800} step={1} value={Number.isNaN(cooldown_sec) ? '' : cooldown_sec}
                          onChange={e => change(kind, { cooldown_sec: e.target.valueAsNumber })} />
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
          <ErrorNotice error={error} />
          <footer className="dialog-actions">
            <button className="btn" type="button" disabled={busy || !draft} onClick={() => setDraft(null)}>放弃修改</button>
            <Submit busy={busy} disabled={!draft}>保存规则</Submit>
          </footer>
        </form>
      )}
    </section>
  )
}

function ChannelForm({ channels, update }: { channels: Channels; update: (body: object) => Promise<void> }) {
  const { notify } = useConsole()
  const { busy, error, run } = useMutation()
  const [clearWebhook, setClearWebhook] = useState(false)
  const [clearTelegram, setClearTelegram] = useState(false)

  async function save(form: HTMLFormElement) {
    const data = new FormData(form)
    const field = (key: string) => String(data.get(key) ?? '').trim() || undefined
    const webhook_url = clearWebhook ? '' : field('webhook_url')
    const telegram_token = clearTelegram ? '' : field('telegram_token')
    const telegram_chat_id = clearTelegram ? '' : field('telegram_chat_id')
    if (webhook_url === undefined && telegram_token === undefined && telegram_chat_id === undefined) {
      throw new Error('请输入新配置或勾选需要关闭的渠道')
    }
    if (!channels.telegram && Boolean(telegram_token) !== Boolean(telegram_chat_id)) {
      throw new Error('首次启用 Telegram 需要同时填写令牌和会话 ID')
    }
    // Undefined fields are omitted by JSON.stringify. Only explicit removal sends empty strings.
    await update({ webhook_url, telegram_token, telegram_chat_id })
    form.reset()
    setClearWebhook(false)
    setClearTelegram(false)
    notify('通知渠道已保存')
  }

  return (
    <form className="form" autoComplete="off" onSubmit={e => {
      e.preventDefault()
      const form = e.currentTarget
      void run(() => save(form))
    }}>
      <p className="muted">凭据不回显，留空保留原值。修改或关闭渠道会清除该渠道待发的通知和原有恢复标记。</p>
      <fieldset disabled={busy}>
        <legend>Webhook · {channels.webhook ? '已配置' : '未配置'}</legend>
        <label>已授权的公网 HTTPS 地址（443 或 8443 端口）
          <input type="password" name="webhook_url" autoComplete="new-password" maxLength={2048}
            disabled={clearWebhook} spellCheck={false} />
        </label>
        {channels.webhook && <label className="check">
          <input type="checkbox" checked={clearWebhook} onChange={e => setClearWebhook(e.target.checked)} />
          关闭 Webhook 并清除凭据
        </label>}
      </fieldset>
      <fieldset disabled={busy}>
        <legend>Telegram · {channels.telegram ? '已配置' : '未配置'}</legend>
        <div className="form-grid">
          <label>机器人令牌
            <input type="password" name="telegram_token" autoComplete="new-password" disabled={clearTelegram} spellCheck={false} />
          </label>
          <label>会话 ID 或 @频道名
            <input type="password" name="telegram_chat_id" autoComplete="new-password" disabled={clearTelegram} spellCheck={false} />
          </label>
        </div>
        {channels.telegram && <label className="check">
          <input type="checkbox" checked={clearTelegram} onChange={e => setClearTelegram(e.target.checked)} />
          关闭 Telegram 并清除凭据
        </label>}
      </fieldset>
      <ErrorNotice error={error} />
      <footer className="dialog-actions"><Submit busy={busy}>保存渠道</Submit></footer>
    </form>
  )
}

function Notifications() {
  const { session } = useConsole()
  const query = useAlertConfig<Channels>('/channels')
  return (
    <section className="panel">
      <header className="panel-header"><h2>通知渠道</h2></header>
      <ErrorNotice error={query.error} retry={query.reload} />
      {query.loading && <Loading />}
      {query.data && (session.demo
        ? <p className="muted">演示模式禁止配置和外发通知。Webhook {query.data.webhook ? '已配置' : '未配置'}，Telegram {query.data.telegram ? '已配置' : '未配置'}。</p>
        : <ChannelForm channels={query.data} update={query.save} />)}
    </section>
  )
}

export default function Events({ tab }: { tab: string | null }) {
  const rules = tab === 'rules'
  const channels = tab === 'channels'
  return (
    <>
      <nav className="tabs" aria-label="事件与告警视图">
        <a href="#/events" aria-current={!rules && !channels ? 'page' : undefined}>事件时间线</a>
        <a href="#/events?tab=rules" aria-current={rules ? 'page' : undefined}>告警规则</a>
        <a href="#/events?tab=channels" aria-current={channels ? 'page' : undefined}>通知渠道</a>
      </nav>
      {rules ? <Rules /> : channels ? <Notifications /> : <Timeline />}
    </>
  )
}
