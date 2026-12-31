// /platform/* the console's request layer.
//
// It knows only what belongs to this subtree: the base path, which token it sends, that a 401 means a dead
// session, and that a successful body is wrapped in `data`. Everything protocol-shaped — the session header,
// JSON encoding, the decision "did this fail", and the sentence shown for it — comes from src/net/client, so
// this subtree and the tenant app cannot drift apart again. apiBase is resolved here by the same rule the
// tenant app uses in config/base.js (the runtime source of truth is window.APP_CONFIG.apiBase /
// VITE_API_BASE), because src/platform/ must stay liftable out of the tree.
//
// Response convention (nexus/docs/error-codes.md):
//   - success: {code:200, msg, data}                    → resolves to `data`
//   - business failure: {code:400, error, params, msg}   → throws RequestError with code / error / params / data
//   - transport: 401/403/404/409/5xx {error, message}    → throws RequestError with the status
//     401 also drops the local session (expired token, disabled account)

import { getToken, clearAuth } from './auth'
import { createClient, errorFrom, readJson, RequestError } from '../net/client'
import i18n, { formatError } from '../locales'

const t = (key, params) => i18n.global.t(key, params)

const resolveApiBase = () => {
  if (typeof window !== 'undefined' && window.APP_CONFIG?.apiBase) {
    return window.APP_CONFIG.apiBase
  }
  return import.meta.env.VITE_API_BASE || '/nexus'
}

const apiBase = resolveApiBase()

// A 401 is always reported in the console's own words: the gateways send an English `message`, and letting it
// through would put an English phrase into a Chinese bar (and the mirror image into the English one).
const sessionExpired = () =>
  formatError({ error: 'auth.session_expired', message: t('apiError.sessionExpired') })

const client = createClient({
  getToken,
  // The console's 401 is a dead session: drop it, then hand the caller the sentence that says to sign in again.
  onUnauthorized: () => {
    clearAuth()
    throw new RequestError(sessionExpired(), { status: 401, error: 'auth.session_expired' })
  },
  // The console's envelope convention: a screen wants `data`, not the wrapper.
  unwrap: (body) => (body ? body.data : null)
})

const url = (path) => `${apiBase}/platform${path}`

// request sends one platform call and resolves to `data`; every failure throws RequestError.
// auth=false is for login, where there is no token yet.
const request = (path, opts = {}) => client.request(url(path), opts)

const qs = (params) => {
  const p = new URLSearchParams()
  Object.entries(params || {}).forEach(([k, v]) => {
    if (v !== undefined && v !== null && v !== '') p.set(k, v)
  })
  const s = p.toString()
  return s ? `?${s}` : ''
}

const seg = (v) => encodeURIComponent(v)

// blobRequest takes a binary body (an asset package). The JSON path would choke on it, so the same client is
// asked for the raw response and only the outcome is decided here — with the download's own wording when the
// body has nothing to say.
const blobRequest = async (path) => {
  const resp = await client.request(url(path), { raw: true })
  if (!resp.ok) {
    throw errorFrom(await readJson(resp), resp, t('apiError.downloadFailed', { status: resp.status }))
  }
  const blob = await resp.blob()
  const cd = resp.headers.get('Content-Disposition') || ''
  const m = /filename="?([^";]+)"?/.exec(cd)
  return { blob, filename: m ? m[1] : 'asset.zip' }
}

