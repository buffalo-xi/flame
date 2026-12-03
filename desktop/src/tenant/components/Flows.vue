<template>
  <div class="wf-instances">
    <!-- 全屏模式显示子组件 -->
    <div v-if="fullScreenMode" class="full-screen-form">
      <div ref="headerRef" class="full-screen-header" :class="'header--' + headerSize">
        <div class="header-actions">
          <el-button size="small" @click="handleBackGuarded">
            <el-icon><ArrowLeft /></el-icon>{{ t('flow.list.backToList') }}
          </el-button>
        </div>
        <el-icon class="header-icon"><Share /></el-icon>
        <div class="header-info">
          <div class="header-name-wrapper">
            <span v-if="!isEditingName" class="header-name"
                  :title="instanceProps.name || (currentWFId ? t('flow.list.editFlow') : t('flow.list.newFlow'))"
                  @click="startEditName">{{ instanceProps.name || (currentWFId ? t('flow.list.editFlow') : t('flow.list.newFlow')) }}</span>
            <!-- ESC 在这里只取消改名（.stop 拦住页面级 ESC，否则会退出编辑器） -->
            <el-input v-else v-model="editName" size="small" class="header-name-input"
                      maxlength="64" :placeholder="t('flow.list.namePlaceholder')"
                      @blur="saveEditName" @keyup.enter="saveEditName"
                      @keydown.esc.stop="cancelEditName" ref="nameInputRef" />
          </div>
          <div class="header-desc-wrapper">
            <span class="header-desc"
                  :title="instanceProps.description || t('flow.list.noDescription')"
                  @click="openDescDialog">{{ instanceProps.description || t('flow.list.noDescription') }}</span>
          </div>
        </div>
        <div class="header-buttons">
          <span v-if="isDirty" class="dirty-indicator" :title="t('flow.list.dirtyTip')">{{ t('flow.list.unsaved') }}</span>
          <el-button size="small" class="header-action-btn run-panel-btn" @click="openRunPanel">{{ t('flow.list.testRun') }}</el-button>
          <div class="variables-card">
            <el-tooltip :content="t('flow.header.flowVars')" placement="bottom">
              <el-icon class="variable-icon" @click="flowRef.toggleVariablesPanel('flow')"><ChromeFilled /></el-icon>
            </el-tooltip>
            <el-tooltip :content="t('flow.header.envVars')" placement="bottom">
              <el-icon class="variable-icon" @click="flowRef.toggleVariablesPanel('environment')"><Notification /></el-icon>
            </el-tooltip>
            <el-tooltip :content="t('flow.header.globalVarsReadonly')" placement="bottom">
              <el-icon class="variable-icon" @click="flowRef.toggleVariablesPanel('global')"><Key /></el-icon>
            </el-tooltip>
          </div>
          <el-button size="small" class="header-action-btn" @click="handleSave">{{ t('flow.list.save') }}</el-button>
          <!-- 版本：正式调用只运行已发布的那一版，所以「现在是第几版」必须随时可见 -->
          <el-tooltip :content="versionTip" placement="bottom">
            <el-button size="small" class="header-action-btn version-btn"
                       :class="{ 'version-btn--draft': !releasedVersion, 'version-btn--dirty': draftDirty }"
                       @click="openVersionPanel">{{ currentVersionLabel }}</el-button>
          </el-tooltip>
          <el-button size="small" type="primary" class="header-action-btn" @click="handleExposeWF()">
            {{ t('flow.list.endpoints') }}
          </el-button>
          <!-- 窄档：只有变量面板收进「⋯」—— 试运行是主操作，始终平铺 -->
          <el-dropdown class="header-more" trigger="click" @command="onHeaderMore">
            <el-button size="small" class="header-action-btn more-btn" :title="t('flow.list.more')">
              <el-icon><MoreFilled /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="vars-flow">{{ t('flow.header.flowVars') }}</el-dropdown-item>
                <el-dropdown-item command="vars-env">{{ t('flow.header.envVars') }}</el-dropdown-item>
                <el-dropdown-item command="vars-global">{{ t('flow.header.globalVars') }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </div>
      <div class="full-screen-content">
        <Flow
          ref="flowRef"
          :key="flowRenderKey"
          v-model:instanceProps="instanceProps"
          :findings="nodeFindings"
          @refreshList="fetchflows"
          @dirty-change="isDirty = $event"
          @graph-change="scheduleFindings"
        />

        <!-- version panel: the same right-hand float as the trial run (same radius / shadow / top-bottom gap), which is
             why it lives in .full-screen-content and follows .run-panel's positioning.
             Information structure follows the agent / skill / tool version window: a three-state line, then the release
             block (action plus its explanations), then the history. Each row reads head (no / current tag / time), note,
             meta, actions - actions get their own line instead of being mixed into the metadata. -->
        <div v-if="versionPanelVisible" class="version-panel">
          <div class="version-panel-header">
            <span class="version-panel-title">{{ t('flow.versionPanel.title') }}</span>
            <el-icon class="version-panel-close" @click="versionPanelVisible = false"><Close /></el-icon>
          </div>
          <div class="version-panel-body">
            <!-- Three states, same source as the header badge: nothing released / released with unreleased changes /
                 production matches the canvas -->
            <div class="ver-status">{{ versionStatusLine }}</div>

            <div class="ver-release">
              <!-- The two actions sit on one line, vertically centred: el-button is inline-flex, so the wrapper is what
                   keeps them on a shared middle axis whatever their heights or padding turn out to be. -->
              <div class="ver-release-actions">
                <!-- The note is asked for in a dialog (see doRelease) instead of an input inside the panel: an inline
                     input turns "publish" into "publish whatever happens to be in the box". Same shape as the agent /
                     skill / tool release dialog. -->
                <el-button size="small" type="primary" :loading="releasing" @click="doRelease">
                  {{ t('flow.versionPanel.publish') }}
                </el-button>
                <!-- Unrelease clears is_current only; deleting the flow needs it done first (a release blocks the delete) -->
                <el-button v-if="releasedVersion" size="small"
                           :loading="unreleasing" @click="doUnrelease">
                  {{ t('flow.versionPanel.unrelease') }}
                </el-button>
              </div>
              <div class="ver-hint">
                <p>{{ t('flow.versionPanel.publishHint') }}</p>
                <p>{{ t('flow.versionPanel.publishHint2') }}</p>
                <p>{{ t('flow.versionPanel.publishHint3') }}</p>
              </div>
            </div>

            <el-empty v-if="!versions.length && !versionLoading" :description="t('flow.versionPanel.empty')" />
            <div v-else v-loading="versionLoading" class="ver-list">
              <div v-for="v in versions" :key="v.version" class="ver-item">
                <div class="ver-head">
                  <span class="ver-no">v{{ v.version }}</span>
                  <el-tag v-if="v.is_current" size="small" type="success">{{ t('flow.versionPanel.current') }}</el-tag>
                  <span class="ver-time">{{ fmtVersionTime(v.created_at) }}</span>
                </div>
                <div v-if="v.note" class="ver-note">{{ v.note }}</div>
                <div class="ver-meta">
                  <span v-if="v.created_by_name">{{ v.created_by_name }}</span>
                </div>
                <div class="ver-actions">
                  <!-- Read-only preview: the only way to see what a version froze without loading it into the canvas -->
                  <el-button size="small" text type="primary" @click="doViewVersion(v)">
                    {{ t('flow.versionPanel.view') }}
                  </el-button>
                  <!-- 切到线上 = 只改 is_current：画布不动，适合「刚发布就发现不对」 -->
                  <el-button size="small" type="primary" plain :disabled="v.is_current"
                             :loading="rollingBack === v.version" @click="doSwitchVersion(v)">
                    {{ t('flow.versionPanel.switchToOnline') }}
                  </el-button>
                  <!-- 载入画布 = 该版本写回草稿（线上不动）；对当前版本同样有用：丢掉草稿、回到线上那一份 -->
                  <el-button size="small" :loading="applyingVersion === v.version" @click="doApplyVersion(v)">
                    {{ t('flow.versionPanel.loadToCanvas') }}
                  </el-button>
                  <!-- 删除只清历史行：当前版本是正式调用的定义来源，唯一版本删了就没有历史可回退 -->
                  <el-button size="small" text type="danger"
                             :disabled="v.is_current || versions.length <= 1"
                             :title="versions.length <= 1 && !v.is_current ? t('version.lastOne') : ''"
                             :loading="deletingVersion === v.version" @click="doDeleteVersion(v)">
                    {{ t('flow.versionPanel.delete') }}
                  </el-button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 正常模式显示工作流列表 -->
    <div v-else class="wf-instances-list-mode">
      <!-- 工作流管理头部 -->
      <div
        ref="listHeaderRef"
        class="wf-instances-header"
        :class="['header--' + listHeaderSize, { 'header--search-open': listSearchOpen }]"
      >
        <!-- 状态筛选：全部 / 正常 / 废弃（三按钮紧挨成组） -->
        <div class="status-filters">
          <el-button :class="{ active: selectedType === 'all' }" @click="selectType('all')">
            <el-icon><Refresh /></el-icon>
            <span>{{ t('flow.list.tabAll') }}{{ statusCounts.all ? ` (${statusCounts.all})` : '' }}</span>
          </el-button>
          <el-button class="btn-enable" :class="{ active: selectedType === 'normal' }" @click="selectType('normal')">
            <el-icon><CircleCheck /></el-icon>
            <span>{{ statusMeta(1).text }}{{ statusCounts.normal ? ` (${statusCounts.normal})` : '' }}</span>
          </el-button>
          <el-button class="btn-disable" :class="{ active: selectedType === 'deprecated' }" @click="selectType('deprecated')">
            <el-icon><CircleClose /></el-icon>
            <span>{{ statusMeta(3).text }}{{ statusCounts.deprecated ? ` (${statusCounts.deprecated})` : '' }}</span>
          </el-button>
        </div>
        <!-- 窄档：状态筛选合并成一个下拉 -->
        <el-dropdown class="status-filter-compact" trigger="click" @command="selectType">
          <el-button :class="['active', activeStatus.cls]">
            <el-icon><component :is="activeStatus.icon" /></el-icon>
            <span>{{ activeStatusLabel }}</span>
            <el-icon class="caret"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-for="opt in STATUS_FILTERS" :key="opt.key" :command="opt.key">
                <el-icon><component :is="opt.icon" /></el-icon>
                <span>{{ opt.label }}{{ statusCounts[opt.key] ? ` (${statusCounts[opt.key]})` : '' }}</span>
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <!-- 搜索框 -->
        <div class="search-box">
          <el-input
            ref="listSearchInputRef"
            v-model="searchQuery"
            :placeholder="t('flow.list.searchPlaceholder')"
            prefix-icon="Search"
            clearable
            @keydown.esc="closeListSearch"
          />
        </div>
        <!-- 窄档：搜索收成图标，点击展开为整行搜索 -->
        <el-button
          class="search-toggle"
          :class="{ active: !!searchQuery }"
          :title="t('flow.list.search')"
          @click="toggleListSearch"
        >
          <el-icon><component :is="listSearchOpen ? Close : Search" /></el-icon>
        </el-button>
        <!-- 页面级帮助：列表页与编辑器各要点的总览 -->
        <HelpButton topic="page-flows" />
        <!-- 导入：从资产包装一个工作流。次要动作，不抢「新增」的主色 -->
        <el-button class="header-import-btn" @click="importVisible = true" round :title="t('flow.list.importFlow')">
          <el-icon><Upload /></el-icon>
          <span>{{ t('flow.list.import') }}</span>
        </el-button>
        <!-- 新增工作流按钮（窄档 sm/xs 只留 +，文字由 CSS 收起；title 兜住语义） -->
        <el-button class="header-create-btn" type="primary" @click="addFlow" round :title="t('flow.list.newFlow')">
          <el-icon><Plus /></el-icon>
          <span>{{ t('flow.list.newFlow') }}</span>
        </el-button>

      </div>
      
      <div class="wf-instances-content">
        <div v-if="isLoading" class="loading">{{ t('flow.list.loading') }}</div>
        <!-- 筛选 / 搜索没命中时只留一行提示；"一个工作流都没有"的引导放在列表下方，与技能、智能体列表同款 -->
        <div v-else-if="filteredflows.length === 0" class="no-data">{{ emptyText }}</div>
        <div v-else class="wf-instances-list">
          <!-- 悬停提示：鼠标进入整张卡片即显示。
               鼠标压到卡片体上的操作浮层时关掉它（见 actionsHovered），避免与按钮自己的 tip 打架 -->
          <el-tooltip v-for="instance in filteredflows" :key="instance.id"
                      :content="instance.status === 3 ? t('flow.list.cardTipDeprecated') : t('flow.list.cardTipEditable')"
                      placement="top" :disabled="actionsHovered">
              <div class="wf-instance-card" @click="handleEditFlow(instance)"
                   @mousemove="onCardMove" @mouseleave="actionsHovered = false">
              <div class="card-header">
                <div class="header-content">
                  <div class="card-title" :class="titleClass(instance.status)">
                    <span class="card-title-text">{{ instance.name }}</span>
                  </div>
                  <div class="card-description">
                    <el-tag size="small" effect="dark" :type="statusMeta(instance.status).tag">
                      {{ statusMeta(instance.status).text }}
                    </el-tag>
                    <!-- 当前发布版本：0 表示还没发布（正式调用不可用，只能调试）。
                         用原生 title 而不是 el-tooltip —— 整卡已有一个 tooltip，嵌套 popper 会打架 -->
                    <el-tag size="small" effect="plain" type="info" class="tag-version"
                            :title="instance.current_version ? t('flow.list.versionTip', { version: instance.current_version }) : t('flow.list.versionTipNone')">
                      {{ instance.current_version ? `v${instance.current_version}` : t('flow.list.unpublished') }}
                    </el-tag>
                    <template v-if="(instance.endpoints || []).length > 0">
                      <span
                        v-for="p in instance.endpoints"
                        :key="p.protocol"
                        class="endpoint-tag"
                        :style="{ color: getEndpointTextColor(p) }"
                      >
                        {{ (p.protocol || '').toLowerCase() }}
                      </span>
                    </template>
                    <span v-else>{{ t('flow.list.noEndpoints') }}</span>
                  </div>
                </div>
            </div>
            <div class="card-body">
              <div class="card-body-bottom">
                <div class="info-item">
                  <span class="info-label">{{ t('flow.list.descLabel') }}</span>
                  <span class="info-value description-value">{{ instance.description || t('flow.list.emptyDesc') }}</span>
                </div>
                <div class="info-item">
                  <span class="info-label">{{ t('flow.list.updatedLabel') }}</span>
                  <span class="info-value">{{ instance.updated_by_name || t('flow.list.unknown') }} · {{ formatDate(instance.updated_at) }}</span>
                </div>
              </div>
              <!-- 操作浮层：只覆盖「卡片头下方」那块（card-body），按钮居中（与技能卡片一致） -->
              <div class="card-actions" @click.stop>
                <!-- 两态：正常(1) / 废弃(3)。「锁定」已取消：线上由版本管理，改草稿不影响线上 -->
                <el-tooltip v-if="instance.status !== 1" :content="t('flow.list.enableTip')" placement="top">
                  <button class="card-action-btn" @click="handleSetWFStatus(instance, 1)">
                    <el-icon><CircleCheck /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip v-if="instance.status !== 3" :content="t('flow.list.disableTip')" placement="top">
                  <button class="card-action-btn" @click="handleSetWFStatus(instance, 3)">
                    <el-icon><CircleClose /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip :content="t('flow.list.endpoints')" placement="top">
                  <button class="card-action-btn" @click="handleExposeWF(instance)">
                    <el-icon><EndpointIcon /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip :content="t('flow.list.exportTip')" placement="top">
                  <button class="card-action-btn" @click="exportEntity('workflow', instance.id, instance.name)">
                    <el-icon><Download /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip :content="t('flow.list.deleteTip')" placement="top">
                  <button class="card-action-btn danger" @click="handleDeleteFlow(instance)">
                    <el-icon><Delete /></el-icon>
                  </button>
                </el-tooltip>
              </div>
            </div>
            </div>
          </el-tooltip>
        </div>

        <!-- 没有任何工作流时，列表下方给出引导（与技能 / 智能体列表同款，按钮沿用页头的「新增工作流」） -->
        <EmptyGuide v-if="tenantHasNoFlows" class="flow-guide"
                    :title="t('flow.list.guideTitle')"
                    :lead="t('flow.list.guideLead')"
                    :points="[t('flow.list.guidePointCanvas'), t('flow.list.guidePointControl'),
                              t('flow.list.guidePointNodes'), t('flow.list.guidePointVars'),
                              t('flow.list.guidePointRun'), t('flow.list.guidePointCall'),
                              t('flow.list.guidePointExpose')]"
                    :steps="[t('flow.list.guideStepChat'), t('flow.list.guideStepManual')]">
          <template #action>
            <el-button size="small" type="primary" plain @click="addFlow">{{ t('flow.list.newFlow') }}</el-button>
          </template>
        </EmptyGuide>
      </div>
    </div>

    <FlowEndpointsPanel
      v-if="exposeDrawerVisible"
      :wf="currentExposeWF"
      :refresh-list="fetchflows"
      :sync-card="syncCardEndpoints"
      @close="exposeDrawerVisible = false"
    />

    <!-- 资产包导入（对话框本体是四类资产共用的通用组件） -->
    <AssetImportDialog v-model="importVisible" kind="workflow" @imported="fetchflows" />

    <!-- 描述单独用大框编辑：头部那行字号只有 12px、还被单行省略，长描述在原位输入框里基本没法看 -->
    <el-dialog v-model="descDialogVisible" :title="t('flow.descDialog.title')" width="640px" append-to-body
               :close-on-click-modal="false" class="wf-desc-dialog">
      <el-input v-model="descDraft" type="textarea" :rows="8" resize="vertical"
                :placeholder="t('flow.descDialog.placeholder')"
                @keydown.ctrl.enter="confirmDescDialog" />
      <div class="wf-desc-hint">
        {{ t('flow.descDialog.hint') }}
      </div>
      <template #footer>
        <el-button size="small" @click="descDialogVisible = false">{{ t('common.cancel') }}</el-button>
        <el-button size="small" type="primary" @click="confirmDescDialog">{{ t('common.confirm') }}</el-button>
      </template>
    </el-dialog>

    <!-- Read-only preview of one version: the frozen graph drawn by the canvas in read-only mode, with the definition
         summary beside it. For a workflow the graph is the definition, so a preview without it could not answer "what did
         this version look like" - and the only other way to see a graph is Load to canvas, which overwrites the draft.
         The canvas mounted here is a second instance; the editor's canvas (the draft) is neither unmounted nor written. -->
    <el-dialog v-model="previewVisible" width="min(1280px, 94vw)" top="5vh" append-to-body
               class="wf-version-preview">
      <template #header>
        <div class="preview-head">
          <div class="preview-head-text">
            <span class="preview-title">{{ t('flow.versionPanel.viewTitle', { version: previewVersion }) }}</span>
            <span class="preview-sub">{{ t('flow.versionPanel.viewIntro') }}</span>
          </div>
          <!-- The column is a reading surface, not the point of the preview: one click hands the graph the whole dialog,
               the same click brings the summary back, and a node click reopens it by itself so nothing can be inspected
               into a hidden panel. -->
          <el-tooltip placement="bottom"
                      :content="t(previewSideOpen ? 'flow.versionPanel.sideHide' : 'flow.versionPanel.sideShow')">
            <el-button class="preview-side-toggle" text bg size="small"
                       :aria-label="t(previewSideOpen ? 'flow.versionPanel.sideHide' : 'flow.versionPanel.sideShow')"
                       :aria-expanded="previewSideOpen"
                       @click="previewSideOpen = !previewSideOpen">
              <el-icon><Fold v-if="previewSideOpen" /><Expand v-else /></el-icon>
            </el-button>
          </el-tooltip>
        </div>
      </template>
      <div v-loading="previewLoading" class="wf-preview">
        <template v-if="previewData">
          <!-- Remounted per version: the canvas hydrates from instanceProps on mount and fits the view once -->
          <div class="wf-preview-canvas">
            <Flow :key="`preview-v${previewVersion}`" readonly :instance-props="previewDefinition"
                  @node-inspect="onPreviewNodeInspect" />
          </div>
          <div v-show="previewSideOpen" class="wf-preview-side">
            <!-- Two tabs, one column: what the version froze, and what one node of it was configured to do. -->
            <el-tabs v-model="previewSideTab" class="wf-preview-tabs">
              <el-tab-pane :label="t('flow.versionPanel.tabInfo')" name="info">
                <!-- Identity is prose, not a field: a label column next to a name it already names costs width for
                     nothing. The four limits are the opposite - short scalars, two per row - and a boolean reads faster
                     as a coloured tag than as a two-character yes / no. -->
                <div class="wf-preview-info">
                  <div class="info-head">
                    <div class="info-name">{{ previewData.name }}</div>
                    <div class="info-desc" :class="{ 'info-muted': !previewData.description }">
                      {{ previewData.description || t('flow.versionPanel.viewDescriptionEmpty') }}
                    </div>
                  </div>

                  <div class="info-grid">
                    <div class="info-cell">
                      <span class="info-cell-label">{{ t('flow.versionPanel.viewTimeout') }}</span>
                      <span class="info-cell-value">{{ previewLimitText(previewData.timeout) }}</span>
                    </div>
                    <div class="info-cell">
                      <span class="info-cell-label">{{ t('flow.versionPanel.viewMaxExec') }}</span>
                      <span class="info-cell-value">{{ previewLimitText(previewData.max_exec_count) }}</span>
                    </div>
                    <div class="info-cell">
                      <span class="info-cell-label">{{ t('flow.versionPanel.viewStoreRuns') }}</span>
                      <el-tag size="small" effect="plain" :type="previewData.store_runs ? 'success' : 'info'">
                        {{ previewBoolText(previewData.store_runs) }}
                      </el-tag>
                    </div>
                    <div class="info-cell">
                      <span class="info-cell-label">{{ t('flow.versionPanel.viewSessionMemory') }}</span>
                      <el-tag size="small" effect="plain" :type="previewData.session_memory ? 'success' : 'info'">
                        {{ previewBoolText(previewData.session_memory) }}
                      </el-tag>
                    </div>
                  </div>

                  <!-- Variables as chips carrying their declared type: a comma-joined line loses the type and breaks a
                       name across lines. Environment variable values never leave the backend, so only names are here. -->
                  <div class="info-block">
                    <span class="info-block-label">{{ t('flow.versionPanel.viewVars') }}</span>
                    <div v-if="previewFlowVars.length" class="info-tags">
                      <el-tag v-for="v in previewFlowVars" :key="v.name" size="small" type="info" effect="plain">
                        {{ v.name }}<span v-if="v.type" class="info-tag-type">{{ v.type }}</span>
                      </el-tag>
                    </div>
                    <span v-else class="info-muted">{{ t('flow.versionPanel.viewVarsEmpty') }}</span>
                  </div>

                  <div class="info-block">
                    <span class="info-block-label">{{ t('flow.versionPanel.viewEnvVars') }}</span>
                    <div v-if="previewEnvVars.length" class="info-tags">
                      <el-tag v-for="v in previewEnvVars" :key="v.name" size="small" type="info" effect="plain">
                        {{ v.name }}<span v-if="v.type" class="info-tag-type">{{ v.type }}</span>
                      </el-tag>
                    </div>
                    <span v-else class="info-muted">{{ t('flow.versionPanel.viewVarsEmpty') }}</span>
                  </div>

                  <!-- Arguments are the one field whose shape is unknown up front, so this is the block that scrolls. -->
                  <div class="info-block">
                    <span class="info-block-label">{{ t('flow.versionPanel.viewArgs') }}</span>
                    <pre v-if="previewArgs" class="wf-preview-args">{{ previewArgs }}</pre>
                    <span v-else class="info-muted">{{ t('flow.versionPanel.viewArgsEmpty') }}</span>
                  </div>

                  <div class="wf-preview-note">{{ t('flow.versionPanel.viewCanvasNote') }}</div>
                </div>
              </el-tab-pane>
              <el-tab-pane :label="t('flow.versionPanel.tabNode')" name="node">
                <!-- The same panel the editor uses, docked and read-only: one rendering, so a field cannot be missing here
                     and present there. Its writes are no-ops (the canvas has no flow id) and the fieldset blocks the input. -->
                <PropsPanel
                  v-if="previewNode"
                  docked
                  readonly
                  :selected-node="previewNode"
                  :flow-arguments="previewDefinition.arguments || {}"
                  :flow-limits="previewLimits"
                  :flow-flow-variables="previewDefinition.flow_vars || {}"
                  :flow-environment-variables="previewDefinition.env_vars || {}"
                  @close="previewSideTab = 'info'"
                />
                <div v-else class="wf-preview-node-empty">{{ t('flow.versionPanel.tabNodeEmpty') }}</div>
              </el-tab-pane>
            </el-tabs>
          </div>
        </template>
      </div>
    </el-dialog>

    <!-- Pre-save static check. The findings come from the backend's shared/flowcheck, the same list the agent's
         validate_flow tool returns - so the canvas and the agent cannot disagree about what is wrong.
         It warns and lets the author save anyway: the canvas is a draft, and a half-built graph is a normal state. -->
    <el-dialog v-model="checkDialogVisible" :title="checkDialogTitle" width="600px" append-to-body
               class="wf-check-dialog" @closed="settleCheck(false)">
      <!-- Custom header for its size only: the default .el-dialog__title is 18px, which next to 13px findings reads as a
           page heading. titleId / titleClass keep the dialog's aria wiring intact, and the close button is outside the
           slot, so it stays. -->
      <template #header="{ titleId, titleClass }">
        <span :id="titleId" :class="titleClass" class="wf-check-title">{{ checkDialogTitle }}</span>
      </template>
      <!-- The lead carries the severity: the whole dialog is either "cannot run" or "runs, probably not as meant", and a
           grey paragraph makes those two read the same. -->
      <div class="wf-check-lead" :class="checkErrorCount ? 'is-error' : 'is-warning'">
        <el-icon>
          <CircleCloseFilled v-if="checkErrorCount" />
          <WarningFilled v-else />
        </el-icon>
        <span>
          {{ checkErrorCount
            ? t('flow.check.leadError', { count: checkErrorCount })
            : t('flow.check.leadWarning', { count: checkFindings.length }) }}
        </span>
      </div>
      <ul class="wf-check-list">
        <!-- A row is a shortcut to the place that needs fixing: click it and the editor jumps there with the panel open.
             Rows without a node (duplicate labels, a broken diagram) have nowhere to jump and stay plain text. -->
        <li v-for="(f, i) in checkFindings" :key="i" class="wf-check-item" :class="[f.severity, { 'is-link': !!f.node_id }]"
            @click="focusFinding(f)">
          <span class="wf-check-sev">{{ t('flow.check.severity.' + f.severity) }}</span>
          <span class="wf-check-body">
            <span class="wf-check-text">{{ checkCodeText(f) }}</span>
            <span v-if="checkWhere(f)" class="wf-check-where">{{ checkWhere(f) }}</span>
          </span>
        </li>
      </ul>
      <div v-if="checkFindings.some((f) => f.node_id)" class="wf-check-hint">{{ t('flow.check.hint') }}</div>
      <template #footer>
        <el-button size="small" @click="settleCheck(false)">{{ t('common.cancel') }}</el-button>
        <el-button size="small" :type="checkErrorCount ? 'warning' : 'primary'" @click="settleCheck(true)">
          {{ checkErrorCount ? t('flow.check.saveAnyway') : t('flow.check.continue') }}
        </el-button>
      </template>
    </el-dialog>

  </div>
