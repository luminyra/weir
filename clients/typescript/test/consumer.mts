import { WeirClient, type HttpOptions } from '@luminyra/weir'

declare const options: HttpOptions
new WeirClient(options).me()
// @ts-expect-error Outside the typed user API.
new WeirClient(options).revokeKey(42)
