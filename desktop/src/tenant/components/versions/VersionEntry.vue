<template>
  <span ref="rootRef" class="version-entry">
    <!-- 私有技能没有独立版本号：写明归属，不给入口（后端对私有技能也确实没有版本表行） -->
    <span v-if="privateHint" class="version-static" :title="privateTip">{{ $t('version.badge') }}</span>

    <el-tooltip v-else :content="badgeTip" placement="bottom">
      <el-button size="small" class="version-badge" :class="badgeClass" :disabled="!target"
                 @click="open">
        {{ badgeText }}
      </el-button>
    </el-tooltip>

    <!-- The version window is the same window as the settings panel, not an el-drawer: a panel anchored to the editor
         container - same top, same height, hugging its right edge - so the two never read as different kinds of window. -->
    <teleport to="body">
      <div v-if="visible" class="version-panel" :style="panelStyle">
        <div class="panel-header">
          <span class="panel-title">{{ panelTitle }}</span>
          <span class="close-icon" @click="close">&#xd7;</span>
        </div>
        <div class="panel-body">
          <!-- 三态与工作流编辑器同一套口径：未发布 / 已发布但有改动 / 与线上一致 -->
          <div class="version-status">{{ statusLine }}</div>

          <div class="version-release">
            <!-- The two actions sit on one line, vertically centred: el-button is inline-flex, so the wrapper is what
                 keeps them on a shared middle axis whatever their heights or padding turn out to be. -->
            <div class="version-release-actions">
              <el-button size="small" type="primary" :loading="releasing" :disabled="!canRelease"
                         @click="release">
                {{ $t('version.releaseCurrent') }}
              </el-button>
              <!-- Unrelease clears is_current only; the backend refuses to delete an entity that still has a release -->
              <el-button v-if="currentVersion" size="small" :loading="unreleasing"
                         :disabled="!canRelease" @click="unrelease">
                {{ $t('version.unrelease') }}
              </el-button>
            </div>
            <div v-if="!canRelease" class="version-hint">
              {{ $t('version.readonlyNotice') }}
            </div>
            <div class="version-hint">
              {{ $t('version.pointerNotice') }}
            </div>
          </div>

          <el-empty v-if="!loading && !versions.length" :description="$t('version.empty')" />
          <div v-else v-loading="loading" class="version-list">
            <div v-for="v in versions" :key="v.version" class="version-item">
              <div class="version-item-head">
                <span class="version-no">v{{ v.version }}</span>
                <el-tag v-if="v.is_current" size="small" type="success">{{ $t('version.currentTag') }}</el-tag>
                <span class="version-time">{{ formatTime(v.created_at) }}</span>
              </div>
              <div v-if="v.note" class="version-note">{{ v.note }}</div>
              <div class="version-item-meta">
                <span v-if="v.files_count !== undefined">{{ $t('version.filesCount', { n: v.files_count }) }}</span>
                <span v-if="v.private_skills !== undefined">{{ $t('version.privateSkills', { n: v.private_skills }) }}</span>
                <span v-if="v.created_by_name">{{ v.created_by_name }}</span>
              </div>
              <div class="version-item-actions">
                <!-- Read-only preview: the only way to see what a version froze without loading it into the draft -->
                <el-button size="small" text type="primary" @click="openPreview(v)">{{ $t('version.view') }}</el-button>
                <!-- 切到线上 = 只改 is_current：草稿不动，适合「刚发布就发现不对」 -->
                <el-button size="small" type="primary" plain
                           :disabled="!canRelease || v.is_current" @click="rollback(v)">{{ $t('version.rollback') }}</el-button>
                <!-- 载入 = 该版本写回草稿（线上不动）；要改线上还得再发布一次 -->
                <el-button size="small" :disabled="!canRelease" @click="apply(v)">{{ $t('version.apply') }}</el-button>
                <!-- 删除只清历史：当前版本是正式调用的定义来源，唯一版本删了就没有历史可回退 —— 两种情况都不给点，
                     接口侧同样会拦（取消发布之后「唯一版本」才第一次可点，所以不能只按 is_current 判断） -->
                <el-button size="small" text type="danger"
                           :disabled="!canRelease || v.is_current || versions.length <= 1"
                           :title="versions.length <= 1 && !v.is_current ? $t('version.lastOne') : ''"
                           @click="remove(v)">{{ $t('version.delete') }}</el-button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </teleport>

    <!-- Read-only preview of one frozen version. It never mounts the draft editor: the only calls it makes are the two
         read endpoints with ?version=N, which the write handlers do not accept at all.
         Same window language as the definition editor: one title plus one line of explanation, then a fixed-height stage
         holding two white cards, so the tree and the file each scroll on their own instead of stretching the dialog. -->
    <el-dialog v-model="previewVisible" width="min(1040px, 92vw)" top="6vh"
               append-to-body class="version-preview-dialog">
      <template #header>
        <div class="preview-head">
          <span class="preview-title">{{ $t('version.viewTitle', { v: previewVersion }) }}</span>
          <span class="preview-sub">{{ $t('version.viewIntro') }}</span>
        </div>
      </template>
      <VersionFiles :kind="kind" :target="target" :version="previewVersion" />
    </el-dialog>
  </span>