</template>

<script setup>
import { ref, computed, onMounted, onActivated, onUnmounted, onDeactivated, nextTick, watch, provide } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElButton, ElInput, ElIcon, ElMessage, ElMessageBox, ElDialog } from 'element-plus'
import { Plus, Search, Refresh, Delete, Grape, Magnet, Management, Paperclip, HotWater, Share, ArrowLeft, ChromeFilled, Notification, CircleCheck, CircleClose, CircleCloseFilled, WarningFilled, ArrowDown, Close, Upload, Download, Key, Fold, Expand } from '@element-plus/icons-vue'
import EndpointIcon from './icons/EndpointIcon.vue'
import adminApi from '../config/admin.js'
import { api } from '../config/api.js'
import { getToken } from '../utils/auth.js'
import { exportEntity } from '../utils/assetTransfer.js'
import AssetImportDialog from './AssetImportDialog.vue'
import EmptyGuide from './EmptyGuide.vue'
import { useHeaderCompact } from '../utils/useHeaderCompact.js'
import {
  statusMeta, titleClass, NAME_RE,
  getProtocolColor, getEndpointTextColor, formatTime, formatDate
} from '../utils/flowFormat.js'
import Flow from './flows/Flow.vue'
import PropsPanel from './flows/flow/PropsPanel.vue'
import FlowEndpointsPanel from './flows/FlowEndpointsPanel.vue'
import HelpButton from '../../help/HelpButton.vue'
import { useEscClose } from '../composables/useEscClose'
import { formatDateTime } from '@/utils/datetime.js'

