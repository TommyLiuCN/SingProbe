import { useState } from 'react'
import { ArrowRight, Plus, Search, Server } from 'lucide-react'
import { bj, fmt, monthly, now, relativeTime } from '../domain.ts'
import { useConsole } from '../state.tsx'
import { NodeEditor } from '../node-management.tsx'
import { Empty, NodeName, NodeStatus, Select } from '../ui.tsx'

export default function Nodes() {
  const { nodes, session } = useConsole()
  const [create, setCreate] = useState(false)
  const [search, setSearch] = useState('')
  const [status, setStatus] = useState('all')
  const [order, setOrder] = useState('id')
  const filtered = nodes.filter(n => {
    const words = [n.name, n.provider, n.region, n.line, n.config].join(' ').toLowerCase()
    const state = n.revoked ? 'revoked' : n.online ? 'online' : n.last_seen ? 'offline' : 'waiting'
    return words.includes(search.trim().toLowerCase()) && (status === 'all' || state === status)
  })
  if (order === 'price') filtered.sort((a, b) => (monthly(a) ?? 0) - (monthly(b) ?? 0))
  if (order === 'expiry') filtered.sort((a, b) => (a.expires || '9999').localeCompare(b.expires || '9999'))
  if (order === 'name') filtered.sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'))
  const today = bj(now(), 'day')

  return (
    <>
      <div className="toolbar">
        <div className="filters">
          <label className="search">
            <Search size={16} />
            <input
              type="search"
              aria-label="搜索节点"
              placeholder="搜索节点、服务商或地区"
              value={search}
              onChange={event => setSearch(event.target.value)}
            />
          </label>
          <Select aria-label="节点状态" value={status} onChange={event => setStatus(event.target.value)}>
            <option value="all">全部状态</option>
            <option value="online">在线</option>
            <option value="offline">离线</option>
            <option value="waiting">待接入</option>
            <option value="revoked">已吊销</option>
          </Select>
          <Select aria-label="排序方式" value={order} onChange={event => setOrder(event.target.value)}>
            <option value="id">默认排序</option>
            <option value="name">按名称排序</option>
            <option value="price">月均成本从低到高</option>
            <option value="expiry">即将到期优先</option>
          </Select>
        </div>
        {session.demo ? <span className="muted">演示节点仅供查看</span> : (
          <button className="btn primary" type="button" onClick={() => setCreate(true)}><Plus size={16} />添加节点</button>
        )}
      </div>
      <section className="panel">
        <header className="panel-header"><h2>服务器 <small>{filtered.length} 台</small></h2></header>
        {!filtered.length ? <Empty
          title={nodes.length ? '没有匹配的节点' : '尚未添加节点'}
          icon={Server}
          note={nodes.length ? '尝试修改筛选条件。' : '点击「添加节点」登记套餐信息，随后获取独立探针密钥。'}
        /> : (
          <div className="table-wrap">
            <table className="responsive" aria-label="VPS 列表">
              <thead><tr>
                <th>节点 / 地区</th><th>状态</th><th>服务商 / 线路</th><th>配置</th>
                <th>月均成本</th><th>到期日期</th><th>上次心跳</th><th></th>
              </tr></thead>
              <tbody>
                {filtered.map(node => (
                  <tr key={node.id}>
                    <td><NodeName node={node} byline={node.region} /></td>
                    <td data-label="状态"><NodeStatus node={node} /></td>
                    <td data-label="服务商 / 线路" className="wrap">
                      {node.provider || '—'}<small>{node.line}</small>
                    </td>
                    <td data-label="配置" className="wrap">{node.config || '—'}</td>
                    <td data-label="月均成本">¥{fmt(monthly(node), 2)}</td>
                    <td data-label="到期日期" className={node.expires && node.expires < today ? 'text-danger' : ''}>
                      {node.expires || '未设置'}
                    </td>
                    <td data-label="上次心跳" title={node.last_seen ? bj(node.last_seen) : undefined}>
                      {relativeTime(node.last_seen)}
                    </td>
                    <td><a href={'#/nodes/' + node.id} className="link">详情<ArrowRight size={14} /></a></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {create && <NodeEditor close={() => setCreate(false)} />}
    </>
  )
}
