<template>
  <!-- Inline panel: it opens under the instance row it belongs to, so the load numbers stay on screen next to the
       policy that produced them (a dialog would cover exactly what you are comparing against). -->
  <div class="rt-panel">
    <template v-if="config">
      <p class="rt-panel-meta">{{ t('platform.runtime.configMeta', { time }) }}</p>

      <template v-if="pool === 'browser'">
        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.bcfgIsolation') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgMode') }}</span><b>{{ config.mode || dash }}</b>
            <span>{{ t('platform.runtime.engine') }}</span><b>{{ engine || dash }}</b>
            <span>{{ t('platform.runtime.bcfgHeadless') }}</span><b>{{ yesNo(config.headless_default) }}</b>
            <span>{{ t('platform.runtime.bcfgHeaded') }}</span><b>{{ yesNo(config.headed_available) }}</b>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.bcfgCapacity') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.capWorkers') }}</span><b>{{ num(config.workers) }}</b>
            <span>{{ t('platform.runtime.bcfgMaxPerTenant') }}</span><b>{{ num(config.max_per_tenant) }}</b>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.bcfgQueue') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.bcfgQueueTimeout') }}</span><b>{{ sec(config.queue_timeout) }}</b>
            <span>{{ t('platform.runtime.cfgIdleSec') }}</span><b>{{ sec(config.idle_sec) }}</b>
            <span>{{ t('platform.runtime.cfgJanitor') }}</span><b>{{ sec(config.janitor_sec) }}</b>
          </div>
        </div>
      </template>

      <template v-else>
        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.cfgIsolation') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgMode') }}</span><b>{{ config.mode || dash }}</b>
            <span>{{ t('platform.runtime.cfgNetExec') }}</span><b>{{ config.network?.exec || dash }}</b>
            <span>{{ t('platform.runtime.cfgNetCode') }}</span><b>{{ config.network?.code || dash }}</b>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.cfgLimits') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgMemory') }}</span><b>{{ mb(config.limits?.memory_mb) }}</b>
            <span>{{ t('platform.runtime.cfgCPU') }}</span><b>{{ num(config.limits?.cpu_count) }}</b>
            <span>{{ t('platform.runtime.cfgPids') }}</span><b>{{ num(config.limits?.max_pids) }}</b>
            <span>{{ t('platform.runtime.cfgFile') }}</span><b>{{ mb(config.limits?.max_file_mb) }}</b>
            <span>{{ t('platform.runtime.cfgTimeout') }}</span><b>{{ sec(config.limits?.timeout_sec) }}</b>
            <span>{{ t('platform.runtime.cfgOutput') }}</span><b>{{ asMB(config.limits?.max_output_bytes) }}</b>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.cfgCode') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgAcquire') }}</span><b>{{ sec(config.code?.acquire_timeout_sec) }}</b>
            <span>{{ t('platform.runtime.cfgMaxSec') }}</span><b>{{ sec(config.code?.max_sec) }}</b>
          </div>
          <div v-if="pools.length" class="rt-pool">
            <div class="rt-pool-row rt-pool-row--head">
              <span>{{ t('platform.runtime.colLang') }}</span>
              <span>{{ t('platform.runtime.colWarm') }}</span>
              <span>{{ t('platform.runtime.colResident') }}</span>
              <span>{{ t('platform.runtime.colMaxConc') }}</span>
              <span>{{ t('platform.runtime.cfgAcquire') }}</span>
            </div>
            <div v-for="p in pools" :key="p.lang" class="rt-pool-row">
              <span>{{ p.lang }}</span>
              <span>{{ p.initial }}</span>
              <span>{{ p.idle_max }}</span>
              <span>{{ p.max_concurrent }}</span>
              <span>{{ secDash(p.acquire_timeout_sec) }}</span>
            </div>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.cfgInteractive') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgIdleSec') }}</span><b>{{ sec(config.interactive?.idle_sec) }}</b>
            <span>{{ t('platform.runtime.cfgEphemeral') }}</span><b>{{ sec(config.interactive?.ephemeral_idle_sec) }}</b>
            <span>{{ t('platform.runtime.cfgJanitor') }}</span><b>{{ sec(config.interactive?.janitor_sec) }}</b>
          </div>
        </div>

        <div class="rt-panel-group">
          <div class="rt-panel-title">{{ t('platform.runtime.cfgLangs') }}</div>
          <div class="rt-panel-grid">
            <span>{{ t('platform.runtime.cfgLangsRun') }}</span><b>{{ (config.langs || []).join(' · ') || dash }}</b>
            <span>{{ t('platform.runtime.cfgLangsCode') }}</span><b>{{ (config.code_langs || []).join(' · ') || dash }}</b>
          </div>
        </div>
      </template>
    </template>
    <p v-else class="rt-panel-empty">{{ t(missingKey) }}</p>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  // 'sandbox' | 'browser': the two pools report different groups under the same entry.
  pool: { type: String, default: 'sandbox' },
  // The raw config section, or null when the peer did not report one (an older sandboxd / browserd).
  config: { type: Object, default: null },
  // Sandbox only: the code-pool bounds, which come from the load snapshot rather than the config section.
  pools: { type: Array, default: () => [] },
  // Browser only: engine + version, which are probe facts rather than configuration.
  engine: { type: String, default: '' },
  time: { type: String, default: '' }
})

