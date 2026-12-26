<template>
  <div class="audit-tab">
    <div class="audit-bar">
      <el-date-picker v-model="dateRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                      :start-placeholder="t('settings.audit.from')" :end-placeholder="t('settings.audit.to')" />
      <el-input v-model="filters.action" size="small" :placeholder="t('settings.audit.actionPlaceholder')" clearable style="width: 180px" />
      <el-input v-model="filters.actorId" size="small" :placeholder="t('settings.audit.actorPlaceholder')" clearable style="width: 190px" />
      <el-select v-model="filters.status" size="small" clearable style="width: 130px" :placeholder="t('settings.audit.statusPlaceholder')">
        <el-option :label="t('settings.audit.statusOk')" value="ok" />
        <el-option :label="t('settings.audit.statusError')" value="error" />
      </el-select>
      <el-button size="small" type="primary" :loading="loading" @click="reload">{{ t('settings.audit.query') }}</el-button>
    </div>
    <el-table v-loading="loading" :data="rows" size="small" max-height="520" @row-click="openDetail">
      <el-table-column :label="t('settings.audit.colTime')" width="170">
        <template #default="{ row }">{{ fmtTime(row.occurred_at) }}</template>
      </el-table-column>
      <el-table-column :label="t('settings.audit.colActor')" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.actor_name || row.actor_id || '—' }}<span class="audit-kind"> · {{ row.actor_kind }}</span></template>
      </el-table-column>
      <el-table-column prop="action" :label="t('settings.audit.colAction')" min-width="170" show-overflow-tooltip />
      <el-table-column :label="t('settings.audit.colTarget')" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ targetText(row) }}</template>
      </el-table-column>
      <el-table-column :label="t('settings.audit.colStatus')" width="90">
        <template #default="{ row }">
          <el-tag size="small" :type="row.status === 'ok' ? 'success' : 'danger'" effect="plain">{{ row.status || '—' }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="path" :label="t('settings.audit.colPath')" min-width="180" show-overflow-tooltip />
      <template #empty>{{ t('settings.audit.empty') }}</template>
    </el-table>
    <div class="audit-pager">
      <span class="audit-total">{{ t('settings.audit.total', { n: total }) }}</span>
      <el-pagination v-model:current-page="page" :page-size="pageSize" :total="total" layout="prev, pager, next"
                     small @current-change="load" />
    </div>

    <el-drawer v-model="detailVisible" size="480px" :title="t('settings.audit.detailTitle')">
      <div v-if="detail" class="audit-detail">
        <div class="ad-row"><span>{{ t('settings.audit.colTime') }}</span><b>{{ fmtTime(detail.occurred_at) }}</b></div>
        <div class="ad-row"><span>{{ t('settings.audit.colActor') }}</span>
          <b>{{ detail.actor_name || detail.actor_id || '—' }} ({{ detail.actor_kind }})</b></div>
        <div class="ad-row"><span>{{ t('settings.audit.colAction') }}</span><b>{{ detail.action }}</b></div>
        <div class="ad-row"><span>{{ t('settings.audit.colTarget') }}</span><b>{{ targetText(detail) }}</b></div>
        <div class="ad-row"><span>{{ t('settings.audit.colStatus') }}</span>
          <b>{{ detail.status || '—' }}<template v-if="detail.error_code"> · {{ detail.error_code }}</template></b></div>
        <div v-if="detail.schema" class="ad-row"><span>{{ t('settings.audit.schema') }}</span><b>{{ detail.schema }}</b></div>
        <div class="ad-row"><span>{{ t('settings.audit.http') }}</span><b>{{ detail.http_method }} {{ detail.path }}</b></div>
        <div class="ad-label">{{ t('settings.audit.before') }}</div>
        <pre class="ad-pre">{{ pretty(detail.before) }}</pre>
        <div class="ad-label">{{ t('settings.audit.after') }}</div>
        <pre class="ad-pre">{{ pretty(detail.after) }}</pre>
      </div>
    </el-drawer>
  </div>
</template>

<script setup>
import { ref, reactive, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import apiConfig, { api } from '../../../config/api.js'

const props = defineProps({
  active: { type: Boolean, default: false }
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
    if (filters.action.trim()) p.set('action', filters.action.trim())
    if (filters.actorId.trim()) p.set('actor_id', filters.actorId.trim())
    if (filters.status) p.set('status', filters.status)
    p.set('limit', String(pageSize))
    p.set('offset', String((page.value - 1) * pageSize))
    const res = await api.request(`${apiConfig.admin.audit()}?${p.toString()}`)
    const d = res?.data || res || {}
    rows.value = d.items || []
    total.value = d.total || 0
  } catch (e) {
    ElMessage.error(e?.message || t('settings.audit.loadFailed'))
  } finally {
    loading.value = false
  }
}
const reload = () => {
  page.value = 1
  load()
}

const openDetail = async (row) => {
  try {
    const res = await api.request(apiConfig.admin.auditDetail(row.id))
    detail.value = (res?.data || res)?.entry || row
    detailVisible.value = true
  } catch (e) {
    ElMessage.error(e?.message || t('settings.audit.loadFailed'))
  }
}

watch(() => props.active, (a) => { if (a) reload() })
onMounted(() => { if (props.active) reload() })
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
</style>
