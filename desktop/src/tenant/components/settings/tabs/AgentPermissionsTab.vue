<template>
  <div class="module-section">
    <div class="module-head">
      <h3>{{ t('settings.tabs.agentPermissions.title') }}</h3>
      <div class="head-actions">
        <el-button size="small" :icon="Refresh" :loading="loading" @click="load">
          {{ t('settings.agentPermissions.refresh') }}
        </el-button>
      </div>
    </div>

    <!-- Which write actions the tenant delegates to the super agent - not a tool list: per-tool
         authorization would be a second ACL fighting agent_tool_grants. One row per blast radius, all on
         by default, effective on the next call (the backend reads the switches per call). -->
    <el-alert
      class="perm-tip"
      type="info"
      :closable="false"
      show-icon
      :title="t('settings.agentPermissions.scopeTip')"
    />

    <div v-loading="loading" class="perm-list">
      <div v-for="s in switches" :key="s.key" class="perm-row">
        <div class="perm-copy">
          <div class="perm-title">{{ t('settings.agentPermissions.' + s.key + '.title') }}</div>
          <div class="perm-hint">{{ t('settings.agentPermissions.' + s.key + '.hint') }}</div>
        </div>
        <el-switch
          v-model="s.value"
          :loading="s.saving"
          :disabled="s.saving"
          @change="(v) => save(s, v)"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import adminApi from '../../../config/admin.js'
import { api } from '../../../config/api.js'

const props = defineProps({
  // Settings.vue renders every tab with v-show and passes active: no request until this tab is visited
  active: { type: Boolean, default: true }
})

const { t } = useI18n()
const loading = ref(false)

// Keys map one-to-one onto platform.tenant_settings.settings; the backend applies its default when a key is absent
const KEYS = [
  'agents_write_global_vars', 'agents_write_versions', 'agents_publish_versions',
  'agents_write_endpoints', 'agents_expose_endpoints', 'agents_manage_connections'
]
// All six write switches default on.
const switches = ref(KEYS.map((key) => ({ key, value: true, saving: false })))

const load = async () => {
  loading.value = true
  try {
    const data = await api.request(adminApi.tenantSettings.get)
    const saved = data.data || {}
    for (const s of switches.value) {
      if (typeof saved[s.key] === 'boolean') s.value = saved[s.key]
    }
  } catch (e) {
    ElMessage.error(t('settings.agentPermissions.loadFailed', { msg: e.message }))
  } finally {
    loading.value = false
  }
}

// A failed save flips the switch back: what is shown must be the backend's truth, not the user's click
const save = async (s, value) => {
  s.saving = true
  try {
    await api.request(adminApi.tenantSettings.update, {
      method: 'PUT',
      body: { [s.key]: value }
    })
    ElMessage.success(t('settings.agentPermissions.saved'))
  } catch (e) {
    s.value = !value
    ElMessage.error(t('settings.agentPermissions.saveFailed', { msg: e.message }))
  } finally {
    s.saving = false
  }
}

onMounted(() => {
  if (props.active) load()
})

// Every activation re-reads: the switches are cheap to read and someone may have changed them in
// another window, so the shown state must come from the backend rather than from the first mount.
watch(() => props.active, (on) => {
  if (on) load()
})
</script>

<style scoped>
/* The same card shell every settings tab carries in its own scoped block (users / bindings / global
   variables have a copy each): white rounded card, head split to both ends so the actions sit on the
   title's right, button spacing via gap. It cannot live in Settings.vue - scoped styles never reach a
   child component. */
.module-section {
  background: #fff;
  border: 1px solid #e0e0e0;
  border-radius: 12px;
  padding: 20px 24px 24px;
}

.module-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 18px;
}

.module-head h3 {
  font-size: 16px;
  font-weight: 500;
  color: #202124;
  margin: 0;
}

.head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.head-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.perm-tip {
  margin-bottom: 12px;
}
.perm-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.perm-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 12px 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
}
.perm-copy {
  min-width: 0;
}
.perm-title {
  font-size: 13px;
  font-weight: 600;
}
.perm-hint {
  margin-top: 3px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}
</style>
