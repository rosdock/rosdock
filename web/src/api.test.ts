import { afterEach, describe, expect, it, vi } from 'vitest'
import { NETWORK_ERROR, REDIRECTED, get, post, setHooks } from './api'

type Call = { url: string; init: RequestInit }

function mockFetch(...answers: (Response | Error)[]): Call[] {
  const calls: Call[] = []
  vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
    calls.push({ url, init })
    const a = answers.shift()
    return a instanceof Error ? Promise.reject(a) : Promise.resolve(a)
  })
  return calls
}

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

afterEach(() => {
  vi.unstubAllGlobals()
  setHooks({ csrf: () => '', unauthorized: () => {}, reconfirm: () => Promise.resolve(false) })
})

describe('request', () => {
  it('sends the CSRF token only with changing requests', async () => {
    setHooks({ csrf: () => 'token-1' })
    const calls = mockFetch(json(200, { a: 1 }), json(200, { b: 2 }))
    expect(await get('/api/x')).toEqual({ a: 1 })
    expect(await post('/api/y', { v: 1 })).toEqual({ b: 2 })
    const h0 = calls[0]!.init.headers as Record<string, string>
    const h1 = calls[1]!.init.headers as Record<string, string>
    expect(h0['X-CSRF-Token']).toBeUndefined()
    expect(h1['X-CSRF-Token']).toBe('token-1')
    expect(h1['Content-Type']).toBe('application/json')
    expect(calls[1]!.init.credentials).toBe('same-origin')
    expect(calls[1]!.init.redirect).toBe('manual')
  })

  it('takes an answer without a body as done, and a broken body as an error of the server', async () => {
    // "Check now" answers 202 without a body: the check runs on (issue of the updates page).
    mockFetch(new Response(null, { status: 202 }), new Response(null, { status: 204 }), new Response('<html>', { status: 200 }))
    expect(await post('/api/updates/check')).toBeUndefined()
    expect(await post('/api/x')).toBeUndefined()
    await expect(get('/api/y')).rejects.toMatchObject({ code: 'http.unexpected', status: 200 })
  })

  it('turns error answers into codes', async () => {
    mockFetch(json(429, { error: { code: 'auth.rate_limited', params: { seconds: '3' } } }), new Response('<html>', { status: 502 }))
    await expect(post('/api/auth/login')).rejects.toMatchObject({ status: 429, code: 'auth.rate_limited', params: { seconds: '3' } })
    await expect(get('/api/x')).rejects.toMatchObject({ status: 502, code: 'http.internal' })
  })

  it('reports a network error and a redirect of a login proxy', async () => {
    // With redirect "manual" a browser hands over a redirect as an opaque answer.
    const redirect = new Response(null, { status: 200 })
    Object.defineProperty(redirect, 'type', { value: 'opaqueredirect' })
    mockFetch(new TypeError('offline'), redirect)
    await expect(get('/api/x')).rejects.toMatchObject({ code: NETWORK_ERROR })
    await expect(get('/api/x')).rejects.toMatchObject({ code: REDIRECTED })
  })

  it('ends the session in the UI at 401', async () => {
    const unauthorized = vi.fn()
    setHooks({ unauthorized })
    mockFetch(json(401, { error: { code: 'auth.session.missing' } }))
    await expect(get('/api/audit')).rejects.toMatchObject({ status: 401 })
    expect(unauthorized).toHaveBeenCalledOnce()
  })

  it('asks for a reconfirmation and sends the request once more', async () => {
    const reconfirm = vi.fn(() => Promise.resolve(true))
    setHooks({ reconfirm })
    const need = () => json(403, { error: { code: 'auth.reconfirm.required' } })
    const calls = mockFetch(need(), json(200, { done: true }))
    expect(await post('/api/confirm/thing', { x: 1 })).toEqual({ done: true })
    expect(reconfirm).toHaveBeenCalledOnce()
    expect(calls).toHaveLength(2)

    // Asked again after the retry: no loop.
    mockFetch(need(), need())
    await expect(post('/api/confirm/thing')).rejects.toMatchObject({ code: 'auth.reconfirm.required' })
    expect(reconfirm).toHaveBeenCalledTimes(2)

    // Cancelled dialog: the error stays.
    reconfirm.mockImplementation(() => Promise.resolve(false))
    mockFetch(need())
    await expect(post('/api/confirm/thing')).rejects.toMatchObject({ code: 'auth.reconfirm.required' })
  })
})
