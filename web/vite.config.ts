import { readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { defineConfig, type Plugin } from 'vitest/config'

const localesDir = fileURLToPath(new URL('./src/locales', import.meta.url))

// languages writes the languages of the UI into index.html. The server reads them at start
// and refuses a ROSDOCK_UI_DEFAULT_LANGUAGE the UI does not have.
function languages(): Plugin {
  return {
    name: 'rosdock-languages',
    transformIndexHtml(html) {
      const langs = readdirSync(localesDir)
        .filter((f) => f.endsWith('.json'))
        .map((f) => f.slice(0, -'.json'.length))
        .sort()
      return html.replace('<head>', `<head>\n    <meta name="rosdock-languages" content="${langs.join(',')}">`)
    },
  }
}

export default defineConfig({
  plugins: [vue(), languages()],
  define: {
    // Messages are compiled by intl-messageformat (src/i18n.ts), without eval, as the CSP
    // requires (prompt 5.10). vue-i18n's own compiler is not used; the flag keeps it from
    // falling back to code generation.
    __INTLIFY_JIT_COMPILATION__: true,
    __INTLIFY_PROD_DEVTOOLS__: false,
    __VUE_OPTIONS_API__: false,
    __VUE_PROD_DEVTOOLS__: false,
    __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: false,
  },
  build: {
    outDir: 'dist/ui',
    emptyOutDir: true,
    // Every file is its own file under /assets/: no data: URLs, which the CSP forbids.
    assetsInlineLimit: 0,
    sourcemap: false,
    target: 'es2023',
  },
  server: {
    // Development only: the API of a local rosdock-server.
    proxy: { '/api': { target: 'http://localhost:8080', changeOrigin: false } },
  },
  test: {
    environment: 'happy-dom',
    include: ['src/**/*.test.ts'],
    // The most used CI runner is much slower than the other (seen in CI): three times the
    // default of 5 seconds per test.
    testTimeout: 15_000,
    // CSS reaches the tests empty, except the design tokens, whose contrast design/tokens.test.ts checks.
    css: { include: [/design\/tokens\.css/] },
    // With MESSAGES_DIR (CI), what the tests print to stderr goes into a report as well:
    // scripts/messages-report.mjs, whose list scripts/expected-messages.json names what is
    // expected and why.
    reporters: process.env.MESSAGES_DIR ? ['default', './scripts/messages-reporter.mjs'] : ['default'],
  },
})