const { t, te } = useI18n()

// 搜索关键词
const searchQuery = ref('')

// 鼠标是否正压在卡片体上的操作浮层：压上去时把「点击编辑工作流」的 tip 关掉
// （el-tooltip 的 disabled 会立刻关闭已显示的 tip），否则外层 tip 会和按钮自己的 tip 一起冒出来。
// 用 mousemove + closest 判定：指针从卡片外直接进到按钮上时 mouseenter 不一定触发，
// 而卡片整体带 @mousemove，一定会经过。
const actionsHovered = ref(false)
const onCardMove = (e) => { actionsHovered.value = !!e.target?.closest?.('.card-actions') }
// 选中的类型（状态筛选）：all 全部 | normal 正常(1) | deprecated 废弃(3)
// 缺省「全部」——废弃的如果默认藏起来，用户就找不到切回正常的入口了
const selectedType = ref('all')
// 工作流实例列表
const flowsList = ref([])
// 资产包导入（对话框本体是通用组件，这里只管开关）
const importVisible = ref(false)

// 跨页跳转（「工具与端点 → 端点 → 点目标名」）：切到本页后直接进入该工作流的编辑页。
// 父层每次传入新对象（含 ts），所以同一工作流重复点也能触发。
const props = defineProps({ focus: { type: Object, default: null } })
// focus.id 可能是 id，也可能是名称：会话联动的工具结果被截断时只剩参数里的 flow 名
const findFlowByRef = (ref) => flowsList.value.find((x) =>
  String(x.id) === String(ref) || (x.name && String(x.name) === String(ref)))
watch(() => props.focus, async (f) => {
  if (!f || f.nav !== 'wf-instances' || !f.id) return
  let inst = findFlowByRef(f.id)
  // 会话里刚 create_flow：keep-alive 的列表还是旧快照，先刷一次再找
  if (!inst) {
    await fetchflows()
    inst = findFlowByRef(f.id)
  }
  if (inst) handleEditFlow(inst, f.node_id || '')
})
// 状态数量统计（用于筛选按钮上显示；为 0 时模板不渲染数字）
const statusCounts = computed(() => {
  const list = flowsList.value
  return {
    all: list.length,
    normal: list.filter(instance => (instance.status || 1) === 1).length,
    deprecated: list.filter(instance => instance.status === 3).length
  }
})
// 过滤后的工作流列表（先按状态筛选，再按关键词）
const filteredflows = computed(() => {
  let list = flowsList.value
  if (selectedType.value === 'normal') {
    list = list.filter(instance => (instance.status || 1) === 1)
  } else if (selectedType.value === 'deprecated') {
    list = list.filter(instance => instance.status === 3)
  }
  if (!searchQuery.value) {
    return list
  }
  const query = searchQuery.value.toLowerCase()
  return list.filter(instance => {
    return instance.name.toLowerCase().includes(query) ||
           (instance.description && instance.description.toLowerCase().includes(query))
  })
})
// 空列表提示文案（区分「搜索无结果」与「该状态下暂无数据」）
const emptyText = computed(() => {
  if (searchQuery.value) {
    return t('flow.list.emptySearch')
  }
  if (selectedType.value === 'normal') {
    return t('flow.list.emptyNone')
  }
  if (selectedType.value === 'deprecated') {
    return t('flow.list.emptyDeprecated')
  }
  return t('flow.list.emptyNone')
})
// The tenant has no flow at all — different from "this filter / search matched nothing": only then does the empty
// state explain what a workflow is and offer the create entry.
const tenantHasNoFlows = computed(() => flowsList.value.length === 0 && !searchQuery.value)
// 加载状态
const isLoading = ref(false)

// 全屏模式
const fullScreenMode = ref(false)

// 头部窄屏分层降级：宽度不足时收起描述，并把变量面板收进「⋯」。
// 试运行是主操作，任何档位都平铺 —— 收进下拉等于每次多一次点击。
const headerRef = ref(null)
const headerSize = useHeaderCompact(headerRef, { md: 1100, sm: 900 })
const onHeaderMore = (cmd) => {
  if (cmd === 'vars-flow') flowRef.value && flowRef.value.toggleVariablesPanel('flow')
  else if (cmd === 'vars-env') flowRef.value && flowRef.value.toggleVariablesPanel('environment')
  else if (cmd === 'vars-global') flowRef.value && flowRef.value.toggleVariablesPanel('global')
}

// 列表头部窄屏分层降级：先把状态筛选合并为下拉，仍不够再把搜索框收成图标（点击展开为整行搜索）
const listHeaderRef = ref(null)
const listHeaderSize = useHeaderCompact(listHeaderRef, { md: 1050, sm: 880, xs: 500 })
const listSearchOpen = ref(false)
const listSearchInputRef = ref(null)
const toggleListSearch = () => {
  listSearchOpen.value = !listSearchOpen.value
  if (listSearchOpen.value) nextTick(() => listSearchInputRef.value && listSearchInputRef.value.focus())
}
const closeListSearch = () => { listSearchOpen.value = false }
// 离开最窄档后收起搜索展开态，避免隐藏状态下残留
watch(listHeaderSize, (s) => { if (s !== 'xs') listSearchOpen.value = false })
// 状态筛选项（紧凑下拉用；与模板里的平铺按钮一一对应）
const STATUS_FILTERS = computed(() => [
  { key: 'all', label: t('flow.list.tabAll'), icon: Refresh, cls: '' },
  { key: 'normal', label: statusMeta(1).text, icon: CircleCheck, cls: 'btn-enable' },
  { key: 'deprecated', label: statusMeta(3).text, icon: CircleClose, cls: 'btn-disable' }
])
const activeStatus = computed(() => STATUS_FILTERS.value.find(o => o.key === selectedType.value) || STATUS_FILTERS.value[0])
const activeStatusLabel = computed(() => {
  const o = activeStatus.value
  const n = statusCounts.value[o.key]
  return o.label + (n ? ` (${n})` : '')
})
// 当前编辑的工作流ID
const currentWFId = ref(null)
// 当前编辑工作流的状态（1 正常 / 3 废弃）。废弃的流程不允许进入编辑（见 handleEditFlow），
// 这里留着是为了「编辑期间状态被别处改掉」时保存前能提前拦一下（后端同样会拒）
const currentWFStatus = ref(1)
// Flow组件引用
const flowRef = ref(null)
// 换 key 强制重建 Flow：等价于「退出编辑再进一次」，用于 Agent 改完流程图后重画画布
const flowRenderKey = ref(0)
// 是否有未保存修改
const isDirty = ref(false)
// 编辑状态
const isEditingName = ref(false)
const editName = ref('')
const nameInputRef = ref(null)
// 描述走弹窗编辑：头部那行只有 12px 且单行省略，原位输入框对长描述不可用
const descDialogVisible = ref(false)
const descDraft = ref('')
// 打开时的原始名字：改名会改变对外工具名（local__<name>），保存前要据此提示。
// 新建流程时为空 —— 没有「旧名」也就没有对外改名的风险。
const originalWFName = ref('')
// 表单数据
const instanceProps = ref({
  name: '',
  diagram: '',
  description: '',
  arguments: '',
  outputs: '',
  env_vars: '',
  flow_vars: '',
  timeout: 300,
  max_exec_count: -1,
  store_runs: true,
  session_memory: true
})

// 打开新增工作流抽屉
const addFlow = () => {
  // 重置当前编辑的工作流ID
  currentWFId.value = null
  currentWFStatus.value = 1
  originalWFName.value = ''
  // 重置表单
  instanceProps.value = {
    name: '',
    diagram: '',
    description: '',
    arguments: '',
    outputs: '',
    env_vars: '',
    flow_vars: '',
    timeout: 300,
    max_exec_count: -1,
    store_runs: true,
    session_memory: true
  }
  // 进入全屏模式
  fullScreenMode.value = true
}

// 把后端返回的完整定义灌进编辑器（首次打开与「已打开时刷新」共用）。
const applyFlowDetail = (wfData) => {
  // 设置当前编辑的工作流ID / 状态（以后端返回为准，避免外部入口漏设）
  currentWFId.value = wfData.id
  currentWFStatus.value = wfData.status || 1
  // 记下原名：改名会改掉对外工具名（local__<name>），保存前据此提示
  originalWFName.value = wfData.name || ''
  // 填充表单数据（使用完整的后端数据）
  instanceProps.value = {
    id: wfData.id,
    name: wfData.name || '',
    diagram: wfData.diagram || '',
    description: wfData.description || '',
    arguments: wfData.arguments || '',
    outputs: wfData.outputs || '',
    env_vars: wfData.env_vars || '',
    flow_vars: wfData.flow_vars || '',
    timeout: wfData.timeout ?? -1,
    max_exec_count: wfData.max_exec_count ?? -1,
    store_runs: wfData.store_runs !== false,
    session_memory: wfData.session_memory !== false
  }
  // 版本状态以后端为准（头部「v3 / 未发布 / 有改动」不能拿本地状态糊弄）
  releasedVersion.value = wfData.current_version || 0
  draftDirty.value = !!wfData.dirty
  loadVersions()
}

