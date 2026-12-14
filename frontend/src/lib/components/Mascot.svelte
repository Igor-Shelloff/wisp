<script lang="ts">
  type EmotionType = 'default' | 'happy' | 'thinking' | 'sad' | 'excited';

  let { emotion = 'default', size = 'w-32 h-32', animate = false }: {
    emotion?: EmotionType;
    size?: string;
    animate?: boolean;
  } = $props();

  const images: Record<EmotionType, string> = {
    default: '/mascot_default.png',
    happy: '/mascot_happy.png',
    thinking: '/mascot_thinking.png',
    sad: '/mascot_sad.png',
    excited: '/mascot_excited.png'
  };

  const src = $derived(images[emotion] || images['default']);
</script>

<img
  {src}
  alt="Wisp Mascot"
  class="{size} object-contain {animate ? 'animate-float' : ''} transition-all duration-300 select-none pointer-events-none drop-shadow-xl"
  draggable="false"
/>
