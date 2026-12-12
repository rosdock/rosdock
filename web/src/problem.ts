import { reactive } from 'vue'

/** A problem that keeps the UI from starting, for example a login proxy that refuses. */
export const problem = reactive<{ error: unknown }>({ error: null })
