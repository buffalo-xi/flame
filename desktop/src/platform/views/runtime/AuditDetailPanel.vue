<template>
  <teleport to="body">
    <div v-if="visible" class="history-panel" :style="panelStyle">
      <div class="panel-resizer" @mousedown="startResize"></div>
      <div class="panel-header">
        <span class="panel-title">{{ title }}</span>
        <span class="close-icon" @click="$emit('close')">&#xd7;</span>
      </div>
      <div class="panel-body">
        <slot />
      </div>
    </div>
  </teleport>
</template>

<script setup>
/**
 * Right-hand detail panel for the platform Runtime audit tab.
 *
 * Same shell as the tenant HistoryDetailPanel / agent settings window: fixed, flush with the right edge,
 * resizable from the left edge, closes on ESC and on a click outside (Element Plus overlays excluded).
 */
import { ref, computed, watch, onUnmounted } from 'vue'
import { useEscClose } from '../../../composables/useEscClose'

const props = defineProps({
  visible: { type: Boolean, default: false },
  title: { type: String, default: '' },
  width: { type: Number, default: 400 },
  minWidth: { type: Number, default: 320 },
  maxWidth: { type: Number, default: 900 }
})

const emit = defineEmits(['close'])
useEscClose(() => props.visible, () => emit('close'))

const draggedWidth = ref(null)
const panelStyle = computed(() => {
  const w = Math.max(props.minWidth, Math.min(draggedWidth.value ?? props.width, props.maxWidth))
  return {
    top: '12px',
    right: '0px',
    width: w + 'px',
    height: 'calc(100vh - 24px)'
  }
})

const startResize = (e) => {
  const panelEl = e.currentTarget ? e.currentTarget.parentElement : null
  const startWidth = panelEl ? panelEl.getBoundingClientRect().width : (draggedWidth.value ?? props.width)
  const startX = e.clientX
  draggedWidth.value = Math.round(startWidth)
  const onMove = (ev) => {
    draggedWidth.value = Math.max(props.minWidth, Math.min(startWidth + (startX - ev.clientX), props.maxWidth))
  }
  const onUp = () => {
    document.removeEventListener('mousemove', onMove)
    document.removeEventListener('mouseup', onUp)
  }
  document.addEventListener('mousemove', onMove)
  document.addEventListener('mouseup', onUp)
}

const onOutsideClick = (e) => {
  const t = e.target
  if (!t || !t.closest) return
  if (t.closest('.el-popper') || t.closest('.el-overlay') || t.closest('.el-select-dropdown') || t.closest('.el-message-box')) return
  if (t.closest('.history-panel')) return
  emit('close')
}

watch(() => props.visible, (visible) => {
  if (visible) {
    draggedWidth.value = null
    document.addEventListener('mousedown', onOutsideClick)
  } else {
    document.removeEventListener('mousedown', onOutsideClick)
  }
}, { immediate: true })

onUnmounted(() => {
  document.removeEventListener('mousedown', onOutsideClick)
})
</script>

<style scoped>
.history-panel {
  position: fixed;
  z-index: 2000;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: #ffffff;
  border-radius: 6px 0 0 6px;
  box-shadow: -4px 0 20px rgba(0, 0, 0, 0.2);
}
.panel-resizer { position: absolute; left: 0; top: 0; bottom: 0; width: 6px; z-index: 10; cursor: col-resize; background: transparent; }
.panel-resizer:hover { background: #e0e0e0; }
.panel-header { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-shrink: 0; padding: 6px 16px; color: black; }
.panel-title { font-weight: 600; font-size: 14px; }
.close-icon { cursor: pointer; padding: 4px; border-radius: 4px; font-size: 18px; line-height: 1; }
.close-icon:hover { background: rgba(0, 0, 0, 0.1); }
.panel-body { flex: 1; min-height: 0; overflow-y: auto; padding: 16px; scrollbar-gutter: stable; scrollbar-width: thin; scrollbar-color: transparent transparent; }
.panel-body:hover { scrollbar-color: #c0c4cc transparent; }
.panel-body::-webkit-scrollbar { width: 8px; }
.panel-body::-webkit-scrollbar-thumb { background: transparent; border-radius: 4px; }
.panel-body:hover::-webkit-scrollbar-thumb { background: #c0c4cc; }
</style>
