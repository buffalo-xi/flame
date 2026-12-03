<template>
  <!-- "Progress output": a progress bar - a track with part of it filled. RefreshRight (the previous glyph) is the redo
       half of the refresh pair, which reads "run it again" and sits one mirror-image away from loop (RefreshLeft), so
       the node looked like a retry rather than the channel that reports how far the run has got.
       The track is deliberately thick (11 of 24): a thin one rendered as a 4px underline at badge size, which read as
       a divider rather than a bar. The filled part is a solid rounded block instead of a second stroke, so the bar
       keeps its weight when the glyph is squeezed to 16px. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <rect x="3.5" y="6.5" width="17" height="11" rx="5.5" />
    <rect x="6" y="9" width="8" height="6" rx="3" fill="currentColor" stroke="none" />
  </svg>
</template>
