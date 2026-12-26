<template>
  <div ref="pageAnchorRef" class="llm-usage">
    <div class="lu-bar">
      <span class="lu-title">{{ t('running.llmUsage.title') }}</span>
      <el-date-picker
        v-model="dateRange"
        class="lu-date"
        type="daterange"
        size="small"
        value-format="YYYY-MM-DD"
        :clearable="false"
        :shortcuts="rangeShortcuts"
        :start-placeholder="t('running.llmUsage.startDate')"
        :end-placeholder="t('running.llmUsage.endDate')"
        @change="onRangeChange"
      />
      <el-radio-group v-model="mode" size="small" @change="onModeChange">
        <el-radio-button value="summary">{{ t('running.llmUsage.viewSummary') }}</el-radio-button>
        <el-radio-button value="details">{{ t('running.llmUsage.viewDetails') }}</el-radio-button>
      </el-radio-group>
      <el-radio-group v-if="mode === 'summary'" v-model="usageGroup" size="small" @change="loadSummary">
        <el-radio-button value="user">{{ t('running.llmUsage.user') }}</el-radio-button>
        <el-radio-button value="agent">{{ t('running.llmUsage.agent') }}</el-radio-button>
        <el-radio-button value="flow">{{ t('running.llmUsage.flow') }}</el-radio-button>
        <el-radio-button value="model">{{ t('running.llmUsage.model') }}</el-radio-button>
      </el-radio-group>
      <el-button size="small" :icon="Refresh" :loading="usageLoading || recordsLoading" @click="reload">
        {{ t('running.refresh') }}
      </el-button>
      <el-button v-if="purgeAllowed" size="small" type="danger" plain @click="openPurge">
        {{ t('running.llmUsage.cleanup') }}
      </el-button>
      <HelpButton topic="page-running" />
    </div>

    <!-- ===== summary ===== -->
    <div v-if="mode === 'summary'" v-loading="usageLoading" class="lu-body">
      <template v-if="usageData">
        <div class="lu-total">
          {{ t('running.llmUsage.total', { calls: usageData.totals.calls, tokens: usageData.totals.total_tokens }) }}
          <span v-if="usageData.totals.cost != null"> · {{ usageData.totals.cost }}</span>
          <el-button link type="primary" size="small" class="lu-all-btn" @click="openAllDetails">
            {{ t('running.llmUsage.allDetails') }}
          </el-button>
        </div>
        <div v-if="usageData.usage" class="lu-meta">
          {{ t('running.llmUsage.today', { used: usageData.usage.daily_tokens, limit: limitText(usageData.quota?.daily_tokens) }) }}
          · {{ t('running.llmUsage.month', { used: usageData.usage.monthly_tokens, limit: limitText(usageData.quota?.monthly_tokens) }) }}
        </div>
        <div v-if="myQuota" class="lu-meta">
          {{ t('running.llmUsage.self') }}:
          {{ t('running.llmUsage.today', { used: myQuota.usage.daily_tokens, limit: limitText(myQuota.quota?.daily_tokens) }) }}
          · {{ t('running.llmUsage.month', { used: myQuota.usage.monthly_tokens, limit: limitText(myQuota.quota?.monthly_tokens) }) }}
        </div>
        <div v-if="usageData.items?.length" class="lu-list">
          <div
            v-for="it in usageData.items"
            :key="it.key || 'none'"
            class="lu-row lu-row--click"
            @click="openDrill(it)"
          >
            <span class="lu-name">{{ it.name || it.key || t('running.llmUsage.unassigned') }}</span>
            <span class="lu-meta">
              {{ it.calls }} · {{ it.total_tokens }} tokens<template v-if="it.cost != null"> · {{ it.cost }}</template>
              <span class="lu-arrow">›</span>
            </span>
          </div>
        </div>
      </template>
    </div>

    <!-- ===== per-call details ===== -->
    <div v-else class="lu-body">
      <div class="lu-filters">
        <span v-if="drill" class="lu-chip">
          {{ dimLabel(drill.dim) }}: {{ drill.name || drill.key || t('running.llmUsage.unassigned') }}
          <span class="lu-chip-x" @click="clearDrill">×</span>
        </span>
        <el-select v-model="statusFilter" class="lu-status" size="small" clearable
                   :placeholder="t('running.llmUsage.statusPlaceholder')" @change="loadRecords(false)">
          <el-option :label="t('running.llmUsage.statusOk')" value="ok" />
          <el-option :label="t('running.llmUsage.statusError')" value="error" />
          <el-option :label="t('running.llmUsage.statusCancelled')" value="cancelled" />
        </el-select>
        <el-input v-model="runFilter" class="lu-run" size="small" clearable
                  :placeholder="t('running.llmUsage.runIdPlaceholder')"
                  @keyup.enter="loadRecords(false)" @clear="loadRecords(false)" />
        <el-input v-model="sessionFilter" class="lu-run" size="small" clearable
                  :placeholder="t('running.llmUsage.sessionIdPlaceholder')"
                  @keyup.enter="loadRecords(false)" @clear="loadRecords(false)" />
        <el-button size="small" :loading="recordsLoading" @click="loadRecords(false)">
          {{ t('running.llmUsage.apply') }}
        </el-button>
        <span class="lu-meta">{{ t('running.llmUsage.recordsTotal', { total: recordsTotal }) }}</span>
      </div>

      <el-table
        v-loading="recordsLoading"
        :data="records"
        size="small"
        class="lu-table"
        row-class-name="lu-click-row"
        @row-click="openRecord"
      >
        <el-table-column :label="t('running.llmUsage.colTime')" width="150">
          <template #default="{ row }">{{ fmtTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colUser')" width="150">
          <template #default="{ row }">
            <div>{{ userText(row) }}</div>
            <div class="lu-meta">{{ initiatorLabel(row.initiator_kind) }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colSource')" width="110">
          <template #default="{ row }">{{ sourceLabel(row.source) }}</template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colTarget')" min-width="170">
          <template #default="{ row }">{{ targetText(row) }}</template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colModel')" min-width="140" prop="model_name" />
        <el-table-column :label="t('running.llmUsage.colStatus')" width="140">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 'ok' ? 'success' : row.status === 'cancelled' ? 'info' : 'danger'" effect="plain">
              {{ statusLabel(row.status) }}
            </el-tag>
            <div v-if="row.error_code" class="lu-meta">{{ row.error_code }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colTokens')" width="150">
          <template #default="{ row }">
            <div>{{ row.total_tokens }}</div>
            <div class="lu-meta">{{ row.prompt_tokens }} + {{ row.completion_tokens }}</div>
          </template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colLatency')" width="90">
          <template #default="{ row }">{{ row.latency_ms }} ms</template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colCost')" width="90">
          <template #default="{ row }">{{ row.cost ?? '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('running.llmUsage.colRun')" width="130">
          <template #default="{ row }">
            <span class="lu-mono" :title="row.run_id">{{ shortId(row.run_id) }}</span>
          </template>
        </el-table-column>
      </el-table>

      <div class="lu-more">
        <el-button v-if="records.length < recordsTotal" size="small" :loading="recordsLoadingMore" @click="loadRecords(true)">
          {{ t('running.llmUsage.loadMore', { loaded: records.length, total: recordsTotal }) }}
        </el-button>
        <span v-else-if="records.length" class="lu-meta">{{ t('running.llmUsage.noMore') }}</span>
        <span v-else-if="!recordsLoading" class="lu-meta">{{ t('running.llmUsage.noRecords') }}</span>
      </div>
    </div>

    <el-dialog v-model="purgeVisible" :title="t('running.llmUsage.cleanupTitle')" width="520px">
      <div class="lu-purge">
        <el-radio-group v-model="purgeMode" size="small">
          <el-radio-button value="days">{{ t('running.llmUsage.cleanupModeDays') }}</el-radio-button>
          <el-radio-button value="range">{{ t('running.llmUsage.cleanupModeRange') }}</el-radio-button>
        </el-radio-group>
        <div v-if="purgeMode === 'days'" class="lu-purge-row">
          <span>{{ t('running.llmUsage.cleanupDays') }}</span>
          <el-input-number v-model="purgeDays" size="small" :min="1" :max="36500" />
        </div>
        <div v-else class="lu-purge-row">
          <el-date-picker
            v-model="purgeRange"
            type="daterange"
            size="small"
            value-format="YYYY-MM-DD"
            :clearable="false"
            :start-placeholder="t('running.llmUsage.startDate')"
            :end-placeholder="t('running.llmUsage.endDate')"
          />
        </div>
        <div class="lu-note">{{ t('running.llmUsage.cleanupRangeHint') }}</div>
        <el-checkbox v-model="purgeIncludeDaily">{{ t('running.llmUsage.cleanupIncludeDaily') }}</el-checkbox>
        <div v-if="purgePreviewError" class="lu-purge-err">{{ purgePreviewError }}</div>
        <div v-else-if="purgePreview" class="lu-purge-preview">
          <div>{{ t('running.llmUsage.cleanupWillDelete', {
            records: purgePreview.raw_rows,
            days: purgePreview.days,
            daily: purgeIncludeDaily ? t('running.llmUsage.cleanupDailyPart', { daily: purgePreview.daily_rows }) : ''
          }) }}</div>
          <div class="lu-meta">{{ t('running.llmUsage.cleanupEffectiveTo', { date: purgePreview.effective_to }) }}</div>
        </div>
      </div>
      <template #footer>
        <el-button @click="purgeVisible = false">{{ t('common.cancel') }}</el-button>
        <el-button :loading="purgePreviewLoading" @click="loadPurgePreview">{{ t('running.llmUsage.cleanupPreview') }}</el-button>
        <el-button type="danger" :loading="purgeRunning" :disabled="!purgeCanConfirm" @click="runPurge">
          {{ t('running.llmUsage.cleanupConfirm') }}
        </el-button>
      </template>
    </el-dialog>

    <HistoryDetailPanel
      :visible="detailVisible"
      :anchor="panelAnchor || pageAnchorRef"
      :title="t('running.llmUsage.detailTitle')"
      @close="detailVisible = false"
    >
      <div v-if="detail" class="lu-detail">
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailRecordId') }}</span><b class="lu-mono">{{ detail.id }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailTime') }}</span><b>{{ fmtTime(detail.created_at) }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailUser') }}</span><b>{{ userText(detail) }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailInitiator') }}</span><b>{{ initiatorLabel(detail.initiator_kind) }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailSource') }}</span><b>{{ sourceLabel(detail.source) }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailRunId') }}</span>
          <b class="lu-mono">{{ detail.run_id || '—' }}<el-button v-if="detail.run_id" link size="small" @click="copy(detail.run_id)">{{ t('running.llmUsage.copy') }}</el-button></b>
        </div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailSessionId') }}</span>
          <b class="lu-mono">{{ detail.session_id || '—' }}<el-button v-if="detail.session_id" link size="small" @click="copy(detail.session_id)">{{ t('running.llmUsage.copy') }}</el-button></b>
        </div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailAgent') }}</span><b>{{ detail.agent_name || detail.agent_id || '—' }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailFlow') }}</span><b>{{ detail.flow_name || detail.flow_id || '—' }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailNode') }}</span><b>{{ detail.node_id || '—' }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailModel') }}</span><b>{{ detail.model_name || detail.model_id || '—' }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailStatus') }}</span>
          <b>{{ statusLabel(detail.status) }}<template v-if="detail.error_code"> · {{ detail.error_code }}</template></b>
        </div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailTokens') }}</span>
          <b>{{ detail.total_tokens }} ({{ detail.prompt_tokens }} + {{ detail.completion_tokens }})</b>
        </div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailUsageSource') }}</span><b>{{ usageSourceLabel(detail.usage_source) }}</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailLatency') }}</span><b>{{ detail.latency_ms }} ms</b></div>
        <div class="lu-dt-row"><span>{{ t('running.llmUsage.detailCost') }}</span><b>{{ detail.cost ?? '—' }}</b></div>
        <div class="lu-note">{{ t('running.llmUsage.detailNote') }}</div>
        <div v-if="detail.usage_source !== 'provider'" class="lu-note">{{ t('running.llmUsage.estimatedNote') }}</div>
        <div v-if="detail.run_id" class="lu-trace-toggle">
          <el-button size="small" link type="primary" @click="showTrace = !showTrace">
            {{ showTrace ? t('running.trace.hide') : t('running.llmUsage.viewTrace') }}
          </el-button>
        </div>
        <RunTrace v-if="showTrace && detail.run_id" :run-id="detail.run_id" />
      </div>
    </HistoryDetailPanel>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import apiConfig from '../config/api.js'
