/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; what the overview says while a block
 * of it is slow or cannot be read; and a walk by the keyboard.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Page } from "playwright";
import { build, preview, type PreviewServer } from "vite";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const pages = ["", "usage", "usage?by=member", "usage?view=trends", "usage?view=requests", "providers", "providers/anthropic", "providers/bedrock-eu", "providers/llama-in-the-cellar", "accounts", "proxies", "routes", "routes/sonnet", "models", "models?tab=yours", "models/claude-sonnet-5-6", "members", "keys", "applications", "applications/app-reader", "budgets", "capacity", "safety", "mcp", "alerts", "audit", "me", "nowhere"];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];

let browser: Browser;
let server: PreviewServer;
let base: string;
let dist: string;
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "weir-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch(), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
});
after(async () => {
  await browser.close();
  await server.close();
  await rm(dist, { recursive: true });
});

// open is a new browser at a page of the console, signed in with a key, or at
// ward where ward says so, with what went wrong.
async function open(address: string, look: BrowserContextOptions = {}, state = "") {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  if (address !== "sign-in")
    await page.addInitScript((atWard) => {
      sessionStorage.setItem("weir.token", atWard ? "@ward" : "look");
      if (atWard) sessionStorage.setItem("weir.ward", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id: "look" }));
    }, state === "denied" || state === "member");
  await page.goto(`${base}/#/${address}`);
  // The heading of the page itself: what stands in for it while it loads is a status.
  await page.locator(state === "slow" ? "[data-slot=sidebar-wrapper] h1" : "h1:not([role=status] *)").first().waitFor({ state: "attached" });
  return { page, problems, close: () => context.close() };
}

