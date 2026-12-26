<template>
  <div class="lu-tab">
    <div class="lu-bar">
      <span class="lu-title">{{ t('platform.runtime.llmUsage.title') }}</span>
      <el-date-picker
        v-model="dateRange"
        class="lu-date"
        type="daterange"
        size="small"
        value-format="YYYY-MM-DD"
        :clearable="false"
        :shortcuts="rangeShortcuts"
        :start-placeholder="t('platform.runtime.llmUsage.startDate')"
        :end-placeholder="t('platform.runtime.llmUsage.endDate')"
        @change="load"
      />
      <span class="lu-spacer"></span>
      <el-button size="small" :icon="Refresh" :loading="loading" @click="load">
        {{ t('common.refresh') }}
      </el-button>
    </div>

    <section class="lu-card">
      <div class="lu-settings">
        <span>{{ t('platform.runtime.llmUsage.retentionLabel') }}</span>
        <el-input-number v-model="retentionDays" size="small" :min="1" :max="36500" />
        <el-button size="small" :loading="savingRetention" @click="saveRetention">
          {{ t('platform.runtime.llmUsage.saveRetention') }}
        </el-button>
        <span class="lu-spacer"></span>
        <el-button size="small" type="danger" plain @click="openPurge">
          {{ t('platform.runtime.llmUsage.cleanup') }}
        </el-button>
      </div>

      <p v-if="error" class="lu-err">{{ error }}</p>
      <p v-else-if="!items.length && !loading" class="lu-none">{{ t('platform.runtime.llmUsage.noTenants') }}</p>
      <div v-else class="lu-table">
        <div class="lu-row lu-row--head">
          <span>{{ t('platform.runtime.llmUsage.tenant') }}</span>
          <span>{{ t('platform.runtime.llmUsage.calls') }}</span>
          <span>{{ t('platform.runtime.llmUsage.tokens') }}</span>
          <span>{{ t('platform.runtime.llmUsage.cost') }}</span>
          <span>{{ t('platform.runtime.llmUsage.allowPurge') }}</span>
        </div>
        <div v-for="it in items" :key="it.schema" class="lu-row" :class="{ 'lu-row--zero': it.has_usage === false }">
          <span class="lu-tenant">{{ it.display_name || it.schema }} <em class="lu-schema">{{ it.schema }}</em></span>
          <span>{{ it.calls }}</span>
          <span>{{ it.total_tokens }}</span>
          <span>{{ it.cost ?? '—' }}</span>
          <span>
            <el-switch
              :model-value="it.purge_allowed !== false"
              size="small"
              :loading="it._granting"
              @change="(v) => togglePurge(it, v)"
            />
          </span>
        </div>
      </div>
    </section>

    <el-dialog v-model="purgeVisible" :title="t('platform.runtime.llmUsage.cleanupTitle')" width="540px">
      <div class="lu-purge">
        <el-radio-group v-model="purgeScope" size="small">
          <el-radio-button value="all">{{ t('platform.runtime.llmUsage.scopeAll') }}</el-radio-button>
          <el-radio-button value="tenant">{{ t('platform.runtime.llmUsage.scopeTenant') }}</el-radio-button>
        </el-radio-group>
        <el-select v-if="purgeScope === 'tenant'" v-model="purgeSchema" size="small"
                   :placeholder="t('platform.runtime.llmUsage.selectTenant')" filterable>
          <el-option v-for="it in items" :key="it.schema" :value="it.schema"
                     :label="`${it.display_name || it.schema} (${it.schema})`" />
        </el-select>
        <el-radio-group v-model="purgeMode" size="small">
          <el-radio-button value="days">{{ t('platform.runtime.llmUsage.modeDays') }}</el-radio-button>
          <el-radio-button value="range">{{ t('platform.runtime.llmUsage.modeRange') }}</el-radio-button>
        </el-radio-group>
        <div v-if="purgeMode === 'days'" class="lu-purge-row">
          <span>{{ t('platform.runtime.llmUsage.daysToKeep') }}</span>
          <el-input-number v-model="purgeDays" size="small" :min="1" :max="36500" />
        </div>
        <div v-else class="lu-purge-row">
          <el-date-picker v-model="purgeRange" type="daterange" size="small" value-format="YYYY-MM-DD"
                          :clearable="false" :start-placeholder="t('platform.runtime.llmUsage.startDate')"
                          :end-placeholder="t('platform.runtime.llmUsage.endDate')" />
        </div>
        <div class="lu-note">{{ t('platform.runtime.llmUsage.rangeHint') }}</div>
        <el-checkbox v-model="purgeIncludeDaily">{{ t('platform.runtime.llmUsage.includeDaily') }}</el-checkbox>
        <div v-if="purgePreviewError" class="lu-err">{{ purgePreviewError }}</div>
        <div v-else-if="purgePreview" class="lu-purge-preview">
          <div>{{ t('platform.runtime.llmUsage.willDelete', {
            records: purgePreview.raw_rows,
            days: purgePreview.days,
            daily: purgeIncludeDaily ? t('platform.runtime.llmUsage.dailyPart', { daily: purgePreview.daily_rows }) : ''
          }) }}</div>
          <div class="lu-none">{{ t('platform.runtime.llmUsage.effectiveTo', { date: purgePreview.effective_to }) }}</div>
        </div>
      </div>
      <template #footer>
        <el-button @click="purgeVisible = false">{{ t('common.cancel') }}</el-button>
        <el-button :loading="purgePreviewLoading" @click="loadPurgePreview">
          {{ t('platform.runtime.llmUsage.preview') }}
        </el-button>
        <el-button type="danger" :loading="purgeRunning" :disabled="!purgeCanConfirm" @click="runPurge">
          {{ t('platform.runtime.llmUsage.confirm') }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import { api } from '../../api'

const { t } = useI18n()

const fmtDate = (d) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const addDays = (dateStr, n) => {
  const [y, m, d] = dateStr.split('-').map(Number)
  const dt = new Date(y, m - 1, d)
  dt.setDate(dt.getDate() + n)
  return fmtDate(dt)
}
const today = new Date()
const defaultStart = new Date(today)
defaultStart.setDate(today.getDate() - 29)
const dateRange = ref([fmtDate(defaultStart), fmtDate(today)])
const rangeShortcuts = computed(() => [
  { text: t('platform.runtime.llmUsage.presetToday'), value: () => [new Date(), new Date()] },
  { text: t('platform.runtime.llmUsage.preset7'), value: () => { const d = new Date(); const s = new Date(d); s.setDate(d.getDate() - 6); return [s, d] } },
  { text: t('platform.runtime.llmUsage.preset30'), value: () => { const d = new Date(); const s = new Date(d); s.setDate(d.getDate() - 29); return [s, d] } }
])

const loading = ref(false)
const items = ref([])
const error = ref('')

const retentionDays = ref(90)
const savingRetention = ref(false)

const purgeVisible = ref(false)
const purgeScope = ref('all')
const purgeSchema = ref('')
const purgeMode = ref('days')
const purgeDays = ref(90)
const purgeRange = ref([])
const purgeIncludeDaily = ref(false)
const purgePreview = ref(null)
const purgePreviewError = ref('')
const purgePreviewLoading = ref(false)
const purgeRunning = ref(false)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.getLlmUsageSummary({ from: dateRange.value?.[0] || '', to: dateRange.value?.[1] || '' })
    items.value = (data?.items || []).map((it) => ({ ...it, _granting: false }))
  } catch (e) {
    error.value = e?.message || t('platform.runtime.llmUsage.empty')
    items.value = []
  } finally {
    loading.value = false
  }
}

