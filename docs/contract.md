# v1 开发契约

路径相对于仓库根目录。模块名见 go.mod，字段以 internal/model/model.go 为准。JSON snake_case，时间戳 Unix 秒，时区 Asia/Shanghai，金额人民币。ID 为正整数，区间 [from,to)。列表空值用 []。前端 hash 路由。

完整的请求、响应、鉴权方式和限制见 [OpenAPI 3.1 接口定义](openapi.yaml)。除根路径 `/healthz` 外，以下接口均以 `/api/v1` 为前缀。除文件导出和 WebSocket 握手外，返回直接 JSON 数据，错误为 `{"error":"简短中文说明"}`，无响应体的成功写入返回 204。管理端使用 HttpOnly 会话 Cookie。

浏览器写请求和 WebSocket 握手须带一个同源 `Origin`，非浏览器写请求可省略。空值或重复的 `Origin` 返回 403。写请求拒绝跨站或多值的 `Sec-Fetch-Site`（403），要求单个 `Content-Type: application/json`（否则 415），空体 DELETE 可省略。探针心跳只接受一个 `Authorization` 请求头（否则 401）。

- GET /session → {authenticated:boolean,demo:boolean,version:string}。POST /login {password}，POST /logout {}。演示自动认证，只读节点、任务、密钥和通知，允许更改分析设置、告警规则（本地模拟）。GET /ws 同源 WebSocket 发送 {"type":"refresh","at":秒}。
- GET /nodes → Node[]。POST /nodes {name,provider,region,config,price,billing_months,line,expires} → {node:Node,token:string}。PUT /nodes/{id} 同输入 → Node。DELETE /nodes/{id} 级联删除，POST /nodes/{id}/rotate {} → {token:string}，POST /nodes/{id}/revoke {}。
- GET /targets → Target[]。POST /targets 提交完整 Target，省略 id（兼容 0）→ Target。PUT /targets/{id} 只允许修改 name、enabled、interval_sec、node_ids，提交全量，非零 id 须与路径一致。删除目标 DELETE /targets/{id} 级联。明确勾选 authorized。1–16 个授权节点/目标，最多 32 个目标/节点。单目标唯一协议、地址族与方向。监测方向 VPS→目标，throughput 仅 HTTPS 目标→VPS 下载。interval_sec 15..86400，trace 最少300秒，throughput 最少3600秒、单次 65536..8388608 字节，每节点最多2个启用的吞吐量任务。tcp 端口 1..65535，http/https/tls/throughput 仅 80,443,8080,8443。path 仅 HTTP 类（含吞吐）以 / 开头，无参数、转义、锚点、凭据。禁内网、特殊保留地址、重定向和批量扫描。
- POST /agent/heartbeat Header Authorization: Bearer <token>，15s 一次，首次 results=[]，请求 Heartbeat 返回 Plan。探针独立从本地已授权主机列表过滤（精确 host 匹配）、校验并固定公网地址。System 和 Result 只用受限类型与安全错误码。服务器按凭据决定节点，校验已分配的目标及频率，拒绝非法数据。时间超出服务器时间 ±120 秒不写入。凭据仅首次创建和轮换时明文返回。无 WebSocket 探针命令。
- GET /settings → Settings，PUT /settings 完整 → Settings。peak_start/end 为 HH:mm，起止不能相同，可跨午夜。raw_days 1..90，aggregate_days >=raw_days 且 <=730，权重各 0..100 且总和>0。
- GET /rules → Rule[]，PUT /rules 完整数组 → Rule[]。GET /events?limit=100&node_id=&active=true → Event[]，参数均可选。GET /channels → {webhook:boolean,telegram:boolean}。PUT /channels {webhook_url?:string,telegram_token?:string,telegram_chat_id?:string} → 同 GET。省略保留，空字符串清除，凭据永不回显。
- GET /analysis?target_id=1&node_ids=1,2,3&from=秒&to=秒&step=秒&bandwidth_target_id=2 → 下列 Analysis。仅 target_id 必填，默认关联全部节点、过去24h，默认自选 step，bandwidth_target_id 可选，指定独立下载服务以计算吞吐量。禁止混合其他服务。GET /export?format=csv|json|html 其余参数同分析，导出可追溯的区间数据。GET /latest?node_id=1 → (Result & {node_id:number})[]，每一已分配的节点-目标的最后结果，node_id 可选，尚无结果时不返回该对。
- GET /healthz 在根路径，返回 {"status":"ok"}。

Analysis = {demo:boolean,from:number,to:number,step:number,target:Target,bandwidth_target?:Target,settings:Settings,nodes:NodeAnalysis[],archived:boolean,retained_from?:number}
NodeAnalysis = {node:Node,summary:Metrics,peak:Metrics,off_peak:Metrics,series:Point[],monthly_cost:number,score:number|null,components:Record<string,number|null>}
Point = Metrics & {at:number}
Metrics = {ok:number,failed:number,missing:number,latency_ms:number|null,jitter_ms:number|null,loss_pct:number|null,availability:number|null,p50:number|null,p95:number|null,p99:number|null,avg_mbps:number|null,peak_mbps:number|null}
百分比取值 0..100。缺测不补 0。score 0..100，components 为各指标 0..100 子分值，缺项为 null 并排除相应权重。按区间内目标采样间隔估算缺口，明确标注估算。对比按相同目标服务进行。
