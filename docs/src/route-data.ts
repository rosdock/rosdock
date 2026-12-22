// Starlight route middleware (architecture D-170): the hero of a start page whose title is the plain
// name "rosdock" shows the two-colour wordmark instead, as the header does (components/SiteTitle.astro,
// classes rd-ros and rd-dock in styles/theme.css). The content keeps the plain name, so llms.txt and
// the page title carry no HTML. The entry is copied, not changed: the content collection is shared.
import { defineRouteMiddleware } from '@astrojs/starlight/route-data'

const wordmark =
  '<span translate="no"><span class="rd-ros">ros</span><span class="rd-dock">dock</span></span>'

export const onRequest = defineRouteMiddleware((context) => {
  const route = context.locals.starlightRoute
  const { data } = route.entry
  if (!data.hero || (data.hero.title ?? data.title) !== 'rosdock') {
    return
  }
  route.entry = { ...route.entry, data: { ...data, hero: { ...data.hero, title: wordmark } } }
})
