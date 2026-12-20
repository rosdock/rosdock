// The text of a task (6.26): the tree of markdown.ts as Vue elements, never as an HTML string.
// Check boxes can be clicked when the page allows it and their lines are known (D-160).
import { computed, defineComponent, h, type VNode } from 'vue'
import { useText } from '../i18n'
import { parse, type MdNode } from '../markdown'
import UiCheck from './ui/UiCheck.vue'

export default defineComponent({
  name: 'TaskMarkdown',
  props: {
    source: { type: String, required: true },
    /** Clicking a check box sends toggle; off while a change is on its way. */
    interactive: { type: Boolean, default: false },
    busy: { type: Boolean, default: false },
  },
  emits: {
    toggle: (line: number, want: boolean, checked: boolean) => Number.isInteger(line) && typeof want === 'boolean' && typeof checked === 'boolean',
  },
  setup(props, { emit }) {
    const { t } = useText()
    const md = computed(() => parse(props.source))

    /** The text of a node without its markup, for the name of a check box. */
    function plain(n: MdNode): string {
      if (n.t === 'text') return n.text
      if (n.t === 'box') return ''
      return n.children.map(plain).join('')
    }

    function render(n: MdNode, key: number, step = ''): VNode | string {
      switch (n.t) {
        case 'text':
          return n.text
        case 'link':
          return h('a', { key, href: n.href, target: '_blank', rel: 'noopener noreferrer' }, n.children.map((c, i) => render(c, i)))
        case 'box': {
          const line = md.value.lines?.[n.index]
          const usable = props.interactive && line !== undefined
          // UiCheck is as big as a target must be and keeps showing n.checked: the page shows
          // the new state once the server has it.
          return h(UiCheck, {
            key,
            class: 'md-box',
            modelValue: n.checked,
            disabled: !usable || props.busy,
            label: t(n.checked ? 'tasks.step.uncheck' : 'tasks.step.check', { step }),
            hideLabel: true,
            'onUpdate:modelValue': (checked: unknown) => {
              if (usable) {
                emit('toggle', line, n.checked, !!checked)
              }
            },
          })
        }
      }
      const attrs: Record<string, unknown> = { key }
      if (n.start !== undefined) {
        attrs.start = n.start
      }
      if (n.align) {
        attrs.class = `md-${n.align}`
      }
      if (n.tag === 'h3') {
        attrs.class = `md-h md-h${n.level ?? 1}`
      }
      if (n.tag === 'li' && n.children[0]?.t === 'box') {
        attrs.class = 'md-task'
        // The step is the text of the item, without the lists inside it.
        const own = n.children.filter((c) => !(c.t === 'el' && (c.tag === 'ul' || c.tag === 'ol')))
        const step = own.map(plain).join('').trim().replace(/\s+/g, ' ').slice(0, 80)
        return h('li', attrs, n.children.map((c, i) => render(c, i, step)))
      }
      return h(n.tag, attrs, n.tag === 'hr' || n.tag === 'br' ? undefined : n.children.map((c, i) => render(c, i)))
    }

    return () => h('div', { class: 'task-md' }, md.value.nodes.map((c, i) => render(c, i)))
  },
})
