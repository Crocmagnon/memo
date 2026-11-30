// Screenshots of memo's web UI, taken by a headless Chromium running in docker, for checking a UI
// change on a headless server.
//
//   node screenshot.ts --path /day/2026-11-26 [--width 1280] [--height 900] [--theme light|dark]
//     [--click 'details summary']... [--press ArrowLeft]... [--selector css | --viewport] [--name x]
//   node screenshot.ts --html board.html --name board   # a local page, no memo server
//
// The whole page is captured, unless --selector picks one element or --viewport limits it to the
// window (use one of them for long transcripts).
//
// It builds the working tree, serves it on a free port with a throwaway config and auth, over the
// real notes in ~/memo (or --data), and writes results/screenshots/<name>.png at the repo root.
import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { createRequire } from "node:module";
import https from "node:https";
import { createServer } from "node:net";
import { homedir, tmpdir } from "node:os";
import path from "node:path";
import { parseArgs } from "node:util";
import { chromium, type Browser } from "playwright";

const { values: args } = parseArgs({
  options: {
    path: { type: "string", default: "/" },
    html: { type: "string" }, // render a local HTML file instead of memo (e.g. a design board)
    width: { type: "string", default: "1280" },
    height: { type: "string", default: "900" },
    theme: { type: "string", default: "light" },
    click: { type: "string", multiple: true, default: [] },
    press: { type: "string", multiple: true, default: [] },
    data: { type: "string", default: path.join(homedir(), "memo") },
    name: { type: "string" },
    viewport: { type: "boolean", default: false },
    selector: { type: "string" },
  },
});

const root = execFileSync("git", ["rev-parse", "--show-toplevel"], { encoding: "utf8" }).trim();
const out = path.join(root, "results", "screenshots");
mkdirSync(out, { recursive: true });
const password = randomUUID();
const name = args.name ?? `${args.path!.replace(/[^a-z0-9]+/gi, "-").replace(/^-|-$/g, "") || "root"}-${args.width}-${args.theme}`;

// Undone in reverse order on exit, success or not.
const cleanups: (() => void)[] = [];
function cleanup() {
  while (cleanups.length > 0) {
    try {
      cleanups.pop()!();
    } catch (err) {
      console.error(err);
    }
  }
}
for (const [signal, code] of [["SIGINT", 130], ["SIGTERM", 143]] as const) {
  process.on(signal, () => {
    cleanup();
    process.exit(code);
  });
}

function freePort(): Promise<number> {
  return new Promise((resolve) => {
    const server = createServer().listen(0, () => {
      const { port } = server.address() as { port: number };
      server.close(() => resolve(port));
    });
  });
}

async function waitFor<T>(what: string, timeoutMs: number, attempt: () => Promise<T>): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    try {
      return await attempt();
    } catch (err) {
      if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}: ${err}`);
      await new Promise((r) => setTimeout(r, 500));
    }
  }
}

async function startMemo(): Promise<number> {
  const dir = mkdtempSync(path.join(tmpdir(), "memo-shot-"));
  cleanups.push(() => rmSync(dir, { recursive: true, force: true }));
  const bin = path.join(dir, "memo");
  execFileSync("go", ["build", "-o", bin, "."], { cwd: root, stdio: "inherit" });
  const port = await freePort();
  // Keeps the real host names and classification rules; only the data dir and port change.
  const realConfig = path.join(homedir(), ".config", "memo", "config.json");
  const base = existsSync(realConfig) ? JSON.parse(readFileSync(realConfig, "utf8")) : {};
  writeFileSync(path.join(dir, "config.json"), JSON.stringify({ ...base, dataDir: args.data, listen: "127.0.0.1", port }));
  writeFileSync(path.join(dir, "auth"), `shot:${password}\n`, { mode: 0o600 });

  const child: ChildProcess = spawn(bin, ["serve"], { env: { ...process.env, MEMO_CONFIG_DIR: dir }, stdio: "inherit" });
  cleanups.push(() => child.kill());
  await waitFor("memo serve", 15_000, () => new Promise<void>((resolve, reject) => {
    // memo serves a fresh self-signed certificate.
    https.get(`https://127.0.0.1:${port}/`, { rejectUnauthorized: false }, (res) => {
      res.resume();
      res.statusCode === 401 ? resolve() : reject(new Error(`HTTP ${res.statusCode}`));
    }).on("error", reject);
  }));
  return port;
}

async function startBrowser(): Promise<Browser> {
  const version = createRequire(import.meta.url)("playwright/package.json").version as string;
  const port = await freePort();
  const container = execFileSync("docker", [
    "run", "--rm", "-d",
    // Host network: the browser reaches memo on 127.0.0.1, so neither listens beyond loopback.
    "--network", "host",
    `${process.env.PLAYWRIGHT_REGISTRY ?? "mcr.microsoft.com"}/playwright:v${version}-noble`,
    "npx", "-y", `playwright@${version}`, "run-server", "--port", String(port), "--host", "127.0.0.1",
  ], { encoding: "utf8" }).trim();
  cleanups.push(() => execFileSync("docker", ["stop", container], { stdio: "ignore" }));
  return waitFor("the playwright container", 180_000, () =>
    chromium.connect(`ws://127.0.0.1:${port}/`, { timeout: 5_000 }),
  );
}

try {
  // Sequential: a failed build must not leave a container started behind the cleanup's back.
  const memoPort = args.html ? 0 : await startMemo();
  const browser = await startBrowser();
  const page = await browser.newPage({
    viewport: { width: Number(args.width), height: Number(args.height) },
    colorScheme: args.theme as "light" | "dark",
    httpCredentials: { username: "shot", password },
    ignoreHTTPSErrors: true,
  });
  page.on("console", (m) => console.error(`console.${m.type()}: ${m.text()}`));
  page.on("pageerror", (e) => console.error(`pageerror: ${e.message}`));
  if (args.html) {
    await page.setContent(readFileSync(args.html, "utf8"));
  } else {
    await page.goto(`https://127.0.0.1:${memoPort}${args.path}`);
  }
  for (const selector of args.click!) {
    await page.locator(selector).first().click();
  }
  for (const key of args.press!) {
    const before = page.url();
    await page.keyboard.press(key);
    // A key may navigate (day, month, filter) or just change the page (focus, folding).
    await page.waitForURL((u) => u.toString() !== before, { timeout: 2_000 }).catch(() => {});
    await page.waitForLoadState();
  }
  console.log(page.url());
  const file = path.join(out, `${name}.png`);
  if (args.selector) {
    await page.locator(args.selector).first().screenshot({ path: file });
  } else {
    await page.screenshot({ path: file, fullPage: !args.viewport });
  }
  console.log(file);
  await browser.close();
} catch (err) {
  console.error(err instanceof Error ? err.message : err);
  process.exitCode = 1;
} finally {
  cleanup();
}
