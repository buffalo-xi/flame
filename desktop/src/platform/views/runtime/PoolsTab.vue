<template>
  <RuntimeBar
    v-model:auto="auto"
    :loading="loading"
    :last-refresh="lastRefresh"
    @refresh="refresh"
  />

  <!-- Sandbox pool: the metrics shape depends on what the base address points at (sandboxd = flat occupancy, sandboxg =
       one row per backend), so both shapes are rendered from the same answer. -->
  <section class="blk">
    <div class="blk-head">
      <span class="blk-title">{{ t('platform.runtime.sandboxTitle') }}</span>
      <span class="blk-hint">{{ sandbox?.url || '' }}</span>
      <span class="blk-space"></span>
      <!-- Straight at one sandboxd there is no per-instance row to hang the button on, so the block head carries it. -->
      <button
        v-if="sandbox?.configured && !backends(sandbox)"
        type="button"
        class="rt-link"
        :aria-expanded="isOpen('sandbox', '', 'config')"
        @click="togglePanel('sandbox', '', 'config')"
      >
        {{ openLabel('sandbox', '', 'config') }}
      </button>
    </div>
    <ConfigPanel
      v-if="isOpen('sandbox', '', 'config')"
      :config="cfg"
      :pools="cfgPools"
      :time="panelTime"
    />
    <div class="blk-body">
      <p v-if="sandboxErr" class="rt-bad">{{ sandboxErr }}</p>
      <p v-else-if="!sandbox" class="rt-none">{{ t('common.loading') }}</p>
      <p v-else-if="!sandbox.configured" class="rt-none">{{ t('platform.runtime.notConfigured') }}</p>
      <template v-else>
        <p v-if="!sandbox.reachable" class="rt-bad">
          {{ t('platform.runtime.unreachable', { reason: sandbox.error || '—' }) }}
        </p>
        <template v-else>
          <p v-if="backends(sandbox)" class="rt-sum">
            {{ t('platform.runtime.poolSummary', {
              healthy: sandbox.metrics.backends_healthy ?? 0,
              total: sandbox.metrics.backends_total ?? 0,
              score: sandbox.metrics.total_score ?? 0
            }) }}
          </p>
          <div v-if="backends(sandbox)" class="rt-table rt-table--sbx">
            <div class="rt-row rt-row--head rt-row--sbx">
              <span>{{ t('platform.runtime.colUrl') }}</span>
              <span>{{ t('platform.runtime.colHealth') }}</span>
              <span>{{ t('platform.runtime.colScore') }}</span>
              <span>{{ t('platform.runtime.colExec') }}</span>
              <span>{{ t('platform.runtime.colCode') }}</span>
              <span>{{ t('platform.runtime.colSessions') }}</span>
              <span>{{ t('platform.runtime.colActive') }}</span>
              <span></span>
            </div>
            <template v-for="b in backends(sandbox)" :key="b.url">
              <div class="rt-row rt-row--sbx">
                <span class="rt-ellipsis" :title="b.url">{{ b.url }}</span>
                <span :class="b.healthy ? 'rt-ok' : 'rt-bad'">
                  {{ b.healthy ? t('platform.runtime.healthy') : t('platform.runtime.unhealthy') }}
                </span>
                <span>{{ b.score }}</span>
                <span>{{ b.exec_inflight }}</span>
                <span>{{ b.code_busy }}</span>
                <span>{{ b.interactive_sessions }}</span>
                <span>{{ b.interactive_active }}</span>
                <button
                  type="button"
                  class="rt-link"
                  :aria-expanded="isOpen('sandbox', b.url, 'config')"
                  @click="togglePanel('sandbox', b.url, 'config')"
                >
                  {{ openLabel('sandbox', b.url, 'config') }}
                </button>
              </div>
              <ConfigPanel
                v-if="isOpen('sandbox', b.url, 'config')"
                :config="cfg"
                :pools="cfgPools"
                :time="panelTime"
              />
            </template>
          </div>
          <div v-else class="rt-chips">
            <span class="rt-chip">
              {{ t('platform.runtime.colExec') }}<b>{{ sandbox.metrics?.exec_inflight ?? '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.colSessions') }}<b>{{ sandbox.metrics?.interactive_sessions ?? '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.colProcesses') }}<b>{{ sandbox.metrics?.interactive_processes ?? '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.colActive') }}<b>{{ sandbox.metrics?.interactive_active ?? '—' }}</b>
            </span>
          </div>
          <!-- Code pool per language: what the deployment allows, and what is actually in use. `prewarm` / `resident`
               bound the idle hosts (idle.initial / idle.max), `max parallel` is the concurrency gate that produces the
               "busy" answers; `in use` is the lens of that gate currently lent out. -->
          <div class="rt-sub-title">{{ t('platform.runtime.codePoolTitle') }}</div>
          <div
            v-if="codePoolRows(sandbox).length"
            class="rt-table"
            :class="poolWide(sandbox) ? 'rt-table--poolgw' : 'rt-table--pool'"
          >
            <div class="rt-row rt-row--head" :class="poolWide(sandbox) ? 'rt-row--poolgw' : 'rt-row--pool'">
              <span>{{ t('platform.runtime.colLang') }}</span>
              <span v-if="poolWide(sandbox)">{{ t('platform.runtime.colInstance') }}</span>
              <span>{{ t('platform.runtime.colWarm') }}</span>
              <span>{{ t('platform.runtime.colResident') }}</span>
              <span>{{ t('platform.runtime.colIdleReady') }}</span>
              <span>{{ t('platform.runtime.colInUse') }}</span>
              <span>{{ t('platform.runtime.colMaxConc') }}</span>
            </div>
            <div
              v-for="row in codePoolRows(sandbox)"
              :key="row.key"
              class="rt-row"
              :class="poolWide(sandbox) ? 'rt-row--poolgw' : 'rt-row--pool'"
            >
              <span>{{ row.lang }}</span>
              <span v-if="poolWide(sandbox)" class="rt-ellipsis" :title="row.url">{{ row.url }}</span>
              <span>{{ row.initial }}</span>
              <span>{{ row.idle_max }}</span>
              <span>{{ row.idle }}</span>
              <span :class="{ 'rt-hot': row.busy >= row.max_concurrent }">{{ row.busy }}</span>
              <span>{{ row.max_concurrent }}</span>
            </div>
          </div>
          <p v-else class="rt-none">{{ t('platform.runtime.codePoolNone') }}</p>

          <div class="rt-caps">
            <span class="rt-chip">
              {{ t('platform.runtime.mode') }}<b>{{ sandbox.capabilities?.mode || '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.network') }}
              <b>{{ sandbox.capabilities?.network?.exec || '—' }} / {{ sandbox.capabilities?.network?.code || '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.codeLangs') }}
              <b>{{ (sandbox.capabilities?.code_langs || []).join(' · ') || '—' }}</b>
            </span>
            <span v-if="sandbox.capabilities?.error" class="rt-chip rt-bad">
              {{ t('platform.runtime.capStale') }}<b>{{ sandbox.capabilities.error }}</b>
            </span>
          </div>
        </template>
      </template>
    </div>
  </section>

  <!-- Browser pool -->
  <section class="blk">
    <div class="blk-head">
      <span class="blk-title">{{ t('platform.runtime.browserTitle') }}</span>
      <span class="blk-hint">{{ browser?.url || '' }}</span>
      <span class="blk-space"></span>
      <button
        v-if="browser?.configured && !backends(browser)"
        type="button"
        class="rt-link"
        :aria-expanded="isOpen('browser', '', 'config')"
        @click="togglePanel('browser', '', 'config')"
      >
        {{ openLabel('browser', '', 'config') }}
      </button>
    </div>
    <ConfigPanel
      v-if="isOpen('browser', '', 'config')"
      pool="browser"
      :config="cfg"
      :engine="cfgEngine"
      :time="panelTime"
    />
    <div class="blk-body">
      <p v-if="browserErr" class="rt-bad">{{ browserErr }}</p>
      <p v-else-if="!browser" class="rt-none">{{ t('common.loading') }}</p>
      <p v-else-if="!browser.configured" class="rt-none">{{ t('platform.runtime.noBrowser') }}</p>
      <template v-else>
        <p v-if="!browser.reachable" class="rt-bad">
          {{ t('platform.runtime.unreachable', { reason: browser.error || '—' }) }}
        </p>
        <template v-else>
          <p v-if="backends(browser)" class="rt-sum">
            {{ t('platform.runtime.poolSummary', {
              healthy: browser.metrics.backends_healthy ?? 0,
              total: browser.metrics.backends_total ?? 0,
              score: browser.metrics.total_score ?? 0
            }) }}
          </p>
          <div v-if="backends(browser)" class="rt-table rt-table--brw">
            <div class="rt-row rt-row--head rt-row--brw">
              <span>{{ t('platform.runtime.colUrl') }}</span>
              <span>{{ t('platform.runtime.colHealth') }}</span>
              <span>{{ t('platform.runtime.colWorkers') }}</span>
              <span>{{ t('platform.runtime.colSessions') }}</span>
              <span>{{ t('platform.runtime.colBusy') }}</span>
              <span>{{ t('platform.runtime.colQueue') }}</span>
              <span>{{ t('platform.runtime.colEngine') }}</span>
              <span></span>
            </div>
            <template v-for="b in backends(browser)" :key="b.url">
              <div class="rt-row rt-row--brw">
                <span class="rt-ellipsis" :title="b.url">{{ b.url }}</span>
                <span :class="b.healthy ? 'rt-ok' : 'rt-bad'">
                  {{ b.healthy ? t('platform.runtime.healthy') : t('platform.runtime.unhealthy') }}
                </span>
                <span>{{ b.workers }}</span>
                <span>
                  <button
                    v-if="sortedTenants(b.per_tenant).length"
                    type="button"
                    class="rt-link"
                    :title="t('platform.runtime.sessHint')"
                    :aria-expanded="isOpen('browser', b.url, 'sessions')"
                    @click="togglePanel('browser', b.url, 'sessions')"
                  >
                    {{ b.sessions }}
                  </button>
                  <template v-else>{{ b.sessions }}</template>
                </span>
                <span>{{ b.busy }}</span>
                <span>{{ b.queue }}</span>
                <span class="rt-ellipsis">{{ [b.engine, b.version].filter(Boolean).join(' ') || '—' }}</span>
                <button
                  type="button"
                  class="rt-link"
                  :aria-expanded="isOpen('browser', b.url, 'config')"
                  @click="togglePanel('browser', b.url, 'config')"
                >
                  {{ openLabel('browser', b.url, 'config') }}
                </button>
              </div>
              <ConfigPanel
                v-if="isOpen('browser', b.url, 'config')"
                pool="browser"
                :config="cfg"
                :engine="cfgEngine"
                :time="panelTime"
              />
              <SessionsPanel
                v-if="isOpen('browser', b.url, 'sessions')"
                :rows="sessRows"
                :total="sessTotal"
                :untagged="sessUntagged"
                :time="panelTime"
              />
            </template>
          </div>
          <div class="rt-caps">
            <span class="rt-chip">
              {{ t('platform.runtime.available') }}
              <b :class="browser.capabilities?.available ? 'rt-ok' : 'rt-bad'">
                {{ browser.capabilities?.available ? t('platform.runtime.yes') : t('platform.runtime.no') }}
              </b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.engine') }}
              <b>{{ [browser.capabilities?.engine, browser.capabilities?.version].filter(Boolean).join(' ') || '—' }}</b>
            </span>
            <span class="rt-chip">
              {{ t('platform.runtime.capWorkers') }}<b>{{ browser.capabilities?.workers ?? '—' }}</b>
            </span>
            <span v-if="browser.capabilities?.error" class="rt-chip rt-bad">
              {{ t('platform.runtime.capStale') }}<b>{{ browser.capabilities.error }}</b>
            </span>
          </div>
        </template>
      </template>
    </div>
  </section>

  <!-- The other tab answers "who is taking this capacity"; the link carries no number so this tab never has to read the
       run ledger (that is the expensive half of the page). -->
  <div class="rt-foot">
    <button type="button" class="rt-link" @click="emit('go-runs')">{{ t('platform.runtime.goRuns') }}</button>
  </div>

