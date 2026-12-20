import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react'
import type { LucideIcon } from 'lucide-react'
import {
  Activity, Bell, BellRing, ChartNoAxesCombined, CircleCheck, Clock3, FlaskConical,
  History, LayoutDashboard, LogOut, Menu, Moon, PanelLeftClose, PanelLeftOpen,
  Radio, Server, Settings2, Sun, WifiOff, X,
} from 'lucide-react'
import { subscribe, write } from './api.ts'
import { bj, now } from './domain.ts'
import { ConsoleContext, snapshot, useMutation, useQuery } from './state.tsx'
import { Brand, Empty, ErrorNotice, IconButton, Loading } from './ui.tsx'
import type { Session, VPS } from './types.ts'
import { Overview } from './pages/Overview.tsx'

const Nodes = lazy(() => import('./pages/Nodes.tsx'))
const Detail = lazy(() => import('./pages/Detail.tsx'))
const Monitor = lazy(() => import('./pages/Monitor.tsx'))
const Compare = lazy(() => import('./pages/Compare.tsx'))
const Trends = lazy(() => import('./pages/Trends.tsx'))
const Events = lazy(() => import('./pages/Events.tsx'))
const Settings = lazy(() => import('./pages/Settings.tsx'))

const navigation: { name: string; path: string; icon: LucideIcon; section?: string }[] = [
  { path: '/', name: '全局概览', icon: LayoutDashboard, section: '监测中心' },
  { path: '/nodes', name: 'VPS 列表', icon: Server },
  { path: '/monitor', name: '实时网络监测', icon: Activity },
  { path: '/compare', name: '多节点对比', icon: ChartNoAxesCombined, section: '分析与运维' },
  { path: '/history', name: '历史趋势', icon: History },
  { path: '/events', name: '事件与告警', icon: BellRing },
  { path: '/settings', name: '系统设置', icon: Settings2, section: '管理' },
]

function getTheme() {
  try { return localStorage.getItem('singprobe.theme') === 'dark' }
  catch { return false }
}

function Clock() {
  const [time, setTime] = useState(now)
  useEffect(() => {
    const ticker = setInterval(() => setTime(now()), 1000)
    return () => clearInterval(ticker)
  }, [])
  return <span className="clock"><Clock3 size={16} />北京时间 <time>{bj(time, 'clock')}</time></span>
}

function Navigation({ current, count, connected, session, close, logout }: {
  current: string
  count: number
  connected: boolean
  session: Session
  close?: () => void
  logout: () => void
}) {
  return (
    <div className="sidebar">
      <header>
        <a href="#/" aria-label="SingProbe 首页" onClick={close}><Brand /></a>
        {close && <IconButton icon={X} label="关闭导航" onClick={close} />}
      </header>
      <nav aria-label="主导航">
        {navigation.map(({ path, name, icon: Icon, section }) => (
          <div key={path}>
            {section && <div className="nav-section">{section}</div>}
            <a
              href={'#' + path}
              title={name}
              aria-label={name}
              aria-current={current === path ? 'page' : undefined}
              onClick={close}
            >
              <Icon size={19} />
              <span>{name}</span>
              {path === '/events' && count > 0 && <b>{count >= 100 ? '99+' : count}</b>}
            </a>
          </div>
        ))}
      </nav>
      <footer>
        <div className="connection" title={connected ? 'WebSocket 已连接' : 'WebSocket 正在重连，定时刷新中'}>
          {connected ? <Radio size={19} /> : <WifiOff size={19} />}
          <span>{connected ? '实时连接正常' : '正在重连'}</span>
        </div>
        <div className="sidebar-version">
          <span>SingProbe v{session.version}</span>
          {!session.demo && <IconButton label="退出登录" icon={LogOut} onClick={logout} />}
        </div>
      </footer>
    </div>
  )
}

function Page({ path, node, params }: { path: string; node?: VPS; params: URLSearchParams }) {
  if (node) return <Detail node={node} />
  switch (path) {
    case '/': return <Overview />
    case '/nodes': return <Nodes />
    case '/monitor': return <Monitor tab={params.get('tab')} />
    case '/compare': return <Compare />
    case '/history': return <Trends />
    case '/events': return <Events tab={params.get('tab')} />
    case '/settings': return <Settings tab={params.get('tab')} />
    default: return <section className="panel"><Empty title="未找到页面或节点" action={<a className="link" href="#/">返回概览</a>} /></section>
  }
}

