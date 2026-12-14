import { writable, get } from 'svelte/store';

export type Theme = 'light' | 'dark' | 'system';
export const currentTheme = writable<Theme>('system');

export function applyTheme(theme: Theme) {
  const root = document.documentElement;
  const isDark = theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);

  if (isDark) {
    root.classList.add('dark');
  } else {
    root.classList.remove('dark');
  }
  localStorage.setItem('theme', theme);
}

export function initTheme() {
  const saved = localStorage.getItem('theme') as Theme | null;
  if (saved) {
    currentTheme.set(saved);
    applyTheme(saved);
  } else {
    applyTheme('system');
  }

  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (get(currentTheme) === 'system') {
      applyTheme('system');
    }
  });
}