</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../../api'
import RuntimeBar from './RuntimeBar.vue'
import ConfigPanel from './ConfigPanel.vue'
import SessionsPanel from './SessionsPanel.vue'

// Same cadence as the gateways' own scrape interval: polling faster would only re-read the same snapshot.
const REFRESH_MS = 10000

const emit = defineEmits(['go-runs'])

const { t } = useI18n()

const sandbox = ref(null)
const browser = ref(null)
const sandboxErr = ref('')
const browserErr = ref('')
const loading = ref(false)
const auto = ref(true)
const lastRefresh = ref(0)

// backends() reads the gateway shape; a single sandboxd / browserd reports a flat object instead, so an absent array
// means "this address points at one instance" rather than "nothing is running".
const backends = (pool) => {
  const list = pool?.metrics?.backends
  return Array.isArray(list) && list.length ? list : null
}

// The code pool is per language and, behind a gateway, per backend — two nodes may run different language sets or
// different limits. Rows are therefore (backend × language) when a backend list is present, and plain languages when the
// address points straight at one sandboxd.
const poolWide = (pool) => backends(pool) !== null

const codePoolRows = (pool) => {
  const rows = []
  const list = backends(pool)
  if (list) {
    list.forEach((b) => {
      Object.entries(b.code_pools || {}).forEach(([lang, v]) => {
        rows.push({ key: `${b.url}/${lang}`, lang, url: b.url, ...v })
      })
    })
  } else {
    Object.entries(pool?.metrics?.code_pools || {}).forEach(([lang, v]) => {
      rows.push({ key: lang, lang, url: '', ...v })
    })
  }
  // Stable order: language first, then instance, so the same language does not jump around between refreshes.
  return rows.sort((a, b) => (a.lang === b.lang ? a.url.localeCompare(b.url) : a.lang.localeCompare(b.lang)))
}

