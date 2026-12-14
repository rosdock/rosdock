// Entry of the pattern page (D-109). It loads the design system the way G1.2 will load it
// for the whole UI: fonts, tokens and base, without the old styles.css.
import { createApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import '../design/fonts.css'
import '../design/tokens.css'
import '../design/base.css'
import { i18n } from '../i18n'
import PatternsPage from './PatternsPage.vue'

// Links and tabs of the samples need a router; the page stays where it is.
const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:rest(.*)*', component: { render: () => null } }],
})
void router.push('/hosts/web-01')

i18n.global.locale.value = 'de'
createApp(PatternsPage).use(router).use(i18n).mount('#app')
