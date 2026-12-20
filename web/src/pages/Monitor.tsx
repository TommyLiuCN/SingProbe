import { useState } from 'react'
import { Pencil, Plus, Radio, Target as TargetIcon, Trash2 } from 'lucide-react'
import { ChartPanel, DataNotes, Direction, Filters, SetupPrompt, useAnalysis } from '../analysis.tsx'
import { write } from '../api.ts'
import { endpoint, intervalLabel, kinds, targetLabel } from '../domain.ts'
import { LatestTable } from '../latest.tsx'
import { useConsole, useMutation } from '../state.tsx'
import type { Kind, Target, TargetFields } from '../types.ts'
import {
  Dialog, DialogActions, Empty, ErrorNotice, IconButton, NodePicker, Select, Toggle,
} from '../ui.tsx'

function TargetEditor({ target, close }: { target?: Target; close: () => void }) {
  const { nodes, refresh, notify } = useConsole()
  const { error, busy, run } = useMutation()
  const [kind, setKind] = useState(target?.kind ?? 'icmp')
  const [enabled, setEnabled] = useState(target?.enabled ?? true)
  const [ids, setIds] = useState<number[]>(target?.node_ids ?? [])
  const download = kind === 'throughput'
  const hasPort = !['icmp', 'dns', 'trace'].includes(kind)
  const hasPath = ['http', 'https', 'throughput'].includes(kind)
  const minimum = download ? 3600 : kind === 'trace' ? 300 : 15
  const port = target?.port ?? (kind === 'http' ? 80 : 443)

  async function submit(f: FormData) {
    if (!ids.length) throw new Error('请至少选择一个执行节点')
    const input: TargetFields = {
      name: String(f.get('name')).trim(),
      kind,
      host: target?.host ?? String(f.get('host')).trim(),
      port: target?.port ?? (hasPort ? Number(f.get('port')) : 0),
      path: target?.path ?? (hasPath ? String(f.get('path')).trim() : ''),
      family: target?.family ?? (f.get('family') === '6' ? 6 : 4),
      max_bytes: target?.max_bytes ?? (download ? Number(f.get('max_bytes')) : 0),
      interval_sec: Number(f.get('interval_sec')),
      node_ids: ids,
      enabled,
      authorized: f.has('authorized'),
    }
    if (target) await write('PUT', '/targets/' + target.id, { ...input, id: target.id })
    else await write('POST', '/targets', input)
    notify(target ? '监测目标已更新' : '监测目标已创建')
    refresh()
    close()
  }

  return (
    <Dialog title={target ? '编辑目标' : '添加目标'} close={close} busy={busy} wide>
      <form className="form" onSubmit={event => {
        event.preventDefault()
        const f = new FormData(event.currentTarget)
        void run(() => submit(f))
      }}>
        <div className="form-grid">
          <label>目标名称<input name="name" required autoFocus maxLength={64} defaultValue={target?.name} /></label>
          <label>测量类型
            <Select
              name="kind"
              value={kind}
              disabled={!!target}
              onChange={event => {
                const next = event.target.value as Kind
                setKind(next)
                if (next === 'throughput') setEnabled(false)
              }}
            >
              {Object.entries(kinds).map(([key, title]) => <option key={key} value={key}>{title}</option>)}
            </Select>
          </label>
          <label className="span-all">公网域名或 IP
            <input
              name="host" required maxLength={253} autoComplete="off" disabled={!!target}
              defaultValue={target?.host}
              placeholder={kind === 'dns' ? '输入完整域名' : '单个地址，不含协议、端口、路径或凭据'}
            />
          </label>
          <label>地址族
            <Select name="family" disabled={!!target} defaultValue={target?.family ?? 4}>
              <option value="4">IPv4</option>
              <option value="6">IPv6</option>
            </Select>
          </label>
          {hasPort && <label key={'port-' + kind}>端口
            {kind === 'tcp' ? (
              <input name="port" type="number" min={1} max={65535} required disabled={!!target} defaultValue={port} />
            ) : (
              <Select name="port" disabled={!!target} defaultValue={port}>
                {[80, 443, 8080, 8443].map(p => <option key={p} value={p}>{p}</option>)}
              </Select>
            )}
          </label>}
          {hasPath && <label className="span-all">请求路径
            <input name="path" required disabled={!!target} maxLength={256} defaultValue={target?.path ?? '/'} />
          </label>}
          <label key={'interval-' + kind}>采样间隔（秒）
            <input name="interval_sec" type="number" required min={minimum} max={86400} defaultValue={target?.interval_sec ?? Math.max(60, minimum)} />
          </label>
          {download && <label>单次下载量（字节）
            <input name="max_bytes" type="number" required min={65536} max={8388608} disabled={!!target} defaultValue={target?.max_bytes ?? 1048576} />
          </label>}
        </div>
        <p className="muted">
          {download
            ? 'HTTPS 目标 → VPS，单次 64 KiB 至 8 MiB，每小时最多一次，每台节点最多启用 2 个下载任务。'
            : `VPS → 目标，最小间隔 ${minimum} 秒。`}
          {target && '若需更换服务地址、协议或下载量，请新建目标。'}
        </p>
        <NodePicker label="执行节点" nodes={nodes} ids={ids} change={setIds} />
        <p className="muted">确认各探针的 SP_AGENT_ALLOW 包含此主机。非标准 TCP 端口需明确填写主机和端口。</p>
        <div className="toggle-row"><span>启用监测</span><Toggle label="启用监测" checked={enabled} onChange={setEnabled} /></div>
        <label className="check"><input name="authorized" type="checkbox" required />
          我已获授权对该目标执行所选测试{download ? '，并确认下载量和频率' : ''}
        </label>
        <ErrorNotice error={error} />
        <DialogActions cancel={close} submit={target ? '保存修改' : '创建目标'} busy={busy} />
      </form>
    </Dialog>
  )
}