// 拉一次最新定义。失败由请求层按状态码 + 业务码抛错，这里只把 null 当「读不到」。
const fetchFlowDetail = async (flowId) => {
  if (!getToken()) return null
  // 失败一律 return null（调用方都按 null 处理），原因由请求层翻译后直接说出来
  try {
    const data = await api.request(`${adminApi.flows.base}${flowId}`)
    if (!data.data) {
      ElMessage.error(t('flow.save.loadFailed'))
      return null
    }
    return data.data
  } catch (e) {
    ElMessage.error(e.message || t('flow.save.loadFailed'))
    return null
  }
}

// ===== 版本 =====
// 正式入口（MCP / RPC / 其它流程直调）只运行 is_current 那一版，草稿只在「试运行」里生效。
// 所以头部要一直显示「现在是第几版」，否则用户改完画布会误以为线上已经变了。
const versions = ref([])
const versionPanelVisible = ref(false)
const versionLoading = ref(false)
const releasing = ref(false)
const unreleasing = ref(false)
const rollingBack = ref(0)
const applyingVersion = ref(0)
const deletingVersion = ref(0)

// 服务端算好的版本状态（GetFlow 返回的 current_version / dirty），
// 比自己从版本列表里推更可靠：发布、保存之后它和脏标记要一起变。
const releasedVersion = ref(0)
const draftDirty = ref(false)

const currentVersion = computed(() => versions.value.find(v => v.is_current) || null)
const currentVersionLabel = computed(() => {
  if (!releasedVersion.value) return t('flow.list.unpublished')
  return draftDirty.value
    ? t('flow.release.draftDirty', { version: releasedVersion.value })
    : `v${releasedVersion.value}`
})
const versionTip = computed(() => {
  if (!releasedVersion.value) return t('flow.release.notReleasedTip')
  if (draftDirty.value) return t('flow.release.dirtyTip', { version: releasedVersion.value })
  return t('flow.release.currentTip', { version: releasedVersion.value })
})

// Three-state line at the top of the panel: the same source as the header badge (releasedVersion / draftDirty), spelled
// out as a full sentence - the badge can only show "v3" or "v3 · 有改动"
const versionStatusLine = computed(() => {
  if (!releasedVersion.value) return t('flow.versionPanel.statusUnreleased')
  return draftDirty.value
    ? t('flow.versionPanel.statusDirty', { version: releasedVersion.value })
    : t('flow.versionPanel.statusClean', { version: releasedVersion.value })
})

// 只刷新版本状态，不动画布（保存后调用：内容已经落库，但还没发布）
const refreshVersionState = async () => {
  if (!currentWFId.value) return
  try {
    const wfData = await fetchFlowDetail(currentWFId.value)
    if (!wfData) return
    releasedVersion.value = wfData.current_version || 0
    draftDirty.value = !!wfData.dirty
  } catch {
    // 版本状态拿不到不影响主流程，保持原值
  }
}

const fmtVersionTime = (value) => (value ? (formatDateTime(value) || '—') : '—')

// A business failure is a 400 carrying `error` (same envelope as fetchFlowDetail); the request layer throws it.
const versionRequest = async (url, options = {}) => {
  if (!getToken()) throw new Error(t('flow.save.notSignedIn'))
  // 业务失败由请求层抛（message 已翻译），调用方照旧 try/catch
  const data = await api.request(url, options)
  return data.data
}

// Read-only preview of one version: the frozen graph (drawn by the canvas in readonly mode) plus a right-hand column with
// two tabs - the version's definition, and the properties of whichever node the user clicked.
const previewVisible = ref(false)
const previewVersion = ref(0)
const previewLoading = ref(false)
const previewData = ref(null)
const previewSideTab = ref('info')
const previewSideOpen = ref(true)
const previewNode = ref(null)

// The canvas owns "which node", this dialog owns "where it is shown": a click switches to the node tab, clicking the pane
// goes back to the summary. A `null` node means the inspector is empty, not that the tab should disappear.
const onPreviewNodeInspect = (node) => {
  previewNode.value = node || null
  previewSideTab.value = node ? 'node' : 'info'
  // A node click is the one gesture that always means "show me that node", so it brings a collapsed column back. A pane
  // click leaves the column alone: hiding it was the reader's own choice, and reopening on every empty click would undo it.
  if (node) previewSideOpen.value = true
}

const doViewVersion = async (v) => {
  previewVersion.value = v.version
  previewData.value = null
  previewSideTab.value = 'info'
  previewSideOpen.value = true
  previewNode.value = null
  previewVisible.value = true
  previewLoading.value = true
  try {
    previewData.value = await versionRequest(adminApi.flows.version(currentWFId.value, v.version))
  } catch (error) {
    ElMessage.error(error.message || t('flow.versionPanel.viewLoadFailed'))
  } finally {
    previewLoading.value = false
  }
}

// Variables are declared as { name: { type, ... } }: list them as chips carrying the declared type, which is what "what
// did this version declare" means. Values of environment variables never leave the backend.
const previewVarList = (vars) => {
  const map = vars && typeof vars === 'object' && !Array.isArray(vars) ? vars : {}
  return Object.keys(map).map((n) => ({ name: n, type: (map[n] && map[n].type) || '' }))
}
const previewFlowVars = computed(() => previewVarList(previewData.value?.flow_vars))
const previewEnvVars = computed(() => previewVarList(previewData.value?.env_vars))
// `''` rather than a placeholder string: the template decides between the scrolling box and the muted "none" line.
const previewArgs = computed(() => {
  const a = previewData.value?.arguments
  const empty = !a || (Array.isArray(a) ? !a.length : typeof a === 'object' && !Object.keys(a).length)
  return empty ? '' : JSON.stringify(a, null, 2)
})
// -1 is the start node's "this limit is switched off" sentinel - the run then falls back to the system cap. Printing the
// sentinel reads as a real limit of -1.
const previewLimitText = (n) => (n === -1 || n === null || n === undefined
  ? t('flow.versionPanel.viewLimitUnset')
  : String(n))
const previewBoolText = (v) => (v ? t('flow.versionPanel.viewBoolYes') : t('flow.versionPanel.viewBoolNo'))

// What the read-only canvas consumes: the same shape the editor's instanceProps has, filled from the frozen version.
// No `id`: in readonly mode the canvas must not attach to the live debug channel, and an absent id keeps that structural
// rather than relying on the guard alone.
const previewDefinition = computed(() => {
  const d = previewData.value
  if (!d) return {}
  return {
    name: d.name,
    description: d.description,
    diagram: d.diagram,
    arguments: d.arguments,
    env_vars: d.env_vars,
    flow_vars: d.flow_vars,
    timeout: d.timeout,
    max_exec_count: d.max_exec_count,
    store_runs: d.store_runs,
    session_memory: d.session_memory
  }
})

// The frozen version row in the shape PropsPanel's start-node form expects (it reads limits, not the version record).
const previewLimits = computed(() => ({
  timeout: previewData.value?.timeout ?? -1,
  max_exec_count: previewData.value?.max_exec_count ?? -1,
  store_runs: previewData.value?.store_runs !== false,
  session_memory: previewData.value?.session_memory !== false
}))

const loadVersions = async () => {
  if (!currentWFId.value) {
    versions.value = []
    return
  }
  versionLoading.value = true
  try {
    const data = await versionRequest(adminApi.flows.versions(currentWFId.value))
    versions.value = data?.versions || []
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    versionLoading.value = false
  }
}

const openVersionPanel = async () => {
  if (!currentWFId.value) {
    ElMessage.warning({ message: t('flow.save.saveFirstForVersion'), duration: 3000 })
    return
  }
  // 再点一次按钮就收起（外面那层 document 监听排除了按钮本身，所以这里自己 toggle）
  if (versionPanelVisible.value) {
    versionPanelVisible.value = false
    return
  }
  // 与「试运行」互斥：两个都是右侧浮层，同时开会叠在一起
  flowRef.value?.closeRunPanel?.()
  versionPanelVisible.value = true
  await loadVersions()
}

// The version panel is a "look and leave" float: pressing anywhere outside it puts it away - mousedown rather than
// click, so it goes on press and a canvas drag is left alone.
// Excluded: the panel itself, the button that opens it (that one toggles, see openVersionPanel), and the confirm / toast
// overlays Element Plus teleports to body - pressing a confirmation must not also drop the panel under it.
// Bound in the CAPTURE phase: the canvas and its nodes stop mousedown / pointerdown propagation (dragging, resizing,
// handles), so a bubble listener on document never sees a press on a node - which is where people press most.
const onDocMouseDownCloseVersionPanel = (e) => {
  const target = e.target
  if (!(target instanceof Element)) return
  if (target.closest('.version-panel, .version-btn, .el-overlay, .el-message-box, .el-message')) return
  versionPanelVisible.value = false
}

watch(versionPanelVisible, (visible) => {
  if (visible) document.addEventListener('mousedown', onDocMouseDownCloseVersionPanel, true)
  else document.removeEventListener('mousedown', onDocMouseDownCloseVersionPanel, true)
})

onUnmounted(() => {
  document.removeEventListener('mousedown', onDocMouseDownCloseVersionPanel, true)
})

const doRelease = async () => {
  // 发布冻结的是「已保存」的内容：有未保存改动时先保存，否则发出去的不是眼前这份
  if (isDirty.value) {
    ElMessage.warning({ message: t('flow.save.dirtyBeforePublish'), duration: 3000 })
    return
  }
  // Ask for the note first: the dialog also states that publishing takes effect immediately, which the panel's inline
  // input said nowhere. MaxNoteLen is 200 runes server-side (versions.NormalizeNote) - checked here so a long note does
  // not fail after the dialog has closed.
  let note = ''
  try {
    const r = await ElMessageBox.prompt(t('flow.versionPanel.releasePrompt'), t('flow.versionPanel.releaseTitle'), {
      confirmButtonText: t('flow.versionPanel.publish'),
      cancelButtonText: t('common.cancel'),
      inputPlaceholder: t('flow.versionPanel.notePlaceholder'),
      inputValidator: (value) => (value || '').length <= 200 || t('flow.versionPanel.noteTooLong')
    })
    note = (r.value || '').trim()
  } catch {
    return // cancelled
  }
  releasing.value = true
  try {
    await versionRequest(adminApi.flows.versions(currentWFId.value), {
      method: 'POST',
      body: { note }
    })
    await loadVersions()
    await refreshVersionState()
    ElMessage.success({
      message: t('flow.save.published', { version: currentVersion.value?.version ?? '' }),
      duration: 2500
    })
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    releasing.value = false
  }
}

// Unrelease takes the current version off production by clearing is_current only.
// Official calls then report "unreleased"; the history, the canvas and the endpoints stay, and deleting the flow
// requires this first.
const doUnrelease = async () => {
  const version = releasedVersion.value
  try {
    await ElMessageBox.confirm(
      t('flow.save.unreleaseConfirm', { version }),
      t('flow.save.unreleaseTitle', { version }),
      { type: 'warning', confirmButtonText: t('flow.versionPanel.unrelease'), cancelButtonText: t('common.cancel') }
    )
  } catch {
    return
  }
  unreleasing.value = true
  try {
    await versionRequest(adminApi.flows.unrelease(currentWFId.value), { method: 'POST', body: {} })
    await loadVersions()
    await refreshVersionState()
    ElMessage.success({ message: t('flow.save.unreleased', { version }), duration: 2500 })
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    unreleasing.value = false
  }
}

// 切到线上：只改「正在跑的是哪一版」，画布草稿一动不动
const doSwitchVersion = async (v) => {
  try {
    await ElMessageBox.confirm(
      t('flow.save.switchConfirm', { version: v.version }),
      t('flow.save.switchConfirmTitle', { version: v.version }),
      { type: 'warning', confirmButtonText: t('flow.versionPanel.switchToOnline'), cancelButtonText: t('common.cancel') }
    )
  } catch {
    return
  }
  rollingBack.value = v.version
  try {
    await versionRequest(adminApi.flows.rollback(currentWFId.value, v.version), {
      method: 'POST',
      body: {}
    })
    await loadVersions()
    await refreshVersionState()
    ElMessage.success({ message: t('flow.save.switched', { version: v.version }), duration: 2500 })
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    rollingBack.value = 0
  }
}