// 静态资源路径：icon 形如 /static/llm/openai.png（后端 static 挂载），完整 URL 原样返回。
// 与控制台的那份逻辑同源，但平台子树不 import 控制台代码，所以这里自带一份。
export const resolveAsset = (p) => {
  if (!p) return ''
  if (/^(https?:)?\/\//.test(p)) return p
  return `${apiBase}${p.startsWith('/') ? p : `/${p}`}`
}

export const api = {
  // 登录：没有租户字段，身份完全由平台用户表决定
  login: (name, password) => request('/login', { method: 'POST', auth: false, body: { name, password } }),

  // 身份与"我的租户"
  me: () => request('/me'),
  myTenants: () => request('/me/tenants'),
  // 「用户」启停自己名下的租户（管理员走 setTenantStatus）
  setMyTenantStatus: (schema, status) =>
    request(`/me/tenants/${seg(schema)}/status`, { method: 'PUT', body: { status } }),

  // 「用户」读写自己名下租户的工作流运行参数（系统级只读对照；管理员走 getTenantFlowConfigs / setTenantFlowConfigs）
  getMyTenantFlowConfigs: (schema) => request(`/me/tenants/${seg(schema)}/flowconfigs`),
  setMyTenantFlowConfigs: (schema, body) =>
    request(`/me/tenants/${seg(schema)}/flowconfigs`, { method: 'PUT', body }),

  // 「用户」读写自己名下租户的智能体运行参数（与 flowconfigs 对称；本表不接受 -1）
  getMyTenantAgentConfigs: (schema) => request(`/me/tenants/${seg(schema)}/agentconfigs`),
  setMyTenantAgentConfigs: (schema, body) =>
    request(`/me/tenants/${seg(schema)}/agentconfigs`, { method: 'PUT', body }),

  // 「用户」读写自己名下租户的会话配额（只开放两个会话字段；管理员走 getTenantQuota / setTenantQuota）
  getMyTenantQuota: (schema) => request(`/me/tenants/${seg(schema)}/quota`),
  setMyTenantQuota: (schema, body) =>
    request(`/me/tenants/${seg(schema)}/quota`, { method: 'PUT', body }),

  // 「用户」为名下租户的根账号 primary 重置密码（忘记初始密码时的自助恢复口）
  resetMyTenantPrimaryPassword: (schema, password) =>
    request(`/me/tenants/${seg(schema)}/primary/password`, { method: 'POST', body: { password } }),

  // 自助改密：本人凭旧密码更换（管理员代人重置走 resetUserPassword）
  changeMyPassword: (oldPassword, newPassword) =>
    request('/me/password', { method: 'POST', body: { old_password: oldPassword, new_password: newPassword } }),

  // 跨租户资源分发（platform.shared_assets）：审核 / 下架 / 可见范围。
  // 平台侧只做治理不搬运：快照由租户侧上架产生（/admin/share/listings），安装也在租户侧。
  // 状态机：draft → pending → listed | rejected；listed → delisted（越级一律 400）。
  listAssets: (params) => request(`/assets${qs(params)}`),
  // 详情比列表多带 manifest（完整文件清单）、install_count（装过几家）、allowlist
  getAsset: (id) => request(`/assets/${seg(id)}`),
  // body: { action: 'approve' | 'reject' | 'delist', note }
  reviewAsset: (id, body) => request(`/assets/${seg(id)}/review`, { method: 'POST', body }),
  // 彻底删除：listed / delisted 都能直接删（不要求先下架）；pending / rejected / draft 后端会拒
  deleteAsset: (id) => request(`/assets/${seg(id)}`, { method: 'DELETE' }),
  getAssetVisibility: (id) => request(`/assets/${seg(id)}/visibility`),
  // body: { visibility: 'all' | 'allowlist', schemas: [] }（白名单全量替换，不提供单条增删）
  setAssetVisibility: (id, body) => request(`/assets/${seg(id)}/visibility`, { method: 'PUT', body }),

  // 跨服务器搬运（手工包）：导出成 zip / 上传 zip 导入。
  // 导出回 Blob（不能走 JSON request）；导入是 multipart，成功回 {asset, overwritten, warnings}。
  // 导入后一律 pending —— 对面审过不等于本机放行，要在审核页重新过一眼。
  exportAssetPackage: (id) => blobRequest(`/assets/${seg(id)}/package`),
  // 导入是 multipart：FormData 交给 client 直接发送（Content-Type 必须留给浏览器自己加 boundary）。
  importAssetPackage: (file, { origin = '', force = false } = {}) => {
    const fd = new FormData()
    fd.append('file', file)
    if (origin) fd.append('origin', origin)
    if (force) fd.append('force', '1')
    return request('/asset-imports', { method: 'POST', body: fd })
  },

  // 跨服务器市场（两个方向）：
  //   peers        —— 我去拉的那一端（对方地址 + 对方给我的市场令牌）
  //   marketTokens —— 允许谁来拉我（明文只在创建时回一次，库里只有 sha256）
  listPeers: () => request('/peers'),
  createPeer: (body) => request('/peers', { method: 'POST', body }),
  updatePeer: (id, body) => request(`/peers/${seg(id)}`, { method: 'PUT', body }),
  deletePeer: (id) => request(`/peers/${seg(id)}`, { method: 'DELETE' }),
  // 代理对端目录，并标注本机是否已导入（imported / local.build）
  peerCatalog: (id, kind = '') => request(`/peers/${seg(id)}/catalog${kind ? `?kind=${encodeURIComponent(kind)}` : ''}`),
  // body: {asset_id, force}；force=true 覆盖同来源同名资产（本地版本 +1）
  importFromPeer: (id, body) => request(`/peers/${seg(id)}/import`, { method: 'POST', body }),
  listMarketTokens: () => request('/market-tokens'),
  createMarketToken: (name) => request('/market-tokens', { method: 'POST', body: { name } }),
  setMarketToken: (id, enabled) =>
    request(`/market-tokens/${seg(id)}`, { method: 'PUT', body: { enabled } }),
  deleteMarketToken: (id) => request(`/market-tokens/${seg(id)}`, { method: 'DELETE' }),
  // 市场出口策略：open=true 表示允许不带令牌读本机市场（默认 false）
  getMarketSettings: () => request('/market-settings'),
  setMarketSettings: (open) => request('/market-settings', { method: 'PUT', body: { open } }),

  // 上架审核策略：租户上架资产要不要过平台审核（全局默认 + 按租户覆盖）
  // 只管「上架」；「从远端拉取」的审核在 peer 的 install_policy 上，两码事。
  getListingPolicy: () => request('/listing-policy'),
  setListingDefault: (requireReview) =>
    request('/listing-policy', { method: 'PUT', body: { require_review: requireReview } }),
  // requireReview 传 null = 删掉该租户的覆盖，回到全局默认
  setListingOverride: (schema, requireReview) =>
    request(`/listing-policy/${seg(schema)}`, { method: 'PUT', body: { require_review: requireReview } }),

  // 租户管理（管理员）
  listTenants: (params) => request(`/tenants${qs(params)}`),
  // 新建租户用：自动探索一个未被占用的 schema（t0、t1、t2… 取第一个可用的）
  nextTenantSchema: () => request('/tenant-schemas/next'),
  createTenant: (body) => request('/tenants', { method: 'POST', body }),
  getTenant: (schema) => request(`/tenants/${seg(schema)}`),
  updateTenant: (schema, body) => request(`/tenants/${seg(schema)}`, { method: 'PUT', body }),
  // 彻底删除租户（不可逆）：正常状态的租户后端会拒，必须先停用
  deleteTenant: (schema) => request(`/tenants/${seg(schema)}`, { method: 'DELETE' }),
  setTenantStatus: (schema, status) => request(`/tenants/${seg(schema)}/status`, { method: 'PUT', body: { status } }),
  // 原始配额行 + 系统顶 + 兜底 + 生效值（编辑框绑原始值，生效值只做展示）
  getTenantQuota: (schema) => request(`/tenants/${seg(schema)}/quota`),
  setTenantQuota: (schema, quota) => request(`/tenants/${seg(schema)}/quota`, { method: 'PUT', body: quota }),

  // 插件授权（platform.tenant_plugins 的租户行；row = 本租户原始行，null = 未开通）
  // 只有租户行：系统默认行已移除，「上架即对所有租户开放」改为逐个授权。
  getTenantPlugins: (schema) => request(`/tenants/${seg(schema)}/plugins`),
  setTenantPlugin: (schema, name, body) =>
    request(`/tenants/${seg(schema)}/plugins/${seg(name)}`, { method: 'PUT', body }),
  deleteTenantPlugin: (schema, name) =>
    request(`/tenants/${seg(schema)}/plugins/${seg(name)}`, { method: 'DELETE' }),
  // 插件管理页一次取全：插件清单（含实现 + blocked）+ 租户列表 + 各租户原始行 + 启用状态
  getPluginOverview: () => request('/plugins'),
  // 全局停用（platform.plugin_gates）：急停口，缺省放行、压过租户的显式开启。
  // 没有列表接口 —— /plugins 上每个插件已经带 blocked。
  setPluginGate: (name, body) => request(`/system/plugin-gates/${seg(name)}`, { method: 'PUT', body }),
  deletePluginGate: (name) => request(`/system/plugin-gates/${seg(name)}`, { method: 'DELETE' }),

  // 工具能力的平台授权（platform.tenant_capabilities；键名仍是 sandbox.*）
  // row = 本租户原始行（null = 没设过 = 未开通），blocked = 全局闸是否拦下，allowed = 生效值。
  // 关闭后即使租户给 agent 授了对应工具，目录置灰且执行层直接拒。
  getTenantCapabilities: (schema) => request(`/tenants/${seg(schema)}/capabilities`),
  setTenantCapability: (schema, key, body) =>
    request(`/tenants/${seg(schema)}/capabilities/${seg(key)}`, { method: 'PUT', body }),
  deleteTenantCapability: (schema, key) =>
    request(`/tenants/${seg(schema)}/capabilities/${seg(key)}`, { method: 'DELETE' }),
  // 全局硬闸（platform.capability_gates）：急停口，缺省放行、压过租户的显式开启。
  // blocked=false 走删行，所以「解除拦截」与 DELETE 等价，界面上只需一个开关 + 恢复默认。
  getCapabilityGates: () => request('/system/capability-gates'),
  setCapabilityGate: (key, body) =>
    request(`/system/capability-gates/${seg(key)}`, { method: 'PUT', body }),
  deleteCapabilityGate: (key) => request(`/system/capability-gates/${seg(key)}`, { method: 'DELETE' }),

  // 工作流运行参数（platform.flow_configs 的租户行；系统行只读，接口里回 system 供对照）
  getTenantFlowConfigs: (schema) => request(`/tenants/${seg(schema)}/flowconfigs`),
  setTenantFlowConfigs: (schema, body) => request(`/tenants/${seg(schema)}/flowconfigs`, { method: 'PUT', body }),

  // 智能体运行参数（platform.agent_configs 的租户行；本表不接受 -1，只接受 >= 1）
  getTenantAgentConfigs: (schema) => request(`/tenants/${seg(schema)}/agentconfigs`),
  setTenantAgentConfigs: (schema, body) =>
    request(`/tenants/${seg(schema)}/agentconfigs`, { method: 'PUT', body }),

  // 系统设置（platform.* 的系统行 tenant_id = ''）：全局默认 / 硬顶
  getSystemFlowConfigs: () => request('/system/flowconfigs'),
  setSystemFlowConfigs: (body) => request('/system/flowconfigs', { method: 'PUT', body }),
  getSystemQuota: () => request('/system/quota'),
  setSystemQuota: (body) => request('/system/quota', { method: 'PUT', body }),
  // LLM usage ledger across tenants (read-only)
  getLlmUsageSummary: (params) => request(`/llm-usage/summary${qs(params)}`),
  getLlmUsageSettings: () => request('/llm-usage/settings'),
  setLlmUsageSettings: (body) => request('/llm-usage/settings', { method: 'PUT', body }),
  setLlmUsagePurgePermission: (schema, body) =>
    request(`/llm-usage/tenants/${seg(schema)}/purge`, { method: 'PUT', body }),
  llmUsagePurgePreview: (body) => request('/llm-usage/purge/preview', { method: 'POST', body }),
  llmUsagePurge: (body) => request('/llm-usage/purge', { method: 'POST', body }),
  // 智能体运行参数的系统行（platform.agent_configs，tenant_id = ''）
  getSystemAgentConfigs: () => request('/system/agentconfigs'),
  setSystemAgentConfigs: (body) => request('/system/agentconfigs', { method: 'PUT', body }),

  // 系统设置 - LLM 服务商预设（platform.llm_provider_presets，全局共享；租户侧只读）
  listLlmPresets: () => request('/system/llm-provider-presets'),
  createLlmPreset: (body) => request('/system/llm-provider-presets', { method: 'POST', body }),
  updateLlmPreset: (id, body) => request(`/system/llm-provider-presets/${seg(id)}`, { method: 'PUT', body }),
  deleteLlmPreset: (id) => request(`/system/llm-provider-presets/${seg(id)}`, { method: 'DELETE' }),

  // Runtime (read-only): the sandbox / browser pools' live load plus the cross-tenant run ledger. An unreachable pool
  // answers 200 with reachable=false, so a rejection here is a real error (session, network, server).
  getRuntimeSandbox: () => request('/runtime/sandbox'),
  getRuntimeBrowser: () => request('/runtime/browser'),
  getRuntimeRuns: (params) => request(`/runtime/runs${qs(params)}`),

  // 管理审计（platform.audit_logs）
  listAudit: (params) => request(`/audit${qs(params)}`),
  listAuditActors: (params) => request(`/audit/actors${qs(params)}`),
  getAuditSettings: () => request('/audit/settings'),
  setAuditSettings: (body) => request('/audit/settings', { method: 'PUT', body }),
  listAuditPurgePermissions: () => request('/audit/purge-permissions'),
  setAuditPurgePermission: (schema, body) =>
    request(`/audit/purge-permissions/${seg(schema)}`, { method: 'PUT', body }),
  setAuditTenantRetention: (schema, retentionDays) =>
    request(`/audit/tenants/${seg(schema)}/retention`, { method: 'PUT', body: { retention_days: retentionDays } }),
  auditPurgePreview: (body) => request('/audit/purge/preview', { method: 'POST', body }),
  auditPurge: (body) => request('/audit/purge', { method: 'POST', body }),
  getAudit: (id) => request(`/audit/${seg(id)}`),

  // 平台用户管理（管理员）
  listUsers: (params) => request(`/users${qs(params)}`),
  // 某用户名下的租户（详情卡「名下租户」块）
  getUserTenants: (id) => request(`/users/${seg(id)}/tenants`),
  createUser: (body) => request('/users', { method: 'POST', body }),
  updateUser: (id, body) => request(`/users/${seg(id)}`, { method: 'PUT', body }),
  resetUserPassword: (id, password) => request(`/users/${seg(id)}/password`, { method: 'POST', body: { password } })
}

export default api
