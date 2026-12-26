<template>
  <div class="rt">
    <div class="rt-bar">
      <span class="rt-title">{{ t('running.trace.title') }}</span>
      <el-button size="small" :loading="loading" @click="load">{{ t('running.refresh') }}</el-button>
    </div>
    <div v-if="error" class="rt-error">{{ error }}</div>
    <div v-else-if="loading && !trace" class="rt-empty">{{ t('running.trace.loading') }}</div>
    <template v-else-if="trace">
      <div class="rt-summary">
        <span>{{ trace.run.kind === 'flow' ? t('running.trace.kindFlow') : t('running.trace.kindAgent') }}</span>
        <span class="rt-mono">{{ trace.run.name || trace.run.id }}</span>
        <el-tag size="small" :type="trace.run.status === 'ok' || trace.run.status === 'completed' ? 'success' : 'danger'" effect="plain">
          {{ trace.run.status || '—' }}
        </el-tag>
        <span v-if="trace.run.duration_ms != null">{{ trace.run.duration_ms }} ms</span>
        <span v-if="trace.run.total_tokens">{{ t('running.trace.tokens', { n: trace.run.total_tokens }) }}</span>
        <span v-if="trace.run.cost != null">${{ Number(trace.run.cost).toFixed(6) }}</span>
      </div>
      <div v-if="!trace.items || !trace.items.length" class="rt-empty">{{ t('running.trace.empty') }}</div>
      <div v-for="(it, i) in trace.items || []" :key="i" class="rt-item">
        <div class="rt-item-head">
          <el-tag size="small" :type="kindType(it.kind)" effect="plain">{{ kindLabel(it.kind) }}</el-tag>
          <span class="rt-name">{{ it.name || it.call_id || '—' }}</span>
          <el-tag size="small" :type="it.status === 'ok' || it.status === 'success' ? 'success' : 'danger'" effect="plain">
            {{ it.status || '—' }}
          </el-tag>
          <span class="rt-duration">{{ it.duration_ms != null ? it.duration_ms + ' ms' : '' }}</span>
          <span class="rt-time">{{ fmtTime(it.started_at) }}</span>
        </div>
        <div v-if="it.error_msg || it.error_code" class="rt-err">{{ it.error_code ? it.error_code + ': ' : '' }}{{ it.error_msg }}</div>
        <el-collapse v-if="it.input || it.output || it.meta" class="rt-collapse">
          <el-collapse-item v-if="it.input" :title="t('running.trace.input')">
            <pre class="rt-pre">{{ it.input }}</pre>
            <div v-if="it.input_truncated" class="rt-hint">{{ t('running.trace.truncated') }}</div>
          </el-collapse-item>
          <el-collapse-item v-if="it.output" :title="t('running.trace.output')">
            <pre class="rt-pre">{{ it.output }}</pre>
            <div v-if="it.output_truncated" class="rt-hint">{{ t('running.trace.truncated') }}</div>
          </el-collapse-item>
          <el-collapse-item v-if="metaText(it.meta)" :title="t('running.trace.meta')">
            <pre class="rt-pre">{{ metaText(it.meta) }}</pre>
          </el-collapse-item>
        </el-collapse>
      </div>
    </template>
    <div v-else-if="runId" class="rt-empty">{{ t('running.trace.loading') }}</div>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import apiConfig, { api } from '../config/api.js'

const props = defineProps({
  runId: { type: String, default: '' }
})

const { t } = useI18n()
const loading = ref(false)
const error = ref('')
const trace = ref(null)

const kindLabel = (kind) => t(`running.trace.kinds.${kind || 'node'}`)
const kindType = (kind) => (kind === 'llm' ? 'warning' : kind === 'tool' ? 'primary' : 'info')

const fmtTime = (ts) => {
  if (!ts) return ''
  const d = new Date(ts)
  if (Number.isNaN(d.getTime())) return ts
  return d.toLocaleTimeString()
}

const metaText = (meta) => {
  if (!meta) return ''
  try {
    const v = typeof meta === 'string' ? JSON.parse(meta) : meta
    return v && Object.keys(v).length ? JSON.stringify(v, null, 2) : ''
  } catch {
    return ''
  }
}

const load = async () => {
  const id = (props.runId || '').trim()
  trace.value = null
  error.value = ''
  if (!id) return
  loading.value = true
  try {
    const res = await api.request(apiConfig.admin.runningTrace(id))
    trace.value = res?.data || res || null
  } catch (e) {
    error.value = e?.message || t('running.trace.loadFailed')
  } finally {
    loading.value = false
  }
}

watch(() => props.runId, (id) => { if (id) load() }, { immediate: true })
defineExpose({ load })
</script>

<style scoped>
.rt { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; padding-top: 12px; border-top: 1px solid #ebeef5; }
.rt-bar { display: flex; justify-content: space-between; align-items: center; }
.rt-title { font-weight: 600; font-size: 13px; }
.rt-summary { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; font-size: 12px; color: #606266; }
.rt-item { border: 1px solid #ebeef5; border-radius: 4px; padding: 8px; }
.rt-item-head { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; font-size: 12px; }
.rt-name { font-weight: 600; }
.rt-duration, .rt-time { color: #909399; }
.rt-mono { font-family: monospace; }
.rt-err { color: #f56c6c; font-size: 12px; margin-top: 4px; }
.rt-collapse { margin-top: 6px; }
.rt-pre { margin: 0; white-space: pre-wrap; word-break: break-all; font-size: 12px; max-height: 220px; overflow: auto; background: #f5f7fa; padding: 6px; border-radius: 3px; }
.rt-hint, .rt-empty { font-size: 12px; color: #909399; }
.rt-error { color: #f56c6c; font-size: 12px; }
</style>
