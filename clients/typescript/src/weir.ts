import { Http, segment, type HttpOptions } from './http.js'

export interface WeirMember {
  id: string
  name: string
  email?: string
  avatar?: string
  role: string
  disabled?: boolean
  max_concurrency?: number
  ward_app_id?: string
  ward_user_id?: string
  created_at: string
  updated_at: string
}

export interface WeirKey {
  application_id: string
  deny_all?: boolean
  disabled?: boolean
  id: string
  name?: string
  member_id: string
  project_id?: string
  admin?: boolean
  end_users?: boolean
  allowed?: string[]
  rpm?: number
  tpm?: number
  max_concurrency?: number
  expires_at?: string
  revoked_at?: string
  last_used_at?: string
  created_at: string
}

export interface WeirIdentity {
  issuer: string
  app_id: string
  user_id: string
  email?: string
  name?: string
  roles?: string[]
  organization_id?: string
  organization_roles?: string[]
}

export interface WeirUsageRow {
  group: string
  name?: string
  split?: string
  split_name?: string
  requests: number
  errors: number
  input_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  output_tokens: number
  audio_tokens: number
  audio_seconds: number
  characters: number
  image_tokens: number
  output_images: number
  web_search_calls: number
  cost: string
  estimated_cost: string
  unknown_requests: number
  ttft_p50_ms: number
  duration_p50_ms: number
  duration_p95_ms: number
}

export interface WeirKeyRequest {
  name: string
  application?: string
  project?: string
  allowed?: string[]
  rpm?: number
  tpm?: number
  expires_at?: string
}

export interface WeirUsageQuery {
  from?: string
  to?: string
  by?: string
  split?: string
  /** @deprecated Personal usage is scoped by the signed-in identity. */
  application?: string
  project?: string
  session?: string
  /** @deprecated Per-end-user reports require a trusted backend. */
  end_user?: string
  /** @deprecated Personal usage does not paginate. */
  after?: string
  /** @deprecated Personal usage does not paginate. */
  limit?: number
}

export interface WeirBudget {
  subject: string
  name?: string
  limits: {window: string, max: string, spent?: string, reserved?: string}[]
  updated_at?: string
}

const me = '/weir/v1/me'

/** Ward self-service only. The base URL precedes /weir. */
export class WeirClient {
  readonly #http: Http
  constructor(options: HttpOptions) { this.#http = new Http(options) }

  me(signal?: AbortSignal) {
    return this.#http.request<{member: WeirMember, ward: WeirIdentity}>('GET', me, {}, {signal})
  }

  updateMe(profile: Partial<Pick<WeirMember, 'name' | 'email' | 'avatar'>>, signal?: AbortSignal) {
    return this.#http.request<WeirMember>('PATCH', me, profile, {signal})
  }

  keys(query: {after?: string, limit?: number} = {}, signal?: AbortSignal) {
    return this.#http.request<{keys: WeirKey[], next?: string}>('GET', me + '/keys', query, {signal})
  }

  keyOptions(signal?: AbortSignal) {
    return this.#http.request<{models: string[], default_rpm: number, default_tpm: number}>(
      'GET', me + '/key-options', {}, {signal})
  }

  /** Show key to its owner once. Never log or cache the response. */
  createKey(input: WeirKeyRequest, signal?: AbortSignal) {
    return this.#http.request<{key: string, record: WeirKey}>('POST', me + '/keys', input, {signal})
  }

  revokeKey(id: string, signal?: AbortSignal) {
    return this.#http.request<WeirKey>('DELETE', me + '/keys/' + segment(id), {}, {signal})
  }

  usage(query: WeirUsageQuery = {}, signal?: AbortSignal) {
    return this.#http.request<{
      from: string, to: string, rows: WeirUsageRow[], total_cost: string, total_requests: number, next?: string
    }>('GET', me + '/usage', query, {signal})
  }

  budgets(signal?: AbortSignal) {
    return this.#http.request<{budgets: WeirBudget[]}>('GET', me + '/budgets', {}, {signal})
  }

  /** Walk key metadata only. Breaking the loop stops further requests. */
  async *keyPages({ after, limit }: { after?: string, limit?: number } = {}, signal?: AbortSignal) {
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