function DeleteTarget({ target, close }: { target: Target; close: () => void }) {
  const { notify, refresh } = useConsole()
  const { busy, error, run } = useMutation()
  return (
    <Dialog title="删除目标" close={close} busy={busy}>
      <form className="form" onSubmit={event => {
        event.preventDefault()
        void run(async () => {
          await write('DELETE', '/targets/' + target.id)
          notify('监测目标已删除')
          refresh()
          close()
        })
      }}>
        <p>删除 {targetLabel(target)} 将永久移除相关测量记录。若需保留历史，请改为停用监测。</p>
        <ErrorNotice error={error} />
        <DialogActions submit="确认删除" cancel={close} busy={busy} danger />
      </form>
    </Dialog>
  )
}

function Targets() {
  const { nodes, targets, session } = useConsole()
  const [edit, setEdit] = useState<Target | 'create'>()
  const [remove, setRemove] = useState<Target>()

  return (
    <section className="panel">
      <header className="panel-header">
        <h2>监测目标 <small>{targets.length} 个</small></h2>
        {session.demo ? <span className="muted">演示目标仅供查看，不发起真实请求</span> : nodes.length > 0 && (
          <button className="btn primary" type="button" onClick={() => setEdit('create')}><Plus size={16} />添加目标</button>
        )}
      </header>
      {!targets.length ? (
        <Empty
          title="暂无监测目标" icon={TargetIcon}
          note={nodes.length ? '每个目标仅对应一个授权服务。' : '添加 VPS 后才能分配监测任务。'}
          action={!nodes.length && <a className="link" href="#/nodes">前往 VPS 列表</a>}
        />
      ) : (
        <div className="table-wrap">
          <table className="responsive" aria-label="监测目标">
            <thead><tr>
              <th>名称 / 类型</th><th>状态</th><th>地址 / 方向</th><th>采样间隔</th>
              <th>执行节点</th>{!session.demo && <th>操作</th>}
            </tr></thead>
            <tbody>
              {targets.map(t => (
                <tr key={t.id}>
                  <td className="wrap"><strong>{t.name}</strong><small>{kinds[t.kind]} · IPv{t.family}</small></td>
                  <td data-label="状态"><span className={'badge ' + (t.enabled ? 'green' : 'neutral')}>{t.enabled ? '启用' : '停用'}</span></td>
                  <td data-label="地址 / 方向" className="wrap">
                    <code>{endpoint(t)}</code>
                    <small>{t.kind === 'throughput' ? `目标 → VPS · ${t.max_bytes.toLocaleString()} B` : 'VPS → 目标'}</small>
                  </td>
                  <td data-label="采样间隔">{intervalLabel(t.interval_sec)}</td>
                  <td data-label="执行节点" className="wrap">{nodes.filter(n => t.node_ids.includes(n.id)).map(n => n.name).join('、') || '未分配'}</td>
                  {!session.demo && (
                    <td>
                      <IconButton icon={Pencil} label={'编辑目标 ' + t.name} onClick={() => setEdit(t)} />
                      <IconButton icon={Trash2} className="text-danger" label={'删除目标 ' + t.name} onClick={() => setRemove(t)} />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {edit && <TargetEditor target={edit === 'create' ? undefined : edit} close={() => setEdit(undefined)} />}
      {remove && <DeleteTarget target={remove} close={() => setRemove(undefined)} />}
    </section>
  )
}

function Live() {
  const state = useAnalysis({ initial: '1h' })
  const { connected } = useConsole()
  if (!state.target) return <SetupPrompt />
  return (
    <>
      <div className="toolbar">
        <Filters state={state} live />
        <span className={'badge ' + (connected ? 'green' : 'amber')}>
          <Radio size={15} />{connected ? '实时更新' : '定时刷新'}
        </span>
      </div>
      <Direction target={state.target} />
      <ChartPanel state={state} title="实时网络质量" />
      <LatestTable targetId={state.target.id} />
      {state.report && <DataNotes data={state.report} />}
    </>
  )
}

export default function Monitor({ tab }: { tab: string | null }) {
  const manage = tab === 'targets'
  return (
    <>
      <nav className="tabs" aria-label="监测视图">
        <a href="#/monitor" aria-current={!manage ? 'page' : undefined}>实时监测</a>
        <a href="#/monitor?tab=targets" aria-current={manage ? 'page' : undefined}>目标管理</a>
      </nav>
      {manage ? <Targets /> : <Live />}
    </>
  )
}
