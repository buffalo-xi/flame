// Shared request layer for both subtrees.
//
// Screens that call fetch() directly re-implement the same four things by hand: the session header, JSON
// encoding, deciding whether the response is a failure, and turning that failure into copy. They drifted —
// some tested response.ok before reading the body and therefore lost the reason, some tested body.code, some
// tested neither. This module is the one implementation; the subtrees configure it instead of copying it.
//
// Both do, and no fetch() is left outside it: the tenant app builds its instance in tenant/config/api.js, the
// console builds its own in platform/api.js — each injects its session (the console's SESSION_KEYS.manage, the
// tenant app's app_flame_auth_token), its base path and its `data` unwrap. So the token source is injected and
// never assumed, and neither subtree imports the other.
//
// It understands both envelopes (nexus/docs/error-codes.md): a business failure is the one that carries an
// `error` code, a transport failure is the one that does not — and both arrive at a real HTTP status, so the
// status is a second, independent signal. Neither envelope has an integer `code` any more: it repeated the
// status, and "over quota" is already 507.
//
// Neutral root module: both subtrees may import it, it imports neither of them (see ../platform/README.md).

import { formatError } from '../locales'

/** A failed call. Carries everything a screen needs to react without re-parsing anything. */
export class RequestError extends Error {
  constructor(message, { status = 0, error = '', params = null, data = null } = {}) {
    super(message)
    this.name = 'RequestError'
    // The HTTP status is the outcome: 200 success, 400 business failure, 507 quota full. Screens branch on
    // 507 to offer "go clean up" instead of a red bar, so it must survive the trip to the caller.
    this.status = status
    // The business code (`agent.not_found`), empty on a transport failure — that one has a `reason` enum and
    // an English `message`, which is a diagnostic, not copy.
    this.error = error
    this.params = params
    this.data = data
  }
}

/** Parse the body, tolerating a gateway HTML page or an empty response. */
export const readJson = async (response) => {
  try {
    return await response.json()
  } catch {
    return null
  }
}

/** True when the body carries a business code — the field that marks a business failure, at any status. */
export const hasBizCode = (body) => !!body && typeof body.error === 'string' && body.error !== ''

/** True when the body is a business failure. */
export const isBizError = hasBizCode

/** A transport failure with no response at all (offline, DNS, connection reset) — there is no status to quote. */
const unreachableMessage = () => formatError({ error: 'common.network_lost' })

/** The response arrived but carried no envelope we could read (a gateway HTML page, a truncated reply). */
const unreadableMessage = (status) =>
  formatError({ error: 'common.invalid_response', params: { status }, message: `HTTP ${status}` })

/**
 * Localised message for a failed response, preferring the machine-readable code.
 *
 * With a body: a business code is translated; a transport body ({reason, message}) falls back to its message.
 * Without one the two causes are kept apart: a status means something answered unreadably, no status at all
 * means nothing answered. `fallback` is for the caller that knows what it was doing — a failed download says
 * "download failed", not "unreadable response" — and is used only when the body says nothing.
 */
export const messageFor = (body, response, fallback = '') => {
  if (body) {
    const text = formatError(body)
    if (text) return text
  }
  if (fallback) return fallback
  // A status means something answered and we could not read it — that is not the same complaint as an
  // unreachable service, and saying "network failed" would send the reader to the wrong place.
  const status = response ? response.status : 0
  return status ? unreadableMessage(status) : unreachableMessage()
}

/**
 * The error a failed response deserves: localised message plus everything a caller may branch on
 * (the status, the business `error` and its `params`, and the failure `data`).
 *
 * Exported so a caller holding the response itself — a blob or a stream it asked for with `raw` — builds the
 * same error instead of writing its own second version of this decision.
 */
export const errorFrom = (body, response, fallback = '') =>
  new RequestError(messageFor(body, response, fallback), {
    status: response ? response.status : 0,
    error: body?.error || '',
    params: body?.params || null,
    data: body?.data ?? null
  })

/**
 * Throw when the call failed, return the parsed body when it did not.
 *
 * Reads the body first, and that order is the whole point: the reason lives in the body (`error` plus
 * `params`), while the status only says that something failed. Testing response.ok first would discard the
 * reason and show "HTTP 400" instead of the sentence that says what to fix.
 */
export const checkOk = async (response) => {
  const body = await readJson(response)
  if (!isBizError(body) && response.ok) return body
  throw errorFrom(body, response)
}

/**
 * Build a client for one subtree.
 *
 * getToken        — reads that subtree's session; omitted means anonymous.
 * onUnauthorized  — called on 401, raw requests included, before anything is thrown (the console clears its
 *                   session and throws its own session-expired sentence; the tenant app deliberately does
 *                   not, so a forbidden action does not log you out). If it throws, that error is the one the
 *                   caller sees.
 * unwrap          — maps the parsed body to the return value. Defaults to the whole body; the console
 *                   passes `(body) => body.data` because that is its convention.
 */
export const createClient = ({ getToken, onUnauthorized, unwrap = (body) => body } = {}) => {
  // auth: false is for the login call — sending the old token along is wrong, and on a locked account it is
  // also how a rejected password turns into "session expired".
  const request = async (url, { method = 'GET', body, headers, signal, raw = false, auth = true } = {}) => {
    const finalHeaders = { ...(headers || {}) }
    const token = auth === false || !getToken ? null : getToken()
    if (token && !finalHeaders.Authorization) finalHeaders.Authorization = `Bearer ${token}`

    const isForm = typeof FormData !== 'undefined' && body instanceof FormData
    if (body !== undefined && !isForm && !finalHeaders['Content-Type']) {
      finalHeaders['Content-Type'] = 'application/json'
    }

    let response
    try {
      response = await fetch(url, {
        method,
        headers: finalHeaders,
        body: body === undefined || isForm ? body : JSON.stringify(body),
        signal
      })
    } catch (e) {
      // An aborted call is a deliberate stop, not a failure: the caller owns that decision and checks
      // the name itself, so it must reach them untouched.
      if (e?.name === 'AbortError') throw e
      // A dropped connection / DNS failure is a failed call too. Without this, it escapes as the browser's
      // own "Failed to fetch" — English, untranslatable — and every screen would have to special-case it
      // (that is how five of them ended up with a private "…: network error" string).
      throw new RequestError(unreachableMessage(), { status: 0 })
    }

    // 401 is the session's business before it is the body's, so it is settled even for a raw request: dropping
    // the token is right whether the caller goes on to parse the body or to read a stream.
    if (response.status === 401 && onUnauthorized) onUnauthorized()
    // raw: the caller wants the stream itself (a zip export, a downloaded file) and will handle failure.
    if (raw) return response
    return unwrap(await checkOk(response))
  }

  return { request }
}
