// The documentation website of rosdock (architecture D-170): Astro with Starlight, dark only, in the
// colours of the logo (D-106), fonts served by the site itself (D-107), nothing from other servers (D-112).
// Only the pages under src/content/docs/ are part of the site; the Markdown files next to this file are
// the documentation for developers and stay as they are.
import { defineConfig, passthroughImageService } from 'astro/config'
import starlight from '@astrojs/starlight'
import starlightLlmsTxt from 'starlight-llms-txt'

// The address the site will have once it is published; llms.txt and the sitemap need a full URL.
// Placeholder until the export to GitHub is decided (D-134).
const site = 'https://rosdock.github.io'
const base = '/docs'

export default defineConfig({
  site,
  base,
  // No image processing: sharp (libvips, LGPL-3.0) is only installed as an optional dependency of
  // astro and is never called (D-170).
  image: { service: passthroughImageService() },
  // No requests to other servers while building or in the page (D-112).
  telemetry: false,
  integrations: [
    starlight({
      title: 'rosdock',
      description:
        'rosdock manages Docker Compose stacks on many hosts from one Git repository: a server with the web UI and a small agent on every Docker host.',
      logo: { src: './src/assets/signet-dark.svg', alt: 'rosdock' },
      favicon: '/favicon.svg',
      defaultLocale: 'root',
      locales: {
        root: { label: 'English', lang: 'en' },
        de: { label: 'Deutsch', lang: 'de' },
      },
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/rosdock/rosdock' }],
      customCss: [
        './src/styles/fonts.css',
        './src/styles/theme.css',
      ],
      // Dark only: no theme switch, and nothing that picks the light colours (D-170).
      // SiteTitle: the two-colour wordmark "ros" + "dock", as in the hero of the start page.
      components: {
        SiteTitle: './src/components/SiteTitle.astro',
        ThemeSelect: './src/components/Empty.astro',
        ThemeProvider: './src/components/Empty.astro',
      },
      expressiveCode: { themes: ['starlight-dark'] },
      // The hero of the start page shows the two-colour wordmark (src/route-data.ts).
      routeMiddleware: './src/route-data.ts',
      sidebar: [
        {
          label: 'Start here',
          translations: { de: 'Erste Schritte' },
          items: [{ slug: 'getting-started' }],
        },
      ],
      plugins: [
        starlightLlmsTxt({
          projectName: 'rosdock',
          description:
            'rosdock manages Docker Compose stacks on many hosts from one Git repository: a server with the web UI and a small agent on every Docker host that connects to the server by itself.',
          details:
            'The documentation is split into sets below, one per area of the site. Load only the set a question needs; llms-full.txt holds everything, llms-small.txt a shorter version without tips and notes.',
          // One file per area of the sidebar: llms.txt is the menu that links to each (D-170).
          customSets: [
            {
              label: 'Start here',
              description: 'what rosdock is and how to install the server and the first agent',
              paths: ['getting-started'],
            },
          ],
        }),
      ],
    }),
  ],
})
