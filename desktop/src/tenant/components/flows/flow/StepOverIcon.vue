<template>
  <!-- The debugger's "step over" glyph: an arc that jumps over a landing dot. It reads as "skip this one and carry on",
       which is what a continue node does - Upload (an up arrow) read as "send something up" instead. Kept in one file so
       the run panel's step-over button and the node type cannot drift apart. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <!-- The arc ends inside the head, just short of it: an open chevron at 14px merged with the stroke and read as a
         bent line, so the head is a solid triangle that the arc runs into. -->
    <path d="M4.2 12.8C5.3 5.4 14.2 4.6 15.9 8.7" />
    <path d="M20.2 13.6 13.4 10.8 18.3 6.6Z" fill="currentColor" stroke="none" />
    <!-- The dot sits lower than the arc's ends so the two never touch at 14px. -->
    <circle class="dot" cx="11.4" cy="18.2" r="2" fill="currentColor" stroke="none" />
  </svg>
</template>
