<script lang="ts">

  let { checked, label, onToggle }: {
    checked: boolean;
    label: string;
    onToggle: (next: boolean) => void;
  } = $props();
</script>

<button
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  onclick={() => onToggle(!checked)}
  class="touch grid w-14 shrink-0 place-items-center rounded-full"
>
  <span class="relative block h-7 w-12 rounded-full border transition-colors {checked ? 'border-accent bg-accent' : 'border-line-strong bg-surface'}">
    <span class="absolute top-0.5 size-5 rounded-full transition-all {checked ? 'left-6 bg-canvas' : 'left-0.5 bg-muted'}"></span>
  </span>
</button>