export function Console({ session, renew }: { session: Session; renew: () => void }) {
  const [hash, setHash] = useState(location.hash)
  const [dark, setDark] = useState(getTheme)
  const [compact, setCompact] = useState(false)
  const [revision, setRevision] = useState(0)
  const [connected, setConnected] = useState(false)
  const [toast, setToast] = useState('')
  const menu = useRef<HTMLDialogElement>(null)
  const refresh = useCallback(() => setRevision(n => n + 1), [])
  const { data, error, reload } = useQuery('snapshot', revision, snapshot)
  const logout = useMutation()
  const [rawPath, query] = hash.slice(1).split('?')
  const path = rawPath || '/'
  const nodeMatch = path.match(/^\/nodes\/([1-9]\d*)$/)
  const node = nodeMatch ? data?.nodes.find(n => n.id === Number(nodeMatch[1])) : undefined
  const page = navigation.find(item => item.path === (nodeMatch ? '/nodes' : path))
  const title = node?.name || (nodeMatch ? '节点详情' : page?.name) || '页面不存在'
  const count = data?.active.length ?? 0

  useEffect(() => {
    const onNavigate = () => {
      setHash(location.hash)
      window.scrollTo(0, 0)
      menu.current?.close()
    }
    window.addEventListener('hashchange', onNavigate)
    return () => window.removeEventListener('hashchange', onNavigate)
  }, [])
  useEffect(() => subscribe(refresh, setConnected), [refresh])
  useEffect(() => {
    document.title = title + (session.demo ? ' · 模拟数据' : '') + ' | SingProbe'
    return () => { document.title = 'SingProbe' }
  }, [title, session.demo])
  useEffect(() => {
    const theme = dark ? 'dark' : 'light'
    document.documentElement.dataset.theme = theme
    try { localStorage.setItem('singprobe.theme', theme) } catch { /* State still works without storage. */ }
  }, [dark])
  useEffect(() => {
    if (!toast) return
    const timeout = setTimeout(() => setToast(''), 3000)
    return () => clearTimeout(timeout)
  }, [toast])

  const navProps = {
    session, current: page?.path || '', connected, count,
    logout: () => {
      menu.current?.close()
      void logout.run(async () => { await write('POST', '/logout'); renew() })
    },
  }

  return (
    <div className={'shell' + (compact ? ' compact' : '')}>
      <aside><Navigation {...navProps} /></aside>
      <dialog
        aria-label="移动导航"
        className="mobile-nav"
        ref={menu}
        onClick={event => { if (event.currentTarget === event.target) menu.current?.close() }}
      >
        <Navigation {...navProps} close={() => menu.current?.close()} />
      </dialog>
      <div className="workspace">
        <header className="topbar">
          <div className="page-heading">
            <IconButton
              className="sidebar-toggle"
              icon={compact ? PanelLeftOpen : PanelLeftClose}
              label={compact ? '展开导航' : '收起导航'}
              onClick={() => setCompact(!compact)}
            />
            <IconButton className="menu-toggle" icon={Menu} label="打开导航" onClick={() => menu.current?.showModal()} />
            {nodeMatch && <a className="back" href="#/nodes">VPS 列表 <span>/</span></a>}
            <h1>{title}</h1>
          </div>
          <div className="page-tools">
            {session.demo && (
              <span className="demo-badge" aria-label="演示模式 · 模拟数据">
                <FlaskConical size={15} /><span>演示模式 · </span>模拟数据
              </span>
            )}
            <Clock />
            <IconButton
              label={dark ? '切换亮色主题' : '切换暗色主题'}
              icon={dark ? Sun : Moon}
              onClick={() => setDark(!dark)}
            />
            <a className="icon-button bell" href="#/events" aria-label="查看告警" title="查看告警">
              <Bell size={20} />{count > 0 && <i />}
            </a>
          </div>
        </header>
        <main>
          <ErrorNotice error={logout.error} />
          <ErrorNotice error={error ? (data ? '快照未更新，' : '') + error : undefined} retry={reload} />
          {!data && !error && <Loading />}
          {data && (
            <ConsoleContext.Provider value={{ ...data, revision, session, dark, connected, refresh, notify: setToast }}>
              <Suspense fallback={<Loading />}>
                <Page key={hash} path={path} node={node} params={new URLSearchParams(query)} />
              </Suspense>
            </ConsoleContext.Provider>
          )}
        </main>
      </div>
      {toast && <div className="toast" role="status"><CircleCheck size={18} />{toast}</div>}
    </div>
  )
}
