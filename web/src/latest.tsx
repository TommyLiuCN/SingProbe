import { useState } from 'react'
import { Route } from 'lucide-react'
import { get } from './api.ts'
import { bj, fmt, metricText, now, targetLabel } from './domain.ts'
import { useConsole, useQuery } from './state.tsx'
import type { Latest, Target, VPS } from './types.ts'
import { Dialog, Empty, ErrorNotice, Loading, NodeName, NodeStatus } from './ui.tsx'

const reasons: Record<string, string> = {
  not_allowed: '本地未授权',
  unsafe_target: '目标地址被拦截',
  permission: '探针权限不足',
  rate_limit: '已限频',
  state_error: '限频状态不可用',
  busy: '探针繁忙',
  unsupported: '不支持此测试',
  dns: '域名解析失败',
  timeout: '测试超时',
  connect: '连接失败',
  tls: 'TLS 握手失败',
  http: 'HTTP 响应异常',
  redirect: '重定向被拦截',
  payload: '下载内容异常',
  unreachable: '目标不可达',
}

function ResultBadge({ target, sample, node }: { target: Target; sample?: Latest; node: VPS }) {
  if (!sample) return <span className="badge neutral">{target.enabled ? '暂无测量' : '已停用'}</span>
  const stale = now() - sample.at > Math.max(60, target.interval_sec * 2 + 15)
  const [text, color] = sample.status === 'failed' ? ['测试失败', 'red']
    : sample.status === 'missing' ? ['测量缺失', 'amber'] : ['成功', 'green']
  const note = !target.enabled ? '目标停用' : !node.online ? '节点离线' : stale ? '数据过期' : ''
  return (
    <>
      <span className={'badge ' + (note ? 'neutral' : color)}>{note ? '末次' : ''}{text}</span>
      {note && <small>{note}</small>}
      {sample.reason && <small title={sample.reason}>{reasons[sample.reason] ?? sample.reason}</small>}
    </>
  )
}

type Trace = { node: VPS; target: Target; sample: Latest }

export function LatestTable({ nodeId, targetId }: { nodeId?: number; targetId?: number }) {
  const { nodes, targets, revision } = useConsole()
  const [trace, setTrace] = useState<Trace>()
  const path = nodeId ? '/latest?node_id=' + nodeId : '/latest'
  const { data, error, loading, reload } = useQuery(path, revision, signal => get<Latest[]>(path, signal))
  const selectedNodes = nodes.filter(n => !nodeId || n.id === nodeId)
  const selectedTargets = targets.filter(t => !targetId || t.id === targetId)
  const rows = selectedNodes.flatMap(node => selectedTargets.filter(t => t.node_ids.includes(node.id)).map(target => {
    const sample = data?.find(r => r.node_id === node.id && r.target_id === target.id)
    return { node, target, sample }
  }))

  return (
    <section className="panel">
      <header className="panel-header">
        <h2>最新测量</h2>
        <span className="muted">仅 ICMP 统计丢包，吞吐量为 HTTPS 下载</span>
      </header>
      <ErrorNotice error={error} retry={reload} />
      {loading && <Loading />}
      {data && !rows.length && <Empty title="尚无目标分配" />}
      {data && rows.length > 0 && (
        <div className="table-wrap">
          <table className="responsive" aria-label="最新测量">
            <thead><tr>
              <th>{nodeId ? '目标 / 方向' : '节点'}</th>
              {!nodeId && <th>节点状态</th>}<th>测试结果</th><th>延迟</th><th>抖动</th><th>丢包率</th>
              <th>吞吐量 / 路径</th><th>测量时间</th>
            </tr></thead>
            <tbody>
              {rows.map(({ node, target, sample }) => (
                <tr key={node.id + '-' + target.id}>
                  <td>{nodeId ? (
                    <>
                      <strong>{targetLabel(target)}</strong>
                      <small>{target.kind === 'throughput' ? '目标 → VPS' : 'VPS → 目标'}</small>
                    </>
                  ) : <NodeName node={node} byline={node.line} />}</td>
                  {!nodeId && <td data-label="节点状态"><NodeStatus node={node} /></td>}
                  <td data-label="测试结果"><ResultBadge target={target} node={node} sample={sample} /></td>
                  <td data-label="延迟">{metricText('latency_ms', sample?.latency_ms)}</td>
                  <td data-label="抖动">{metricText('jitter_ms', sample?.jitter_ms)}</td>
                  <td data-label="丢包率">{metricText('loss_pct', sample?.loss_pct)}</td>
                  <td data-label="吞吐量 / 路径">
                    {target.kind === 'trace' && sample?.hops?.length ? (
                      <button type="button" className="link" onClick={() => setTrace({ node, target, sample })}>
                        <Route size={14} />查看路径
                      </button>
                    ) : <>
                      {metricText('avg_mbps', sample?.mbps)}
                      {Boolean(sample?.bytes) && <small>{sample!.bytes.toLocaleString()} B</small>}
                    </>}
                  </td>
                  <td data-label="测量时间">{sample ? bj(sample.at) : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {trace && (
        <Dialog title="网络路径" close={() => setTrace(undefined)}>
          <p>{trace.node.name} → {trace.target.host}</p>
          <p className="muted">{bj(trace.sample.at)} · IPv{trace.target.family}</p>
          <div className="table-wrap">
            <table>
              <thead><tr><th>跳数</th><th>地址</th><th>往返延迟</th></tr></thead>
              <tbody>
                {trace.sample.hops?.map(hop => (
                  <tr key={hop.ttl}>
                    <td>{hop.ttl}</td><td><code>{hop.ip || '未返回公网地址'}</code></td>
                    <td>{fmt(hop.latency_ms, 2, ' ms')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Dialog>
      )}
    </section>
  )
}