// 载入画布：只改草稿，线上不动；载入后是「有改动」，要发布才生效
const doApplyVersion = async (v) => {
  // 载入当前版本 = 丢掉草稿、回到线上那一份；载入旧版本 = 以旧版本为起点继续改
  const tip = v.is_current
    ? t('flow.save.loadConfirmDirty', { version: v.version })
    : t('flow.save.loadConfirmClean', { version: v.version })
  try {
    await ElMessageBox.confirm(tip, t('flow.save.loadTitle', { version: v.version }), {
      type: 'warning',
      confirmButtonText: t('flow.versionPanel.loadToCanvas'),
      cancelButtonText: t('common.cancel')
    })
  } catch {
    return
  }
  applyingVersion.value = v.version
  try {
    await versionRequest(adminApi.flows.applyVersion(currentWFId.value, v.version), {
      method: 'POST',
      body: {}
    })
    // 画布以服务端为准：载入改的是工作副本，本地画布必须跟着重建
    const wfData = await fetchFlowDetail(currentWFId.value)
    if (wfData) applyFlowDetail(wfData)
    await nextTick()
    flowRef.value?.snapshotDiagram?.()
    ElMessage.success({
      message: v.is_current
        ? t('flow.save.loadedDirty', { version: v.version })
        : t('flow.save.loadedClean', { version: v.version }),
      duration: 2500
    })
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    applyingVersion.value = 0
  }
}

// 删除历史版本：只清历史行，线上（当前版本）与画布都不动。
// 当前版本按钮上不出现，接口侧也会拦（ErrCannotDeleteCurrentVersion）。
const doDeleteVersion = async (v) => {
  try {
    await ElMessageBox.confirm(
      t('flow.save.deleteVersionConfirm', { version: v.version }),
      t('flow.save.deleteVersionTitle', { version: v.version }),
      { type: 'warning', confirmButtonText: t('flow.versionPanel.delete'), cancelButtonText: t('common.cancel') }
    )
  } catch {
    return
  }
  deletingVersion.value = v.version
  try {
    // DELETE 不带 body；versionRequest 只负责把后端业务码翻成异常
    await versionRequest(adminApi.flows.deleteVersion(currentWFId.value, v.version), {
      method: 'DELETE'
    })
    await loadVersions()
    ElMessage.success({ message: t('flow.save.versionDeleted', { version: v.version }), duration: 2500 })
  } catch (error) {
    ElMessage.error(error.message)
  } finally {
    deletingVersion.value = 0
  }
}

// Flow 换 key 后新旧实例会交接一下，等新实例的 ref 就绪再动它
const waitForFlowRef = async (tries = 20) => {
  for (let i = 0; i < tries; i++) {
    if (flowRef.value) return true
    await new Promise(r => setTimeout(r, 50))
  }
  return false
}

// 编辑器已经开着这条工作流时，按服务端最新定义重画。
// 之前这里只定位不刷新，画布留的还是内存里的旧 nodes：Agent 新增的看不到、删掉的还在，
// 必须退出重进才正常 —— 漏的就是这一步。
// 会话联动一律直接刷新：用户在对话里让 Agent 改流程，画布就该以服务端为准，
// 不再弹「是否放弃未保存改动」的确认（本地未保存的改动会被丢弃）。
//
// 重画方式改成「换 key 重建」：增量刷新（Flow 的 diagram watch 里重建 nodes/edges）实测会
// 残留旧布局 —— 容器尺寸与边锚点跟新数据对不上；重新挂载与「退出编辑再进一次」完全等价。
const refreshOpenFlow = async (instance, focusNodeId = '') => {
  try {
    const wfData = await fetchFlowDetail(instance.id)
    if (!wfData) return
    applyFlowDetail(wfData)
    // 同一个 tick 内换 key：老实例卸载，新实例带着新 instanceProps 直接挂载
    flowRenderKey.value += 1
    await nextTick()
    await waitForFlowRef()
    // 等首帧把节点尺寸量完（容器组件会自己撑一下）再重置「未保存」基线
    await new Promise(r => setTimeout(r, 200))
    flowRef.value?.snapshotDiagram?.()
    if (focusNodeId) flowRef.value?.focusNode(String(focusNodeId))
  } catch (error) {
    ElMessage.error(error.message)
    if (focusNodeId) flowRef.value?.focusNode(String(focusNodeId))
  }
}

// 处理编辑工作流
// focusNodeId：会话里改了某个节点时带过来的定位目标（空 = 只打开工作流）。
const handleEditFlow = async (instance, focusNodeId = '') => {
  // 废弃（status=3）不可进入编辑（后端 UpdateFlow 同样会拦截写入）。
  // 「锁定」态已取消：线上由版本管理，改草稿不影响线上，不需要再挡编辑
  if ((instance.status || 1) === 3) {
    ElMessage.warning({ message: t('flow.save.deprecatedCannotEdit', { name: instance.name }), duration: 3000 })
    return
  }
  // 已经在这个工作流的编辑页：Agent 可能刚改过服务端 diagram，必须重新拉一次再定位
  if (fullScreenMode.value && String(currentWFId.value) === String(instance.id)) {
    await refreshOpenFlow(instance, focusNodeId)
    return
  }
  currentWFStatus.value = instance.status || 1
  try {
    const wfData = await fetchFlowDetail(instance.id)
    if (!wfData) return
    applyFlowDetail(wfData)
    // 进入全屏模式
    fullScreenMode.value = true
    // 会话联动：等 Flow 挂载后定位到被改的节点（Flow 内部还会重试等 diagram 渲染完）
    if (focusNodeId) {
      await nextTick()
      flowRef.value?.focusNode(String(focusNodeId))
    }
  } catch (error) {
    ElMessage.error(error.message)
  }
}

// 开始编辑名字
const startEditName = () => {
  editName.value = instanceProps.value.name || ''
  isEditingName.value = true
  nextTick(() => {
    nameInputRef.value?.focus()
  })
}

// 保存名字编辑
const saveEditName = () => {
  // A cancel has already cleared the flag: keep the untouched name even if a blur still fires
  if (!isEditingName.value) return
  instanceProps.value.name = editName.value.trim() || (currentWFId.value ? t('flow.list.editFlow') : t('flow.list.newFlow'))
  isEditingName.value = false
}

// ESC 取消改名：与「保存」相反，改了一半的名字直接丢弃
const cancelEditName = () => {
  isEditingName.value = false
}

// 点头部描述那行：打开大框编辑
const openDescDialog = () => {
  descDraft.value = instanceProps.value.description || ''
  descDialogVisible.value = true
}

// 只改本地表单，落库仍走「保存」—— 这样不会绕过废弃态与「未保存」提示
const confirmDescDialog = () => {
  const next = (descDraft.value || '').trim()
  if (!next) {
    ElMessage.warning({ message: t('flow.descDialog.empty'), duration: 3000 })
    return
  }
  instanceProps.value.description = next
  descDialogVisible.value = false
}

// Pre-save static check state. The findings arrive from the backend (shared/flowcheck), so this file holds only the
// presentation: how a code / node_id / path turns into a sentence, and whether the author may go on.
const checkDialogVisible = ref(false)
const checkFindings = ref([])
const checkErrorCount = ref(0)
// Node id -> label, built when the check runs so a rename made just before saving is reflected in the list.
const checkLabels = ref({})
// Resolver of the promise handleSave awaits; the dialog only decides "run the write or not".
let checkSettle = null
// The finding set the author already said "save anyway" to. Saving is frequent on a canvas, and asking the same question
// again is how a dialog starts being clicked without being read.
let confirmedCheckSignature = ''

const checkDialogTitle = computed(() => (checkErrorCount.value
  ? t('flow.check.titleError', { count: checkErrorCount.value })
  : t('flow.check.titleWarning', { count: checkFindings.value.length })))

// checkCodeText falls back to one generic line: a newer backend may add a code before this bundle knows its wording.
const checkCodeText = (f) => (te(`flow.check.code.${f.code}`)
  ? t(`flow.check.code.${f.code}`)
  : t('flow.check.code.unknown'))

// checkWhere names the node (by label, what the author sees on the canvas) and the config path inside it.
const checkWhere = (f) => {
  const parts = []
  if (f.node_id) parts.push(t('flow.check.where', { node: checkLabels.value[f.node_id] || f.node_id }))
  if (f.path) parts.push(f.path)
  return parts.join(' · ')
}

// checkSignature identifies one finding set for one flow: same set = the author already answered this question.
const checkSignature = (findings) => {
  const items = findings
    .map((f) => [f.severity, f.code, f.node_id || '', f.path || ''].join('|'))
    .sort()
  return `${currentWFId.value || 'new'}::${items.join(';')}`
}

// settleCheck resolves the pending save; the dialog's @closed covers closing with X / ESC.
const settleCheck = (go) => {
  checkDialogVisible.value = false
  const fn = checkSettle
  checkSettle = null
  if (fn) fn(go)
}

// focusFinding turns a dialog row into a jump: this save is dropped (the author is going to fix something), the dialog
// closes, and the canvas selects the node with its settings panel open - the same move a badge click makes.
const focusFinding = (f) => {
  if (!f?.node_id) return
  const target = f.node_id
  settleCheck(false)
  nextTick(() => flowRef.value?.focusNode?.(target))
}

// requestFindings asks the backend for the static findings of one diagram.
//
// null means "no answer" (signed out, endpoint down, an error body): the caller treats that as "do not judge", never as
// "clean" - a check that cannot run must not turn into a save that silently skips it.
const requestFindings = async (diagramData) => {
  if (!getToken()) return null
  try {
    const res = await api.request(adminApi.flows.validate, {
      method: 'POST',
      body: { diagram: JSON.stringify(diagramData) }
    })
    const data = res?.data
    if (!data) return null
    return {
      findings: Array.isArray(data.findings) ? data.findings : [],
      errorCount: Number(data.error_count || 0)
    }
  } catch {
    return null
  }
}

// The canvas paints a badge on every node that has findings, so the check also runs while editing (debounced: a drag
// emits a change per pointer event, and each check posts the whole diagram).
const nodeFindings = ref([])
let findingsTimer = null
// Two checks can be in flight if the author edits again while one is answering; only the newest may paint.
let findingsSeq = 0

const refreshFindings = async () => {
  findingsTimer = null
  if (!fullScreenMode.value) return
  const diagramData = flowRef.value?.getDiagramData?.()
  if (!diagramData) return
  const seq = ++findingsSeq
  const res = await requestFindings(diagramData)
  if (res && seq === findingsSeq) nodeFindings.value = res.findings
}

const scheduleFindings = () => {
  if (!fullScreenMode.value) return
  if (findingsTimer) clearTimeout(findingsTimer)
  findingsTimer = setTimeout(refreshFindings, 800)
}

onUnmounted(() => {
  if (findingsTimer) clearTimeout(findingsTimer)
})

// runSaveCheck asks the backend for the same findings before writing anything.
//
// It never blocks on its own failure: an unreachable check must not become "you cannot save". It resolves true (write) /
// false (the author said cancel).
const runSaveCheck = async (diagramData) => {
  const res = await requestFindings(diagramData)
  if (!res) return true
  const { findings, errorCount } = res
  // Keep the badges in step with what this save is about to write, whether or not the dialog is shown.
  nodeFindings.value = findings
  if (!findings.length && !errorCount) return true

  const signature = checkSignature(findings)
  if (signature === confirmedCheckSignature) return true

  const labels = {}
  for (const n of diagramData?.nodes || []) {
    if (n?.id) labels[n.id] = n.data?.label || n.id
  }
  checkLabels.value = labels
  checkFindings.value = findings
  checkErrorCount.value = errorCount
  return new Promise((resolve) => {
    checkSettle = (go) => {
      // Only "save anyway" is an answer to this exact set; cancelling means the list is still to be dealt with.
      if (go) confirmedCheckSignature = signature
      resolve(go)
    }
    checkDialogVisible.value = true
  })
}

// 处理返回
const handleBack = () => {
  fullScreenMode.value = false
  currentWFId.value = null
  // 重置表单
  instanceProps.value = {
    name: '',
    diagram: '',
    description: '',
    arguments: '',
    outputs: '',
    env_vars: '',
    flow_vars: '',
    timeout: 300,
    max_exec_count: -1,
    store_runs: true,
    session_memory: true
  }
  // The badges belong to the diagram that was open; the next flow starts from its own findings.
  nodeFindings.value = []
  findingsSeq++ // an answer still in flight must not paint onto the next flow
  if (findingsTimer) clearTimeout(findingsTimer)
  findingsTimer = null
  // 编辑器里可能新建 / 收回过端点，卡片上的端点与状态要整表刷新才准
  fetchflows()
}

// Leaving the editor: ESC and the back button share this. Ask first when the canvas has unsaved edits —
// the key is easy to hit by accident, and silently dropping the draft costs more than one extra click.
const handleBackGuarded = async () => {
  if (isDirty.value) {
    try {
      await ElMessageBox.confirm(
        t('common.leaveUnsavedConfirm'),
        t('common.leaveUnsavedTitle'),
        { type: 'warning', confirmButtonText: t('common.leave'), cancelButtonText: t('common.cancel') }
      )
    } catch {
      return
    }
  }
  handleBack()
}

// The pages sit inside <keep-alive>: switching to another page only deactivates this one, so its ESC
// entries have to step aside or a press somewhere else would pop this editor's leave prompt.
const pageActive = ref(true)
onActivated(() => { pageActive.value = true })
onDeactivated(() => { pageActive.value = false })