import { api } from '../config/api.js'
import HelpButton from '../../help/HelpButton.vue'
import HistoryDetailPanel from './HistoryDetailPanel.vue'
import RunTrace from './RunTrace.vue'

const props = defineProps({
  // Same anchor contract as RunHistory / AgentHistory: the Running page box (top / height / right edge),
  // so the detail panel opens at the same position and size as the agent-history run detail panel.
  panelAnchor: { type: Object, default: null }
})

const { t } = useI18n()

const PAGE_SIZE = 50
const pageAnchorRef = ref(null)

const fmtDate = (d) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const today = new Date()
const defaultStart = new Date(today)
defaultStart.setDate(today.getDate() - 29)
const dateRange = ref([fmtDate(defaultStart), fmtDate(today)])
const rangeShortcuts = computed(() => [
  { text: t('running.llmUsage.presetToday'), value: () => [new Date(), new Date()] },
  { text: t('running.llmUsage.preset7'), value: () => { const d = new Date(); const s = new Date(d); s.setDate(d.getDate() - 6); return [s, d] } },
  { text: t('running.llmUsage.preset30'), value: () => { const d = new Date(); const s = new Date(d); s.setDate(d.getDate() - 29); return [s, d] } }
])
const from = () => dateRange.value?.[0] || ''
const to = () => dateRange.value?.[1] || ''

