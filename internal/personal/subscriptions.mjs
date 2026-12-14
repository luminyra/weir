// Built-ins implement the same auth.loader / fetch boundary as external
// providers. Only the published CLIs handle subscription credentials.
import { spawn, spawnSync } from "node:child_process"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { createInterface as lines } from "node:readline"

function failure(status, message) {
  return Response.json({ error: { type: "invalid_request_error", message } }, { status })
}

function subscription(name) {
  return {
    auth: {
      provider: name,
      loader: async () => ({
        baseURL: "https://" + name + ".invalid",
        fetch: async (_, init) => generate(name, JSON.parse(init.body)),
      }),
    },
  }
}

function loggedIn(name, cwd) {
  const codex = name === "codex"
  const r = spawnSync(name, codex ? ["login", "status"] : ["auth", "status", "--json"], {
    cwd,
    encoding: "utf8",
    timeout: 15000,
    stdio: ["ignore", "pipe", "pipe"],
  })
  if (r.status !== 0) return false
  if (codex) return /Logged in using ChatGPT/i.test(r.stdout + r.stderr)
  const status = JSON.parse(r.stdout)
  return status.loggedIn && status.authMethod === "claude.ai"
}

function promptFor(req) {
  if (
    !Array.isArray(req.messages) ||
    !req.messages.length ||
    req.n > 1 ||
    req.functions?.length ||
    (req.response_format?.type && req.response_format.type !== "text")
  )
    return
  const messages = []
  for (const m of req.messages) {
    if (!["system", "developer", "user", "assistant", "tool"].includes(m.role)) return
    let text = m.content ?? (m.tool_calls ? "" : null)
    if (Array.isArray(text) && text.every((p) => p.type === "text")) text = text.map((p) => p.text).join("")
    if (typeof text !== "string") return
    messages.push({ role: m.role, content: text, tool_calls: m.tool_calls, tool_call_id: m.tool_call_id })
  }
  if (messages.length === 1 && messages[0].role === "user") return messages[0].content
  return (
    "Continue the following conversation. Return only the next assistant message.\n" +
    JSON.stringify(messages)
  )
}

// The CLI may request a client function but never runs it. Buffer its
// structured decision before releasing any function arguments to the client.
const toolSchema = {
  type: "object",
  additionalProperties: false,
  required: ["content", "calls"],
  properties: {
    content: { type: "string" },
    calls: {
      type: "array",
      items: {
        type: "object",
        additionalProperties: false,
        required: ["name", "arguments"],
        properties: { name: { type: "string" }, arguments: { type: "string" } },
      },
    },
  },
}
function toolPrompt(req, prompt) {
  return [
    "You are responding through a client that executes functions. Never execute tools yourself.",
    "Return a JSON object with content (text) and calls (array). For each call give name and arguments (a JSON-encoded object string).",
    "When the answer needs no tools use an empty calls array. Follow tool_choice.",
    JSON.stringify({
      tools: req.tools,
      tool_choice: req.tool_choice ?? "auto",
      parallel_tool_calls: req.parallel_tool_calls,
    }),
    prompt,
  ].join("\n")
}
function decision(req, raw) {
  const { content, calls } = JSON.parse(raw)
  const choice = req.tool_choice
  if (
    typeof content !== "string" ||
    !Array.isArray(calls) ||
    (!calls.length && (choice === "required" || choice?.function)) ||
    (calls.length > 1 && req.parallel_tool_calls === false)
  )
    throw Error("invalid tool choice")
  if (!calls.length) return { role: "assistant", content }
  const tool_calls = calls.map((c) => {
    const obj = JSON.parse(c.arguments)
    if (
      !obj ||
      Array.isArray(obj) ||
      typeof obj !== "object" ||
      !req.tools.some((t) => t.type === "function" && t.function.name === c.name) ||
      (choice?.function && c.name !== choice.function.name)
    )
      throw Error("unknown tool")
    return {
      type: "function",
      id: "call_" + crypto.randomUUID(),
      function: { name: c.name, arguments: c.arguments },
    }
  })
  return { role: "assistant", content: content || null, tool_calls }
}

function flags(name, model, cwd, tools) {
  const schema = []
  if (tools && name === "codex") {
    const path = join(cwd, "output.json")
    writeFileSync(path, JSON.stringify(toolSchema))
    schema.push("--output-schema", path)
  } else if (tools) schema.push("--json-schema", JSON.stringify(toolSchema))

  const selection = model === "default" ? [] : ["--model", model]
  if (name === "codex")
    return [
      "exec",
      "--json",
      "--ephemeral",
      "--ignore-user-config",
      "--ignore-rules",
      "--skip-git-repo-check",
      "--sandbox",
      "read-only",
      "--disable",
      "shell_tool",
      "--disable",
      "unified_exec",
      "--disable",
      "hooks",
      "--disable",
      "multi_agent",
      "-c",
      'web_search="disabled"',
      ...schema,
      ...selection,
      "-",
    ]
  return [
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
    "stream-json",
    "--verbose",
    "--include-partial-messages",
    ...schema,
    ...selection,
  ]
}

