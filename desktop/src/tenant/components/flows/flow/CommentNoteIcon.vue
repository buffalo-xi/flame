<template>
  <!-- "Comment": a note with a folded corner - the node pastes a remark on the canvas and never runs. ChatLineSquare
       (the previous glyph) is the chat bubble, which the LLM node already owns, so the two read as the same kind of
       node; the note keeps the remark metaphor without borrowing the conversation one. -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M4.6 7.6a3 3 0 0 1 3-3h8.8a3 3 0 0 1 3 3v5.9l-6 6H7.6a3 3 0 0 1-3-3Z" />
    <path d="M13.4 19.5v-3.9a2.2 2.2 0 0 1 2.2-2.2h3.8" />
  </svg>
</template>
