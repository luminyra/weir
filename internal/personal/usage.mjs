// Query the CLI's own allowance display. Never read OAuth files or use a
// model completion as a quota probe.
async function codexUsage(cwd) {
  const server = spawn("codex", ["app-server"], { cwd, stdio: ["pipe", "pipe", "ignore"] })
  const stop = () => server.kill("SIGTERM")
  process.once("SIGINT", stop)
  server.stdin.on("error", () => {})
  const send = (method, params, id) => server.stdin.write(JSON.stringify({ id, method, params }) + "\n")
  try {
    send("initialize", { clientInfo: { name: "weir", version: "1.0.0" } }, 1)
    for await (const line of lines({ input: server.stdout })) {
      const msg = JSON.parse(line)
      if (msg.id === 1 && msg.result) {
        send("initialized")
        send("account/rateLimits/read", {}, 2)
      } else if (msg.id === 2 && msg.result) {
        const limits = msg.result.rateLimits ?? msg.result.rateLimitsByLimitId?.codex
        const windows = []
        for (const k of ["primary", "secondary"]) {
          const w = limits?.[k]
          if (!w || !Number.isFinite(w.usedPercent)) continue
          const m = w.windowDurationMins
          const name = !m ? k : m % 1440 === 0 ? m / 1440 + "d" : m % 60 === 0 ? m / 60 + "h" : m + "m"
          windows.push({ name, used: w.usedPercent, resetsAt: w.resetsAt, span: m ? m * 60 : 0 })
        }
        // The credit balance is an optional add-on. Zero credits do not
        // imply a spent plan.
        return { windows, plan: limits?.planType }
      } else if (msg.error) throw Error("account query failed")
    }
    throw Error("missing account limits")
  } finally {
    process.off("SIGINT", stop)
    stop()
  }
}

function claudeReset(line, now) {
  // The CLI prints a local month/day with no year. Run it in UTC and
  // only infer the next year when the next reset is within a month.
  const m =
    /resets\s+(?:on )?(?:([A-Za-z]+)\s+(\d{1,2})(?:,)?\s+(?:at )?)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)\b/i.exec(
      line,
    )
  if (!m) return
  const month = m[1]
    ? "jan feb mar apr may jun jul aug sep oct nov dec".split(" ").indexOf(m[1].slice(0, 3).toLowerCase())
    : now.getUTCMonth()
  if (month < 0) return
  const hour = (Number(m[3]) % 12) + (m[5].toLowerCase() === "pm" ? 12 : 0)
  const reset = new Date(
    Date.UTC(now.getUTCFullYear(), month, Number(m[2] ?? now.getUTCDate()), hour, Number(m[4] ?? 0)),
  )
  if (reset < now) {
    if (!m[1]) reset.setUTCDate(reset.getUTCDate() + 1)
    else reset.setUTCFullYear(reset.getUTCFullYear() + 1)
  }
  if (reset - now <= 32 * 86400000) return reset.toISOString()
}

async function claudeUsage(cwd) {
  const args = [
    "--print",
    "--setting-sources",
    "",
    "--safe-mode",
    "--restricted",
    "--tools",
    "",
    "--strict-mcp-config",
    "--no-session-persistence",
    "--output-format",
    "json",
    "/usage",
  ]
  const child = spawn("claude", args, {
    cwd,
    env: { ...process.env, TZ: "UTC", LANG: "en_US.UTF-8" },
    stdio: ["ignore", "pipe", "ignore"],
  })
  const stop = () => child.kill("SIGKILL")
  process.once("SIGINT", stop)
  try {
    let raw = ""
    child.stdout.setEncoding("utf8")
    for await (const chunk of child.stdout) raw += chunk
    const response = JSON.parse(raw)
    if (response.is_error || response.usage?.input_tokens > 0) throw Error("usage command unavailable")
    const windows = []
    for (const line of response.result.split("\n")) {
      const m = /^Current (session|week)(?: \(([^)]+)\))?:\s*([\d.]+)% used/i.exec(line.trim())
      if (!m) continue
      const session = m[1].toLowerCase() === "session"
      const model = m[2] && !/^all models$/i.test(m[2]) ? m[2] : ""
      windows.push({
        name: session ? "5h" : "7d",
        model,
        used: Number(m[3]),
        resetsAt: claudeReset(line, new Date()),
        span: session ? 18000 : 604800,
      })
    }
    return { windows }
  } finally {
    process.off("SIGINT", stop)
    stop()
  }
}

async function readUsage(auth, provider) {
  let usage
  if (builtin) {
    const cwd = mkdtempSync(join(tmpdir(), "weir-usage-"))
    try {
      if (!loggedIn(file, cwd)) throw Error("not logged in")
      usage = await (file === "codex" ? codexUsage(cwd) : claudeUsage(cwd))
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  } else {
    if (!auth.usage) return output(JSON.stringify({ unsupported: true }))
    usage = await auth.usage(getAuth, provider)
  }
  if (usage?.error) throw Error("quota unavailable")
  const windows = []
  for (const w of usage?.windows ?? []) {
    if (!Number.isFinite(w.used) || w.used < 0) continue
    let reset = w.resetsAt
    if (typeof reset === "number" && reset < 1e12) reset *= 1000
    const resets_at =
      reset && Number.isFinite(new Date(reset).getTime()) ? new Date(reset).toISOString() : undefined
    windows.push({
      name: String(w.name ?? "window"),
      used: w.used,
      limit: 100,
      unit: "%",
      resets_at,
      span: w.span ?? 0,
      model: w.model ?? "",
    })
  }
  if (!windows.length) throw Error("no quota windows")
  return output(JSON.stringify({ windows, plan: usage.plan }))
}