</template>

<script setup>
import { ref, computed, nextTick, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox, useZIndex } from 'element-plus'
import adminApi from '../../config/admin.js'
// 本文件里的 `api` 是「按实体类型选端点组」的 computed，请求层因此另起别名
import { api as http } from '../../config/api.js'
import { useEscClose } from '../../../composables/useEscClose.js'
import VersionFiles from './VersionFiles.vue'

// kind 决定用哪一组端点（三组接口形状一致，只有 key 是 id 还是 name 的差别）
const props = defineProps({
  kind: { type: String, required: true }, // agent | skill | tool
  target: { type: String, default: '' }, // agent/skill = id，tool = name
  currentVersion: { type: Number, default: 0 },
  dirty: { type: Boolean, default: false },
  canRelease: { type: Boolean, default: true },
  privateHint: { type: Boolean, default: false },
  // 留空用默认标题（默认值不能写死文案：它不随语言变）
  title: { type: String, default: '' },
  // The editor container. With it the panel gets the same top / height as the settings panel of this entity type (both
  // anchor to the same element); without it - not every host has one - it falls back to the full window height.
  anchorEl: { type: Object, default: null }
})
// applied = 草稿被整份替换（父级要重挂载文件树）；changed = 只是线上指针变了（父级刷徽标即可）
const emit = defineEmits(['applied', 'changed'])

const { t } = useI18n()
const panelTitle = computed(() => props.title || t('version.defaultTitle'))
// Same width as the settings window of the same entity type: the skill panel defaults to 360px, the agent panel to 420px.
const panelWidth = computed(() => (props.kind === 'skill' ? 360 : 420))

const api = computed(() => {
  if (props.kind === 'tool') return adminApi.customTools
  if (props.kind === 'skill') return adminApi.skills
  return adminApi.agents
})


const visible = ref(false)
// The badge (the whole entry, since the teleported panel is not a DOM child of it)
const rootRef = ref(null)
// Panel geometry and layer. The rect is mirrored from the editor container (null = no anchor, so the panel takes the full
// window height instead of guessing an offset); the z-index comes from the Element Plus counter rather than a fixed 3200,
// because every confirmation here (release / rollback / apply / delete) is an ElMessageBox that takes its layer from that
// same counter - a fixed value would put the panel on top of its own dialogs, which is what el-drawer used to avoid for us.
const { nextZIndex } = useZIndex()
const panelZIndex = ref(0)
const panelRect = ref(null)
const panelStyle = computed(() => {
  const width = panelWidth.value + 'px'
  const zIndex = panelZIndex.value
  const r = panelRect.value
  if (!r) return { top: '0px', left: '', right: '0px', width, height: '100vh', zIndex }
  return { top: r.top + 'px', left: r.left + 'px', right: '', width, height: r.height + 'px', zIndex }
})
// The panel is teleported to body and position:fixed, so the editor container's overflow can never clip it; it reads the
// container's rect instead - the same anchor the settings panel of this entity type uses.
const updatePanelRect = () => {
  const el = props.anchorEl
  if (!el) {
    panelRect.value = null
    return
  }
  const r = el.getBoundingClientRect()
  // Hug the container's right edge, but clamp to the window edge when the panel is wider than the container: being out of
  // the container's clipping box, a negative left is the one thing that would put part of the panel off screen.
  panelRect.value = { top: r.top, left: Math.max(0, r.right - panelWidth.value), height: r.height }
}
const close = () => {
  visible.value = false
}
useEscClose(visible, close)

