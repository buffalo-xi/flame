<template>
  <div class="audit-tab">
    <div class="audit-bar">
      <el-date-picker v-model="dateRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                      :start-placeholder="t('running.audit.from')" :end-placeholder="t('running.audit.to')" />
      <el-autocomplete v-model="filters.action" size="small" clearable style="width: 220px"
                       :placeholder="t('running.audit.actionPlaceholder')"
                       :fetch-suggestions="queryActionPrefixes">
        <template #default="{ item }">
          <span>{{ item.label }}</span>
          <span class="audit-kind"> · {{ item.value }}</span>
        </template>
      </el-autocomplete>
      <el-select v-model="filters.actorId" size="small" filterable clearable style="width: 200px"
                 :placeholder="t('running.audit.actorPlaceholder')">
        <el-option v-for="a in actorOptions" :key="a.id" :label="actorLabel(a)" :value="a.id" />
      </el-select>
      <el-select v-model="filters.status" size="small" clearable style="width: 130px" :placeholder="t('running.audit.statusPlaceholder')">
        <el-option :label="t('running.audit.statusOk')" value="ok" />
        <el-option :label="t('running.audit.statusError')" value="error" />
      </el-select>
      <el-button size="small" type="primary" :loading="loading" @click="reload">{{ t('running.audit.query') }}</el-button>
      <el-button v-if="purgeAllowed && metaRetentionDays > 0" size="small" type="danger" plain @click="openPurge">{{ t('running.audit.purge') }}</el-button>
      <HelpButton topic="page-running" />
    </div>
    <el-table v-loading="loading" :data="rows" size="small" max-height="520" @row-click="openDetail">
      <el-table-column :label="t('running.audit.colTime')" width="170">
        <template #default="{ row }">{{ fmtTime(row.occurred_at) }}</template>
      </el-table-column>
      <el-table-column :label="t('running.audit.colActor')" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.actor_name || row.actor_id || '—' }}<span class="audit-kind"> · {{ row.actor_kind }}</span></template>
      </el-table-column>
      <el-table-column prop="action" :label="t('running.audit.colAction')" min-width="170" show-overflow-tooltip />
      <el-table-column :label="t('running.audit.colTarget')" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ targetText(row) }}</template>
      </el-table-column>
      <el-table-column :label="t('running.audit.colStatus')" width="90">
        <template #default="{ row }">
          <el-tag size="small" :type="row.status === 'ok' ? 'success' : 'danger'" effect="plain">{{ row.status || '—' }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="path" :label="t('running.audit.colPath')" min-width="180" show-overflow-tooltip />
      <template #empty>{{ t('running.audit.empty') }}</template>
    </el-table>
    <div class="audit-pager">
      <span class="audit-total">{{ t('running.audit.total', { n: total }) }}</span>
      <el-pagination v-model:current-page="page" :page-size="pageSize" :total="total" layout="prev, pager, next"
                     small @current-change="load" />
    </div>

    <HistoryDetailPanel :visible="detailVisible" :anchor="panelAnchor" :title="t('running.audit.detailTitle')"
                        :width="400" :min-width="320" @close="detailVisible = false">
      <div v-if="detail" class="audit-detail">
        <div class="ad-row"><span>{{ t('running.audit.colTime') }}</span><b>{{ fmtTime(detail.occurred_at) }}</b></div>
        <div class="ad-row"><span>{{ t('running.audit.colActor') }}</span>
          <b>{{ detail.actor_name || detail.actor_id || '—' }} ({{ detail.actor_kind }})</b></div>
        <div class="ad-row"><span>{{ t('running.audit.colAction') }}</span><b>{{ detail.action }}</b></div>
        <div class="ad-row"><span>{{ t('running.audit.colTarget') }}</span><b>{{ targetText(detail) }}</b></div>
        <div class="ad-row"><span>{{ t('running.audit.colStatus') }}</span>
          <b>{{ detail.status || '—' }}<template v-if="detail.error_code"> · {{ detail.error_code }}</template></b></div>
        <div v-if="detail.schema" class="ad-row"><span>{{ t('running.audit.schema') }}</span><b>{{ detail.schema }}</b></div>
        <div class="ad-row"><span>{{ t('running.audit.http') }}</span><b>{{ detail.http_method }} {{ detail.path }}</b></div>
        <div class="ad-label">{{ t('running.audit.before') }}</div>
        <pre class="ad-pre">{{ pretty(detail.before) }}</pre>
        <div class="ad-label">{{ t('running.audit.after') }}</div>
        <pre class="ad-pre">{{ pretty(detail.after) }}</pre>
      </div>
    </HistoryDetailPanel>

    <el-dialog v-model="purgeVisible" :title="t('running.audit.purgeTitle')" width="460px">
      <div class="audit-purge">
        <el-date-picker v-model="purgeRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                        :start-placeholder="t('running.audit.from')" :end-placeholder="t('running.audit.to')" />
        <div class="audit-purge-hint">{{ t('running.audit.purgeHint') }}</div>
        <div v-if="purgePreview !== null" class="audit-purge-preview">
          {{ t('running.audit.purgePreview', { n: purgePreview }) }}
        </div>
        <div v-if="purgeRetentionDays > 0 && purgeEffectiveTo" class="audit-purge-hint">
          {{ t('running.audit.purgeRetention', { days: purgeRetentionDays, to: purgeEffectiveTo.slice(0, 10) }) }}
        </div>
        <div v-if="purgeError" class="audit-purge-err">{{ purgeError }}</div>
      </div>
      <template #footer>
        <el-button size="small" @click="purgeVisible = false">{{ t('running.audit.cancel') }}</el-button>
        <el-button size="small" :loading="purgePreviewLoading" :disabled="!purgeRange || purgeRange.length !== 2"
                   @click="loadPurgePreview">{{ t('running.audit.purgePreviewBtn') }}</el-button>
        <el-button size="small" type="danger" :loading="purgeRunning" :disabled="!purgePreview"
                   @click="runPurge">{{ t('running.audit.purgeConfirm') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, watch, onMounted, onActivated } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import apiConfig, { api } from '../config/api.js'
import HelpButton from '../../help/HelpButton.vue'
import HistoryDetailPanel from './HistoryDetailPanel.vue'

const props = defineProps({
  active: { type: Boolean, default: false },
  panelAnchor: { type: Object, default: null }
})

const { t } = useI18n()
const loading = ref(false)
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 50
const dateRange = ref([])
const filters = reactive({ action: '', actorId: '', status: '' })
const detailVisible = ref(false)
const detail = ref(null)
const actorOptions = ref([])
const purgeAllowed = ref(false)
const metaRetentionDays = ref(0)
const purgeVisible = ref(false)
const purgeRange = ref([])
const purgePreview = ref(null)
const purgeRetentionDays = ref(0)
const purgeEffectiveTo = ref('')
const purgePreviewLoading = ref(false)
const purgeRunning = ref(false)
const purgeError = ref('')

const actionPrefixes = computed(() => [
  { value: 'user.', label: t('running.audit.actionUser') },
  { value: 'tenant.', label: t('running.audit.actionTenant') },
  { value: 'asset.', label: t('running.audit.actionAsset') },
  { value: 'endpoint.', label: t('running.audit.actionEndpoint') },
  { value: 'connection.', label: t('running.audit.actionConnection') },
  { value: 'llm_usage.', label: t('running.audit.actionLlmUsage') },
  { value: 'http:', label: t('running.audit.actionHttp') }
])
const queryActionPrefixes = (query, cb) => {
  const q = String(query || '').toLowerCase()
  cb(actionPrefixes.value.filter(o => !q || o.value.toLowerCase().includes(q) || o.label.toLowerCase().includes(q)))
}

const actorLabel = (a) => `${a.name || a.id}${a.kind ? ' · ' + a.kind : ''}`
const loadMeta = async () => {
  try {
    const res = await api.request(apiConfig.admin.auditMeta)
    const d = res?.data || res || {}
    purgeAllowed.value = !!d.purge_allowed
    metaRetentionDays.value = d.effective_retention_days || 0
  } catch {
    purgeAllowed.value = false
    metaRetentionDays.value = 0
  }
}

const openPurge = () => {
  purgeRange.value = []
  purgePreview.value = null
  purgeRetentionDays.value = 0
  purgeEffectiveTo.value = ''
  purgeError.value = ''
  purgeVisible.value = true
}
const purgeBody = () => ({ from: purgeRange.value[0], to: purgeRange.value[1] })
const loadPurgePreview = async () => {
  if (!purgeRange.value || purgeRange.value.length !== 2) return
  purgePreviewLoading.value = true
  purgeError.value = ''
  purgePreview.value = null
  purgeRetentionDays.value = 0
  purgeEffectiveTo.value = ''
  try {
    const res = await api.request(apiConfig.admin.auditPurgePreview, { method: 'POST', body: purgeBody() })
    const d = res?.data || res || {}
    purgePreview.value = d.rows ?? 0
    purgeRetentionDays.value = d.retention_days || 0
    purgeEffectiveTo.value = d.effective_to || ''
  } catch (e) {
    purgeError.value = e?.message || t('running.audit.purgeFailed')
  } finally {
    purgePreviewLoading.value = false
  }
}
const runPurge = async () => {
  if (!purgeRange.value || purgeRange.value.length !== 2) return
  purgeRunning.value = true
  try {
    const res = await api.request(apiConfig.admin.auditPurge, { method: 'POST', body: purgeBody() })
    const n = (res?.data || res)?.deleted ?? 0
    ElMessage.success(t('running.audit.purgeDone', { n }))
    purgeVisible.value = false
    reload()
  } catch (e) {
    ElMessage.error(e?.message || t('running.audit.purgeFailed'))
  } finally {
    purgeRunning.value = false
  }
}

const loadActors = async () => {
  try {
    const res = await api.request(apiConfig.admin.auditActors)
    actorOptions.value = (res?.data || res)?.items || []
  } catch {
    // The actor dropdown is optional; a failed options load must not block the audit list.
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
    const p = new URLSearchParams()
    if (dateRange.value?.length === 2) {
      p.set('from', dateRange.value[0])
      p.set('to', dateRange.value[1])
    }
    if ((filters.action || '').trim()) p.set('action', filters.action.trim())
    if ((filters.actorId || '').trim()) p.set('actor_id', filters.actorId.trim())
    if (filters.status) p.set('status', filters.status)
    p.set('limit', String(pageSize))
    p.set('offset', String((page.value - 1) * pageSize))
    const res = await api.request(`${apiConfig.admin.audit()}?${p.toString()}`)
    const d = res?.data || res || {}
    rows.value = d.items || []
    total.value = d.total || 0
  } catch (e) {
    ElMessage.error(e?.message || t('running.audit.loadFailed'))
  } finally {
    loading.value = false
  }
}
const reload = () => {
  page.value = 1
  loadMeta()
  loadActors()
  load()
}

const openDetail = async (row) => {
  try {
    const res = await api.request(apiConfig.admin.auditDetail(row.id))
    detail.value = (res?.data || res)?.entry || row
    detailVisible.value = true
  } catch (e) {
    ElMessage.error(e?.message || t('running.audit.loadFailed'))
  }
}

watch(() => props.active, (a) => { if (a) reload() })
onMounted(() => { if (props.active) reload() })
onActivated(() => { if (props.active) reload() })
</script>

<style scoped>
.audit-tab { display: flex; flex-direction: column; gap: 10px; }
.audit-bar { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.audit-kind { color: #909399; font-size: 12px; }
.audit-pager { display: flex; justify-content: space-between; align-items: center; }
.audit-total { font-size: 12px; color: #909399; }
.audit-detail { display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.ad-row { display: flex; justify-content: space-between; gap: 12px; }
.ad-row span { color: #909399; flex-shrink: 0; }
.ad-row b { text-align: right; word-break: break-all; }
.ad-label { margin-top: 8px; font-weight: 600; }
.ad-pre { margin: 0; white-space: pre-wrap; word-break: break-all; font-size: 12px; background: #f5f7fa; padding: 8px; border-radius: 4px; max-height: 280px; overflow: auto; }
.audit-purge { display: flex; flex-direction: column; gap: 10px; }
.audit-purge-hint { font-size: 12px; color: #909399; line-height: 1.6; }
.audit-purge-preview { font-size: 13px; color: #303133; }
.audit-purge-err { font-size: 12px; color: #f56c6c; }
</style>
