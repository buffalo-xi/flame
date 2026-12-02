<template>
  <!-- Inline panel under the browser row: "the pool is full" is answered by the row, "whose" is answered here. -->
  <div class="rt-panel">
    <p class="rt-panel-meta">{{ t('platform.runtime.sessMeta', { n: total, time }) }}</p>

    <div v-if="rows.length" class="rt-sess-list">
      <div v-for="r in rows" :key="r.tenant" class="rt-sess-row">
        <span class="rt-sess-tenant" :title="r.tenant">{{ r.tenant }}</span>
        <b>{{ r.count }}</b>
      </div>
    </div>
    <p v-else class="rt-panel-empty">{{ t('platform.runtime.sessEmpty') }}</p>

    <!-- A session without a tenant is legitimate; it must not be folded into a fake row. -->
    <p v-if="untagged" class="rt-sess-note">{{ t('platform.runtime.sessUntagged', { n: untagged }) }}</p>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'

defineProps({
  // [{ tenant, count }], already sorted (the caller sorts so both places agree on the order).
  rows: { type: Array, default: () => [] },
  total: { type: Number, default: 0 },
  // Sessions the gateway could not attribute to a tenant (Sessions - Σ rows).
  untagged: { type: Number, default: 0 },
  time: { type: String, default: '' }
})

const { t } = useI18n()
</script>

<style scoped>
.rt-panel {
  padding: 10px 12px 12px;
  background: #fafbfc;
  border-top: 1px solid #f0f2f5;
  border-bottom: 1px solid #f0f2f5;
  border-left: 2px solid #1890ff;
}

.rt-panel-meta {
  margin: 0 0 8px;
  font-size: 12px;
  color: #909399;
}

.rt-panel-empty {
  margin: 0;
  font-size: 13px;
  color: #a8abb2;
}

.rt-sess-row {
  display: grid;
  grid-template-columns: 1fr 56px;
  align-items: center;
  gap: 8px;
  padding: 5px 0;
  font-size: 12px;
  color: #303133;
}

.rt-sess-row + .rt-sess-row {
  border-top: 1px solid #f0f2f5;
}

.rt-sess-tenant {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rt-sess-row b {
  font-weight: 600;
  text-align: right;
}

/* A tenant list can get long on a shared pool: cap it, and reveal the scrollbar on hover like every other box. */
.rt-sess-list {
  max-height: 240px;
  overflow: auto;
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.rt-sess-list:hover {
  scrollbar-color: rgba(144, 147, 153, 0.4) transparent;
}

.rt-sess-list::-webkit-scrollbar {
  width: 6px;
}

.rt-sess-list::-webkit-scrollbar-track {
  background: transparent;
}

.rt-sess-list::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 3px;
}

.rt-sess-list:hover::-webkit-scrollbar-thumb {
  background: rgba(144, 147, 153, 0.4);
}

.rt-sess-note {
  margin: 8px 0 0;
  font-size: 12px;
  color: #a8abb2;
}
</style>
