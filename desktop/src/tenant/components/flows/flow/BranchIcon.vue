<template>
  <!-- A branch drawn as an "E" lying on its side: the middle stroke crosses the spine and sticks out to the left as the
       incoming edge, while the three arms on the right are the lanes it splits into. The dot-and-fork version read too
       close to the workflow icon (Share), which is a triangle of connected dots.
       The body sits slightly left of the box centre and a little smaller than the full box: with the tail on one side a
       centred drawing reads as "pushed right" inside the square badge. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <!-- spine + the two outer lanes -->
    <path d="M9 5.25v13.5M9 5.25h9.5M9 18.75h9.5" />
    <!-- middle lane: crosses the spine and leaves a stub on the left as the input -->
    <path d="M2.7 12h15.8" />
  </svg>
</template>