async function* events(name, req, prompt) {
  const cwd = mkdtempSync(join(tmpdir(), "weir-"))
  let child
  const stop = () => {
    child?.kill("SIGKILL")
  }
  process.once("SIGINT", stop)
  try {
    if (!loggedIn(name, cwd)) {
      yield { error: failure(503, "Check CLI installation and run weir auth login " + name) }
      return
    }
    child = spawn(name, flags(name, req.model, cwd, req.tools?.length), {
      cwd,
      stdio: ["pipe", "pipe", "ignore"],
    })
    const exit = new Promise((resolve) => {
      child.once("error", () => resolve(-1))
      child.once("close", resolve)
    })
    child.stdin.on("error", () => {})
    child.stdin.end(prompt)
    let input = 0,
      output = 0,
      cached = 0,
      done = false,
      sent = false
    for await (const line of lines({ input: child.stdout })) {
      if (!line.trim()) continue
      const e = JSON.parse(line)
      if (e.type === "error" && /^Reconnecting/i.test(e.message ?? "")) continue
      if (e.type === "rate_limit_event" && e.rate_limit_info?.status === "rejected") {
        const resp = failure(429, "Subscription limit reached")
        const wait = Math.ceil(e.rate_limit_info.resetsAt - Date.now() / 1000)
        if (Number.isFinite(wait) && wait > 0) resp.headers.set("retry-after", String(wait))
        yield { error: resp }
        return
      }
      if (e.type === "error" || e.type === "turn.failed" || e.is_error) {
        const limited = /rate.limit|usage.limit|hit your limit|quota|too many requests/i.test(
          JSON.stringify(e),
        )
        yield {
          error: failure(
            limited ? 429 : 502,
            limited ? "Subscription limit reached" : name + " request failed. Check login and model.",
          ),
        }
        return
      }
      let text
      if (name === "codex") {
        if (
          e.type === "item.completed" &&
          e.item.type === "agent_message" &&
          (!req.tools?.length || e.item.phase !== "commentary")
        )
          text = e.item.text
        if (e.type === "turn.completed") {
          input = e.usage?.input_tokens ?? 0
          output = e.usage?.output_tokens ?? 0
          cached = e.usage?.cached_input_tokens ?? 0
          done = true
        }
      } else {
        if (e.type === "stream_event" && e.event?.delta?.type === "text_delta") text = e.event.delta.text
        if (e.type === "result") {
          if (e.structured_output) {
            sent = true
            yield { structured: e.structured_output }
          } else if (!sent) text = e.result
          cached = e.usage?.cache_read_input_tokens ?? 0
          input = (e.usage?.input_tokens ?? 0) + (e.usage?.cache_creation_input_tokens ?? 0) + cached
          output = e.usage?.output_tokens ?? 0
          done = e.subtype === "success"
        }
      }
      if (text) {
        sent = true
        yield { text }
      }
    }
    if ((await exit) !== 0 || !done || !sent) {
      yield { error: failure(502, name + " did not complete. Check CLI version, model and subscription.") }
      return
    }
    yield {
      usage: {
        prompt_tokens: input,
        completion_tokens: output,
        total_tokens: input + output,
        prompt_tokens_details: { cached_tokens: cached },
      },
    }
  } finally {
    stop()
    process.off("SIGINT", stop)
    rmSync(cwd, { recursive: true, force: true })
  }
}

async function generate(name, req) {
  const prompt = promptFor(req)
  if (!prompt)
    return failure(400, "Subscription CLI requires text messages, one completion and no response_format")
  if (req.tool_choice === "none") delete req.tools
  if (!req.tools?.length && (req.tool_choice === "required" || req.tool_choice?.function))
    return failure(400, "tool_choice requires a function")
  const tools = req.tools?.length
  if (tools && !req.tools.every((t) => t.type === "function" && t.function?.name))
    return failure(400, "Only client functions are supported")
  const meta = {
    id: "chatcmpl-" + crypto.randomUUID(),
    created: Math.floor(Date.now() / 1000),
    model: req.model,
  }
  const it = events(name, req, tools ? toolPrompt(req, prompt) : prompt)
  let message, usage
  if (!req.stream || tools) {
    let content = "",
      structured
    for await (const part of it) {
      if (part.error) return part.error
      if (part.text) content += part.text
      if (part.structured) structured = part.structured
      if (part.usage) usage = part.usage
    }
    try {
      message = tools
        ? decision(req, structured ? JSON.stringify(structured) : content)
        : { role: "assistant", content }
    } catch {
      return failure(502, "Subscription CLI returned an invalid function decision")
    }
  } else {
    const first = (await it.next()).value
    if (first.error) {
      await it.return()
      return first.error
    }
    message = { role: "assistant", content: first.text }
  }
  const reason = message.tool_calls ? "tool_calls" : "stop"
  if (!req.stream)
    return Response.json({
      ...meta,
      object: "chat.completion",
      choices: [{ index: 0, message, finish_reason: reason }],
      usage,
    })
  const chunk = (delta, finish_reason = null) => ({ choices: [{ index: 0, delta, finish_reason }] })
  const frame = (data) =>
    "data: " + JSON.stringify({ ...meta, object: "chat.completion.chunk", ...data }) + "\n\n"
  async function* stream() {
    if (message.tool_calls) message.tool_calls = message.tool_calls.map((v, index) => ({ ...v, index }))
    yield frame(chunk(message))
    for await (const part of it) {
      if (part.error) {
        yield "data: " + (await part.error.text()) + "\n\n"
        return
      }
      if (part.text) yield frame(chunk({ content: part.text }))
      if (part.usage) usage = part.usage
    }
    yield frame(chunk({}, reason))
    if (req.stream_options?.include_usage) yield frame({ choices: [], usage })
    yield "data: [DONE]\n\n"
  }
  return new Response(stream(), { headers: { "content-type": "text/event-stream" } })
}
