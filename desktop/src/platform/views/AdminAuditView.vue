<template>
  <div class="audit-view">
    <div class="card">
      <div class="bar">
        <span class="title">{{ t('platform.audit.title') }}</span>
        <el-input v-model="filters.schema" size="small" clearable style="width: 140px"
                  :placeholder="t('platform.audit.schemaPlaceholder')" @keyup.enter="reload" />
        <el-date-picker v-model="dateRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                        :start-placeholder="t('platform.audit.from')" :end-placeholder="t('platform.audit.to')" />
        <el-input v-model="filters.action" size="small" clearable style="width: 180px"
                  :placeholder="t('platform.audit.actionPlaceholder')" @keyup.enter="reload" />
        <el-select v-model="filters.status" size="small" clearable style="width: 120px"
                   :placeholder="t('platform.audit.statusPlaceholder')">
          <el-option :label="t('platform.audit.statusOk')" value="ok" />
          <el-option :label="t('platform.audit.statusError')" value="error" />
        </el-select>
        <el-button size="small" type="primary" :loading="loading" @click="reload">{{ t('platform.audit.query') }}</el-button>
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

    <el-drawer v-model="detailVisible" size="500px" :title="t('platform.audit.detailTitle')">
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
    </el-drawer>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import api from '../api.js'
import HelpButton from '../../help/HelpButton.vue'

const { t } = useI18n()
const loading = ref(false)
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 50
const dateRange = ref([])
const filters = reactive({ schema: '', action: '', status: '' })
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
    const params = {
      schema: filters.schema.trim(),
      action: filters.action.trim(),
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

onMounted(load)
</script>

<style scoped>
.audit-view { flex: 1; min-height: 0; padding: 12px; display: flex; flex-direction: column; }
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
</style>
