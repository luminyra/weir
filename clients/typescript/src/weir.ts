import { WeirApi, type WeirKeyQuery, type WeirUsageQuery } from './api.js'

export * from './api.js'

/** Ward self-service only. The base URL precedes /weir. */
export class WeirClient extends WeirApi {
  /** Walk key metadata only. Breaking the loop stops further requests. */
  async *keyPages({ after, limit }: WeirKeyQuery = {}, signal?: AbortSignal) {
    const seen = new Set<string>()
    for (;;) {
      signal?.throwIfAborted()
      if (after && seen.has(after)) throw new Error('Repeated key cursor')
      if (after) seen.add(after)
      const page = await this.keys({ after, limit }, signal)
      signal?.throwIfAborted()
      after = page.next
      yield page
      if (!after) return
    }
  }

  /** The query filters usage only. Budgets always reflect the current member. */
  async spending(query: Pick<WeirUsageQuery, 'from' | 'to' | 'by' | 'split' | 'project' | 'session'> = {},
                 signal?: AbortSignal) {
    const [usage, { budgets }] = await Promise.all([this.usage(query, signal), this.budgets(signal)])
    return { usage, budgets }
  }
}