// One instance's per-tenant lease counts, biggest first, then by name so the order is stable between refreshes.
const sortedTenants = (map) => Object.entries(map || {})
  .map(([tenant, count]) => ({ tenant, count }))
  .sort((a, b) => (b.count - a.count) || a.tenant.localeCompare(b.tenant))

// ===== Inline panels: per-instance config and per-tenant sessions =====
// A panel expands under the row it belongs to (or under the block head when the address points straight at one
// instance), so the load numbers stay on screen next to the policy behind them. Nothing is fetched here: the snapshot
// the page already polls carries both.
const dash = '—'
const panel = ref(null) // { pool: 'sandbox' | 'browser', url: '', kind: 'config' | 'sessions' } | null

const panelPoolData = computed(() => (panel.value?.pool === 'browser' ? browser.value : sandbox.value))

const panelRow = computed(() => {
  const url = panel.value?.url
  if (!url) return null
  return (backends(panelPoolData.value) || []).find((b) => b.url === url) || null
})

// Two different clocks: a backend row was last seen by the gateway's metrics pull, while the flat shape takes the
// capability snapshot (which is the older of the two, about once a minute).
const panelTime = computed(() => {
  const at = panel.value?.url ? panelRow.value?.last_seen : panelPoolData.value?.capabilities?.fetched_at
  return at ? new Date(at).toLocaleTimeString() : dash
})