// Pressing outside puts the panel away: it is a "look and leave" float, not a modal, so it must not need the x to go.
// mousedown rather than click - it fires on press, and the click itself still lands on whatever was pressed.
// Excluded: the panel, the badge that opens it (that one toggles, see open()), and everything Element Plus teleports to
// body (confirmations, toasts, the read-only preview) - pressing a confirmation must not also drop the panel under it.
const onOutsideMouseDown = (e) => {
  const target = e.target
  if (!(target instanceof Element)) return
  if (target.closest('.version-panel')) return
  if (rootRef.value && rootRef.value.contains(target)) return
  if (target.closest('.el-overlay, .el-message-box, .el-message, .el-popper')) return
  close()
}

watch(visible, (now) => {
  if (now) {
    nextTick(updatePanelRect) // the layout can still settle between the click and the mount
    window.addEventListener('resize', updatePanelRect)
    document.addEventListener('mousedown', onOutsideMouseDown)
  } else {
    window.removeEventListener('resize', updatePanelRect)
    document.removeEventListener('mousedown', onOutsideMouseDown)
  }
})
// A host can hand over the container after the badge mounts (the editor form is created after the toolbar holding it)
watch(() => props.anchorEl, () => {
  if (visible.value) updatePanelRect()
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', updatePanelRect)
  document.removeEventListener('mousedown', onOutsideMouseDown)
})

const loading = ref(false)
const releasing = ref(false)
const unreleasing = ref(false)
const versions = ref([])
// Preview state lives here rather than in VersionFiles so the dialog keeps its identity while the tree reloads.
const previewVisible = ref(false)
const previewVersion = ref(0)

const privateTip = computed(() => t('version.privateTip'))

const badgeText = computed(() => {
  if (!props.currentVersion) return t('version.labelUnreleased')
  return props.dirty
    ? t('version.labelDirty', { v: props.currentVersion })
    : `v${props.currentVersion}`
})
const badgeClass = computed(() => ({
  'is-unreleased': !props.currentVersion,
  'is-dirty': !!props.currentVersion && props.dirty
}))
const badgeTip = computed(() => {
  if (!props.currentVersion) return t('version.badgeTipUnreleased')
  if (props.dirty) return t('version.badgeTipDirty', { v: props.currentVersion })
  return t('version.badgeTipClean', { v: props.currentVersion })
})
const statusLine = computed(() => {
  if (!props.currentVersion) return t('version.statusUnreleased')
  if (props.dirty) return t('version.statusDirty', { v: props.currentVersion })
  return t('version.statusClean', { v: props.currentVersion })
})

const formatTime = (ts) => {
  if (!ts) return ''
  return String(ts).replace('T', ' ').slice(0, 19)
}

const open = async () => {
  if (!props.target) return
  // Pressing the badge again takes the panel away; the outside-press handler skips the badge, so the toggle lives here
  if (visible.value) {
    close()
    return
  }
  updatePanelRect() // before the mount: the panel renders in place instead of jumping in from the top-left corner
  panelZIndex.value = nextZIndex() // above what is on screen now, below whatever opens next (its own dialogs)
  visible.value = true
  await load()
}

const load = async () => {
  loading.value = true
  try {
    const body = await http.request(api.value.versions(props.target))
    versions.value = body.data?.versions || []
  } catch (e) {
    ElMessage.error(e.message || t('version.loadFailed'))
  } finally {
    loading.value = false
  }
}