const { t } = useI18n()

const dash = '—'

const missingKey = computed(() => (props.pool === 'browser'
  ? 'platform.runtime.browserConfigMissing'
  : 'platform.runtime.configMissing'))

// A cap of 0 means "no extra limit", which is not the same as "not reported" (an older peer): the first reads as
// "unlimited", the second as an empty cell.
const cfgValue = (raw, format) => {
  if (raw === undefined || raw === null || raw === '') return dash
  const n = Number(raw)
  if (!Number.isFinite(n)) return dash
  return n > 0 ? format(n) : t('platform.runtime.cfgUnlimited')
}

const num = (n) => cfgValue(n, (v) => String(v))
const mb = (n) => cfgValue(n, (v) => `${v} MB`)
const sec = (n) => cfgValue(n, (v) => `${v}s`)
const asMB = (n) => cfgValue(n, (v) => `${Math.round((v / 1048576) * 10) / 10} MB`)
// Pool bounds are counts, not caps: 0 means "none", so it stays a number.
const secDash = (n) => (Number(n) > 0 ? `${n}s` : dash)
// A boolean item: "not reported" must not look like "off".
const yesNo = (v) => (v === undefined || v === null ? dash : t(v ? 'platform.runtime.yes' : 'platform.runtime.no'))
</script>

<style scoped>
/* A strip that belongs to the row above it: the left accent is what says "this is not another row". */
.rt-panel {
  padding: 10px 12px 12px;
  background: #fafbfc;
  border-top: 1px solid #f0f2f5;
  border-bottom: 1px solid #f0f2f5;
  border-left: 2px solid #1890ff;
}

.rt-panel-meta {
  margin: 0 0 10px;
  font-size: 12px;
  color: #909399;
}

.rt-panel-empty {
  margin: 0;
  font-size: 13px;
  color: #a8abb2;
}

.rt-panel-group + .rt-panel-group {
  margin-top: 12px;
}

.rt-panel-title {
  margin-bottom: 6px;
  font-size: 12px;
  font-weight: 600;
  color: #303133;
}

/* Two label/value pairs per line: one per line would read as a wall at this length. */
.rt-panel-grid {
  display: grid;
  grid-template-columns: 96px 1fr 96px 1fr;
  gap: 6px 12px;
  font-size: 12px;
}

.rt-panel-grid > span {
  color: #909399;
}

.rt-panel-grid > b {
  font-weight: 500;
  color: #303133;
  word-break: break-all;
}

.rt-pool {
  margin-top: 8px;
  border: 1px solid #eef0f3;
  border-radius: 6px;
  overflow: hidden;
  background: #fff;
}

.rt-pool-row {
  display: grid;
  grid-template-columns: 80px 56px 72px 64px 72px;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  font-size: 12px;
  color: #303133;
}

.rt-pool-row + .rt-pool-row {
  border-top: 1px solid #f5f6f8;
}

.rt-pool-row--head {
  background: #fafafa;
  font-weight: 600;
  color: #909399;
}
</style>
