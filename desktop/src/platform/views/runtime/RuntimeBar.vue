<template>
  <!-- Shared refresh controls for one runtime tab: the timestamp is local to that tab's data, so a tab that has never
       loaded says nothing rather than showing the other tab's time. -->
  <div class="rt-bar">
    <span v-if="lastRefresh" class="rt-time">{{ t('platform.runtime.lastRefresh', { time: timeText }) }}</span>
    <span class="rt-spacer"></span>
    <el-button size="small" :icon="Refresh" :loading="loading" @click="emit('refresh')">
      {{ t('common.refresh') }}
    </el-button>
    <el-switch
      :model-value="auto"
      size="small"
      :active-text="t('platform.runtime.autoRefresh')"
      @update:model-value="(v) => emit('update:auto', v)"
    />
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Refresh } from '@element-plus/icons-vue'

const props = defineProps({
  loading: { type: Boolean, default: false },
  lastRefresh: { type: Number, default: 0 },
  auto: { type: Boolean, default: true }
})
const emit = defineEmits(['refresh', 'update:auto'])

const { t } = useI18n()

const timeText = computed(() =>
  props.lastRefresh ? new Date(props.lastRefresh).toLocaleTimeString() : '')
</script>

<style scoped>
.rt-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.rt-spacer {
  flex: 1;
}

.rt-time {
  font-size: 12px;
  color: #909399;
}
</style>
