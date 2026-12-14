// Builds the pattern page on its own (D-109), for its approval as a private page:
// "npm run build:patterns" writes dist-patterns/, which is not in the repository, never in
// dist/ and never in the image.
import { mergeConfig } from 'vite'
import base from './vite.config.ts'

export default mergeConfig(base, {
  base: './',
  build: {
    outDir: 'dist-patterns',
    emptyOutDir: true,
    rollupOptions: { input: 'patterns.html' },
  },
})