const release = async () => {
  let note = ''
  try {
    const r = await ElMessageBox.prompt(t('version.releasePrompt'), t('version.releaseTitle'), {
      confirmButtonText: t('version.release'),
      cancelButtonText: t('common.cancel'),
      inputPlaceholder: t('version.releasePlaceholder')
    })
    note = r.value || ''
  } catch {
    return // 取消
  }
  releasing.value = true
  try {
    const body = await http.request(api.value.versions(props.target), {
      method: 'POST',
      body: { note }
    })
    // Release responses differ by kind: agent / skill / tool wrap the frozen row as {version:{version:n}},
    // while rollback / unrelease / delete send the plain number. Read the number, so the toast stays
    // "Released v3" instead of interpolating the whole row (the flow panel reads it the same way).
    const released = body.data?.version
    const releasedNo = released && typeof released === 'object' ? released.version : released
    ElMessage.success(t('version.released', { v: releasedNo ?? '' }))
    // Releasing leaves the draft alone: the parent only has to re-read the version state, not remount the file tree.
    emit('changed')
    await load()
  } catch (e) {
    ElMessage.error(e.message || t('version.releaseFailed'))
  } finally {
    releasing.value = false
  }
}

// Unrelease clears is_current only: the entity stays alive (the draft can still be edited and released again),
// while official calls immediately report "unreleased". A released version blocks deleting the entity, so this is
// the prerequisite for a delete - a delete must not double as a service stop.
const unrelease = async () => {
  if (!props.currentVersion) return
  try {
    await ElMessageBox.confirm(
      t('version.unreleaseConfirm', { v: props.currentVersion }),
      t('version.unreleaseTitle', { v: props.currentVersion }),
      {
        type: 'warning',
        confirmButtonText: t('version.unrelease'),
        cancelButtonText: t('common.cancel')
      }
    )
  } catch {
    return
  }
  unreleasing.value = true
  try {
    const body = await http.request(api.value.unrelease(props.target), { method: 'POST' })
    ElMessage.success(t('version.unreleased', { v: body.data?.version ?? props.currentVersion }))
    // Neither the version row nor the draft moved: the parent only has to re-read the version state (badge -> unreleased)
    emit('changed')
    await load()
  } catch (e) {
    ElMessage.error(e.message || t('version.unreleaseFailed'))
  } finally {
    unreleasing.value = false
  }
}

// Preview is a pure read: it must stay usable on a deprecated entity and on any historical version, including one that
// cannot be loaded (the last version is refused by delete, not by reading).
const openPreview = (v) => {
  previewVersion.value = v.version
  previewVisible.value = true
}

// 切到线上：只翻 is_current，不新增版本、不动草稿 —— 这是「回退」的正确形态。
// 少了它，回退只能「载入草稿 → 再发布」：既覆盖正在改的草稿，又凭空多一个版本号。
const rollback = async (v) => {
  try {
    await ElMessageBox.confirm(
      t('version.rollbackConfirm', { v: v.version }),
      t('version.rollbackTitle'),
      {
        type: 'warning',
        confirmButtonText: t('version.confirmSwitch'),
        cancelButtonText: t('common.cancel')
      }
    )
  } catch {
    return
  }
  try {
    await http.request(api.value.rollbackVersion(props.target, v.version), { method: 'POST' })
    ElMessage.success(t('version.rolledBack', { v: v.version }))
    // 草稿没动：父级只需重读版本状态（当前版本号变了，「有改动」可能跟着变）
    emit('changed')
    await load()
  } catch (e) {
    ElMessage.error(e.message || t('version.rollbackFailed'))
  }
}

const apply = async (v) => {
  try {
    await ElMessageBox.confirm(
      t('version.applyConfirm', { v: v.version }),
      t('version.applyTitle'),
      {
        type: 'warning',
        confirmButtonText: t('version.confirmApply'),
        cancelButtonText: t('common.cancel')
      }
    )
  } catch {
    return
  }
  try {
    await http.request(api.value.applyVersion(props.target, v.version), { method: 'POST' })
    ElMessage.success(t('version.applied', { v: v.version }))
    // 草稿内容变了：父级要重读实体（文件树 / 正文），否则界面还停在旧内容上
    emit('applied')
    await load()
  } catch (e) {
    ElMessage.error(e.message || t('version.applyFailed'))
  }
}

const remove = async (v) => {
  try {
    await ElMessageBox.confirm(
      t('version.deleteConfirm', { v: v.version }),
      t('version.deleteTitle'),
      {
        type: 'warning',
        confirmButtonText: t('version.confirmDelete'),
        cancelButtonText: t('common.cancel')
      }
    )
  } catch {
    return
  }
  try {
    await http.request(api.value.deleteVersion(props.target, v.version), { method: 'DELETE' })
    ElMessage.success(t('version.deleted', { v: v.version }))
    await load()
  } catch (e) {
    ElMessage.error(e.message || t('version.deleteFailed'))
  }
}
</script>

