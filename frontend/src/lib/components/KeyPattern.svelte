<script lang="ts">

  import type { PeerState } from '$lib/peerState';

  let { hash = '', size = 'size-12', state = 'offline' }: {
    hash?: string;
    size?: string;
    state?: PeerState;
  } = $props();

  const cells = $derived.by(() => {
    const hex = hash.replace(/[^0-9a-f]/gi, '').padEnd(4, '0').slice(0, 4);
    const bits = parseInt(hex, 16);
    const out: { x: number; y: number }[] = [];
    for (let row = 0; row < 5; row++) {
      for (let col = 0; col < 3; col++) {
        if ((bits >> (row * 3 + col)) & 1) {
          out.push({ x: col, y: row });
          if (col < 2) out.push({ x: 4 - col, y: row });
        }
      }
    }
    return out;
  });

  const tone: Record<PeerState, string> = {
    trusted: 'border-transparent bg-key/15 text-key',
    unverified: 'border-warn bg-surface text-key',
    offline: 'border-line-strong bg-surface text-muted',
    changed: 'border-warn bg-warn-soft text-warn'
  };
</script>

<span class="relative block aspect-square shrink-0 rounded-full border-2 transition-colors {tone[state]} {size}" aria-hidden="true">
  <svg class="absolute inset-[20%] h-[60%] w-[60%]" viewBox="0 0 5 5" shape-rendering="crispEdges">
    {#each cells as c}
      <rect x={c.x} y={c.y} width="1" height="1" fill="currentColor" />
    {/each}
  </svg>
</span>