// ESC walks out one layer at a time: every panel / menu above registers its own stack entry, so this
// entry only answers once they are all closed.
// - skipWhenEditable: while renaming in the header, ESC belongs to the input;
// - enabled: only while this page is the one on screen, and only when the description / pre-save-check
//   el-dialogs are closed (useEscClose also steps aside while any el-overlay is open).
useEscClose(() => fullScreenMode.value && pageActive.value, handleBackGuarded, {
  skipWhenEditable: true,
  enabled: () => !descDialogVisible.value && !checkDialogVisible.value
})

// The version panel is hand-drawn (no el-drawer, so no built-in ESC): give it the same way out
useEscClose(() => versionPanelVisible.value && pageActive.value, () => { versionPanelVisible.value = false })

// 端点面板状态
const exposeDrawerVisible = ref(false)
const currentExposeWF = ref(null)

// 端点变更后局部更新对应卡片的端点显示（不刷新整个列表）。
// 端点数据在端点面板内部，这里只接收快照，避免把 exposedEndpoints 提到父级。
const syncCardEndpoints = (wfId, endpoints) => {
  const target = flowsList.value.find(item => String(item.id) === String(wfId))
  if (!target) return
  target.endpoints = endpoints
}

// 打开端点面板：只负责「定住是哪一个 + 打开面板」，
// 端点加载与表单初值由面板自己的力量在 onMounted 里做。
const handleExposeWF = (instance) => {
  const wf = instance || { ...instanceProps.value, id: currentWFId.value }
  if (!wf.id) {
    ElMessage.error({ message: t('flow.save.saveFirstForEndpoints'), duration: 3000, offset: 20, showClose: true })
    return
  }
  currentExposeWF.value = wf
  exposeDrawerVisible.value = true
}

// 试运行（只开面板，真正执行是面板里的「运行」按钮）
const openRunPanel = () => {
  flowRef.value?.toggleRunPanel()
}

// 保存工作流
// 保存工作流。
// 返回值：保存成功 → 工作流 id；校验不过或保存失败 → null。
// 「新建未保存就点运行」要靠这个返回值判断（见 RunPanel 的 onRun），
// 所以不能再是 void —— 否则调用方拿到 undefined，分不清「失败」和「还没到那一步」。
// 当前工作流是否有端点对外开放：保存前提醒用。
// 数据取 instanceProps.endpoints，缺失时回落到列表里同 id 的那一项。
// 注意：端点对外开放**不影响**状态（见 shared/models 的状态注释），所以它不会被状态挡在门外。
const hasExposedEndpoint = computed(() => {
  const props = instanceProps.value?.endpoints
  const eps = Array.isArray(props) && props.length
    ? props
    : (flowsList.value.find(f => String(f.id) === String(currentWFId.value))?.endpoints || [])
  return Array.isArray(eps) && eps.some(e => e && e.exposed)
})

const handleSave = async () => {
  // 编辑期间被别处切成了废弃：后端也会拦，这里提前给一句能纠正的提示
  if (currentWFStatus.value === 3) {
    ElMessage.warning({ message: t('flow.save.deprecatedBeforeSave', { status: statusMeta(1).text }), duration: 3000 })
    return null
  }
  const flowName = (instanceProps.value.name || '').trim()
  if (!flowName) {
    ElMessage.error({
      message: t('flow.save.nameRequired'),
      duration: 3000,
      offset: 20,
      showClose: true
    })
    return null
  }
  // 名称规则：字母或数字开头，后续只允许字母数字横线，≤64。
  // 不是起名洁癖：这个名字就是端点名，也就是 MCP 的 tool.name 与 agent 侧的
  // local__<name>，后者只认 ASCII —— 中文写描述。
  if (!NAME_RE.test(flowName)) {
    ElMessage.error({
      message: t('flow.save.nameInvalid'),
      duration: 5000,
      offset: 20,
      showClose: true
    })
    return null
  }
  instanceProps.value.name = flowName

  // 端点已对外开放：保存会立即影响线上调用方，先提醒一次（不是禁止，确认即可继续）。
  // 改名还要多说一句 —— 对外工具名会跟着变，外部接入方得同步更新。
  if (hasExposedEndpoint.value) {
    const renamed = !!currentWFId.value && !!originalWFName.value && flowName !== originalWFName.value
    try {
      await ElMessageBox.confirm(
        renamed
          ? t('flow.save.renameExposedConfirm', { old: originalWFName.value, new: flowName })
          : t('flow.save.exposedSaveConfirm'),
        renamed ? t('flow.save.renameExposedTitle') : t('flow.save.exposedTitle'),
        { confirmButtonText: t('flow.save.confirmSave'), cancelButtonText: t('common.cancel'), type: 'warning' }
      )
    } catch {
      return null
    }
  }

  try {
    if (!getToken()) {
      ElMessage.error({
        message: t('flow.save.notSignedIn'),
        duration: 5000,
        offset: 20,
        showClose: true
      })
      return null
    }

    const diagramData = flowRef.value?.getDiagramData?.() || { nodes: [], edges: [] }
    // Static check before the write: the same findings the agent gets from validate_flow. Errors are shown as such but
    // the author may still save - a draft is allowed to be half-built (the server keeps the hard invariants).
    if (!(await runSaveCheck(diagramData))) return null
    const flowArguments = flowRef.value?.getFlowArguments?.() || {}
    const flowLimits = flowRef.value?.getFlowLimits?.() || {}
    const flowVariables = flowRef.value?.getFlowVariables?.() || {}
    const environmentVariables = flowRef.value?.getEnvironmentVariables?.() || {}
    // instanceProps.value.diagram = JSON.stringify(diagramData) // 不更新本地 props，避免触发 watch 刷新界面

    let url, method
    if (currentWFId.value) {
      url = `${adminApi.flows.base}${currentWFId.value}`
      method = 'PUT'
    } else {
      url = adminApi.flows.create
      method = 'POST'
    }

    const data = await api.request(url, {
      method,
      body: {
        name: instanceProps.value.name,
        diagram: JSON.stringify(diagramData),
        description: instanceProps.value.description,
        arguments: flowArguments,
        env_vars: environmentVariables,
        flow_vars: flowVariables,
        timeout: flowLimits.timeout ?? -1,
        max_exec_count: flowLimits.max_exec_count ?? -1,
        store_runs: flowLimits.store_runs !== false,
        session_memory: flowLimits.session_memory !== false
      }
    })

    ElMessage.success({
      message: currentWFId.value ? t('flow.save.savedUpdated') : t('flow.save.savedCreated'),
      duration: 700
    })
    // 新建成功后必须把 id 回写进 instanceProps：试运行面板的 flowId 取自它
    // （Flow.vue 里 :flow-id="props.instanceProps?.id"）。只更新 currentWFId 的话，
    // 界面显示「创建成功」，但点运行会报「缺少工作流实例 ID（flowId）」。
    // 回写后 Flow.vue 的 watch(props.instanceProps.id) 会顺带同步调试通道的 flowId 与断点。
    // 更新分支的响应也带 id；两个分支都兜住，返回值才稳定
    const savedId = data.data?.id || currentWFId.value
    if (!currentWFId.value && savedId) {
      currentWFId.value = savedId
    }
    if (savedId && instanceProps.value.id !== savedId) {
      instanceProps.value = { ...instanceProps.value, id: savedId }
    }
    // 保存成功后刷新画布的「未保存修改」基线
    flowRef.value?.snapshotDiagram?.()
    // 名字已落库：后续再改一次时的对比基准要跟着走，否则同一处改动会重复弹窗提示
    originalWFName.value = flowName
    fetchflows()
    // 保存只改工作副本：头部要立刻显示「v3 · 有改动」，提示还没发布
    refreshVersionState()
    return savedId || null
  } catch (error) {
    ElMessage.error({
      message: t('flow.save.saveFailedReason', { msg: error.message || t('flow.save.saveFailed') }),
      duration: 5000,
      offset: 20,
      showClose: true
    })
    return null
  }
}

// 「运行前确保已保存」：新建工作流还没落库时，试运行面板点「运行」会先调它拿 id。
// RunPanel 是 Flow.vue 的子组件，这里的 provide 对整条后代链可见，不必逐层转交。
provide('ensureFlowSaved', handleSave)

// 选择类型
const selectType = (type) => {
  selectedType.value = type
  fetchflows()
}

// 状态切换（两态）：1 正常 / 3 废弃。锁定态已取消（线上由版本管理）。
// 只有切「废弃」会由后端自动收回该工作流的全部端点对外（记录保留）；
// 切回「正常」不会收回端点 —— 端点对外与生命周期是两件事。
const handleSetWFStatus = async (instance, status) => {
  const meta = statusMeta(status)
  if (status === 3) {
    try {
      await ElMessageBox.confirm(
        t('flow.save.deprecateConfirm', { name: instance.name }),
        t('flow.save.confirmTitle'),
        { type: status === 1 ? 'info' : 'warning' }
      )
    } catch {
      return
    }
  }
  try {
    if (!getToken()) {
      ElMessage.error({ message: t('flow.save.notSignedIn'), duration: 5000, offset: 20, showClose: true })
      return
    }
    await api.request(adminApi.flows.status(instance.id), { method: 'PUT', body: { status } })
    instance.status = status
    ElMessage.success({ message: t('flow.save.statusChanged', { status: meta.text }), duration: 700 })
    await fetchflows()
  } catch (error) {
    ElMessage.error({ message: t('flow.save.updateFailedReason', { msg: error.message || t('flow.save.updateFailed') }), duration: 5000, offset: 20, showClose: true })
  }
}

// 获取工作流实例列表
const fetchflows = async () => {
  isLoading.value = true
  try {
    if (!getToken()) return

    const data = await api.request(adminApi.flows.base, { method: 'POST', body: { page: 1, limit: -1 } })
    flowsList.value = data.data.items || []
  } catch (error) {
    console.error(t('flow.save.loadListFailed'), error)
  } finally {
    isLoading.value = false
  }
}

// 处理编辑工作流


// 处理删除工作流
const handleDeleteFlow = (instance) => {
  // 弹出确认对话框
  ElMessageBox.confirm(
    t('flow.save.deleteConfirm', { name: instance.name }),
    t('flow.save.deleteConfirmTitle'),
    {
      confirmButtonText: t('common.confirm'),
      cancelButtonText: t('common.cancel'),
      type: 'warning'
    }
  ).then(async () => {
    try {
      if (!getToken()) {
        ElMessage.error({
        message: t('flow.save.notSignedIn'),
        duration: 5000,
        offset: 20,
        showClose: true
      })
        return
      }

      await api.request(`${adminApi.flows.base}/${instance.id}`, { method: 'DELETE' })
      ElMessage.success({
        message: t('flow.save.deleted'),
        duration: 700
      })
      // 刷新工作流列表
      fetchflows()
    } catch (error) {
      ElMessage.error({
        message: t('flow.save.deleteFailedReason', { msg: error.message || t('flow.save.deleteFailed') }),
        duration: 5000,
        offset: 20,
        showClose: true
      })
    }
  }).catch(() => {
    // 取消删除操作
  })
}

// 页面加载时获取工作流实例列表
onMounted(() => {
  fetchflows()
})

// 页面激活时获取工作流实例列表
onActivated(() => {
  fetchflows()
})
</script>

<style scoped>
.wf-instances {
  position: relative;
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  /* 保持 0：全屏编辑表单（.full-screen-form）是流内元素，若这里加内边距会把它整体缩小。
     列表页的 20px 留白改放在 .wf-instances-list-mode 上，与智能体/技能页视觉一致 */
  padding: 0px;
  background-color: #fafafa;
  overflow: hidden;
}

.wf-instances-list-mode {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 20px; /* 列表页四周留白（与 .agents / .agent-skills 的根容器留白等效） */
  overflow: hidden;
}

.full-screen-form {
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  background-color: #fafafa;
}

/* 高度锁 64px：与智能体 / 技能编辑页、工作台标签条（.wb-tabbar）同一套头部尺寸 */
.full-screen-header {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 8px;
  height: 64px;
  box-sizing: border-box;
  padding: 0 20px;
  border-bottom: 1px solid #f0f0f0;
  flex-shrink: 0; /* 锁死 64px：内容超高时不让头部被挤压（与 Agents / Skills 同口径） */
  min-width: 0;   /* 允许头部参与收缩，子项才能按档位收起 */
}

.header-actions {
  margin-right: 16px;
  flex-shrink: 0;
}

.header-actions .el-button {
  border-radius: 20px;
  height: 36px;
  padding: 0 16px;
}

.header-icon {
  font-size: 40px;
  color: #9dc4c4;
  flex-shrink: 0;
}

.header-name {
  font-size: 14px;
  font-weight: 600;
  color: #333;
}

.header-desc {
  font-size: 12px;
  color: #999;
}

