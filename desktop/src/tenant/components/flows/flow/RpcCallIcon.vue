<template>
  <!-- "RPC": the call reaching a service on the other end - the arrow is the invocation, the dot is the remote endpoint.
       Mouse (the previous glyph) is a click, which is already what the local call node means, so the two nodes were
       indistinguishable in the palette.
       Both ends are solid on purpose: a stroked chevron plus a 3.2 hollow ring was a thin horizontal strip at badge
       size and read as lighter than every other glyph. The endpoint stays a dot rather than a block so it cannot be
       mistaken for the "into a box" shape assign used to have. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M2.2 12h7.4" />
    <path d="M14.8 12 9.4 8.4 9.4 15.6Z" fill="currentColor" stroke="none" />
    <circle cx="18.8" cy="12" r="3.5" fill="currentColor" stroke="none" />
  </svg>
</template>
