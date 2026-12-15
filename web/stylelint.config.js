// stylelint for the CSS of the UI (issue #65, docs/design.md "Checks of HTML and CSS"): the standard rules,
// and the <style> blocks of the .vue files through postcss-html.
export default {
  extends: ['stylelint-config-standard', 'stylelint-config-recommended-vue'],
  rules: {
    // Colours have six digits, as the tokens and their contrast test (tokens.test.ts) expect.
    'color-hex-length': 'long',
    // Media queries are written as (max-width: 40rem) throughout.
    'media-feature-range-notation': 'prefix',
    // Font names in the tokens keep their spelling.
    'value-keyword-case': ['lower', { ignoreProperties: ['/^--font-/'] }],
    // Rows and columns of a grid, and direction and wrapping of a flex box, read better apart.
    'declaration-block-no-redundant-longhand-properties': [true, { ignoreShorthands: ['grid-template', 'flex-flow'] }],
  },
}