const mode = ref('summary')
const usageGroup = ref('user')
const usageLoading = ref(false)
const usageData = ref(null)
const myQuota = ref(null)
const limitText = (v) => (v === -1 || v === undefined || v === null ? t('running.llmUsage.unlimited') : String(v))

const drill = ref(null) // { dim: user|agent|flow|model, key, name }
const statusFilter = ref('')
const runFilter = ref('')
const sessionFilter = ref('')
const records = ref([])
const recordsTotal = ref(0)
const recordsLoading = ref(false)
const recordsLoadingMore = ref(false)
const detailVisible = ref(false)
const detail = ref(null)
const showTrace = ref(false)
const purgeAllowed = ref(false)
const purgeVisible = ref(false)
const purgeMode = ref('days')
const purgeDays = ref(90)
const purgeRange = ref([])
const purgeIncludeDaily = ref(false)
const purgePreview = ref(null)
const purgePreviewError = ref('')
const purgePreviewLoading = ref(false)
const purgeRunning = ref(false)

const DIM_PARAM = { user: 'user_id', agent: 'agent_id', flow: 'flow_id', model: 'model_id' }
const dimLabel = (dim) => t(`running.llmUsage.${dim}`)

const fmtTime = (v) => (v ? String(v).replace('T', ' ').slice(0, 19) : '—')
const shortId = (v) => (v ? String(v).slice(0, 8) : '—')
const userText = (r) => r.user_name || r.user_id || t('running.llmUsage.unassigned')
const targetText = (r) => {
  if (r.agent_name || r.agent_id) return r.agent_name || r.agent_id
  if (r.flow_name || r.flow_id) return `${r.flow_name || r.flow_id}${r.node_id ? ' · ' + r.node_id : ''}`
  return r.node_id || '—'
}
const sourceLabel = (s) => t(`running.llmUsage.source_${s || 'agent'}`)
const initiatorLabel = (k) => t(`running.llmUsage.initiator_${k || 'system'}`)
const statusLabel = (s) => t(`running.llmUsage.status_${s || 'ok'}`)
const usageSourceLabel = (s) => t(`running.llmUsage.usage_${s || 'provider'}`)