.header-info {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  /* 占满按钮区之外的剩余宽度并允许压缩：名称/描述都靠这一层的宽度做单行省略，
     不收起来也不换行 —— 窗口变窄时文字是「越挤越短」，不是整行消失 */
  flex: 1 1 auto;
}

.header-name-wrapper, .header-desc-wrapper {
  cursor: pointer;
  min-width: 0;   /* 原来是 100px：父级变窄时子项会溢出、压到右侧按钮上 */
}

/* 单行省略：截断而不是溢出遮挡 */
.header-name, .header-desc {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.header-name:hover, .header-desc:hover {
  color: #1890ff;
}

.header-name-input {
  width: min(200px, 100%);
}

.header-name-input :deep(.el-input__wrapper) {
  border-radius: 4px;
  box-shadow: 0 0 0 1px #1890ff;
}

/* 描述弹窗里的说明行 */
.wf-desc-hint {
  margin-top: 8px;
  font-size: 12px;
  color: #909399;
  line-height: 1.5;
}

/* Pre-save check dialog: one line per finding, severity first, the location underneath */
.wf-check-title {
  font-size: 14px;
  font-weight: 600;
  line-height: 22px;
  color: #303133;
}

.wf-check-lead {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin-bottom: 12px;
  padding: 8px 10px;
  border-radius: 4px;
  font-size: 13px;
  line-height: 1.6;
}

.wf-check-lead .el-icon {
  flex: none;
  margin-top: 2px;
  font-size: 15px;
}

.wf-check-lead.is-error {
  background: #fef0f0;
  color: #c45656;
}

.wf-check-lead.is-warning {
  background: #fdf6ec;
  color: #b88230;
}

.wf-check-list {
  margin: 0;
  padding: 0;
  list-style: none;
  max-height: 340px;
  /* No horizontal bar: the text wraps instead, and a sideways scrollbar in a 600px dialog only hides the end of a line. */
  overflow-x: hidden;
  overflow-y: auto;
  /* The bar is invisible until the pointer is over the list: a permanent grey stripe in a small dialog reads as
     "something is broken". The gutter is reserved either way, so revealing the thumb does not reflow the list. */
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.wf-check-list:hover {
  scrollbar-color: rgba(144, 147, 153, 0.4) transparent;
}

.wf-check-list::-webkit-scrollbar {
  width: 6px;
}

.wf-check-list::-webkit-scrollbar-track {
  background: transparent;
}

.wf-check-list::-webkit-scrollbar-thumb {
  border-radius: 3px;
  background: transparent;
}

.wf-check-list:hover::-webkit-scrollbar-thumb {
  background: rgba(144, 147, 153, 0.4);
}

.wf-check-item {
  display: flex;
  gap: 8px;
  margin: 0 -6px;
  padding: 8px 6px;
  border-radius: 4px;
  border-top: 1px solid #f0f0f0;
  font-size: 13px;
  line-height: 1.5;
}

.wf-check-item:first-child {
  border-top: none;
}

/* A row with a node is a jump, so it has to look like one: pointer cursor plus a hover wash, no underline. */
.wf-check-item.is-link {
  cursor: pointer;
}

.wf-check-item.is-link:hover {
  background: #f5f7fa;
}

.wf-check-hint {
  margin-top: 10px;
  font-size: 12px;
  color: #909399;
}

.wf-check-sev {
  flex: none;
  height: 20px;
  padding: 0 6px;
  border-radius: 3px;
  background: #fdf6ec;
  color: #e6a23c;
  font-size: 12px;
  line-height: 20px;
}

.wf-check-item.error .wf-check-sev {
  background: #fef0f0;
  color: #f56c6c;
}

/* The body has to be allowed to shrink (flex items default to min-width:auto), otherwise one long token - a config key
   like code.script, a node id - pushes the row wider instead of wrapping. */
.wf-check-body {
  flex: 1;
  min-width: 0;
}

.wf-check-text {
  color: #303133;
  overflow-wrap: anywhere;
}

.wf-check-where {
  display: block;
  margin-top: 2px;
  font-size: 12px;
  color: #909399;
  overflow-wrap: anywhere;
}

.header-buttons {
  margin-left: auto;
  display: flex;
  gap: 8px;
  align-items: center;
  flex-shrink: 0;  /* 窄档下按钮组不被压缩（与 Agents / Skills 同口径） */
}

.dirty-indicator {
  font-size: 11px;
  color: #fff;
  background: #fa8c16;
  padding: 2px 12px;
  border-radius: 999px;
  white-space: nowrap;
}

.header-buttons .el-button {
  border-radius: 20px;
}

.header-action-btn {
  border-radius: 20px;
  height: 36px;
  padding: 0 16px;
}

/* 版本入口：未发布用暖色描边提醒「线上还跑不了」，发布后就是普通按钮 */
.version-btn {
  font-variant-numeric: tabular-nums;
  min-width: 68px;
}

.version-btn--draft {
  color: #d46b08;
  border-color: #ffd591;
  background: #fff7e6;
}

/* 已发布但有未发布的改动：与「未发布」区分——那是有版本只是落后，这是压根没有版本 */
.version-btn--dirty {
  color: #ad6800;
  border-color: #ffe58f;
  background: #fffbe6;
}

/* ===== version panel ===== */
/* Geometry copied from RunPanel's .run-panel: same place (right edge), same top-bottom gap, same radius and left shadow,
   so the two floats can replace each other without a jump. Width is the one deliberate difference, see below. */
.version-panel {
  position: absolute;
  z-index: 100;
  /* right leaves .full-screen-content's padding-right, so the panel's edge lines up with the canvas */
  right: 10px;
  top: 2%;
  bottom: 2%;
  /* Wider than RunPanel's 360: a row here carries four action buttons plus a status line and three hints, which at 360
     left the buttons crammed on one line with no breathing room. The run panel can be dragged wider by its left edge;
     this one is fixed. 420 matches the agent / tool version window. */
  width: 420px;
  background: #ffffff;
  border-radius: 8px 0 0 8px;
  box-shadow: -4px 0 20px rgba(0, 0, 0, 0.2);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.version-panel-header {
  flex-shrink: 0;
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 6px 16px;
  gap: 8px;
}

.version-panel-title {
  flex: 1;
  font-weight: 600;
  font-size: 14px;
  color: #000;
}

.version-panel-close {
  cursor: pointer;
  padding: 4px;
  border-radius: 4px;
  font-size: 16px;
  color: #666;
}

.version-panel-close:hover {
  background: #f0f0f0;
  color: #333;
}

.version-panel-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px;
  /* Same scrollbar treatment as the agent version window: reserve the gutter so the content cannot jump sideways */
  scrollbar-gutter: stable;
  scrollbar-width: thin;
}

/* Three-state line: the same grey box as the agent window's .version-status */
.ver-status {
  font-size: 12px;
  color: #606266;
  background: #f5f7fa;
  border-radius: 4px;
  padding: 8px 10px;
  line-height: 1.5;
}

.ver-release {
  margin: 12px 0;
}

/* One line, vertically centred: the two actions read left to right, and a column doubled the block's height for nothing */
.ver-release-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ver-hint {
  margin-top: 8px;
  font-size: 12px;
  line-height: 1.6;
  color: #909399;
}

.ver-hint p {
  margin: 0 0 4px;
}

.ver-hint p:last-child {
  margin-bottom: 0;
}

.ver-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 60px;
}

.ver-item {
  border: 1px solid #ebeef5;
  border-radius: 6px;
  padding: 10px 12px;
}

.ver-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ver-no {
  font-weight: 600;
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}

.ver-time {
  margin-left: auto;
  font-size: 12px;
  color: #909399;
}

.ver-note {
  margin-top: 6px;
  font-size: 12px;
  color: #606266;
  white-space: pre-wrap;
}

.ver-meta {
  margin-top: 6px;
  display: flex;
  gap: 10px;
  font-size: 12px;
  color: #909399;
}

.ver-actions {
  margin-top: 8px;
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

/* ===== 窄屏分层降级（档位由 useHeaderCompact 计算） ===== */
.header-buttons {
  flex-shrink: 0;   /* 按钮区不参与压缩，宽度不足时靠档位收起次要操作 */
}
/* 「⋯」默认隐藏，只在窄档出现 */
.header-more {
  display: none;
}
.header-more .el-button {
  border-radius: 20px;
  height: 36px;
  padding: 0 10px;
}

/* 描述在任何档位都不收起：靠 .header-info 的宽度收缩 + 单行省略跟着变短，
   点一行就能打开弹窗改成大段文字，比「窄了就不显示」更有用 */


/* 窄档：只把变量面板收进「⋯」。试运行是主操作，任何档位都平铺（保存 / 端点同理） */
.header--sm .variables-card {
  display: none;
}
.header--sm .header-more {
  display: inline-flex;
}

.variables-card {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 4px 12px;
  background-color: #ffffff;
  border-radius: 20px;
}

.variable-icon {
  font-size: 22px;
  color: #666;
  cursor: pointer;
  padding: 4px;
  border-radius: 4px;
  transition: all 0.2s;
}

.variable-icon:hover {
  background-color: #e0e0e0;
  color: #333;
}

.full-screen-content {
  flex: 1;
  min-height: 0;  /* 关键：否则内容超高时撑破容器，把固定的 64px 头部一起挤扁 */
  overflow-y: hidden;
  padding-right: 10px;
  padding-top: 16px;
  /* 版本面板的定位基准：它就是编辑器里 .run-panel 在 .flow 上的那一套绝对定位 */
  position: relative;
}

.wf-instances-header {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 12px;
  margin-bottom: 20px;
  box-sizing: border-box;
}

/* 状态筛选按钮组：三个按钮紧挨成一组（间距 4px，并清掉 el-button 默认的左间距） */
.status-filters {
  display: flex;
  align-items: center;
  gap: 4px;
}

.status-filters :deep(.el-button + .el-button) {
  margin-left: 0;
}

/* 状态语义色：启用=绿、禁止=红。只作用于按钮内的图标与文字，
   不受按钮自身 hover / active 文字色（#333）影响。 */
.status-filters :deep(.el-button.btn-enable .el-icon),
.status-filters :deep(.el-button.btn-enable span) {
  color: #389e0d;
}

.status-filters :deep(.el-button.btn-disable .el-icon),
.status-filters :deep(.el-button.btn-disable span) {
  color: #f56c6c;
}

.wf-instances-header .el-button {
  border-radius: 10px;
  padding: 6px 16px;
  font-size: 14px;
  background: none;
  border: 2px solid white;
  color: #666;
  transition: all 0.3s ease;
}

.wf-instances-header .el-button:hover {
  background-color: #e6e6e6;
  color: #333;
  border: 2px solid white;
}

.wf-instances-header .el-button.active {
  background-color: #e0e0e0;
  color: #333;
  border: 2px solid white;
}

.wf-instances-header .el-button--primary {
  background-color: #1890ff;
  color: white;
  border: 2px solid white;
}

.wf-instances-header .el-button--primary:hover {
  background-color: #40a9ff;
  border: 2px solid white;
  color: white;
}

.search-box {
  margin-left: auto;
  width: 200px;
}

.search-box :deep(.el-input__wrapper) {
  border-radius: 10px;
  border: 2px solid transparent;
}

.search-box :deep(.el-input__wrapper.is-focus) {
  border-color: transparent;
  box-shadow: none;
}

.search-box :deep(.el-input__wrapper:hover) {
  border-color: transparent;
  box-shadow: none;
}

/* ===== 列表头部窄屏分层降级（档位由 useHeaderCompact 计算） =====
   wide：状态筛选平铺 + 搜索框(200) + 新建；
   md  ：状态筛选平铺 + 搜索框(160) + 新建；
   sm  ：状态筛选合并为下拉，搜索框(160) 仍保持展开；
   xs  ：再把搜索框收成图标，点击图标展开为整行搜索。 */
.status-filter-compact,
.search-toggle {
  display: none;
}

.status-filter-compact .caret {
  font-size: 12px;
  margin-left: 2px;
  opacity: 0.7;
}

/* 中/窄档：搜索框收窄，给筛选按钮组让位 */
.header--md .search-box,
.header--sm .search-box {
  width: 160px;
}

/* 窄档 sm：只把平铺筛选收进下拉，搜索框继续展开 */
.header--sm .status-filters {
  display: none;
}
.header--sm .status-filter-compact {
  display: inline-flex;
}

/* 极窄档 xs：再把搜索框收成图标。
   注意 xs 与 sm 是互斥类名（不会同时挂），筛选那两条规则必须重复声明 */
.header--xs .status-filters {
  display: none;
}
.header--xs .status-filter-compact {
  display: inline-flex;
}
.header--xs .search-box {
  display: none;
}
.header--xs .search-toggle {
  display: inline-flex;
  margin-left: auto; /* 压缩后的筛选下拉靠左，搜索 + 新建贴右 */
  padding: 6px 10px;
}

/* 窄档起「新增工作流」只留 +：文字让位给筛选与搜索。
   padding 要同步收紧 —— 只藏文字不改内边距，46px 的左右留白会让它比带字时还宽。
   「导入」与「新增」同一套收缩规则：都是右上角的创建类动作。 */
.header--sm .header-create-btn span,
.header--xs .header-create-btn span,
.header--sm .header-import-btn span,
.header--xs .header-import-btn span {
  display: none;
}
.header--sm .header-create-btn,
.header--xs .header-create-btn,
.header--sm .header-import-btn,
.header--xs .header-import-btn {
  padding: 6px 10px;
}

/* 搜索展开态：整行让给搜索框，其余操作临时收起 */
.header--search-open .status-filter-compact,
.header--search-open .header-create-btn,
.header--search-open .header-import-btn {
  display: none;
}
.header--search-open .search-box {
  display: block;
  flex: 1 1 auto;
  width: auto;
  margin-left: 0;
}
.header--search-open .search-toggle {
  display: inline-flex;
  margin-left: 8px;
}

.wf-instances-content {
  flex: 1;
  min-height: 0;
  background-color: transparent;
  padding: 0px;
  overflow-y: auto;
}

.loading, .no-data {
  text-align: center;
  padding: 40px;
  color: #999;
  font-size: 14px;
}

/* The shared guide sits under whatever the list shows: the cards, or the one-line empty hint.
   It takes the full list width -- the card grid inside EmptyGuide keeps the line length readable.
   Same rule as .agent-guide / .skill-guide. */
.flow-guide {
  margin-top: 14px;
}

/* 工作流实例列表：与技能卡片同口径（200 这一档能让 1200px 内容区排下 5 列） */
.wf-instances-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
  gap: 14px;
  align-content: start;
}

.wf-instance-card {
  position: relative;
  cursor: pointer; /* 整卡可点：点击任意位置进入编辑 */
  background-color: white;
  border: 1px solid #e8e8e8;
  border-radius: 12px;
  padding: 16px;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.1);
  width: 100%;
  min-width: 200px;
  max-width: 250px;
  transition: all 0.3s ease;
}

