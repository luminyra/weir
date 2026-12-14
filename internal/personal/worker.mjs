// One trusted OpenCode auth provider per process. Keep stdout exclusively
// for the status line and response bytes when talking to the Go transport.
import { pathToFileURL } from "node:url"
import { homedir } from "node:os"
import { join } from "node:path"
import { mkdir, readFile, rename, writeFile } from "node:fs/promises"
import { createInterface } from "node:readline/promises"
import { once } from "node:events"

const [mode, file, index] = process.argv.slice(1)
const builtin = file === "codex" || file === "claude"
const root = join(homedir(), ".weir", "plugins")
const interactive = mode === "login" || mode === "status"
if (!interactive) console.log = console.info = console.debug = console.error
let id,
  config = { provider: {} }

function authFile() {
  if (!id) throw Error("provider not initialized")
  return join(root, id + (process.env.WEIR_PROFILE ? "." + process.env.WEIR_PROFILE : "") + ".json")
}

async function getAuth() {
  try {
    return JSON.parse(await readFile(authFile(), "utf8"))
  } catch (e) {
    if (e.code !== "ENOENT") throw e
  }
}

async function setAuth({ path, body }) {
  if (path.id !== id || !["api", "oauth"].includes(body.type)) throw Error("invalid auth")
  await mkdir(root, { recursive: true, mode: 0o700 })
  const tmp = authFile() + "." + crypto.randomUUID()
  await writeFile(tmp, JSON.stringify(body), { mode: 0o600, flag: "wx" })
  await rename(tmp, authFile())
  return { data: true }
}

async function load() {
  if (builtin) return subscription(file)
  const mod = await import(pathToFileURL(file).href)
  const init = mod.default?.server ?? mod.default ?? Object.values(mod).find((v) => typeof v === "function")
  const ctx = {
    directory: root,
    worktree: root,
    client: { auth: { set: setAuth }, app: { log: async () => ({}) } },
  }
  const hooks = await init(ctx)
  if (
    !/^[a-z0-9][a-z0-9_-]{0,62}$/.test(hooks?.auth?.provider ?? "") ||
    typeof hooks.auth.loader !== "function"
  )
    throw Error("missing OpenCode auth provider")
  id = hooks.auth.provider
  await hooks.config?.(config)
  return hooks
}

async function login(auth) {
  const methods = auth.methods ?? []
  methods.forEach((m, i) => console.error(i, m.label))
  const method = methods[Number(index)]
  if (!method) throw Error("no such login method")
  const rl = createInterface({ input: process.stdin, output: process.stderr })
  try {
    const inputs = {}
    for (const p of method.prompts ?? []) {
      if (p.condition && !p.condition(inputs)) continue
      const options = p.options?.map((o) => o.value)
      const value = await rl.question(p.message + (options ? " (" + options.join("/") + ")" : "") + " ")
      if ((options && !options.includes(value)) || p.validate?.(value)) throw Error("invalid choice")
      inputs[p.key] = value
    }
    let result
    if (method.type === "oauth") {
      const flow = await method.authorize(inputs)
      console.error(flow.url, flow.instructions ?? "")
      result = await flow.callback(flow.method === "code" ? await rl.question("Code: ") : undefined)
    } else if (method.authorize) {
      result = await method.authorize(inputs)
    } else {
      // Read the key through a pipe rather than echo it in the terminal.
      if (process.stdin.isTTY) throw Error("pipe an API key on stdin")
      result = { type: "success", key: await rl.question("") }
    }
    if (result?.type !== "success" || (!result.key && !result.refresh && !result.access))
      throw Error("authorization failed")
    const { type, ...body } = result
    await setAuth({ path: { id }, body: { ...body, type: body.key ? "api" : "oauth" } })
    console.error("Saved credentials for", id)
  } finally {
    rl.close()
  }
}

async function run() {
  const hooks = await load()
  const { auth } = hooks
  if (mode === "check") {
    if (builtin) {
      const cwd = mkdtempSync(join(tmpdir(), "weir-check-"))
      try {
        if (!loggedIn(file, cwd)) process.exitCode = 1
      } finally {
        rmSync(cwd, { recursive: true, force: true })
      }
    } else if (!(await getAuth())) process.exitCode = 1
    return
  }
  if (mode === "login") return login(auth)
  if (mode === "status") {
    console.error(id, (await getAuth())?.type ?? "not signed in")
    return
  }
  const provider = { id, models: {}, ...config.provider[id] }
  const dialect =
    { "@ai-sdk/anthropic": "anthropic", "@ai-sdk/openai": "responses", "@ai-sdk/google": "gemini" }[
      provider.npm
    ] ?? "openai"
  if (mode === "metadata") return output(JSON.stringify({ id, dialect }))
  let account = builtin ? undefined : await getAuth()
  if (
    account?.type === "oauth" &&
    auth.refresh &&
    account.expires <= Date.now() + (auth.refreshLead ?? 60000)
  ) {
    account = { ...account, ...(await auth.refresh(account, provider)) }
    await setAuth({ path: { id }, body: account })
  }
  if (mode === "usage") return readUsage(auth, provider)
  let raw = ""
  process.stdin.setEncoding("utf8")
  for await (const chunk of process.stdin) raw += chunk
  const req = JSON.parse(raw)
  const opts = (await auth.loader(getAuth, provider)) ?? {}
  const base =
    opts.baseURL ??
    provider.options?.baseURL ??
    provider.api ??
    (opts.fetch ? "https://" + id + ".invalid" : undefined)
  if (!base) throw Error("provider needs a base URL")
  const headers = new Headers(req.headers)
  for (const [k, v] of Object.entries(provider.options?.headers ?? {})) headers.set(k, v)
  for (const [k, v] of Object.entries(opts.headers ?? {})) headers.set(k, v)
  const key = opts.apiKey ?? provider.options?.apiKey ?? (account?.type === "api" ? account.key : undefined)
  if (key) {
    if (dialect === "anthropic") headers.set("x-api-key", key)
    else if (dialect === "gemini") headers.set("x-goog-api-key", key)
    else headers.set("authorization", "Bearer " + key)
  }
  const url = base.replace(/\/+$/, "") + req.path
  const response = await (opts.fetch ?? fetch)(url, {
    method: "POST",
    headers,
    body: req.body,
    redirect: "error",
  })
  if (response.status === 401 && account?.type === "oauth" && auth.refresh) {
    // Avoid replaying a generation. Flag this token for the next request,
    // unless the loader has already replaced it.
    const current = await getAuth()
    if (current?.access === account.access)
      await setAuth({ path: { id }, body: { ...current, expires: 0 } })
  }
  await reply(response)
}

async function output(data) {
  if (!process.stdout.write(data)) await once(process.stdout, "drain")
}

let started = false
async function reply(response) {
  started = true
  await output(
    JSON.stringify({ status: response.status, retry: response.headers.get("retry-after") ?? "" }) + "\n",
  )
  if (response.body) for await (const chunk of response.body) await output(chunk)
}

try {
  await run()
} catch (err) {
  if (mode === "fetch" && !started)
    await reply(failure(502, "Provider failed. Check weir auth status and the plugin configuration."))
  else {
    if (interactive)
      console.error("OpenCode authorization failed. Check the module, method and login inputs.")
    process.exitCode = 1
  }
}
process.stdout.write("", () => process.exit(process.exitCode ?? 0))
