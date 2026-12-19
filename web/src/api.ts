// Access to the browser API of rosdock (architecture 7.2). Errors come as a code with
// parameters, which the UI translates (prompt 8); a request that changes something carries
// the CSRF token of the session (M-AUTH-06).

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly params: Record<string, string>

  constructor(status: number, code: string, params: Record<string, string> = {}) {
    super(code)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.params = params
  }
}

/** Code of a request that did not reach the server or got no answer from it. */
export const NETWORK_ERROR = 'http.network'

/** Code of an answer that redirects: a login proxy in front of rosdock wants a new login. */
export const REDIRECTED = 'http.redirected'

interface Hooks {
  csrf: () => string
  unauthorized: () => void
  reconfirm: () => Promise<boolean>
}

const hooks: Hooks = {
  csrf: () => '',
  unauthorized: () => {},
  reconfirm: () => Promise.resolve(false),
}

/** setHooks connects the API to the session and to the reconfirmation dialog. */
export function setHooks(h: Partial<Hooks>): void {
  Object.assign(hooks, h)
}

async function errorOf(resp: Response): Promise<ApiError> {
  try {
    const body = (await resp.json()) as { error?: { code?: unknown; params?: unknown } }
    const code = body.error?.code
    const params = body.error?.params
    if (typeof code === 'string') {
      return new ApiError(resp.status, code, isStringMap(params) ? params : {})
    }
  } catch {
    // not JSON: an answer of a proxy in front of rosdock
  }
  return new ApiError(resp.status, resp.status >= 500 ? 'http.internal' : 'http.unexpected')
}

function isStringMap(v: unknown): v is Record<string, string> {
  return typeof v === 'object' && v !== null && Object.values(v).every((x) => typeof x === 'string')
}

/**
 * request sends one request. A 401 ends the session in the UI; a 403 that asks for a
 * reconfirmation opens the dialog and sends the request once more after it succeeded.
 */
export async function request<T>(method: string, path: string, body?: unknown, retried = false): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (method !== 'GET' && method !== 'HEAD') {
    headers['X-CSRF-Token'] = hooks.csrf()
  }
  let resp: Response
  try {
    resp = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'manual',
    })
  } catch {
    throw new ApiError(0, NETWORK_ERROR)
  }
  if (resp.type === 'opaqueredirect') {
    throw new ApiError(0, REDIRECTED)
  }
  if (resp.ok) {
    // An answer without a body, such as 202 for a check that runs on, is no error (issue: "Check
    // now" showed one although the check had started).
    const text = await resp.text()
    if (text.trim() === '') {
      return undefined as T
    }
    try {
      return JSON.parse(text) as T
    } catch {
      throw new ApiError(resp.status, 'http.unexpected')
    }
  }
  const err = await errorOf(resp)
  if (err.status === 401 && err.code === 'auth.session.missing') {
    hooks.unauthorized()
  }
  if (err.status === 403 && err.code === 'auth.reconfirm.required' && !retried && (await hooks.reconfirm())) {
    return request<T>(method, path, body, true)
  }
  throw err
}

export const get = <T>(path: string) => request<T>('GET', path)
export const post = <T>(path: string, body?: unknown) => request<T>('POST', path, body)
export const put = <T>(path: string, body?: unknown) => request<T>('PUT', path, body)
export const del = <T>(path: string) => request<T>('DELETE', path)
