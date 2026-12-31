<template>
  <div class="section">
    <div class="rt-nav">
      <span class="rt-title">{{ t('platform.runtime.title') }}</span>
      <div class="rt-tabs">
        <el-button
          v-for="tab in tabs"
          :key="tab.key"
          class="rt-tab"
          :class="{ active: active === tab.key }"
          @click="active = tab.key"
        >
          <el-icon><component :is="tab.icon" /></el-icon>
          <span>{{ tab.label }}</span>
        </el-button>
      </div>
      <span class="rt-spacer"></span>
      <HelpButton topic="page-platform-runtime" />
    </div>

    <!-- v-if, not v-show: the tab that is not on screen must stop polling. "Pools" costs two HTTP scrapes, "running"
         costs one Redis read per tenant — letting both run behind a hidden tab was the whole reason to split them. -->
    <div class="rt-body">
      <PoolsTab v-if="active === 'pools'" @go-runs="active = 'runs'" />
      <RunsTab v-else-if="active === 'runs'" />
      <LlmUsageTab v-else-if="active === 'llmUsage'" />
      <AuditTab v-else-if="active === 'audit'" />
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Monitor, VideoPlay, DataLine, Document } from '@element-plus/icons-vue'
import HelpButton from '../../help/HelpButton.vue'
import PoolsTab from './runtime/PoolsTab.vue'
import RunsTab from './runtime/RunsTab.vue'
import LlmUsageTab from './runtime/LlmUsageTab.vue'
import AuditTab from './runtime/AuditTab.vue'

const { t } = useI18n()

// Pools first: the page exists to answer "is the capacity healthy", and "who is running" is the drill-down from it.
const active = ref('pools')

const tabs = computed(() => [
  { key: 'pools', label: t('platform.runtime.tabPools'), icon: Monitor },
  { key: 'runs', label: t('platform.runtime.runsTitle'), icon: VideoPlay },
  { key: 'llmUsage', label: t('platform.runtime.tabLlmUsage'), icon: DataLine },
  { key: 'audit', label: t('platform.runtime.tabAudit'), icon: Document }
])
</script>

<style scoped>
.section {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 0;
  background: #f0f2f5;
  border-radius: 12px;
  box-sizing: border-box;
  overflow: hidden;
}

/* Page header: the title and the tabs stay put while a tab's cards scroll under them. */
.rt-nav {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 8px 16px;
  padding: 8px 12px;
  background: #fff;
  border-bottom: 1px solid #ebeef5;
}

.rt-title {
  font-size: 15px;
  font-weight: 600;
  color: #202124;
}

.rt-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
}

.rt-tabs :deep(.el-button + .el-button) {
  margin-left: 0;
}

.rt-tabs :deep(.el-button) {
  border-radius: 10px;
  padding: 6px 16px;
  font-size: 14px;
  background: none;
  border: 2px solid white;
  color: #666;
  transition: all 0.3s ease;
}

.rt-tabs :deep(.el-button:hover) {
  background-color: #e6e6e6;
  color: #333;
  border: 2px solid white;
}

.rt-tabs :deep(.el-button.active) {
  background-color: #e0e0e0;
  color: #333;
  border: 2px solid white;
}

.rt-tabs :deep(.el-button .el-icon) {
  margin-right: 6px;
  font-size: 16px;
}

.rt-spacer {
  flex: 1;
}

.rt-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
  box-sizing: border-box;
  /* Same recipe as the system settings page (.sys-body): a fixed thin track whose thumb is transparent until the
     pointer is over this box. The standard properties are the ones Chromium actually repaints on hover; the
     ::-webkit-* rules keep the identical 6px look everywhere else. */
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.rt-body::-webkit-scrollbar {
  width: 6px;
  height: 6px;
}

.rt-body::-webkit-scrollbar-track {
  background: transparent;
}

.rt-body::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 3px;
}

.rt-body:hover {
  scrollbar-color: rgba(144, 147, 153, 0.4) transparent;
}

.rt-body:hover::-webkit-scrollbar-thumb {
  background: rgba(144, 147, 153, 0.4);
}
</style>