async function loadSettings() {
  try {
    const data = await api.getLlmUsageSettings()
    if (data?.raw_retention_days) retentionDays.value = data.raw_retention_days
  } catch {
    // keep the default 90 in the input; saving still reports its own error
  }
}

async function saveRetention() {
  savingRetention.value = true
  try {
    await api.setLlmUsageSettings({ raw_retention_days: retentionDays.value })
    ElMessage.success(t('platform.runtime.llmUsage.retentionSaved'))
  } catch (e) {
    ElMessage.error(e?.message || t('platform.runtime.llmUsage.previewFailed'))
  } finally {
    savingRetention.value = false
  }
}

async function togglePurge(it, allowed) {
  it._granting = true
  try {
    await api.setLlmUsagePurgePermission(it.schema, { allowed })
    it.purge_allowed = allowed
  } catch (e) {
    ElMessage.error(e?.message || t('platform.runtime.llmUsage.cleanupFailed'))
  } finally {
    it._granting = false
  }
}

const purgeCanConfirm = computed(() => {
  const p = purgePreview.value
  if (!p) return false
  return p.raw_rows > 0 || (purgeIncludeDaily.value && p.daily_rows > 0)
})

function purgePayload() {
  if (purgeMode.value === 'days') {
    const to = fmtDate(new Date(today.getFullYear(), today.getMonth(), today.getDate() - purgeDays.value))
    return { schema: purgeScope.value === 'tenant' ? purgeSchema.value : '', from: '', to, include_daily: purgeIncludeDaily.value }
  }
  const [start, end] = purgeRange.value || []
  if (!start || !end) return null
  return { schema: purgeScope.value === 'tenant' ? purgeSchema.value : '', from: start, to: addDays(end, 1), include_daily: purgeIncludeDaily.value }
}