.wf-instance-card:hover {
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.15);
}

.card-header {
  position: relative;
  display: flex;
  align-items: center;
  margin-bottom: 10px;
  padding-bottom: 8px;
  border-bottom: 1px solid #f0f0f0;
}

/* 名字 + 状态：头部横向空间全给它 */
.header-content {
  flex: 1;
  min-width: 0; /* 允许收缩，长名字才会正确出省略号而不是把卡片撑破 */
  overflow: hidden;
}

/* 废弃（status=3）名字标红：既不可改也不可运行（锁定态已取消） */

.header-content .card-title.title-disabled {
  color: #f56c6c;
}

.header-content .card-title {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  font-size: 15px;
  font-weight: 600;
  color: #333;
}

/* 省略号要落在文字上：title 本体成了 flex 容器，自身 ellipsis 对子项无效 */
.card-title-text {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.header-content .card-description {
  font-size: 12px;
  color: #909399; /* 与技能卡片的次要文字同色 */
  margin: 4px 0 0 0;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

/* 第二行的状态标记：压到 14px 高、10px 字的胶囊（与技能卡片一致） */
.card-description :deep(.el-tag) {
  height: 14px;
  padding: 0 6px;
  font-size: 10px;
  line-height: 12px;
  border-radius: 999px;
}

/* 版本胶囊：等宽数字，v1 → v12 不会左右跳；颜色沿用 plain 的次要灰 */
.card-description :deep(.tag-version) {
  font-variant-numeric: tabular-nums;
}

/* 卡片操作浮层：hover 时浮在卡片体上（inset:0 相对 .card-body），按钮居中。
   不占布局空间 —— 名字与描述保持原样；背景透明，靠按钮自身的浅色底立住。 */
.card-actions {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  /* 200px 窄卡的正文只有 ~168px：5 个按钮压到 24px + 4px 间距才排得下 */
  gap: 4px;
  border-radius: 8px;
  background: transparent;
  opacity: 0;
  pointer-events: none; /* 隐藏时不参与命中测试，否则会挡住整卡的点击 */
  transition: opacity 0.2s ease;
}

.wf-instance-card:hover .card-actions {
  opacity: 1;
  pointer-events: auto;
}

.card-action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  /* 浅色胶囊：底色不透明才挡得住背后的描述文字，hover 再填实 */
  border: 1px solid #a0cfff;
  border-radius: 6px;
  background: #ecf5ff;
  color: #409eff;
  cursor: pointer;
  transition: all 0.2s;
}

.card-action-btn .el-icon {
  font-size: 14px !important;
  color: inherit;
}

.card-action-btn:hover {
  background: #409eff;
  border-color: #409eff;
  color: #fff;
}

/* 删除是破坏性动作：淡红底 */
.card-action-btn.danger {
  background: #fef0f0;
  border-color: #fab6b6;
  color: #f56c6c;
}

.card-action-btn.danger:hover {
  background: #f56c6c;
  border-color: #f56c6c;
  color: #fff;
}

.card-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  /* 操作浮层的定位基准；不再左右缩进，与技能卡片的正文对齐 */
  position: relative;
}

.card-body-bottom {
  display: flex;
  flex-direction: column;
  gap: 6px; /* 与技能卡片一致 */
}

/* 信息行：字号与灰色统一照技能卡片（12px / #909399） */
.info-item {
  display: flex;
  align-items: baseline;
  gap: 4px;
  font-size: 12px;
  color: #909399;
}

.info-label {
  font-size: 12px;
  color: #909399;
  font-weight: 500;
  flex-shrink: 0;
}

.info-value {
  font-size: 12px;
  color: #909399;
  word-break: break-all;
}

.description-value {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  text-overflow: ellipsis;
  line-height: 1.5;
  max-height: 3em;
  flex: 1;
  min-width: 0;
}

/* ===== 主列表滚动条：位置常驻、悬浮才上色 =====
   不悬浮时拇指透明（看不见），鼠标进入列表区域才显示 6px 灰色拇指；
   槽位常驻 6px，条的显隐不会把内容挤动。约定见 platform/README.md，实现同 Chat.vue。 */
.wf-instances-content {
  scrollbar-gutter: stable;
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.wf-instances-content::-webkit-scrollbar {
  width: 6px;
  height: 6px;
}

.wf-instances-content::-webkit-scrollbar-track {
  background: transparent;
}

.wf-instances-content::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 3px;
}

.wf-instances-content:hover {
  scrollbar-color: #c1c1c1 transparent;
}

.wf-instances-content:hover::-webkit-scrollbar-thumb {
  background: #c1c1c1;
}

/* ===== version preview: read-only canvas + definition summary ===== */
/* el-dialog is teleported to body and its internals carry no scope id of this component, hence :global */
/* The dialog defines its own height instead of letting a fixed-height stage define it. `.el-overlay-dialog` is the one that
   scrolls, and it scrolls silently behind a modal: a stage in `vh` plus the header, the dialog's own 16px padding and the
   default 50px bottom margin add up past a short window, and the resulting scrollbar reads as the page having scrolled.
   Now 5vh top offset + 7vh of air at the bottom is the whole vertical budget, with 2vh of slack for a horizontal scrollbar
   (`vh` does not subtract one) - the dialog therefore cannot outgrow the viewport, however short it is. */
:global(.wf-version-preview) {
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  height: calc(100vh - 12vh);
  margin-bottom: 0;
  overflow: hidden;
}

:global(.wf-version-preview .el-dialog__header) {
  margin: 0;
  flex-shrink: 0;
  padding: 10px 16px;
  border-bottom: 1px solid #ebeef5;
}

/* The body takes whatever the header leaves, and the stage inside fills it: every scroll that can happen stays inside the
   canvas, the summary column or the node form. */
:global(.wf-version-preview .el-dialog__body) {
  flex: 1;
  min-height: 0;
  display: flex;
  padding: 12px;
  background: #f5f7fa;
  overflow: hidden;
}

/* Title block on the left, the column toggle on the right; the row keeps clear of the dialog's own close button. */
.preview-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding-right: 32px;
}

.preview-head-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

/* Square, quiet, and in the header rather than over the graph: the canvas is what a preview is for, and a button pinned
   to it would be the first thing to hide a node. */
.preview-side-toggle {
  flex-shrink: 0;
  margin-top: -2px;
  color: #606266;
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

/* The stage fills the dialog body rather than defining its own viewport height: the canvas keeps its size, the summary
   scrolls by itself, and the dialog's box stays what the rule above says it is. */
.wf-preview {
  flex: 1;
  display: flex;
  gap: 12px;
  min-width: 0;
  min-height: 0;
}

.wf-preview-canvas {
  flex: 1;
  min-width: 0;
  background: #fff;
  border-radius: 6px;
  overflow: hidden;
}

/* Wide enough for the node forms (they wrap badly below ~460px); the canvas keeps the rest of the dialog. */
.wf-preview-side {
  width: 460px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: #fff;
  border-radius: 6px;
  overflow: hidden;
}

.wf-preview-tabs {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.wf-preview-tabs :deep(.el-tabs__header) {
  margin: 0;
  padding: 0 12px;
}

.wf-preview-tabs :deep(.el-tabs__content) {
  flex: 1;
  min-height: 0;
  overflow: hidden;
}

.wf-preview-tabs :deep(.el-tab-pane) {
  height: 100%;
}

/* One scroll port for the whole tab: sections stack with a gap instead of running together as table rows. */
.wf-preview-info {
  height: 100%;
  overflow-y: auto;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.info-head {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.info-name {
  font-size: 14px;
  font-weight: 600;
  line-height: 1.4;
  color: #303133;
  overflow-wrap: anywhere;
}

.info-desc {
  font-size: 12px;
  line-height: 1.6;
  color: #606266;
  overflow-wrap: anywhere;
}

/* Two per row: the four limits are short scalars, and one per line pushed three of them below the fold in a 460px column. */
.info-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.info-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 5px;
  min-width: 0;
  padding: 8px 10px;
  background: #fafbfc;
  border: 1px solid #ebeef5;
  border-radius: 6px;
}

.info-cell-label,
.info-block-label {
  font-size: 11px;
  line-height: 1.4;
  color: #909399;
}

.info-cell-value {
  font-size: 13px;
  color: #303133;
  font-variant-numeric: tabular-nums;
}

.info-block {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.info-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  min-width: 0;
}

/* A long variable name shrinks its own chip instead of pushing the row past the column edge. */
.info-tags :deep(.el-tag) {
  max-width: 100%;
  overflow: hidden;
}

.info-tag-type {
  margin-left: 4px;
  color: #a8abb2;
}

.info-muted {
  font-size: 12px;
  color: #a8abb2;
}

.wf-preview-node-empty {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0 24px;
  font-size: 13px;
  color: #909399;
  text-align: center;
}

/* The box that scrolls: arguments are the one field with an unknown shape. */
.wf-preview-args {
  margin: 0;
  max-height: 180px;
  overflow: auto;
  padding: 8px 10px;
  background: #fafbfc;
  border: 1px solid #ebeef5;
  border-radius: 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  color: #303133;
  white-space: pre-wrap;
  word-break: break-word;
}

/* Quiet scrollbars, the rule the node panel already applies to its forms: the bar appears when the pointer is inside the
   box that scrolls, not before. Both are always-scrollable surfaces - a definition can be long, arguments can be long - so
   a permanent stripe would be the default look of the tab instead of a hint that there is more below. The track stays
   reserved in the fallback below, so revealing the thumb never reflows the text under the pointer. */
.wf-preview-info,
.wf-preview-args {
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.wf-preview-info:hover,
.wf-preview-args:hover {
  scrollbar-color: #c1c1c1 transparent;
}

/* Chrome before 121 ignores scrollbar-color; these are the fallback, not a duplicate. */
.wf-preview-info::-webkit-scrollbar,
.wf-preview-args::-webkit-scrollbar {
  width: 8px;
  height: 8px;
}

.wf-preview-info::-webkit-scrollbar-track,
.wf-preview-args::-webkit-scrollbar-track {
  background: transparent;
}

.wf-preview-info::-webkit-scrollbar-thumb,
.wf-preview-args::-webkit-scrollbar-thumb {
  background: transparent;
  border-radius: 4px;
}

.wf-preview-info:hover::-webkit-scrollbar-thumb,
.wf-preview-args:hover::-webkit-scrollbar-thumb {
  background: #c1c1c1;
}

/* An explanation now, not a warning: the graph is right there, this only says how to leave it. `margin-top: auto` pins it
   to the bottom while the content is short and collapses the moment the tab scrolls. */
.wf-preview-note {
  margin-top: auto;
  padding-top: 10px;
  border-top: 1px solid #f0f2f5;
  font-size: 12px;
  line-height: 1.6;
  color: #909399;
}
</style>