const isOpen = (pool, url, kind) =>
  !!panel.value && panel.value.pool === pool && panel.value.url === url && panel.value.kind === kind

// One panel at a time: stacking them turns the page into a wall, and the whole point is reading one instance.
// Opening the other kind (config vs sessions) moves the panel rather than adding a second strip.
const togglePanel = (pool, url, kind) => {
  panel.value = isOpen(pool, url, kind) ? null : { pool, url, kind }
}

const openLabel = (pool, url, kind) =>
  (isOpen(pool, url, kind) ? t('platform.runtime.collapse') : t('platform.runtime.configBtn'))

// A pool whose answer disappears (request failed, or it was just unconfigured) must not leave an orphan strip behind
// claiming the instance reported no config.
watch([sandbox, browser], () => {
  if (panel.value && !panelPoolData.value) panel.value = null
})

const cfg = computed(() => {
  if (panel.value?.kind !== 'config') return null
  return (panel.value.url ? panelRow.value?.config : panelPoolData.value?.capabilities?.config) || null
})

// Code pools exist on the sandbox side only: the browser's capacity is a single worker count.
const cfgPools = computed(() => {
  if (panel.value?.kind !== 'config' || panel.value?.pool !== 'sandbox') return []
  const pools = (panel.value?.url ? panelRow.value?.code_pools : sandbox.value?.metrics?.code_pools) || {}
  return Object.entries(pools)
    .map(([lang, v]) => ({ lang, ...v }))
    .sort((a, b) => a.lang.localeCompare(b.lang))
})