async function audit(page: Page): Promise<string[]> {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  // Through the debugger, as the page's policy lets no other script in.
  await page.evaluate(axe);
  return page.evaluate(async () => {
    // @ts-expect-error axe is a global of the script above.
    const { violations } = await axe.run(document, {
      runOnly: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa", "best-practice"],
      // Without a skip link, axe takes a page below the fold of the sidebar,
      // whose address is in the hash, for one.
      rules: { "target-size": { enabled: false }, "skip-link": { enabled: false }, region: { enabled: !document.querySelector("[role=menu],[role=listbox],[data-sonner-toast]") } },
    });
    // Scrolled out of sight in a dialog, a link to a page, whose address begins
    // with a hash, is taken for a skip link.
    const route = (v: { id: string }, n: { html: string }) => v.id === "skip-link" && /href="[^"]*#\//.test(n.html);
    return violations.flatMap((v: { id: string; nodes: { target: string[]; html: string; failureSummary: string }[] }) => v.nodes.filter((n) => !route(v, n)).map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
  // An address of a record opens it over its list.
  if (/#\/(providers|routes|models|applications)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

describe("every page", { concurrency: 2 }, () => {
  for (const look of looks) {
    describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 3 }, () => {
      for (const address of [...pages, "sign-in"]) {
        test(`/${address}`, async () => {
          const opened = await open(address, look);
          await opened.page.waitForLoadState("networkidle");
          await sound(opened);
          await opened.close();
        });
      }
      for (const state of ["empty", "error", "slow", "partial", "member", "denied"]) {
        test(`when the API is ${state}`, async () => {
          for (const address of state === "denied" || state === "partial" ? [""] : state === "member" ? ["me"] : ["", "usage", "usage?view=trends", "usage?view=requests", "providers/anthropic", "routes/sonnet"]) {
            const opened = await open(address, look, state);
            if (state === "partial") await opened.page.getByText("sonnet").first().waitFor();
            else if (state !== "slow") await opened.page.waitForLoadState("networkidle");
            await sound(opened);
            await opened.close();
          }
        });
      }
    });
  }
});

const todos = (page: Page) => page.getByRole("region", { name: "To do" });

describe("what the overview says", { concurrency: 3 }, () => {
  test("its figures are those of the usage page, and what needs doing leads to where it is done", async () => {
    const { page, close } = await open("");
    await todos(page).getByRole("button", { name: "Show all 7" }).click();
    assert.deepEqual(await todos(page).locator("li p.font-medium").allInnerTexts(), ["Route cellar-llama has a problem", "anthropic / spare is off", "llama-in-the-cellar is off", "Budget of Tomás Ortega: 101% spent", "Budget of Reading room: 93% spent", "zhipu / coding-plan: 88% of the allowance used", "anthropic / main: allowance not read"]);
    assert.deepEqual(await todos(page).getByRole("link").evaluateAll((links) => links.map((a) => a.getAttribute("href"))), ["/#/routes/cellar-llama", "/#/providers/anthropic", "/#/providers/llama-in-the-cellar", "/#/budgets", "/#/budgets", "/#/providers/zhipu", "/#/providers/anthropic"]);
    const figures = await page.locator('[class*="container/figures"]').first().innerText();
    await page.getByRole("link", { name: "Usage by route" }).click();
    await page.getByRole("tab", { name: "Breakdown" }).waitFor();
    const requests = await page.getByText(/^[\d,]{4,}$/).first().innerText();
    assert.ok(figures.includes(requests), `${requests} is in ${figures}`);
    await close();
  });

  test("a block that is slow or cannot be read leaves the others standing", async () => {
    const { page, close } = await open("", {}, "partial");
    await page.getByText("Still reading: provider allowances").waitFor();
    await todos(page).getByText("llama-in-the-cellar is off", { exact: true }).waitFor();
    await page.getByRole("group", { name: /requests from/ }).waitFor();
    await page.getByRole("region", { name: "Busiest routes" }).getByText("the database did not answer").waitFor();
    assert.match(await page.locator('[class*="container/figures"]').first().innerText(), /Requests/);
    await close();
  });

  test("what cannot be read can be asked for again", async () => {
    const { page, close } = await open("", {}, "error");
    for (const name of ["service status", "Providers", "Budgets", "provider allowances"]) await todos(page).getByRole("button", { name: `Try again: ${name}` }).waitFor();
    assert.equal(await page.getByText("Nothing needs doing").count(), 0);
    await close();
  });

  test("a gateway with nothing to do says so", async () => {
    const { page, close } = await open("", {}, "empty");
    await page.getByText("Nothing needs doing").waitFor();
    await page.getByRole("region", { name: "Get started with weir" }).waitFor();
    await close();
  });
});

test("what a request cost is shown however it was priced, with how sure that is", async () => {
  const { page, close } = await open("usage?view=requests");
  const text = (await page.locator("table").last().innerText()).replace(/\s+/g, " ");
  assert.match(text, /\$0\.123\d* estimated/, "a request priced by the fallback");
  assert.match(text, /estimated, partly unseen/);
  assert.match(text, /Unpriced/);
  await close();
});

test("the audit log is narrowed by its filters, and says in words what changed", async () => {
  const { page, close } = await open("audit");
  const rows = page.locator("tbody tr");
  const first = rows.first();
  await first.getByText("Previous name").waitFor();
  assert.match((await first.innerText()).replace(/\s+/g, " "), /Update Provider .*Changed Credential, Name, Disabled, Reason for disabling/);
  await first.getByText("Raw JSON").click();
  await first.getByText('"set_disabled": true').waitFor();
  assert.deepEqual(await audit(page), []);
  assert.match((await rows.filter({ hasText: "notebook" }).innerText()).replace(/\s+/g, " "), /archive notebook nb-1 shelf north/, "words the console does not know");

  await page.getByRole("combobox", { name: "Actor" }).fill("Tom");
  await page.getByRole("option", { name: "Tomás Ortega" }).click();
  await page.waitForURL(/actor=m-tomas/);
  await rows.getByText("Edit profile").waitFor();
  assert.equal(await rows.count(), 1);
  await page.getByRole("search").getByText("Clear", { exact: true }).click();
  await page.getByRole("combobox", { name: "Resource" }).click();
  const asked = page.waitForRequest(/admin\/audit\?.*resource=budget/);
  await page.getByRole("option", { name: "Budget" }).click();
  await asked;
  await rows.getByText("window month at most 400, window day at most 30").waitFor();
  assert.equal(await rows.count(), 1);
  await close();

  const days = await open("audit?from=2020-01-01&to=2020-01-02&action=update");
  await days.page.getByText("No matches").waitFor();
  await days.close();
});

test("an alert endpoint's events have names, and their codes in the hint", async () => {
  const { page, close } = await open("alerts");
  const names = page.getByText("Credential disabled, Budget threshold", { exact: false });
  await names.hover();
  await page.getByText("credential.disabled").waitFor();
  await close();
});

test("the charts that left the overview are on the usage page", async () => {
  const { page, close } = await open("usage?view=trends");
  for (const name of ["Requests per day", "Cost per day", "Duration", "Duration, 95th percentile", "Cost breakdown", "Cache hit rate"]) await page.getByRole("region", { name, exact: true }).waitFor();
  await page.getByRole("tab", { name: "Latest requests" }).click();
  await page.waitForURL(/view=requests/);
  for (const name of ["Latency distribution", "Why requests failed", "When requests come", "Recent requests"]) await page.getByRole("region", { name, exact: true }).waitFor();
  await close();
});

test("a member's own page has no tabs and asks nothing of the admin API", async () => {
  const context = await browser.newContext({ locale: "en-US" });
  await context.addCookies([{ name: "look", value: "member", url: base }]);
  const page = await context.newPage();
  const asked: string[] = [];
  page.on("request", (r) => r.url().includes("/v1/admin/") && asked.push(r.url()));
  await page.addInitScript(() => sessionStorage.setItem("weir.token", "look"));
  await page.goto(`${base}/#/me`);
  await page.getByRole("heading", { name: "Your usage" }).waitFor();
  await page.waitForLoadState("networkidle");
  assert.deepEqual(asked, []);
  assert.equal(await page.getByRole("tab").count(), 0);
  await context.close();
});

test("apps have the icons of ward, and letters without ward", async () => {
  const { page, problems, close } = await open("applications");
  const mark = (name: string) => page.locator("tr", { has: page.getByRole("link", { name, exact: true }) }).locator("span.relative.grid").first();
  await page.locator("tr [data-icon=shown]").first().waitFor();
  assert.equal(await mark("Reading room").getAttribute("data-icon"), "shown");
  assert.deepEqual([await mark("catalogue-search").getAttribute("data-icon"), await mark("catalogue-search").innerText()], ["missing", "CS"]);
  assert.deepEqual(problems, []);
  await page.route("**/oauth2/apps?**", (r) => r.abort());
  await page.reload();
  await mark("Reading room").waitFor();
  await page.waitForTimeout(1500);
  assert.deepEqual([await mark("Reading room").getAttribute("data-icon"), await mark("Reading room").innerText()], [null, "RR"]);
  // The tint of the letters is that of the app at ward, whose ID the mock has,
  // and as ward's login page has it.
  assert.match(await mark("Reading room").getAttribute("class") ?? "", /\btint-1\b/);
  assert.equal(await page.locator("[data-sonner-toast]").count(), 0);
  await close();
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("a link in the busiest routes keeps the focus when new figures arrive", async () => {
    const { page, close } = await open("");
    const table = page.getByRole("region", { name: "Busiest routes" });
    const link = table.getByRole("link", { name: "sonnet", exact: true });
    await link.focus();
    await page.waitForLoadState("networkidle");
    await page.route(/usage\?.*split=day/, async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as { rows: { group: string; requests: number }[] };
      for (const row of body.rows) row.requests += 1000;
      await route.fulfill({ response, json: body });
    });
    const before = await table.getByRole("row", { name: /sonnet/ }).textContent();
    // The figures are old after ten seconds, and read again on coming back.
    await page.evaluate(() => {
      const now = Date.now;
      Date.now = () => now() + 60_000;
      window.dispatchEvent(new Event("visibilitychange"));
    });
    await page.waitForFunction((old) => ![...document.querySelectorAll("tr")].some((r) => r.textContent === old), before);
    assert.ok(await link.evaluate((e) => e === document.activeElement));
    await close();
  });

  test("every control of the overview is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open("");
    await page.getByRole("link", { name: "See budgets" }).first().waitFor();
    await page.getByRole("link", { name: /^sonnet/ }).first().waitFor();
    const reached: string[] = [];
    for (let i = 0; i < 90; i++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]") || !!e.querySelector("rect.stroke-ring");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? "").trim() || e.tagName, seen };
      });
      if (!at) break;
      assert.ok(at.seen, `${at.name} shows the focus`);
      reached.push(at.name);
    }
    for (const name of ["Overview", "Usage", "See provider", "See budgets", "Show all 7", "Flow", "Usage by route", "Capacity"]) assert.ok(reached.includes(name), `${name} is reached, of ${reached}`);
    await close();
  });

  test("the tabs of the usage page go by the arrows", async () => {
    const { page, close } = await open("usage");
    await page.getByRole("tab", { name: "Breakdown" }).focus();
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("Enter");
    await page.waitForURL(/view=trends/);
    assert.equal(await page.getByRole("tab", { name: "Trends" }).getAttribute("aria-selected"), "true");
    await close();
  });

  test("a dialog opens, is sound, and gives the focus back", async () => {
    const { page, close } = await open("providers/anthropic");
    const button = page.getByRole("button", { name: "Delete" });
    await button.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("alertdialog").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await page.getByRole("alertdialog").waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.textContent?.includes("Delete"));
    await close();
  });

  test("the search opens, picks and closes", async () => {
    const { page, close } = await open("");
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("dialog").getByRole("combobox").fill("Budgets");
    await page.getByRole("option", { name: /Budgets/ }).first().waitFor();
    await page.keyboard.press("Enter");
    await page.waitForURL(/budgets$/);
    await close();
  });
});
