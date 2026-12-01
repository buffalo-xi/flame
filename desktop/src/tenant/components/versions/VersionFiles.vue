<template>
  <!-- Read-only browser for one frozen version: it can only list a directory and read a file. There is no upload, no
       save and no delete, so a preview cannot overwrite the draft or the live copy.
       The layout copies the definition editor (AgentFileEditor / SkillFileEditor): one white card for the tree, one for
       the content, a breadcrumb of pills and a tab strip - same numbers, so a preview reads as the same window in
       read-only form. -->
  <div class="version-files">
    <div class="vf-side">
      <div class="vf-bar">
        <button class="vf-root" :class="{ active: !dirSegs.length }" :title="$t('fileEditor.rootTip')"
                @click="openDir('')">
          <el-icon><HomeFilled /></el-icon><span>{{ $t('fileEditor.root') }}</span>
        </button>
        <template v-for="(seg, i) in dirSegs" :key="i">
          <span class="vf-sep">/</span>
          <button class="vf-crumb" :class="{ active: i === dirSegs.length - 1 }"
                  :title="dirSegs.slice(0, i + 1).join('/')"
                  @click="openDir(dirSegs.slice(0, i + 1).join('/'))">{{ seg }}</button>
        </template>
        <el-icon v-if="dirSegs.length" class="vf-icon" :title="$t('fileEditor.upTip')" @click="goUp"><Back /></el-icon>
      </div>

      <div v-loading="dirLoading" class="vf-list">
        <div v-for="e in entries" :key="e.path" class="vf-item"
             :class="{ 'is-active': e.path === filePath }"
             @click="e.is_dir ? openDir(e.path) : openFile(e.path)">
          <el-icon :style="{ color: e.is_dir ? '#f0a020' : '#909399' }">
            <Folder v-if="e.is_dir" /><Document v-else />
          </el-icon>
          <span class="vf-name" :title="e.path">{{ e.name }}</span>
          <span class="vf-size">{{ e.is_dir ? '' : fmtSize(e.size) }}</span>
        </div>
        <div v-if="!entries.length && !dirLoading" class="vf-empty">{{ $t('version.viewEmpty') }}</div>
      </div>
    </div>

    <div class="vf-main">
      <div class="vf-tabs">
        <!-- One frozen file at a time: a single active tab, exactly where the editor puts the open file -->
        <div v-if="filePath" class="vf-tab active" :title="filePath"><span>{{ fileName }}</span></div>
        <span class="vf-readonly">{{ $t('version.viewReadonly') }}</span>
      </div>
      <div v-if="!filePath" class="vf-placeholder">{{ $t('version.viewPickFile') }}</div>
      <pre v-else v-loading="fileLoading" class="vf-pre">{{ content }}</pre>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { Back, Document, Folder, HomeFilled } from '@element-plus/icons-vue'
import adminApi from '../../config/admin.js'
// `api` in this file would read as "the endpoint group"; the request layer keeps its own alias (same as VersionEntry)
import { api as http } from '../../config/api.js'

const props = defineProps({
  kind: { type: String, required: true }, // agent | skill | tool
  target: { type: String, required: true }, // agent / skill = id, tool = name
  version: { type: Number, required: true }
})

const { t } = useI18n()

const endpoints = computed(() => {
  if (props.kind === 'tool') return adminApi.customTools
  if (props.kind === 'skill') return adminApi.skills
  return adminApi.agents
})

// `version=N` is what turns the read endpoints into a preview; the write endpoints do not accept it at all.
const query = (p) => `?path=${encodeURIComponent(p || '')}&version=${props.version}`

const dirPath = ref('')
const entries = ref([])
const dirLoading = ref(false)
const filePath = ref('')
const content = ref('')
const fileLoading = ref(false)

// Breadcrumb segments, same rule as the editor: the root is a pill of its own, then one crumb per directory level
const dirSegs = computed(() => (dirPath.value ? dirPath.value.split('/').filter(Boolean) : []))
const fileName = computed(() => filePath.value.split('/').pop() || '')

