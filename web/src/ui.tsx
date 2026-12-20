import { useEffect, useId, useRef } from 'react'
import type { ButtonHTMLAttributes, ReactNode, SelectHTMLAttributes } from 'react'
import {
  AlertCircle, ArrowRight, Check, ChevronDown, CircleCheck, CircleHelp,
  Cpu, Database, Gauge, Globe2, HardDrive, Inbox, LoaderCircle, MemoryStick,
  RefreshCw, ServerOff, TriangleAlert, WifiOff, X,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { countryFlag, fmt } from './domain.ts'
import type { Incident, VPS } from './types.ts'

export function Brand() {
  return (
    <div className="brand">
      <svg width="38" height="38" viewBox="0 0 42 42" fill="none" aria-hidden="true">
        <g strokeWidth="4.2" strokeLinecap="round">
          <path stroke="#4a8dff" d="M4 22v4m7-12v17m7-24v19"/>
          <path stroke="#38d8df" d="M25 16v18m7-23v15m7-11v4"/>
        </g>
      </svg>
      <span>SingProbe</span>
    </div>
  )
}

type IconProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> & { icon: LucideIcon; label: string }

export function IconButton({ icon: Icon, label, className = '', ...props }: IconProps) {
  return (
    <button type="button" aria-label={label} title={label} className={'icon-button ' + className} {...props}>
      <Icon size={19} />
    </button>
  )
}

export function Loading({ text = '加载中' }: { text?: string }) {
  return <div role="status" className="loading"><LoaderCircle size={20} className="spin" />{text}</div>
}

export function Empty({ title, note, action, icon: Icon = Inbox }: {
  title: string
  note?: ReactNode
  action?: ReactNode
  icon?: LucideIcon
}) {
  return (
    <div className="empty">
      <span><Icon size={25} /></span>
      <strong>{title}</strong>
      {note && <p>{note}</p>}
      {action}
    </div>
  )
}

export function ErrorNotice({ error, retry }: { error?: string; retry?: () => void }) {
  if (!error) return null
  return (
    <div className="notice error" role="alert">
      <AlertCircle size={18} />
      <span>{error}</span>
      {retry && <button type="button" className="link" onClick={retry}><RefreshCw size={14} />重试</button>}
    </div>
  )
}

export function Hint({ children }: { children: ReactNode }) {
  const id = useId()
  return (
    <span className="hint" tabIndex={0} role="note" aria-describedby={id}>
      <CircleHelp size={14} />
      <span role="tooltip" id={id}>{children}</span>
    </span>
  )
}

export function Dialog({ title, children, close, busy = false, wide = false, confirmClose = false }: {
  title: string
  children: ReactNode
  close: () => void
  busy?: boolean
  wide?: boolean
  confirmClose?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useEffect(() => {
    const el = ref.current!
    el.showModal()
    return () => el.close()
  }, [])

  return (
    <dialog
      ref={ref}
      aria-labelledby={id}
      className={wide ? 'dialog-wide' : undefined}
      onCancel={event => {
        event.preventDefault()
        if (!busy && !confirmClose) close()
      }}
      onClick={event => {
        if (!busy && !confirmClose && event.target === event.currentTarget) close()
      }}
    >
      <div className="dialog-body">
        <header>
          <h2 id={id}>{title}</h2>
          {!confirmClose && <IconButton label="关闭" icon={X} disabled={busy} onClick={close} />}
        </header>
        {children}
      </div>
    </dialog>
  )
}

export function Submit({ children = '保存', busy, danger = false, disabled = false }: {
  children?: ReactNode
  busy: boolean
  danger?: boolean
  disabled?: boolean
}) {
  return (
    <button className={danger ? 'btn danger' : 'btn primary'} type="submit" disabled={disabled || busy}>
      {busy && <LoaderCircle className="spin" size={16} />}{children}
    </button>
  )
}

export function DialogActions({ cancel, submit, busy, danger }: {
  cancel: () => void
  submit?: ReactNode
  busy: boolean
  danger?: boolean
}) {
  return (
    <footer className="dialog-actions">
      <button type="button" className="btn" disabled={busy} onClick={cancel}>取消</button>
      <Submit busy={busy} danger={danger}>{submit}</Submit>
    </footer>
  )
}

export function Select({ icon: Icon, children, className = '', ...props }: SelectHTMLAttributes<HTMLSelectElement> & {
  icon?: LucideIcon
}) {
  return (
    <span className={`select ${Icon ? 'has-icon' : ''} ${className}`}>
      {Icon && <Icon size={16} className="select-icon" />}
      <select {...props}>{children}</select>
      <ChevronDown size={15} className="chevron" />
    </span>
  )
}

export function Segments<T extends string>({ label, options, value, onChange }: {
  label: string
  options: { value: T; label: string }[]
  value: T
  onChange: (value: T) => void
}) {
  return (
    <div className="segments" role="group" aria-label={label}>
      {options.map(option => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
        >{option.label}</button>
      ))}
    </div>
  )
}

export function Toggle({ checked, onChange, label }: {
  checked: boolean
  onChange: (next: boolean) => void
  label: string
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      className="toggle"
      aria-label={label}
      onClick={() => onChange(!checked)}
    ><span>{checked && <Check size={10} />}</span></button>
  )
}

export function More({ to, children = '查看全部' }: { to: string; children?: ReactNode }) {
  return <a className="link more" href={'#' + to}>{children}<ArrowRight size={15} /></a>
}

export function NodeName({ node, byline, plain = false }: { node: VPS; byline?: ReactNode; plain?: boolean }) {
  const flag = countryFlag(node.region)
  const contents = (
    <>
      <span className="flag" aria-hidden="true">{flag || <Globe2 size={19} />}</span>
      <span className="node-label">
        <strong>{node.name}</strong>
        {byline && <small>{byline}</small>}
      </span>
    </>
  )
  return plain
    ? <span className="node-name">{contents}</span>
    : <a className="node-name" href={'#/nodes/' + node.id}>{contents}</a>
}

export function NodeStatus({ node }: { node: VPS }) {
  const [label, tone] = node.revoked ? ['已吊销', 'neutral'] : node.online ? ['在线', 'green']
    : node.last_seen === 0 ? ['待接入', 'amber'] : ['离线', 'red']
  return <span className={'badge ' + tone}><i className="dot" />{label}</span>
}

export function NodePicker({ nodes, ids, change, label = '选择节点', limit = 16 }: {
  nodes: VPS[]
  ids: number[]
  change: (values: number[]) => void
  label?: string
  limit?: number
}) {
  return (
    <fieldset className="node-picker">
      <legend>{label}<span>{ids.length} / {nodes.length}</span></legend>
      <div>
        {nodes.map(node => {
          const selected = ids.includes(node.id)
          return (
            <label key={node.id} className={selected ? 'selected' : ''}>
              <input
                type="checkbox"
                checked={selected}
                disabled={!selected && ids.length >= limit}
                onChange={() => change(selected ? ids.filter(v => v !== node.id) : [...ids, node.id])}
              />
              <span>{node.name}</span>
            </label>
          )
        })}
      </div>
    </fieldset>
  )
}

const icons: Record<Incident['kind'], LucideIcon> = {
  latency: Gauge,
  loss: WifiOff,
  offline: ServerOff,
  cpu: Cpu,
  memory: MemoryStick,
  disk: HardDrive,
  expiry: Database,
  failure: TriangleAlert,
}

export function EventIcon({ event }: { event: Incident }) {
  const Icon = event.resolved_at ? CircleCheck : icons[event.kind] || AlertCircle
  const tone = event.resolved_at ? 'green' : ['offline', 'failure', 'loss'].includes(event.kind) ? 'red' : 'amber'
  return <span className={'event-icon ' + tone}><Icon size={18} /></span>
}

export function Meter({ value }: { value: number }) {
  const tone = value >= 90 ? 'red' : value >= 75 ? 'amber' : 'blue'
  return (
    <div className={'meter ' + tone}>
      <div><i style={{ width: fmt(value, 1, '%') }} /></div>
      <span>{fmt(value, 1, '%')}</span>
    </div>
  )
}