async function loadSummary() {
  usageLoading.value = true
  try {
    const [sum, me] = await Promise.all([
      api.request(apiConfig.admin.llmUsage.summary({ from: from(), to: to(), group_by: usageGroup.value })),
      api.request(apiConfig.admin.llmUsage.me)
    ])
    usageData.value = sum?.data || null
    myQuota.value = me?.data || null
    const allowed = me?.data?.purge_allowed ?? sum?.data?.purge_allowed
    purgeAllowed.value = allowed !== false
  } catch (e) {
    console.error('failed to load LLM usage:', e)
  } finally {
    usageLoading.value = false
  }
}

async function loadRecords(append = false) {
  if (append) recordsLoadingMore.value = true
  else recordsLoading.value = true
  try {
    const params = {
      from: from(),
      to: to(),
      status: statusFilter.value,
      run_id: runFilter.value.trim(),
      session_id: sessionFilter.value.trim(),
      limit: PAGE_SIZE,
      offset: append ? records.value.length : 0
    }
    if (drill.value) {
      params[DIM_PARAM[drill.value.dim]] = drill.value.key === '' ? '__none__' : drill.value.key
    }
    const body = await api.request(apiConfig.admin.llmUsage.records(params))
    const items = body?.data?.items || []
    records.value = append ? records.value.concat(items) : items
    recordsTotal.value = body?.data?.total ?? items.length
  } catch (e) {
    ElMessage.error(e?.message || t('running.llmUsage.loadFailed'))
  } finally {
    recordsLoading.value = false
    recordsLoadingMore.value = false
  }
}

