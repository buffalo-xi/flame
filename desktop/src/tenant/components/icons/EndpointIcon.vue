<template>
  <!-- An endpoint is a socket other systems call into, not a link between two things: a plug reads as "interface" where
       the chain glyphs (Connection / Link) read as "these two are attached". Drawn on the same 24 grid and stroke as
       BranchIcon, so the two custom glyphs sit at the same optical weight. Monochrome like every other icon: the colour
       belongs to the surface it sits on (nav text, a card button, a list row), and a decorative tint would read as a
       state - the gold pin version competed with the warning colour and made the icon look permanently "active". -->
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <rect x="2.5" y="3.5" width="11" height="17" rx="3" />
    <path d="M13.5 8.5h8M13.5 15.5h8" />
  </svg>
</template>
