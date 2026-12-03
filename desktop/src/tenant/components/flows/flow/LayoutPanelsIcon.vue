<template>
  <!-- "Layout": two panels side by side - the node arranges regions on the canvas, it does not run. Remove (the glyph
       on the dashed placeholder) was one horizontal line, i.e. nothing at all, and the palette mapped the same node to
       Grid, a 2x2 app grid that reads "menu" rather than "a region you placed".
       Two full-height panels also keep the silhouette away from the framed blocks used by process and mcp.
       Stroke 1.7 and a 5.4 x 10.6 body: at the 32px canvas dot this glyph sat heavier than the dashed circle around it,
       so it is drawn lighter and with more air than the other node icons on purpose. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <rect x="5.4" y="6.7" width="5.4" height="10.6" rx="1.6" />
    <rect x="13.2" y="6.7" width="5.4" height="10.6" rx="1.6" />
  </svg>
</template>
