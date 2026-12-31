<template>
  <div class="audit-view">
    <div class="card">
      <div class="bar">
        <span class="title">{{ t('platform.audit.title') }}</span>
        <el-input v-model="filters.schema" size="small" clearable style="width: 140px"
                  :placeholder="t('platform.audit.schemaPlaceholder')" @keyup.enter="reload" />
        <el-date-picker v-model="dateRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                        :start-placeholder="t('platform.audit.from')" :end-placeholder="t('platform.audit.to')" />
        <el-select v-model="filters.actorId" size="small" filterable clearable style="width: 180px"
                   :placeholder="t('platform.audit.actorPlaceholder')">
          <el-option v-for="a in actorOptions" :key="a.id + a.schema" :label="actorLabel(a)" :value="a.id" />
        </el-select>
        <el-autocomplete v-model="filters.action" size="small" clearable style="width: 220px"
                         :placeholder="t('platform.audit.actionPlaceholder')"
                         :fetch-suggestions="queryActionPrefixes">
          <template #default="{ item }">
            <span>{{ item.label }}</span>
            <span class="dim"> · {{ item.value }}</span>
          </template>
        </el-autocomplete>
        <el-select v-model="filters.status" size="small" clearable style="width: 120px"
                   :placeholder="t('platform.audit.statusPlaceholder')">
          <el-option :label="t('platform.audit.statusOk')" value="ok" />
          <el-option :label="t('platform.audit.statusError')" value="error" />
        </el-select>
        <el-button size="small" type="primary" :loading="loading" @click="reload">{{ t('platform.audit.query') }}</el-button>
        <el-button size="small" @click="openSettings">{{ t('platform.audit.settingsBtn') }}</el-button>
        <el-button size="small" type="danger" plain @click="openPurge">{{ t('platform.audit.purgeBtn') }}</el-button>
        <HelpButton topic="page-platform-audit" />
        <span class="total">{{ t('platform.audit.total', { n: total }) }}</span>
      </div>
      <el-table v-loading="loading" :data="rows" size="small" max-height="calc(100vh - 240px)" @row-click="openDetail">
        <el-table-column :label="t('platform.audit.colTime')" width="170">
          <template #default="{ row }">{{ fmtTime(row.occurred_at) }}</template>
        </el-table-column>
        <el-table-column :label="t('platform.audit.colSchema')" width="90">
          <template #default="{ row }">{{ row.schema || 'platform' }}</template>
        </el-table-column>
        <el-table-column :label="t('platform.audit.colActor')" min-width="140" show-overflow-tooltip>
          <template #default="{ row }">{{ row.actor_name || row.actor_id || '—' }}<span class="dim"> · {{ row.actor_kind }}</span></template>
        </el-table-column>
        <el-table-column prop="action" :label="t('platform.audit.colAction')" min-width="180" show-overflow-tooltip />
        <el-table-column :label="t('platform.audit.colTarget')" min-width="150" show-overflow-tooltip>
          <template #default="{ row }">{{ targetText(row) }}</template>
        </el-table-column>
        <el-table-column :label="t('platform.audit.colStatus')" width="90">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 'ok' ? 'success' : 'danger'" effect="plain">{{ row.status || '—' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="path" :label="t('platform.audit.colPath')" min-width="200" show-overflow-tooltip />
        <template #empty>{{ t('platform.audit.empty') }}</template>
      </el-table>
      <div class="pager">
        <el-pagination v-model:current-page="page" :page-size="pageSize" :total="total" layout="prev, pager, next"
                       small @current-change="load" />
      </div>
    </div>

    <AuditDetailPanel :visible="detailVisible" :title="t('platform.audit.detailTitle')" :width="400" :min-width="320"
                      @close="detailVisible = false">
      <div v-if="detail" class="detail">
        <div class="row"><span>{{ t('platform.audit.colTime') }}</span><b>{{ fmtTime(detail.occurred_at) }}</b></div>
        <div class="row"><span>{{ t('platform.audit.colSchema') }}</span><b>{{ detail.schema || 'platform' }}</b></div>
        <div class="row"><span>{{ t('platform.audit.colActor') }}</span><b>{{ detail.actor_name || detail.actor_id || '—' }} ({{ detail.actor_kind }})</b></div>
        <div class="row"><span>{{ t('platform.audit.colAction') }}</span><b>{{ detail.action }}</b></div>
        <div class="row"><span>{{ t('platform.audit.colTarget') }}</span><b>{{ targetText(detail) }}</b></div>
        <div class="row"><span>{{ t('platform.audit.colStatus') }}</span>
          <b>{{ detail.status || '—' }}<template v-if="detail.error_code"> · {{ detail.error_code }}</template></b></div>
        <div class="row"><span>{{ t('platform.audit.http') }}</span><b>{{ detail.http_method }} {{ detail.path }}</b></div>
        <div class="label">{{ t('platform.audit.before') }}</div>
        <pre class="pre">{{ pretty(detail.before) }}</pre>
        <div class="label">{{ t('platform.audit.after') }}</div>
        <pre class="pre">{{ pretty(detail.after) }}</pre>
      </div>
    </AuditDetailPanel>

    <el-dialog v-model="settingsVisible" :title="t('platform.audit.settingsTitle')" width="560px">
      <div class="audit-settings">
        <div class="as-row">
          <span>{{ t('platform.audit.retentionLabel') }}</span>
          <el-input-number v-model="retentionDays" size="small" :min="0" :max="36500" />
          <el-button size="small" type="primary" :loading="savingSettings" @click="saveSettings">{{ t('platform.audit.save') }}</el-button>
        </div>
        <div class="as-hint">{{ t('platform.audit.retentionHint') }}</div>
        <div class="as-title">{{ t('platform.audit.permissionsTitle') }}</div>
        <div class="as-hint">{{ t('platform.audit.permissionsHint') }}</div>
        <div class="as-list">
          <div v-for="p in permissionItems" :key="p.schema" class="as-item">
            <span class="as-tenant-name">{{ p.display_name || p.schema }} <span class="dim">{{ p.schema }}</span></span>
            <span class="as-tenant-actions">
              <el-input-number size="small" :model-value="p.retention_days ?? undefined" :min="0" :max="36500"
                               controls-position="right" style="width: 120px"
                               :placeholder="t('platform.audit.followDefault')"
                               @change="(v) => setTenantRetention(p, v)" />
              <span class="dim">{{ t('platform.audit.retentionEffective', { days: p.effective_retention_days ?? 0 }) }}</span>
              <el-button v-if="p.retention_days !== null && p.retention_days !== undefined" link size="small"
                         @click="setTenantRetention(p, null)">{{ t('platform.audit.followDefault') }}</el-button>
              <el-switch :model-value="p.purge_allowed" @change="(v) => togglePermission(p, v)" />
            </span>
          </div>
          <div v-if="!permissionItems.length" class="dim">{{ t('platform.audit.noTenants') }}</div>
        </div>
      </div>
    </el-dialog>

    <el-dialog v-model="purgeVisible" :title="t('platform.audit.purgeTitle')" width="480px">
      <div class="audit-settings">
        <div class="as-row">
          <span>{{ t('platform.audit.purgeScope') }}</span>
          <el-select v-model="purgeSchema" size="small" clearable style="width: 220px"
                     :placeholder="t('platform.audit.purgeAllTenants')">
            <el-option v-for="p in permissionItems" :key="p.schema"
                       :label="`${p.display_name || p.schema} (${p.schema})`" :value="p.schema" />
          </el-select>
        </div>
        <el-date-picker v-model="purgeRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                        :start-placeholder="t('platform.audit.from')" :end-placeholder="t('platform.audit.to')" />
        <div class="as-hint">{{ t('platform.audit.purgeHint') }}</div>
        <div v-if="purgePreview !== null" class="as-preview">{{ t('platform.audit.purgePreview', { n: purgePreview }) }}</div>
        <div v-if="purgeRetentionDays > 0 && purgeEffectiveTo" class="as-hint">
          {{ t('platform.audit.purgeRetention', { days: purgeRetentionDays, to: purgeEffectiveTo.slice(0, 10) }) }}
        </div>
        <div v-if="purgeError" class="as-err">{{ purgeError }}</div>
      </div>
      <template #footer>
        <el-button size="small" @click="purgeVisible = false">{{ t('platform.audit.cancel') }}</el-button>
        <el-button size="small" :loading="purgePreviewLoading" :disabled="!purgeRange || purgeRange.length !== 2"
                   @click="loadPurgePreview">{{ t('platform.audit.purgePreviewBtn') }}</el-button>
        <el-button size="small" type="danger" :loading="purgeRunning" :disabled="!purgePreview"
                   @click="runPurge">{{ t('platform.audit.purgeConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import api from '../../api.js'
import HelpButton from '../../../help/HelpButton.vue'
import AuditDetailPanel from './AuditDetailPanel.vue'

const { t } = useI18n()
const loading = ref(false)
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 50
const dateRange = ref([])
const filters = reactive({ schema: '', actorId: '', action: '', status: '' })
const detailVisible = ref(false)
const detail = ref(null)
const actorOptions = ref([])
const settingsVisible = ref(false)
const retentionDays = ref(0)
const savingSettings = ref(false)
const permissionItems = ref([])
const purgeVisible = ref(false)
const purgeSchema = ref('')
const purgeRange = ref([])
const purgePreview = ref(null)
const purgeRetentionDays = ref(0)
const purgeEffectiveTo = ref('')
const purgePreviewLoading = ref(false)
const purgeRunning = ref(false)
const purgeError = ref('')

const actionPrefixes = computed(() => [
  { value: 'user.', label: t('platform.audit.actionUser') },
  { value: 'tenant.', label: t('platform.audit.actionTenant') },
  { value: 'asset.', label: t('platform.audit.actionAsset') },
  { value: 'endpoint.', label: t('platform.audit.actionEndpoint') },
  { value: 'connection.', label: t('platform.audit.actionConnection') },
  { value: 'llm_usage.', label: t('platform.audit.actionLlmUsage') },
  { value: 'http:', label: t('platform.audit.actionHttp') }
])
const queryActionPrefixes = (query, cb) => {
  const q = String(query || '').toLowerCase()
  cb(actionPrefixes.value.filter(o => !q || o.value.toLowerCase().includes(q) || o.label.toLowerCase().includes(q)))
}

const actorLabel = (a) => `${a.name || a.id}${a.kind ? ' · ' + a.kind : ''}${a.schema ? ' (' + a.schema + ')' : ''}`
const loadActors = async () => {
  try {
    const res = await api.listAuditActors({ schema: filters.schema.trim() })
    actorOptions.value = (res?.data || res)?.items || []
  } catch {
    // Optional dropdown data; never block the list on it.
  }
}

const fmtTime = (ts) => {
  if (!ts) return '—'
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString()
}
const targetText = (r) => [r.target_type, r.target_name || r.target_id].filter(Boolean).join(' · ') || '—'
const pretty = (v) => {
  if (v === undefined || v === null || v === '') return '—'
  try {
    const obj = typeof v === 'string' ? JSON.parse(v) : v
    return JSON.stringify(obj, null, 2)
  } catch {
    return String(v)
  }
}

const load = async () => {
  loading.value = true
  try {
    const params = {
      schema: filters.schema.trim(),
      actor_id: (filters.actorId || '').trim(),
      action: (filters.action || '').trim(),
      status: filters.status,
      limit: pageSize,
      offset: (page.value - 1) * pageSize
    }
    if (dateRange.value?.length === 2) {
      params.from = dateRange.value[0]
      params.to = dateRange.value[1]
    }
    const res = await api.listAudit(params)
    const d = res?.data || res || {}
    rows.value = d.items || []
    total.value = d.total || 0
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  } finally {
    loading.value = false
  }
}
const reload = () => {
  page.value = 1
  loadActors()
  load()
}

const openDetail = async (row) => {
  try {
    const res = await api.getAudit(row.id)
    detail.value = (res?.data || res)?.entry || row
    detailVisible.value = true
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  }
}

const loadSettings = async () => {
  try {
    const res = await api.getAuditSettings()
    retentionDays.value = (res?.data || res)?.retention_days ?? 0
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  }
}
const loadPermissions = async () => {
  try {
    const res = await api.listAuditPurgePermissions()
    permissionItems.value = (res?.data || res)?.items || []
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  }
}
const openSettings = async () => {
  await Promise.all([loadSettings(), loadPermissions()])
  settingsVisible.value = true
}
const saveSettings = async () => {
  savingSettings.value = true
  try {
    await api.setAuditSettings({ retention_days: retentionDays.value })
    ElMessage.success(t('platform.audit.saved'))
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  } finally {
    savingSettings.value = false
  }
}
const setTenantRetention = async (p, v) => {
  const days = (v === null || v === undefined || v === '') ? null : Number(v)
  try {
    const res = await api.setAuditTenantRetention(p.schema, days)
    const d = res?.data || res || {}
    p.retention_days = d.retention_days ?? null
    p.effective_retention_days = d.effective_retention_days ?? 0
    ElMessage.success(t('platform.audit.saved'))
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  }
}
const togglePermission = async (p, v) => {
  try {
    await api.setAuditPurgePermission(p.schema, { allowed: v })
    p.purge_allowed = v
    ElMessage.success(t('platform.audit.saved'))
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.loadFailed'))
  }
}
const openPurge = async () => {
  purgeSchema.value = ''
  purgeRange.value = []
  purgePreview.value = null
  purgeRetentionDays.value = 0
  purgeEffectiveTo.value = ''
  purgeError.value = ''
  await loadPermissions()
  purgeVisible.value = true
}
const purgeBody = () => ({ schema: purgeSchema.value || '', from: purgeRange.value[0], to: purgeRange.value[1] })
const loadPurgePreview = async () => {
  if (!purgeRange.value || purgeRange.value.length !== 2) return
  purgePreviewLoading.value = true
  purgeError.value = ''
  purgePreview.value = null
  purgeRetentionDays.value = 0
  purgeEffectiveTo.value = ''
  try {
    const res = await api.auditPurgePreview(purgeBody())
    const d = res?.data || res || {}
    purgePreview.value = d.rows ?? 0
    purgeRetentionDays.value = d.retention_days || 0
    purgeEffectiveTo.value = d.effective_to || ''
  } catch (e) {
    purgeError.value = e?.message || t('platform.audit.purgeFailed')
  } finally {
    purgePreviewLoading.value = false
  }
}
const runPurge = async () => {
  if (!purgeRange.value || purgeRange.value.length !== 2) return
  purgeRunning.value = true
  try {
    const res = await api.auditPurge(purgeBody())
    const n = (res?.data || res)?.deleted ?? 0
    ElMessage.success(t('platform.audit.purgeDone', { n }))
    purgeVisible.value = false
    reload()
  } catch (e) {
    ElMessage.error(e?.message || t('platform.audit.purgeFailed'))
  } finally {
    purgeRunning.value = false
  }
}

onMounted(() => {
  loadActors()
  load()
})
</script>

<style scoped>
.audit-view { min-height: 0; display: flex; flex-direction: column; }
.card { background: #fff; border-radius: 6px; padding: 12px; display: flex; flex-direction: column; gap: 10px; }
.bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.title { font-weight: 600; margin-right: 8px; }
.total { margin-left: auto; font-size: 12px; color: #909399; }
.dim { color: #909399; font-size: 12px; }
.pager { display: flex; justify-content: flex-end; }
.detail { display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.row { display: flex; justify-content: space-between; gap: 12px; }
.row span { color: #909399; flex-shrink: 0; }
.row b { text-align: right; word-break: break-all; }
.label { margin-top: 8px; font-weight: 600; }
.pre { margin: 0; white-space: pre-wrap; word-break: break-all; font-size: 12px; background: #f5f7fa; padding: 8px; border-radius: 4px; max-height: 280px; overflow: auto; }
.audit-settings { display: flex; flex-direction: column; gap: 10px; }
.as-row { display: flex; align-items: center; gap: 10px; }
.as-hint { font-size: 12px; color: #909399; line-height: 1.6; }
.as-title { font-weight: 600; font-size: 13px; margin-top: 6px; }
.as-list { max-height: 260px; overflow: auto; border: 1px solid #ebeef5; border-radius: 4px; padding: 4px 8px; }
.as-item { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 6px 0; font-size: 13px; border-bottom: 1px solid #f5f7fa; }
.as-tenant-name { flex: 1; min-width: 0; }
.as-tenant-actions { display: inline-flex; align-items: center; gap: 8px; flex-shrink: 0; }
.as-item:last-child { border-bottom: 0; }
.as-preview { font-size: 13px; }
.as-err { font-size: 12px; color: #f56c6c; }
</style>
