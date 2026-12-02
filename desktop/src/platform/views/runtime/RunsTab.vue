<template>
  <RuntimeBar
    v-model:auto="auto"
    :loading="loading"
    :last-refresh="lastRefresh"
    @refresh="refresh"
  />

  <section class="blk">
    <div class="blk-body">
      <p v-if="runsErr" class="rt-bad">{{ runsErr }}</p>
      <p v-else-if="!runs" class="rt-none">{{ t('common.loading') }}</p>
      <template v-else>
        <p class="rt-sum">
          {{ t('platform.runtime.runsTotals', {
            all: runs.totals?.all ?? 0,
            agent: runs.totals?.agent ?? 0,
            flow: runs.totals?.flow ?? 0
          }) }}
          · {{ t('platform.runtime.tenantsScanned', { n: runs.tenants_scanned ?? 0 }) }}
          <span v-if="runs.instance"> · {{ t('platform.runtime.instanceLabel', { instance: runs.instance }) }}</span>
        </p>
        <p v-if="!runs.complete" class="rt-warn">{{ t('platform.runtime.incomplete') }}</p>
        <p v-if="!runs.runs?.length" class="rt-none">{{ t('platform.runtime.noRuns') }}</p>
        <template v-else>
          <!-- Aggregate first: this table is what answers "where is the pressure", and its numbers are computed over the
               full ledger (before the detail cap). -->
          <div class="rt-table rt-table--tenants">
            <div class="rt-row rt-row--head rt-row--tenants">
              <span>{{ t('platform.runtime.colTenant') }}</span>
              <span>{{ t('platform.runtime.colAgent') }}</span>
              <span>{{ t('platform.runtime.colFlow') }}</span>
              <span>{{ t('platform.runtime.colTotal') }}</span>
              <span>{{ t('platform.runtime.colLongest') }}</span>
            </div>
            <div
              v-for="row in runs.tenants"
              :key="row.schema"
              class="rt-row rt-row--tenants clickable"
              :class="{ active: drillSchema === row.schema }"
              :title="t('platform.runtime.drillHint')"
              @click="toggleTenant(row.schema)"
            >
              <span class="rt-ellipsis" :title="row.schema">
                {{ row.tenant || row.schema }} <em class="rt-schema">{{ row.schema }}</em>
              </span>
              <span>{{ row.agent }}</span>
              <span>{{ row.flow }}</span>
              <span>{{ row.total }}</span>
              <span>{{ duration(row.longest_ms) }}</span>
            </div>
          </div>

          <!-- Detail rows are capped: a flat list of every run on a busy deployment is a wall of noise. Longest first,
               so a run that has been going for an hour is on top instead of being buried under the short ones. -->
          <div class="rt-detail-head">
            <span class="rt-detail-title">{{ t('platform.runtime.detailTitle') }}</span>
            <span class="rt-detail-count">
              {{ t('platform.runtime.showing', { shown: visibleRows.length, total: detailRows.length }) }}
            </span>
            <span class="rt-spacer"></span>
            <span v-if="drillName" class="rt-filter">
              {{ t('platform.runtime.onlyTenant', { tenant: drillName }) }}
              <button type="button" class="rt-clear" @click="drillSchema = ''">
                {{ t('platform.runtime.clearTenant') }}
              </button>
            </span>
            <el-switch v-model="onlyLong" size="small" :active-text="t('platform.runtime.onlyLong', { min: LONG_MIN })" />
          </div>

          <p v-if="!detailRows.length" class="rt-none">{{ t('platform.runtime.noMatch') }}</p>
          <template v-else>
            <div class="rt-table rt-table--runs">
              <div class="rt-row rt-row--head rt-row--runs">
                <span>{{ t('platform.runtime.colTenant') }}</span>
                <span>{{ t('platform.runtime.colKind') }}</span>
                <span>{{ t('platform.runtime.colTarget') }}</span>
                <span>{{ t('platform.runtime.colTrigger') }}</span>
                <span>{{ t('platform.runtime.colUser') }}</span>
                <span>{{ t('platform.runtime.colInstance') }}</span>
                <span>{{ t('platform.runtime.colElapsed') }}</span>
              </div>
              <div v-for="r in visibleRows" :key="r.run_id" class="rt-row rt-row--runs">
                <span class="rt-ellipsis" :title="r.schema">{{ r.tenant || r.schema }}</span>
                <span>{{ t(`platform.runtime.kind.${r.kind}`) }}</span>
                <span class="rt-ellipsis" :title="r.target_name">{{ r.target_name || r.target_id }}</span>
                <span>{{ r.run_type || '—' }}</span>
                <span class="rt-ellipsis" :title="r.user_id">{{ r.user_id || '—' }}</span>
                <span class="rt-ellipsis" :title="r.instance">{{ r.instance || '—' }}</span>
                <span>{{ duration(r.elapsed_ms) }}</span>
              </div>
            </div>
            <div v-if="canExpand" class="rt-more">
              <el-button v-if="!expanded" size="small" text @click="expandAll">
                {{ t('platform.runtime.expandAll', { n: detailRows.length }) }}
              </el-button>
              <el-button v-else size="small" text @click="expanded = false">
                {{ t('platform.runtime.collapse') }}
              </el-button>
            </div>
          </template>
          <p v-if="runs.truncated" class="rt-none">
            {{ t('platform.runtime.truncated', { n: runs.runs.length }) }}
          </p>
        </template>
      </template>
    </div>
  </section>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../../api'