async function loadPurgePreview() {
  const payload = purgePayload()
  if (!payload || (purgeScope.value === 'tenant' && !payload.schema)) {
    purgePreviewError.value = t('platform.runtime.llmUsage.previewFailed')
    return
  }
  purgePreviewLoading.value = true
  purgePreviewError.value = ''
  try {
    const data = await api.llmUsagePurgePreview(payload)
    purgePreview.value = data || null
  } catch (e) {
    purgePreview.value = null
    purgePreviewError.value = e?.message || t('platform.runtime.llmUsage.previewFailed')
  } finally {
    purgePreviewLoading.value = false
  }
}

function openPurge() {
  purgeScope.value = 'all'
  purgeSchema.value = ''
  purgeMode.value = 'days'
  purgeDays.value = 90
  purgeRange.value = []
  purgeIncludeDaily.value = false
  purgePreview.value = null
  purgePreviewError.value = ''
  purgeVisible.value = true
  loadPurgePreview()
}

watch([purgeScope, purgeSchema, purgeMode, purgeDays, purgeRange, purgeIncludeDaily], () => {
  purgePreview.value = null
  purgePreviewError.value = ''
})

async function runPurge() {
  const payload = purgePayload()
  if (!payload) return
  purgeRunning.value = true
  try {
    const d = await api.llmUsagePurge(payload)
    ElMessage.success(t('platform.runtime.llmUsage.done', { records: d?.deleted_records ?? 0, daily: d?.deleted_daily ?? 0 }))
    purgeVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.message || t('platform.runtime.llmUsage.cleanupFailed'))
  } finally {
    purgeRunning.value = false
  }
}

defineExpose({ reload: () => { load(); loadSettings() } })
onMounted(() => { load(); loadSettings() })
</script>

<style scoped>
.lu-tab {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
  overflow-y: auto;
}

.lu-bar {
  display: flex;
  align-items: center;
  gap: 10px 12px;
  flex-wrap: wrap;
}

.lu-date {
  max-width: 260px;
}

.lu-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.lu-spacer {
  flex: 1;
}

.lu-card {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 10px;
  padding: 12px 14px;
}

.lu-settings {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding-bottom: 10px;
  margin-bottom: 6px;
  border-bottom: 1px solid #f5f7fa;
  font-size: 12px;
  color: #606266;
}

.lu-none,
.lu-err {
  font-size: 12px;
  color: #909399;
  margin: 0;
}

.lu-err {
  color: #f56c6c;
}

.lu-table {
  display: flex;
  flex-direction: column;
}

.lu-row {
  display: grid;
  grid-template-columns: 2fr 1fr 1fr 1fr 1.3fr;
  gap: 12px;
  align-items: center;
  padding: 6px 0;
  border-bottom: 1px solid #f5f7fa;
  font-size: 12px;
  color: #303133;
}

.lu-row--head {
  color: #909399;
  font-weight: 600;
}

.lu-row--zero {
  color: #a8abb2;
}

.lu-schema {
  color: #909399;
  font-style: normal;
  margin-left: 4px;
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

.lu-note {
  padding: 8px 10px;
  border-radius: 6px;
  background: #f5f7fa;
  font-size: 12px;
  color: #909399;
  line-height: 1.6;
}
</style>
