import { useRef, useState } from 'react'
import { Ban, Copy, KeyRound, Pencil, Trash2 } from 'lucide-react'
import { write } from './api.ts'
import { useConsole, useMutation } from './state.tsx'
import type { NodeFields, VPS } from './types.ts'
import { Dialog, DialogActions, ErrorNotice } from './ui.tsx'

interface Credential {
  node: VPS
  token: string
}

function Secret({ credential, close }: { credential: Credential; close: () => void }) {
  const ref = useRef<HTMLInputElement>(null)
  const [message, setMessage] = useState('')
  const { node, token } = credential

  async function copy() {
    try {
      await navigator.clipboard.writeText(token)
      setMessage('已复制，请妥善保管。')
    } catch {
      ref.current?.select()
      setMessage('无法自动复制，已选中密钥，请手动复制。')
    }
  }

  return (
    <Dialog title="保存探针密钥" close={close} confirmClose wide>
      <div className="form">
        <p><strong>{node.name}</strong> 的密钥仅显示一次，关闭后无法找回。请勿写入命令历史或公开日志。</p>
        <div className="copy-field">
          <input
            ref={ref}
            aria-label="探针密钥"
            autoComplete="off"
            spellCheck={false}
            readOnly
            value={token}
            onFocus={event => event.target.select()}
          />
          <button className="btn" type="button" onClick={copy}><Copy size={15} />复制</button>
        </div>
        {message && <p role="status">{message}</p>}
        <ol className="instructions">
          <li>在 VPS 上将密钥单独保存到权限为 0600、仅探针用户可读的文件中。</li>
          <li>设置 <code>SP_AGENT_SERVER</code> 为控制端 HTTPS 源，<code>SP_AGENT_TOKEN_FILE</code> 为密钥文件路径。</li>
          <li>按需设置 <code>SP_AGENT_ALLOW</code> 为逗号分隔的授权主机列表，留空时只上报心跳。启动 <code>singprobe-agent</code>。</li>
        </ol>
        <footer className="dialog-actions">
          <button className="btn primary" type="button" onClick={close}>我已保存密钥</button>
        </footer>
      </div>
    </Dialog>
  )
}

export function NodeEditor({ node, close }: { node?: VPS; close: () => void }) {
  const { refresh, notify } = useConsole()
  const { busy, run, error } = useMutation()
  const [credential, setCredential] = useState<Credential>()

  async function save(f: FormData) {
    const text = (name: string) => String(f.get(name) ?? '').trim()
    const fields: NodeFields = {
      name: text('name'), provider: text('provider'), region: text('region'),
      config: text('config'), line: text('line'), expires: text('expires'),
      price: Number(f.get('price')), billing_months: Number(f.get('billing_months')),
    }
    if (node) {
      await write('PUT', '/nodes/' + node.id, fields)
      notify('节点信息已保存')
      close()
    } else {
      setCredential(await write<Credential>('POST', '/nodes', fields))
    }
    refresh()
  }

  if (credential) return <Secret credential={credential} close={close} />
  return (
    <Dialog title={node ? '编辑节点' : '添加节点'} close={close} busy={busy} wide>
      <form className="form" onSubmit={event => {
        event.preventDefault()
        const fields = new FormData(event.currentTarget)
        void run(() => save(fields))
      }}>
        <div className="form-grid">
          <label>节点名称<input name="name" required autoFocus maxLength={64} defaultValue={node?.name} placeholder="输入易识别的名称" /></label>
          <label>服务商<input name="provider" maxLength={80} defaultValue={node?.provider} /></label>
          <label>地区<input name="region" maxLength={80} defaultValue={node?.region} /></label>
          <label>线路类型<input name="line" list="lines" maxLength={64} defaultValue={node?.line} /></label>
          <datalist id="lines">
            <option value="精品优化线路" /><option value="普通优化线路" /><option value="国际普通线路" />
          </datalist>
          <label className="span-all">配置<input name="config" maxLength={256} defaultValue={node?.config} placeholder="CPU、内存、磁盘与带宽等套餐信息" /></label>
          <label>价格（元）<input type="number" name="price" required min="0" max="100000000" step="0.01" defaultValue={node?.price ?? 0} /></label>
          <label>付费周期（月）<input type="number" name="billing_months" required min="1" max="120" defaultValue={node?.billing_months ?? 1} /></label>
          <label>到期日期<input type="date" name="expires" defaultValue={node?.expires} /></label>
        </div>
        <p className="muted">价格为一个付费周期的总金额。创建后可使用独立密钥接入探针。</p>
        <ErrorNotice error={error} />
        <DialogActions cancel={close} submit={node ? '保存修改' : '创建节点'} busy={busy} />
      </form>
    </Dialog>
  )
}

const actions = {
  rotate: { name: '轮换密钥', action: '确认轮换', icon: KeyRound, body: '旧密钥立即失效，请将新密钥安全地写入探针密钥文件。' },
  revoke: { name: '吊销密钥', action: '确认吊销', icon: Ban, body: '该节点将无法上报心跳或接收任务。可通过轮换密钥重新接入。' },
  delete: { name: '删除节点', action: '确认删除', icon: Trash2, body: '节点、关联的监测数据和事件将永久删除，无法恢复。' },
}

export function NodeActions({ node }: { node: VPS }) {
  const { session, refresh, notify } = useConsole()
  const { busy, run, error } = useMutation()
  const [action, setAction] = useState<keyof typeof actions>()
  const [edit, setEdit] = useState(false)
  const [credential, setCredential] = useState<Credential>()

  if (session.demo) return null
  const close = () => setAction(undefined)

  async function submit() {
    const path = '/nodes/' + node.id
    if (action === 'delete') {
      await write('DELETE', path)
      notify('节点已删除')
      location.hash = '/nodes'
    } else if (action === 'rotate') {
      const { token } = await write<{ token: string }>('POST', path + '/rotate')
      setCredential({ node, token })
    } else if (action === 'revoke') {
      await write('POST', path + '/revoke')
      notify('密钥已吊销')
    }
    refresh()
    close()
  }

  return (
    <div className="actions">
      <button type="button" className="btn" onClick={() => setEdit(true)}><Pencil size={15} />编辑节点</button>
      {(Object.keys(actions) as (keyof typeof actions)[]).map(key => {
        const { name, icon: Icon } = actions[key]
        return (
          <button
            key={key}
            disabled={key === 'revoke' && node.revoked}
            onClick={() => setAction(key)}
            type="button"
            className={'btn' + (key === 'delete' ? ' text-danger' : '')}
          ><Icon size={15} />{name}</button>
        )
      })}
      {edit && <NodeEditor node={node} close={() => setEdit(false)} />}
      {credential && <Secret credential={credential} close={() => setCredential(undefined)} />}
      {action && (
        <Dialog title={actions[action].name} close={close} busy={busy}>
          <form className="form" onSubmit={event => { event.preventDefault(); void run(submit) }}>
            <p><strong>{node.name}</strong> · {actions[action].body}</p>
            <ErrorNotice error={error} />
            <DialogActions cancel={close} submit={actions[action].action} busy={busy} danger={action !== 'rotate'} />
          </form>
        </Dialog>
      )}
    </div>
  )
}
