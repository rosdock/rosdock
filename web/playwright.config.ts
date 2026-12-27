// End-to-end tests against the real rosdock-server (prompt 10): three screen sizes, both
// languages, mode password and mode proxy. E2E_SERVER_BIN names a server built with
// this UI ("npm run build", then "go build ./cmd/rosdock-server").
import { randomBytes } from 'node:crypto'
import { existsSync, mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

const bin = process.env.E2E_SERVER_BIN
if (!bin) {
  throw new Error('set E2E_SERVER_BIN to a rosdock-server built with this UI')
}
// The config is read again in every worker; the values of the first read carry over.
process.env.E2E_PASSWORD ??= `e2e-${randomBytes(18).toString('base64url')}`
process.env.E2E_DATA ??= mkdtempSync(join(tmpdir(), 'rosdock-e2e-'))
// Where the servers (e2e/server-log.mjs) and the browsers (e2e/helpers.ts) write their
// warnings and errors, for scripts/messages-report.mjs; the same folder from every process.
if (process.env.MESSAGES_DIR) {
  process.env.MESSAGES_DIR = resolve(process.env.MESSAGES_DIR)
}

// The stacks directory of the own host (stage B1, e2e/stacks.spec.ts).
const stacks = join(process.env.E2E_DATA, 'stacks')
if (!existsSync(stacks)) {
  for (const [path, content] of Object.entries({
    'wiki/compose.yaml': 'services:\n  web:\n    image: nginx:1.29\n    volumes:\n      - ./nginx.conf:/etc/nginx/nginx.conf:ro\n      - ./data:/data\n',
    'wiki/nginx.conf': 'events {}\n',
    'wiki/.env': 'DB_PASSWORD=e2e-only-in-the-file\n',
    'wiki/data/pages.txt': 'what a container stores\n',
    'shop/compose.yaml': 'services:\n  app:\n    build: .\n',
    'shop/Dockerfile': 'FROM alpine:3.25\n',
    'Not Allowed/compose.yaml': 'services: {}\n',
  })) {
    mkdirSync(join(stacks, path, '..'), { recursive: true })
    writeFileSync(join(stacks, path), content)
  }
}

const sizes = {
  phone: { width: 390, height: 844 },
  tablet: { width: 820, height: 1180 },
  desktop: { width: 1440, height: 900 },
}
const langs = { en: 'en-US', de: 'de-DE' }

const server = (port: number, env: Record<string, string>) => ({
  // The server of E2E_SERVER_BIN, through a small program that also keeps its warnings.
  command: 'node e2e/server-log.mjs',
  url: `http://localhost:${port}/healthz`,
  reuseExistingServer: false,
  stdout: 'pipe' as const,
  stderr: 'pipe' as const,
  env: {
    ROSDOCK_HTTP_PORT: String(port),
    ROSDOCK_HTTP_UI_URL: `http://localhost:${port}`,
    ROSDOCK_CORE_HOST_NAME: 'rosdock.example.org',
    ROSDOCK_LOG_LEVEL: 'warn',
    ROSDOCK_LOG_FORMAT: 'json',
    ...env,
  },
})

export default defineConfig({
  testDir: 'e2e',
  // One worker: the limits against password guessing count per address, and every test
  // signs in from the same one.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: 0,
  // The most used CI runner is much slower than the other: the same run took 12 minutes there
  // and 3 on the other, and the longest test (sites.spec.ts) 32 seconds instead of 5.
  // Three times the default of 30 seconds per test leaves room for that.
  timeout: 90_000,
  // The CI runner builds and tests in parallel; a commit to the repository may take more than
  // the default 5 seconds there, on the slow runner more than 15 (seen in CI). A test that
  // waits longer still finds real errors.
  expect: { timeout: 30_000 },
  reporter: process.env.CI ? [['list']] : [['list'], ['html', { open: 'never' }]],
  use: { ...devices['Desktop Chrome'], trace: 'retain-on-failure' },
  webServer: [
    // A replay of a real Docker (e2e/docker-replay.mjs) as the own host of the server on 8080.
    {
      command: 'node e2e/docker-replay.mjs',
      url: 'http://localhost:8083/healthz',
      reuseExistingServer: false,
      env: { DOCKER_SOCKET: join(process.env.E2E_DATA, 'docker.sock'), DOCKER_REPLAY_PORT: '8083' },
    },
    server(8080, {
      ROSDOCK_AUTH_PASSWORD: process.env.E2E_PASSWORD,
      ROSDOCK_CORE_DATA_DIR: join(process.env.E2E_DATA, 'password'),
      ROSDOCK_DOCKER_HOST_URL: `unix://${join(process.env.E2E_DATA, 'docker.sock')}`,
      ROSDOCK_DOCKER_STACKS_DIR: stacks,
      ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS: '5',
      // The recording is from 2026-12-12; its starts and stops stay in the window (D-78).
      ROSDOCK_CORE_METRICS_RETENTION_DAYS: '3650',
    }),
    // Mode proxy: rosdock on 8082 behind the test's login proxy on 8081 (e2e/login-proxy.mjs).
    server(8082, {
      ROSDOCK_HTTP_UI_URL: 'http://localhost:8081',
      ROSDOCK_AUTH_MODE: 'proxy',
      ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS: '127.0.0.1',
      ROSDOCK_AUTH_PROXY_USER_HEADER: 'Remote-User',
      // The sign-out address of the test's login proxy (D-111).
      ROSDOCK_AUTH_PROXY_LOGOUT_URL: 'http://localhost:8081/proxy-sign-out',
      ROSDOCK_CORE_DATA_DIR: join(process.env.E2E_DATA, 'proxy'),
      // No Docker: never the socket of the machine that runs the tests.
      ROSDOCK_DOCKER_HOST_URL: `unix://${join(process.env.E2E_DATA, 'no-docker.sock')}`,
    }),
    {
      command: 'node e2e/login-proxy.mjs',
      url: 'http://localhost:8081/healthz',
      reuseExistingServer: false,
      env: { PROXY_PORT: '8081', UPSTREAM_PORT: '8082' },
    },
  ],
  projects: [
    ...Object.entries(sizes).flatMap(([size, viewport]) =>
      Object.entries(langs).map(([lang, locale]) => ({
        name: `${size}-${lang}`,
        testMatch: /(password|agents|encryption|hosts|stacks|newstack|remove|sites|routes|findings|tasks|updates|export|metrics|thresholds|watchsettings|html)\.spec\.ts/,
        // A browser zone other than the server's (UTC), so that the zone labels show (prompt 8.1).
        // Phones are used by touch: controls are 44 px there, 32 px with a mouse (D-106).
        use: { viewport, locale, timezoneId: 'Europe/Berlin', baseURL: 'http://localhost:8080', hasTouch: size === 'phone' },
      })),
    ),
    {
      name: 'proxy',
      testMatch: 'proxy.spec.ts',
      use: { viewport: sizes.desktop, locale: 'en-US', baseURL: 'http://localhost:8081' },
    },
    // Screenshots of every page for the design stage G1 (architecture D-106), only with
    // E2E_SCREENS=1: after the tests of desktop-de, whose data they show (e2e/screens.spec.ts).
    // "wide" is a large monitor, where pages use the full width.
    ...(process.env.E2E_SCREENS === '1'
      ? Object.entries({ desktop: sizes.desktop, wide: { width: 2560, height: 1440 }, phone: sizes.phone }).map(([size, viewport]) => ({
          name: `screens-${size}`,
          testMatch: 'screens.spec.ts',
          dependencies: ['desktop-de'],
          use: { viewport, locale: 'de-DE', timezoneId: 'Europe/Berlin', baseURL: 'http://localhost:8080', hasTouch: size === 'phone' },
        }))
      : []),
    // The rendered HTML of every page, only with E2E_HTML_REPORT: the walk of
    // screens.spec.ts without pictures, after the tests of desktop-de. Phones get a layout of
    // their own (D-108). Not with E2E_SCREENS=1: then the projects screens-* walk the same pages
    // and check the HTML on the way.
    ...(process.env.E2E_HTML_REPORT && process.env.E2E_SCREENS !== '1'
      ? Object.entries({ desktop: sizes.desktop, phone: sizes.phone }).map(([size, viewport]) => ({
          name: `html-${size}`,
          testMatch: 'screens.spec.ts',
          dependencies: ['desktop-de'],
          use: { viewport, locale: 'de-DE', timezoneId: 'Europe/Berlin', baseURL: 'http://localhost:8080', hasTouch: size === 'phone' },
        }))
      : []),
  ],
})