// Engine and version are probe facts, not configuration: a gateway row carries them, the flat shape takes them from
// the capability snapshot.
const cfgEngine = computed(() => {
  const row = panel.value?.url ? panelRow.value : null
  const caps = panelPoolData.value?.capabilities || {}
  return [row?.engine ?? caps.engine, row?.version ?? caps.version].filter(Boolean).join(' ') || dash
})

// The gateway reports how many live leases each tenant holds on one instance. A session without a tenant is not
// attributed to one, so the remainder gets its own line instead of a fake tenant row.
const sessRows = computed(() => (panel.value?.kind === 'sessions' ? sortedTenants(panelRow.value?.per_tenant) : []))
const sessTotal = computed(() => panelRow.value?.sessions ?? 0)
const sessTagged = computed(() => sessRows.value.reduce((sum, r) => sum + r.count, 0))
const sessUntagged = computed(() => Math.max(0, sessTotal.value - sessTagged.value))

const failReason = (res) => res.reason?.message || t('platform.runtime.loadFailed')

const apply = (res, target, errTarget) => {
  if (res.status === 'fulfilled') {
    target.value = res.value
    errTarget.value = ''
  } else {
    errTarget.value = failReason(res)
  }
}

// One unreachable pool must not blank the other: the two are read in parallel and applied independently.
const refresh = async () => {
  if (loading.value) return
  loading.value = true
  try {
    const results = await Promise.allSettled([api.getRuntimeSandbox(), api.getRuntimeBrowser()])
    apply(results[0], sandbox, sandboxErr)
    apply(results[1], browser, browserErr)
    lastRefresh.value = Date.now()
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

// Unmounting is the point of the tab split: a hidden tab stops polling entirely (v-if in AdminRuntimeView).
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

.blk-head {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 10px 14px;
  border-bottom: 1px solid #f2f3f5;
}

.blk-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.blk-hint {
  font-size: 12px;
  color: #a8abb2;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Pushes the one header action (the config button of a single-instance pool) to the right edge. */
.blk-space {
  flex: 1;
}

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

.rt-ok {
  color: #67c23a;
}

/* One table = one grid; every column width is fixed except the first, so numbers line up across rows. */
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

.rt-row--sbx {
  grid-template-columns: 1fr 60px 56px 64px 64px 64px 64px 56px;
}

.rt-row--brw {
  grid-template-columns: 1fr 60px 64px 64px 56px 56px 110px 56px;
}

/* Code pool: language / [instance] / prewarm / resident / idle / in use / max parallel. */
.rt-row--pool {
  grid-template-columns: 80px 56px 56px 56px 56px 64px;
}

.rt-row--poolgw {
  grid-template-columns: 80px 1fr 56px 56px 56px 56px 64px;
}

/* A pool that is lent out to its ceiling is the one worth looking at: it answers "busy" to the next call. */
.rt-hot {
  color: #e6a23c;
  font-weight: 600;
}

.rt-sub-title {
  margin: 12px 0 6px;
  font-size: 12px;
  font-weight: 600;
  color: #909399;
}

.rt-ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Capability snapshot: chips rather than a table — these are single facts about the deployment, not rows. */
.rt-caps {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px dashed #f0f2f5;
}

.rt-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.rt-chip {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  padding: 3px 8px;
  font-size: 12px;
  color: #909399;
  background: #f7f8fa;
  border-radius: 10px;
}

.rt-chip b {
  font-weight: 500;
  color: #303133;
}

.rt-foot {
  display: flex;
  justify-content: flex-end;
}

.rt-link {
  padding: 0;
  font-size: 12px;
  color: #1890ff;
  background: none;
  border: 0;
  text-align: left;
  cursor: pointer;
}

.rt-link:hover {
  color: #0b6fd0;
}
</style>
