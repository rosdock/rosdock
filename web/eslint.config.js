import pluginVue from 'eslint-plugin-vue'
import { defineConfigWithVueTs, vueTsConfigs } from '@vue/eslint-config-typescript'
import globals from 'globals'

// HTML sinks that would let data become markup (prompt 5.10: no v-html, no innerHTML).
const htmlSinks = ['innerHTML', 'outerHTML', 'insertAdjacentHTML', 'srcdoc'].map((property) => ({
  selector: `MemberExpression[property.name='${property}']`,
  message: 'Never write HTML from data (prompt 5.10). Use text bindings.',
}))

export default defineConfigWithVueTs(
  { ignores: ['dist/**', 'dist-patterns/**', 'node_modules/**', 'test-results/**', 'playwright-report/**'] },
  pluginVue.configs['flat/recommended'],
  vueTsConfigs.recommendedTypeChecked,
  {
    files: ['**/*.ts', '**/*.vue'],
    rules: {
      'vue/no-v-html': 'error',
      'vue/no-v-text-v-html-on-component': 'error',
      // No fixed texts in templates (prompt 8): every text comes from the locale files.
      'vue/no-bare-strings-in-template': ['error', { allowlist: ['(', ')', ',', '.', '&', '+', '-', '=', '*', '/', '#', '%', '!', '?', ':', '[', ']', '{', '}', '<', '>', '·', '…', '|', '—', '–', '×', '***'] }],
      'vue/require-default-prop': 'off',
      'vue/multi-word-component-names': 'off',
      'no-restricted-syntax': ['error', ...htmlSinks,
        { selector: "CallExpression[callee.object.name='document'][callee.property.name='write']", message: 'No document.write.' },
        { selector: "CallExpression[callee.name='eval']", message: 'No eval (CSP).' },
        { selector: "NewExpression[callee.name='Function']", message: 'No new Function (CSP).' }],
      'no-restricted-properties': ['error',
        { object: 'window', property: 'eval', message: 'No eval (CSP).' }],
    },
  },
  {
    // The pattern page shows sample data and never ships (D-109); its texts need no locale.
    files: ['src/patterns/**'],
    rules: { 'vue/no-bare-strings-in-template': 'off' },
  },
  {
    files: ['scripts/**/*.mjs', 'public/sw.js', '*.config.js'],
    languageOptions: { globals: { ...globals.node, ...globals.serviceworker } },
  },
)