import RuntimeBar from './RuntimeBar.vue'

const REFRESH_MS = 10000

// ===== Run detail: folded by default =====
// The aggregate answers "which tenant is under pressure"; the flat list is only useful when hunting for one specific
// run, so it starts at 20 rows and grows on demand.
const DETAIL_PAGE = 20
const LONG_MIN = 5
const LONG_MS = LONG_MIN * 60 * 1000
const RUNS_LIMIT = 200
const RUNS_LIMIT_MAX = 1000

const { t } = useI18n()

const runs = ref(null)
const runsErr = ref('')
const loading = ref(false)
const auto = ref(true)
const lastRefresh = ref(0)

const expanded = ref(false)
const onlyLong = ref(false)
const drillSchema = ref('')
const runsLimit = ref(RUNS_LIMIT)

const drillName = computed(() => {
  const row = (runs.value?.tenants || []).find((x) => x.schema === drillSchema.value)
  return row ? (row.tenant || row.schema) : ''
})

// Longest first: a run that has been going for an hour is the one worth looking at, not the newest short one.
const detailRows = computed(() => {
  let list = [...(runs.value?.runs || [])]
  if (drillSchema.value) list = list.filter((r) => r.schema === drillSchema.value)
  if (onlyLong.value) list = list.filter((r) => (r.elapsed_ms || 0) >= LONG_MS)
  return list.sort((a, b) => (b.elapsed_ms || 0) - (a.elapsed_ms || 0))
})

const visibleRows = computed(() =>
  expanded.value ? detailRows.value : detailRows.value.slice(0, DETAIL_PAGE))

const canExpand = computed(() => detailRows.value.length > DETAIL_PAGE)

const toggleTenant = (schema) => {
  drillSchema.value = drillSchema.value === schema ? '' : schema
}

// Expanding past the server's page only when it actually cut something: otherwise the rows are already here.
const expandAll = async () => {
  if (!expanded.value && runs.value?.truncated && runsLimit.value < RUNS_LIMIT_MAX) {
    runsLimit.value = RUNS_LIMIT_MAX
    await refresh()
  }
  expanded.value = true
}

// duration is a clock-style elapsed value: no unit words, so the same string reads correctly in both locales.
const duration = (ms) => {
  const total = Math.max(0, Math.floor((Number(ms) || 0) / 1000))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

const refresh = async () => {
  if (loading.value) return
  loading.value = true
  try {
    runs.value = await api.getRuntimeRuns({ limit: runsLimit.value })
    runsErr.value = ''
    lastRefresh.value = Date.now()
  } catch (e) {
    runsErr.value = e?.message || t('platform.runtime.loadFailed')
  } finally {
    loading.value = false
  }
}

let timer = null
const stopTimer = () => {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}
const startTimer = () => {
  stopTimer()
  if (auto.value) timer = setInterval(refresh, REFRESH_MS)
}
watch(auto, startTimer)

// Unmounting is the point of the tab split: a hidden tab stops reading the ledger entirely (v-if in AdminRuntimeView).
onMounted(() => {
  refresh()
  startTimer()
})
onBeforeUnmount(stopTimer)
</script>

<style scoped>
.blk {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 8px;
}

/* No card head here: the tab label already says "running now", and repeating it above the table only adds a line. */
.blk-body {
  padding: 12px 14px 14px;
}

.rt-sum {
  margin: 0 0 8px;
  font-size: 13px;
  color: #606266;
}

.rt-none {
  margin: 0;
  font-size: 13px;
  color: #a8abb2;
}

.rt-bad {
  color: #f56c6c;
  font-size: 13px;
  margin: 0;
}

.rt-warn {
  margin: 0 0 8px;
  font-size: 12px;
  color: #e6a23c;
}

.rt-spacer {
  flex: 1;
}

.rt-table {
  border: 1px solid #f0f2f5;
  border-radius: 6px;
  overflow: hidden;
  margin-bottom: 10px;
}

.rt-row {
  display: grid;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  font-size: 12px;
  color: #303133;
}

.rt-row + .rt-row {
  border-top: 1px solid #f5f6f8;
}

.rt-row--head {
  background: #fafafa;
  font-weight: 600;
  color: #909399;
}

.rt-row--tenants {
  grid-template-columns: 1fr 64px 64px 64px 80px;
}

/* A tenant row is also the drill-down control: clicking it narrows the detail list below. */
.rt-row--tenants.clickable {
  cursor: pointer;
}

.rt-row--tenants.clickable:hover {
  background: #f5f9ff;
}

.rt-row--tenants.active {
  background: #eef5ff;
}

.rt-row--runs {
  grid-template-columns: 120px 64px 1fr 90px 120px 140px 64px;
}

.rt-ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rt-schema {
  font-style: normal;
  color: #a8abb2;
}

/* Detail header: title + how much of the folded list is shown + the active drill-down + the long-run switch. */
.rt-detail-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin: 4px 0 8px;
}

.rt-detail-title {
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.rt-detail-count {
  font-size: 12px;
  color: #909399;
}

.rt-filter {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 8px;
  font-size: 12px;
  color: #1890ff;
  background: #eef5ff;
  border-radius: 10px;
}

.rt-clear {
  padding: 0;
  font-size: 12px;
  color: #909399;
  background: none;
  border: 0;
  cursor: pointer;
}

.rt-clear:hover {
  color: #1890ff;
}

.rt-more {
  display: flex;
  justify-content: center;
  margin-bottom: 6px;
}
</style>
