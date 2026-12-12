// Languages of the UI (prompt 8): one file per language in locales/, nothing else to change.
import IntlMessageFormat from 'intl-messageformat'
import { createI18n, useI18n, type MessageCompiler, type MessageContext } from 'vue-i18n'
import type en from './locales/en.json'

// Every language has the keys of English; scripts/check-i18n.mjs checks it in CI.
type Messages = typeof en

const files = import.meta.glob<Messages>('./locales/*.json', { eager: true, import: 'default' })

export const messages: Record<string, Messages> = {}
for (const [path, m] of Object.entries(files)) {
  const lang = /\/([a-z]{2,3}(?:-[A-Z]{2})?)\.json$/.exec(path)?.[1]
  if (lang) {
    messages[lang] = m
  }
}

/** The languages of the UI, sorted. */
export const languages = Object.keys(messages).sort()

const STORAGE_KEY = 'rosdock.language'

function pick(lang: string | null | undefined): string | undefined {
  if (!lang) {
    return undefined
  }
  if (languages.includes(lang)) {
    return lang
  }
  const base = lang.split('-')[0]
  return base !== undefined && languages.includes(base) ? base : undefined
}

/**
 * detectLanguage: the choice of this browser, else the first browser language the UI has,
 * else the default of the server (ROSDOCK_UI_DEFAULT_LANGUAGE, in the lang attribute of the
 * page), else English.
 */
export function detectLanguage(stored: string | null, browser: readonly string[], serverDefault: string): string {
  return pick(stored) ?? browser.map(pick).find((l) => l !== undefined) ?? pick(serverDefault) ?? 'en'
}

function storedLanguage(): string | null {
  try {
    return localStorage.getItem(STORAGE_KEY)
  } catch {
    return null
  }
}

/**
 * messageCompiler reads the messages as ICU MessageFormat (prompt 8): plural forms are
 * {count, plural, one {# entry} other {# entries}}, numbers and plural rules come from Intl
 * for the language. Tags are plain text (ignoreTag): a message never makes HTML, and Vue
 * escapes it anyway. scripts/check-i18n.mjs parses every message the same way in CI.
 */
export const messageCompiler: MessageCompiler = (message, { locale, key }) => {
  if (typeof message !== 'string') {
    return () => key
  }
  let format: IntlMessageFormat
  try {
    format = new IntlMessageFormat(message, locale, undefined, { ignoreTag: true })
  } catch (err) {
    console.error(`i18n: ${locale}: ${key}: ${String(err)}`)
    return () => key
  }
  return (ctx: MessageContext<string>) => {
    try {
      return format.format(ctx.values as Record<string, string | number>) as string
    } catch (err) {
      console.error(`i18n: ${locale}: ${key}: ${String(err)}`)
      return key
    }
  }
}

export const i18n = createI18n({
  legacy: false,
  messageCompiler,
  locale: detectLanguage(storedLanguage(), navigator.languages, document.documentElement.lang),
  fallbackLocale: 'en',
  messages,
  missingWarn: false,
  fallbackWarn: false,
})

document.documentElement.lang = i18n.global.locale.value

/** setLanguage switches the language and remembers the choice in this browser. */
export function setLanguage(lang: string): void {
  if (!languages.includes(lang)) {
    return
  }
  i18n.global.locale.value = lang
  document.documentElement.lang = lang
  try {
    localStorage.setItem(STORAGE_KEY, lang)
  } catch {
    // private mode: the choice lasts until the page is closed
  }
}

/** languageName names a language in itself, for example "Deutsch". */
export function languageName(lang: string): string {
  try {
    const name = new Intl.DisplayNames([lang], { type: 'language' }).of(lang) ?? lang
    return name.charAt(0).toLocaleUpperCase(lang) + name.slice(1)
  } catch {
    return lang
  }
}

/** useText gives t, te and the locale for a component; te as a plain function. */
export function useText() {
  const c = useI18n()
  return { t: c.t, te: (key: string) => c.te(key), locale: c.locale }
}
