<template>
  <!-- Shared nudge for a list that is empty or holds nothing of the tenant's own: one definition line, then the
       numbered ways to get one. The number on each card comes from the index, so no locale has to carry "1" / "2",
       and the caller's button is rendered inside the last card — "click the button below" and the button itself can
       never drift apart. -->
  <div class="eg">
    <div class="eg-title">{{ title }}</div>
    <div class="eg-lead">{{ lead }}</div>
    <!-- What the thing is good at, one chip per capability: it sits between "what is this" and "how do I start",
         and it stays a single scannable line instead of a third row of boxes competing with the steps below. -->
    <ul v-if="points.length" class="eg-points">
      <li v-for="(point, i) in points" :key="i" class="eg-point">{{ point }}</li>
    </ul>
    <div v-for="(step, i) in steps" :key="i" class="eg-step" :data-step="i + 1">
      {{ step }}
      <div v-if="i === steps.length - 1" class="eg-actions">
        <slot name="action" />
      </div>
    </div>
  </div>
</template>

<script setup>
defineProps({
  title: { type: String, required: true },
  lead: { type: String, required: true },
  // Short capability chips shown between the definition and the steps; omitted when empty.
  points: { type: Array, default: () => [] },
  // One sentence per card, in reading order.
  steps: { type: Array, default: () => [] }
})
</script>

<style scoped>
/* The guide fills the list area it is dropped into. The cards, not the block, keep the measure readable: they sit in
   an auto-fit grid, so a wide window gets two cards side by side and a narrow one falls back to a single column. */
.eg {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(380px, 1fr));
  gap: 10px 14px;
  text-align: left;
}

/* Title and definition line answer "what is this": they span every column, only the steps split. */
.eg-title,
.eg-lead {
  grid-column: 1 / -1;
}

.eg-title {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 0;
}

/* The definition sits one step darker and a size up: it answers "what is this", the cards answer "what do I do" */
.eg-lead {
  margin-bottom: 6px;
  font-size: 13px;
  line-height: 1.8;
  color: #606266;
}

/* Capability chips: light enough that they read as a footnote to the definition, not as another row of cards. */
.eg-points {
  grid-column: 1 / -1;
  display: flex;
  flex-wrap: wrap;
  gap: 6px 8px;
  margin: 0 0 6px;
  padding: 0;
  list-style: none;
}

.eg-point {
  padding: 3px 10px;
  border: 1px solid #d9ecff;
  border-radius: 999px;
  background: #f0f7ff;
  color: #3a7bd5;
  font-size: 12px;
  line-height: 1.6;
}

.eg-step {
  position: relative;
  padding: 12px 14px 12px 42px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fff;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.04);
  text-align: left;
  font-size: 12px;
  line-height: 1.8;
  color: #909399;
}

/* The grid gap already separates the steps; a sibling margin would drop only the right-hand card out of line. */
.eg-step + .eg-step {
  margin-top: 0;
}

.eg-step::before {
  content: attr(data-step);
  position: absolute;
  top: 12px;
  left: 14px;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: #ecf5ff;
  color: #409eff;
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
  text-align: center;
}

.eg-actions {
  margin-top: 10px;
}
</style>
