import { computed, watchEffect } from 'vue'

import { prefs } from './prefs'
import zh from './zh'

/*
 * The app is written in English and speaks Traditional Chinese to devices set
 * to Chinese. The English text is its own key: t('Albums') looks 'Albums' up
 * in zh.ts and falls back to itself, so a missing translation shows English
 * rather than a key.
 *
 * Plurals are written 'one|many' and chosen by {n}. Chinese has one form, so
 * its entries have no bar.
 */

export type Lang = 'en' | 'zh'
export type LangChoice = Lang | 'auto'

function deviceLang(): Lang {
  const first = navigator.languages?.[0] ?? navigator.language ?? ''
  return /^zh\b/i.test(first) ? 'zh' : 'en'
}

/** The language in use: the one chosen in Settings, else the device's. */
export const lang = computed<Lang>(() => (prefs.lang.value === 'auto' ? deviceLang() : prefs.lang.value))

/** For Intl and toLocale* calls. */
export const locale = computed(() => (lang.value === 'zh' ? 'zh-TW' : 'en'))

watchEffect(() => {
  document.documentElement.lang = lang.value === 'zh' ? 'zh-Hant' : 'en'
})

type Vars = Record<string, string | number>

/**
 * Marks text that t() is given later, from a variable: a tab's label, an
 * option's. It changes nothing, but scripts/i18n-check.mjs finds the text
 * through it and makes sure it has a translation.
 */
export const msg = (text: string) => text

export function t(text: string, vars?: Vars): string {
  let out = text
  if (lang.value === 'zh') {
    const found = zh[text]
    if (found !== undefined) out = found
    else if (import.meta.env.DEV) console.warn('no translation for', JSON.stringify(text))
  }
  const bar = out.indexOf('|')
  if (bar >= 0) out = vars?.n === 1 ? out.slice(0, bar) : out.slice(bar + 1)
  return vars ? out.replace(/\{(\w+)\}/g, (all, key: string) => (key in vars ? String(vars[key]) : all)) : out
}

// --- dates ----------------------------------------------------------------------

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 86400],
  ['month', 30 * 86400],
  ['week', 7 * 86400],
  ['day', 86400],
  ['hour', 3600],
  ['minute', 60],
]

/** "3 hours ago", "yesterday", in the app's language. */
export function ago(iso: string): string {
  const s = (Date.now() - new Date(iso).getTime()) / 1000
  if (s < 60) return t('just now')
  const fmt = new Intl.RelativeTimeFormat(locale.value, { numeric: 'auto' })
  for (const [unit, size] of UNITS) {
    if (s >= size) return fmt.format(-Math.floor(s / size), unit)
  }
  return t('just now')
}

/** "Dec 12" or "12月12日". */
export function shortDate(when: string | Date): string {
  const d = typeof when === 'string' ? new Date(when.length === 10 ? `${when}T12:00:00` : when) : when
  return d.toLocaleDateString(locale.value, { month: 'short', day: 'numeric' })
}

/** A date and time, for hovering over a relative one. */
export function exact(iso: string): string {
  return new Date(iso).toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' })
}