function reload() {
  if (mode.value === 'summary') return loadSummary()
  return loadRecords(false)
}

function onModeChange(v) {
  if (v === 'summary') {
    drill.value = null
    loadSummary()
  } else {
    loadRecords(false)
  }
}

function onRangeChange() {
  reload()
}

function openDrill(it) {
  drill.value = { dim: usageGroup.value, key: it.key || '', name: it.name || '' }
  statusFilter.value = ''
  runFilter.value = ''
  sessionFilter.value = ''
  mode.value = 'details'
  loadRecords(false)
}

function openAllDetails() {
  drill.value = null
  statusFilter.value = ''
  runFilter.value = ''
  sessionFilter.value = ''
  mode.value = 'details'
  loadRecords(false)
}

function clearDrill() {
  drill.value = null
  loadRecords(false)
}

function openRecord(row) {
  detail.value = row
  showTrace.value = false
  detailVisible.value = true
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(t('running.llmUsage.copied'))
  } catch {
    // clipboard may be unavailable (non-secure context); the full value is visible in the panel
  }
}

function addDays(dateStr, n) {
  const [y, m, d] = dateStr.split('-').map(Number)
  const dt = new Date(y, m - 1, d)
  dt.setDate(dt.getDate() + n)
  return fmtDate(dt)
}

const purgeCanConfirm = computed(() => {
  const p = purgePreview.value
  if (!p) return false
  return p.raw_rows > 0 || (purgeIncludeDaily.value && p.daily_rows > 0)
})

function purgePayload() {
  if (purgeMode.value === 'days') {
    const to = fmtDate(new Date(today.getFullYear(), today.getMonth(), today.getDate() - purgeDays.value))
    return { from: '', to, include_daily: purgeIncludeDaily.value }
  }
  const [start, end] = purgeRange.value || []
  if (!start || !end) return null
  return { from: start, to: addDays(end, 1), include_daily: purgeIncludeDaily.value }
}

