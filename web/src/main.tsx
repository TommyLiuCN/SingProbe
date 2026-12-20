import { Component, useCallback, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowRight, Eye, EyeOff, LockKeyhole } from 'lucide-react'
import './styles/base.css'
import './styles/layout.css'
import './styles/charts.css'
import './styles/pages.css'
import './styles/responsive.css'
import { get, sessionEvent, write } from './api.ts'
import { useMutation, useQuery } from './state.tsx'
import { Brand, ErrorNotice, IconButton, Loading, Submit } from './ui.tsx'
import { Console } from './Console.tsx'
import type { Session } from './types.ts'

function Login({ authenticated }: { authenticated: () => void }) {
  const [password, setPassword] = useState('')
  const [visible, setVisible] = useState(false)
  const { error, busy, run } = useMutation()
  return (
    <main className="login">
      <div>
        <Brand />
        <form
          className="panel form"
          onSubmit={event => {
            event.preventDefault()
            void run(async () => {
              await write('POST', '/login', { password })
              setPassword('')
              authenticated()
            })
          }}
        >
          <h1>登录控制台</h1>
          <label htmlFor="password">管理员密码</label>
          <input type="hidden" name="username" autoComplete="username" value="admin" />
          <div className="password">
            <LockKeyhole size={17} />
            <input
              id="password"
              type={visible ? 'text' : 'password'}
              autoComplete="current-password"
              name="password"
              required
              autoFocus
              value={password}
              onChange={event => setPassword(event.target.value)}
            />
            <IconButton
              icon={visible ? EyeOff : Eye}
              label={visible ? '隐藏密码' : '显示密码'}
              onClick={() => setVisible(!visible)}
            />
          </div>
          <ErrorNotice error={error} />
          <Submit busy={busy}>登录<ArrowRight size={17} /></Submit>
        </form>
      </div>
    </main>
  )
}

function App() {
  const [generation, setGeneration] = useState(0)
  const renew = useCallback(() => setGeneration(n => n + 1), [])
  const { data, error, reload } = useQuery('session:' + generation, 0, signal => get<Session>('/session', signal))
  useEffect(() => {
    window.addEventListener(sessionEvent, renew)
    return () => window.removeEventListener(sessionEvent, renew)
  }, [renew])

  if (error) return <main className="startup"><ErrorNotice error={error} retry={reload} /></main>
  if (!data) return <main className="startup"><Loading text="连接控制端" /></main>
  if (!data.authenticated) return <Login authenticated={renew} />
  return <Console session={data} renew={renew} />
}

class RenderBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  render() {
    return this.state.failed
      ? <main className="startup"><ErrorNotice error="页面加载异常" retry={() => location.reload()} /></main>
      : this.props.children
  }
}

// Restore the chosen palette before the session request and login screen.
try {
  document.documentElement.dataset.theme = localStorage.getItem('singprobe.theme') === 'dark' ? 'dark' : 'light'
} catch { /* The stylesheet defaults to light when storage is unavailable. */ }

createRoot(document.getElementById('root')!).render(<RenderBoundary><App /></RenderBoundary>)