<style scoped>
.version-entry {
  display: inline-flex;
  align-items: center;
}

.version-badge {
  font-size: 12px;
  padding: 0 8px;
  height: 22px;
  border-radius: 11px;
}

/* 未发布：暖色描边提醒「线上还跑不了」 */
.version-badge.is-unreleased {
  color: #b88230;
  border-color: #e6c07b;
  background: #fdf6ec;
}

/* 已发布但有未发布的改动：与「未发布」区分 —— 那是有版本只是落后 */
.version-badge.is-dirty {
  color: #b88230;
  border-color: #f0d3a3;
  background: #fdfaf3;
}

.version-static {
  font-size: 12px;
  color: #909399;
  cursor: default;
}

.version-status {
  font-size: 12px;
  color: #606266;
  background: #f5f7fa;
  border-radius: 4px;
  padding: 8px 10px;
  line-height: 1.5;
}

.version-release {
  margin: 12px 0;
}

/* One line, vertically centred: the two actions read left to right, and a column doubled the block's height for nothing */
.version-release-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.version-hint {
  margin-top: 6px;
  font-size: 12px;
  color: #909399;
}

.version-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 60px;
}

.version-item {
  border: 1px solid #ebeef5;
  border-radius: 6px;
  padding: 10px 12px;
}

.version-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.version-no {
  font-weight: 600;
  font-size: 13px;
}

.version-time {
  margin-left: auto;
  font-size: 12px;
  color: #909399;
}

.version-note {
  margin-top: 6px;
  font-size: 12px;
  color: #606266;
  white-space: pre-wrap;
}

.version-item-meta {
  margin-top: 6px;
  display: flex;
  gap: 10px;
  font-size: 12px;
  color: #909399;
}

.version-item-actions {
  margin-top: 8px;
  display: flex;
  gap: 8px;
}

/* The version panel is the same window as the settings panel (AgentSettingsPanel / SkillSettingsPanel): one white card
   with the left corners rounded, the same shadow, a 14px header and 16px body padding. Teleported to body + fixed, so the
   editor container's overflow cannot clip it; geometry and layer both come from panelStyle. */
.version-panel {
  position: fixed;
  background: #ffffff;
  border-radius: 6px 0 0 6px;
  box-shadow: -4px 0 20px rgba(0, 0, 0, 0.2);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.version-panel .panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 16px;
  color: #000;
}

.version-panel .panel-title {
  font-size: 14px;
  font-weight: 600;
}

.version-panel .close-icon {
  cursor: pointer;
  padding: 4px;
  border-radius: 4px;
  font-size: 18px;
  line-height: 1;
}

.version-panel .close-icon:hover {
  background: rgba(0, 0, 0, 0.1);
}

.version-panel .panel-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px;
  /* Same scrollbar treatment as the settings panel: reserve the gutter so the content cannot jump sideways. */
  scrollbar-gutter: stable;
  scrollbar-width: thin;
}

/* ===== Read-only preview window =====
   Same frame as the definition editor: a 14px title, one line of explanation, then a #f5f7fa stage holding two white
   cards. The stage has a fixed height, so a long file scrolls inside its card instead of growing the window.
   el-dialog is teleported to body and its internals carry no scope id of this component, hence :global. */
:global(.version-preview-dialog) {
  border-radius: 8px;
  overflow: hidden;
}

:global(.version-preview-dialog .el-dialog__header) {
  margin: 0;
  padding: 10px 16px;
  border-bottom: 1px solid #ebeef5;
}

:global(.version-preview-dialog .el-dialog__body) {
  height: 70vh;
  padding: 12px;
  background: #f5f7fa;
  overflow: hidden;
}

.preview-head {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding-right: 28px; /* keep the text clear of the close button */
}

.preview-title {
  font-size: 14px;
  font-weight: 600;
  color: #000;
}

.preview-sub {
  font-size: 12px;
  color: #909399;
  line-height: 1.5;
}
</style>