// Directories first, then by name with numeric awareness: the same order the draft file tree uses.
const sortEntries = (list) => [...list].sort((a, b) => {
  if (!!a.is_dir !== !!b.is_dir) return a.is_dir ? -1 : 1
  return String(a.name).localeCompare(String(b.name), 'zh-Hans-CN', { numeric: true, sensitivity: 'base' })
})

// Same formatting as the editor's tree, so the two lists do not disagree on the same file
const fmtSize = (n) => {
  if (n === undefined || n === null) return ''
  if (n < 1024) return `${n}B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}K`
  return `${(n / 1024 / 1024).toFixed(1)}M`
}

const loadDir = async (p = '') => {
  dirLoading.value = true
  try {
    const body = await http.request(`${endpoints.value.files(props.target)}${query(p)}`)
    dirPath.value = body.data?.path || ''
    entries.value = sortEntries(body.data?.entries || [])
  } catch (e) {
    ElMessage.error(e.message || t('version.viewLoadFailed'))
  } finally {
    dirLoading.value = false
  }
}

const openFile = async (p) => {
  fileLoading.value = true
  try {
    const body = await http.request(`${endpoints.value.file(props.target)}${query(p)}`)
    filePath.value = body.data?.path || p
    content.value = body.data?.content ?? ''
  } catch (e) {
    ElMessage.error(e.message || t('version.viewFileFailed'))
  } finally {
    fileLoading.value = false
  }
}

// Leaving a directory clears the open file: showing a body from a previous directory next to a new listing reads as if
// that file lived there.
const openDir = (p) => {
  filePath.value = ''
  content.value = ''
  loadDir(p)
}

const goUp = () => {
  const cut = dirPath.value.lastIndexOf('/')
  openDir(cut === -1 ? '' : dirPath.value.slice(0, cut))
}

// What the preview opens by itself on the first listing, per kind, in order of preference:
//   - an agent / skill documents itself in its root Markdown (any other *.md is the next best thing);
//   - a custom tool is code plus a contract, so the script goes first (main.py is the default entry) and TOOL.json second -
//     TOOL.json names the entry, which is where you look when the code file is not main.py.
const PREFERRED_FILES = {
  agent: ['agent.md'],
  skill: ['skill.md'],
  tool: ['main.py', 'tool.json']
}

// On the first listing only: open the preferred file, else (for a definition) the first *.md at the root, else nothing -
// the right card then keeps its "pick a file" hint. Later directory navigation stays manual: auto-opening a file on every
// folder would pick one of several documents on the reader's behalf.
const pickInitialFile = () => {
  const files = entries.value.filter((e) => !e.is_dir)
  for (const name of PREFERRED_FILES[props.kind] || []) {
    const hit = files.find((e) => e.name.toLowerCase() === name)
    if (hit) return hit.path
  }
  // A tool has no Markdown default: its readable contract is TOOL.json, already tried above
  if (props.kind !== 'tool') {
    const md = files.find((e) => /\.md$/i.test(e.name))
    if (md) return md.path
  }
  return ''
}

const loadInitial = async () => {
  await loadDir('')
  const first = pickInitialFile()
  // Nothing to open on failure: openFile already reported why, and a stale body would read as this version's content
  if (first) await openFile(first)
}

watch(() => [props.kind, props.target, props.version], () => {
  filePath.value = ''
  content.value = ''
  loadInitial()
}, { immediate: true })
</script>

<style scoped>
/* ===== Editor geometry: two white cards, 6px apart, on the stage the dialog provides ===== */
.version-files {
  display: flex;
  gap: 6px;
  height: 100%;
  min-height: 0;
}

/* ===== Left: definition file tree (numbers copied from AgentFileEditor's .editor-side) ===== */
.vf-side {
  width: 300px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border-radius: 6px;
  padding: 10px 12px;
  /* Scrolling belongs to .vf-list: the breadcrumb has to stay put while the listing scrolls */
  overflow: hidden;
}