async function loadPurgePreview() {
  const payload = purgePayload()
  if (!payload) {
    purgePreviewError.value = t('running.llmUsage.cleanupPreviewFailed')
    return
  }
  purgePreviewLoading.value = true
  purgePreviewError.value = ''
  try {
    const body = await api.request(apiConfig.admin.llmUsage.purgePreview({
      from: payload.from, to: payload.to, include_daily: payload.include_daily
    }))
    purgePreview.value = body?.data || null
  } catch (e) {
    purgePreview.value = null
    purgePreviewError.value = e?.message || t('running.llmUsage.cleanupPreviewFailed')
  } finally {
    purgePreviewLoading.value = false
  }
}

function openPurge() {
  purgeMode.value = 'days'
  purgeDays.value = 90
  purgeRange.value = []
  purgeIncludeDaily.value = false
  purgePreview.value = null
  purgePreviewError.value = ''
  purgeVisible.value = true
  loadPurgePreview()
}

watch([purgeMode, purgeDays, purgeRange, purgeIncludeDaily], () => {
  purgePreview.value = null
  purgePreviewError.value = ''
})

async function runPurge() {
  const payload = purgePayload()
  if (!payload) return
  purgeRunning.value = true
  try {
    const body = await api.request(apiConfig.admin.llmUsage.purge, {
      method: 'POST',
      body: { from: payload.from, to: payload.to, include_daily: payload.include_daily }
    })
    const d = body?.data || {}
    ElMessage.success(t('running.llmUsage.cleanupDone', { records: d.deleted_records ?? 0, daily: d.deleted_daily ?? 0 }))
    purgeVisible.value = false
    await reload()
  } catch (e) {
    ElMessage.error(e?.message || t('running.llmUsage.cleanupFailed'))
  } finally {
    purgeRunning.value = false
  }
}

onMounted(reload)
defineExpose({ reload })
</script>

<style scoped>
.llm-usage {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  padding: 16px;
  background: #fff;
  border-radius: 12px;
}

.lu-bar {
  display: flex;
  align-items: center;
  gap: 10px 12px;
  flex-wrap: wrap;
}

.lu-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.lu-date {
  max-width: 260px;
}

.lu-body {
  min-height: 80px;
}

.lu-total {
  font-size: 13px;
  color: #303133;
  margin-bottom: 4px;
}

.lu-all-btn {
  margin-left: 10px;
}

.lu-meta {
  font-size: 12px;
  color: #909399;
}

.lu-list {
  margin-top: 10px;
}

.lu-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 0;
  border-bottom: 1px solid #f5f7fa;
  font-size: 12px;
}

.lu-row--click {
  cursor: pointer;
}

.lu-row--click:hover {
  background: #f5f7fa;
}

.lu-name {
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lu-arrow {
  margin-left: 6px;
  color: #c0c4cc;
}

.lu-filters {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}

.lu-status {
  width: 140px;
}

.lu-run {
  width: 180px;
}

.lu-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 8px;
  border-radius: 10px;
  background: #ecf5ff;
  color: #409eff;
  font-size: 12px;
}

.lu-chip-x {
  cursor: pointer;
  font-weight: 600;
}

.lu-table :deep(.lu-click-row) {
  cursor: pointer;
}

.lu-more {
  display: flex;
  justify-content: center;
  padding-top: 10px;
}

.lu-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
}

.lu-detail {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.lu-dt-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  font-size: 12px;
  color: #606266;
}

.lu-dt-row b {
  color: #303133;
  font-weight: 500;
  text-align: right;
  word-break: break-all;
}

.lu-purge {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lu-purge-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
  color: #606266;
}

.lu-purge-preview {
  font-size: 13px;
  color: #303133;
}

.lu-purge-err {
  font-size: 12px;
  color: #f56c6c;
}

.lu-note {
  margin-top: 6px;
  padding: 8px 10px;
  border-radius: 6px;
  background: #f5f7fa;
  font-size: 12px;
  color: #909399;
  line-height: 1.6;
}
</style>
