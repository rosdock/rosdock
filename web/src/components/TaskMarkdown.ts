// The text of a task (6.26): the tree of markdown.ts as Vue elements, never as an HTML string.
// Check boxes can be clicked when the page allows it and their lines are known (D-160).
import { computed, defineComponent, h, type VNode } from 'vue'
import { useText } from '../i18n'
import { parse, type MdNode } from '../markdown'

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

    function render(n: MdNode, key: number): VNode | string {
      switch (n.t) {
        case 'text':
          return n.text
        case 'link':
          return h('a', { key, href: n.href, target: '_blank', rel: 'noopener noreferrer' }, n.children.map(render))
        case 'box': {
          const line = md.value.lines?.[n.index]
          const usable = props.interactive && line !== undefined
          return h('input', {
            key,
            type: 'checkbox',
            class: 'md-box',
            checked: n.checked,
            disabled: !usable || props.busy,
            'aria-label': n.checked ? t('tasks.step.uncheck') : t('tasks.step.check'),
            onChange: (e: Event) => {
              const box = e.target as HTMLInputElement
              const checked = box.checked
              box.checked = n.checked // the page shows the new state once the server has it
              if (usable) {
                emit('toggle', line, n.checked, checked)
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
      }
      return h(n.tag, attrs, n.tag === 'hr' || n.tag === 'br' ? undefined : n.children.map(render))
    }

    return () => h('div', { class: 'task-md' }, md.value.nodes.map(render))
  },
})