.vf-bar {
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 0 0 8px;
  border-bottom: 1px solid #f0f0f0;
  font-size: 12.5px;
  color: #666;
  flex-wrap: wrap;
  flex-shrink: 0;
}

.vf-root {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 3px 8px;
  border: 1px solid #e8e8e8;
  border-radius: 999px;
  background: #fafafa;
  color: #666;
  font: inherit;
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.vf-root:hover,
.vf-root.active {
  color: #1890ff;
  border-color: #bedaff;
  background: #f0f7ff;
}

.vf-crumb {
  max-width: 120px;
  padding: 3px 5px;
  border: none;
  border-radius: 6px;
  background: transparent;
  font: inherit;
  color: inherit;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  cursor: pointer;
}

.vf-crumb:hover { color: #1890ff; background: #f0f7ff; }
.vf-crumb.active { color: #333; font-weight: 500; }
.vf-sep { color: #ccc; flex-shrink: 0; }

.vf-icon {
  margin-left: auto;
  cursor: pointer;
  color: #999;
  font-size: 14px;
}

.vf-icon:hover { color: #1890ff; }

.vf-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  border-radius: 4px;
  padding-top: 2px;
}

.vf-item {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 4px;
  border-radius: 4px;
  font-size: 13px;
  color: #444;
  cursor: pointer;
}

.vf-item:hover { background: #f5f7fa; }
.vf-item .el-icon { flex-shrink: 0; font-size: 15px; }
.vf-item.is-active { background: #ecf5ff; color: #409eff; }

.vf-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.vf-size {
  flex-shrink: 0;
  font-size: 11px;
  color: #c0c4cc;
  font-variant-numeric: tabular-nums;
}

.vf-empty { padding: 14px 4px; font-size: 12px; color: #a8abb2; }

/* ===== Right: the frozen file (numbers copied from .editor-main / .editor-tabs) ===== */
.vf-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: #fff;
  border-radius: 6px;
  padding: 10px 12px;
  overflow: hidden;
}

.vf-tabs {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0; /* keep the strip from being squeezed by the flex:1 body below */
  min-height: 34px;
  border-bottom: 1px solid #e4e7ed;
  margin-bottom: 8px;
}

.vf-tab {
  display: flex;
  align-items: center;
  gap: 4px;
  height: 34px;
  padding: 0 12px;
  font-size: 13px;
  color: #606266;
  border-radius: 4px 4px 0 0;
  white-space: nowrap;
  max-width: 60%;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vf-tab.active { background: #ecf5ff; color: #409eff; }

.vf-readonly {
  margin-left: auto;
  padding-right: 2px;
  font-size: 12px;
  color: #909399;
  white-space: nowrap;
}

.vf-placeholder { margin: auto; font-size: 13px; color: #909399; }

.vf-pre {
  flex: 1;
  min-height: 0;
  margin: 0;
  overflow: auto;
  font-family: ui-monospace, Menlo, Consolas, monospace;
  font-size: 13px;
  line-height: 1.6;
  color: #333;
  white-space: pre-wrap;
  word-break: break-word;
  /* Same scrollbar convention as the editor's textarea: thumb invisible until the pointer is over the body */
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.vf-pre:hover { scrollbar-color: rgba(0, 0, 0, 0.2) transparent; }
.vf-pre::-webkit-scrollbar { width: 8px; height: 8px; }
.vf-pre::-webkit-scrollbar-track { background: transparent; }
.vf-pre::-webkit-scrollbar-thumb { background: transparent; border-radius: 4px; }
.vf-pre:hover::-webkit-scrollbar-thumb { background: rgba(0, 0, 0, 0.2); }
.vf-pre:hover::-webkit-scrollbar-thumb:hover { background: rgba(0, 0, 0, 0.35); }
</style>
