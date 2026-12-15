// html-validate for the templates of the UI (issue #65, docs/design.md "Checks of HTML and CSS").
// npm run check:html checks every .vue file and the two HTML entry points; the end-to-end
// tests check the HTML the browser renders (e2e/html.ts).
export default {
  plugins: ['html-validate-vue'],
  extends: ['html-validate:recommended', 'html-validate-vue:recommended'],
  elements: [
    'html5',
    {
      // UiButton renders a <button> with type="button" unless told otherwise; with
      // type="submit" it submits its form (wcag/h32). html-validate looks names up in
      // lower case.
      uibutton: {
        flow: true,
        phrasing: true,
        interactive: true,
        focusable: true,
        submitButton: (node) => node.getAttribute('type') === 'submit',
      },
    },
  ],
  transform: {
    '^.*\\.vue$': 'html-validate-vue',
  },
  rules: {
    // Building blocks are Vue components in PascalCase (UiButton, RouterLink).
    'element-case': ['error', { style: ['lowercase', 'pascalcase'] }],
    'element-name': [
      'error',
      {
        pattern: '^([a-z][a-z0-9\\-._]*-[a-z0-9\\-._]*|[A-Z][A-Za-z0-9]*)$',
        // Elements inside an inline <svg>, which the HTML metadata does not know.
        whitelist: ['circle', 'clipPath', 'defs', 'ellipse', 'g', 'line', 'path', 'polygon', 'polyline', 'rect', 'text', 'title', 'tspan', 'use'],
      },
    ],
    // The way Vite and the rest of the code write them.
    'doctype-style': ['error', { style: 'lowercase' }],
    'void-style': ['error', { style: 'omit' }],
    // Bound styles carry computed values (a chosen colour, a column width) and are set by
    // Vue through the CSSOM, which the CSP allows; a fixed style belongs in CSS.
    'no-inline-style': ['error', { exclude: [':style', 'v-bind:style'] }],
  },
}
