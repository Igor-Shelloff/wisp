import { writable, derived } from 'svelte/store';
import ru from '../locales/ru.json';
import en from '../locales/en.json';
import de from '../locales/de.json';
import es from '../locales/es.json';
import fr from '../locales/fr.json';
import ptBR from '../locales/pt-BR.json';

export const languages = {
  en: 'English',
  ru: 'Русский',
  de: 'Deutsch',
  es: 'Español',
  fr: 'Français',
  'pt-BR': 'Português (Brasil)'
};

export type Locale = keyof typeof languages;
const messages: Record<Locale, typeof en> = { en, ru, de, es, fr, 'pt-BR': ptBR };
export const locale = writable<Locale>('en');

function supported(value: string | null): value is Locale {
  return value !== null && Object.prototype.hasOwnProperty.call(languages, value);
}

export const t = derived(locale, ($locale) => (key: keyof typeof en, params?: Record<string, string | number>) => {
  const text = messages[$locale][key] || en[key] || key;
  return params ? text.replace(/\{(\w+)\}/g, (token, name) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : token) : text;
});

export function setLocale(value: string) {
  if (!supported(value)) return;
  locale.set(value);
  localStorage.setItem('locale', value);
}

export function initLocale() {
  const saved = localStorage.getItem('locale');
  if (supported(saved)) return locale.set(saved);
  for (const language of navigator.languages || [navigator.language]) {
    const base = language.toLowerCase().split('-')[0];
    if (base === 'pt') return locale.set('pt-BR');
    if (supported(base)) return locale.set(base);
  }
  locale.set('en');
}

locale.subscribe((l) => {
  if (typeof document !== 'undefined') document.documentElement.lang = l;
});
