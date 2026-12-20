import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";

const result = await build({
  root: fileURLToPath(new URL("../", import.meta.url)), configFile: false, plugins: [react()], logLevel: "error",
  define: { "process.env.NODE_ENV": '"production"' },
  build: { write: false, lib: { entry: fileURLToPath(new URL("../test-fixtures/acceptance/account-menu.tsx", import.meta.url)), formats: ["iife"], name: "AccountMenuFixture" } },
});
const output = (Array.isArray(result) ? result[0] : result).output;
const script = output.find(item => item.type === "chunk").code;
const styles = output.filter(item => item.type === "asset" && item.fileName.endsWith(".css")).map(item => String(item.source)).join("\n").replace(/@import\s*["'][^"']*googleapis[^"']*["'];?/g, "");
if (process.argv.includes("--build-only")) { console.log("PASS: account-menu browser fixture compiled (browser assertions not run)"); process.exit(0); }
const { chromium, webkit } = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
for (const engine of [chromium, webkit]) {
  const browser = await engine.launch({ headless: true });
  try {
    for (const [native, hosting] of [["web", "self"], ["web", "cloud"], ["web", undefined], ["legacy", "self"], ["current", "self"]]) {
      const context = await browser.newContext();
      await context.addInitScript(native => {
        localStorage.setItem("tofi:appearance", "system");
        window.installCount = 0; window.unsubscribeCount = 0;
        if (native !== "web") window.tofiDesktop = {
          platform: "darwin", themePreference: "system", appearance: async () => {},
          readWorkspaceState: async () => ({}), writeWorkspaceState: async () => {},
          onFlushState: () => () => {}, onWindowState: () => () => {}, remoteInputFocus: () => {},
          appUpdate: native === "current" ? {
            status: () => new Promise(resolve => { window.resolveInitialUpdate = resolve; }),
            onStatus: fn => { window.emitUpdate = fn; return () => { window.unsubscribeCount++; }; },
            install: async () => { window.installCount++; if (window.rejectInstall) throw new Error("synthetic"); },
          } : undefined,
        };
      }, native);
      const page = await context.newPage();
      await page.route("**/*", route => {
        const path = new URL(route.request().url()).pathname;
        if (path === "/") return route.fulfill({ contentType: "text/html", body: '<meta charset="utf-8"><div id="root"></div><link rel="stylesheet" href="/fixture.css"><script src="/fixture.js"></script>' });
        if (path === "/api/server-info") return route.fulfill({ json: { service: "tofi", protocol_version: 1, instance_id: "00000000-0000-4000-8000-000000000001", auth: { mode: "owner-password" }, ...(hosting ? { hosting } : {}) } });
        if (path === "/api/auth/session") return route.fulfill({ json: { enabled: true, authenticated: true, setup_required: false, password_transport_allowed: true, owner: { username: "Example", email: "example@account.invalid" } } });
        if (path === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: script });
        if (path === "/fixture.css") return route.fulfill({ contentType: "text/css", body: styles });
        return route.fulfill({ json: {} });
      });
      await page.goto("https://workspace.example.test:8443");
      await page.locator(".sidebar-account-identity").waitFor();
      const address = page.locator(".sidebar-account-identity .tb-srow-meta");
      if (hosting === "self" && native === "web") {
        assert.equal(await address.innerText(), "workspace.example.test:8443");
      } else {
        assert.equal(await address.count(), 0, `${native}/${hosting ?? "old server"} has no address line`);
      }
      assert.equal(await page.locator(".sidebar-app-update").count(), 0);
      const avatar = await page.locator(".sidebar-account-monogram").boundingBox();
      // One quiet account row (owner 2026-12-15): no separate Settings row; a small avatar, the name, and a chevron for its menu.
      assert.equal(await page.locator(".sidebar-account .tb-srow").count(), 1, "The account menu is the only sidebar row in the account area");
      const identity = await page.locator(".sidebar-account-identity").boundingBox();
      assert.ok(identity.height <= 40.5, `the account row is one compact line (${identity.height})`);
      assert.equal(Math.round(avatar.width), 24, "the avatar is small");
      assert.ok(avatar.y >= identity.y && avatar.y + avatar.height <= identity.y + identity.height, "the avatar sits in the account row");
      assert.equal(await page.locator(".sidebar-account-identity").evaluate(el => getComputedStyle(el, "::after").borderRightStyle), "solid", "the chevron says the row opens a menu");
      await page.locator(".sidebar-account-identity").click();
      const menu = page.locator('.sidebar-account-menu:not(.sidebar-account-submenu)');
      await menu.waitFor();
      assert.equal(await menu.locator(".sidebar-account-menu-heading strong").innerText(), "Example");
      assert.deepEqual(await menu.locator(":scope > [role=menuitem]").allTextContents(), ["Settings", "Usage", "Artifacts", "Memory", "Language"]);
      const animation = await menu.evaluate(element => getComputedStyle(element).animationName);
      assert.equal(animation, "tb-pop-in", "the account menu uses the shared popup motion (the kit .tb-pop, PR 2.3)");
      const theme = menu.locator(".sidebar-account-theme");
      for (const label of ["Light", "Dark", "System"]) {
        await theme.click();
        await page.waitForFunction(label => document.querySelector(".sidebar-account-theme")?.getAttribute("aria-label") === label, label);
        assert.equal(await menu.count(), 1);
      }
      await page.keyboard.press("Escape");
      await page.locator(".sidebar-account-identity").click();
      await menu.waitFor();
      await menu.getByRole("menuitem", { name: "Settings" }).click();
      await page.locator(".settings-help-links").waitFor();
      assert.deepEqual(await page.locator(".settings-help-links a").allTextContents(), ["Report an issue", "Send feedback", "Report a security issue", "GitHub"]);
      for (const link of await page.locator(".settings-help-links a").all()) {
        assert.equal(await link.getAttribute("target"), "_blank");
        assert.ok((await link.getAttribute("href")).startsWith("https://github.com/JackZhao98/tofibot"));
      }
      if (native === "current") {
        await page.waitForFunction(() => typeof window.emitUpdate === "function");
        // A pushed state wins over an older pending status() read.
        await page.evaluate(() => { window.emitUpdate({state:"downloaded",version:"0.2.5"}); window.resolveInitialUpdate({state:"idle",version:null}); });
        const update = page.locator(".sidebar-app-update");
        await page.waitForFunction(() => document.querySelector(".sidebar-app-update")?.getAttribute("data-state") === "downloaded");
        assert.equal(await update.getAttribute("title"), "Restart to update to 0.2.5");
        await page.evaluate(() => window.emitUpdate({state:"downloaded",version:null}));
        await page.waitForFunction(() => document.querySelector(".sidebar-app-update")?.getAttribute("title") === "Restart to update");
        await update.click();
        await page.waitForFunction(() => window.installCount === 1);
        // The update is a round button right after the account row's chevron, on its centre line (owner 2026-12-15).
        const row = await page.locator(".sidebar-account-identity").boundingBox(), ring = await update.boundingBox();
        assert.ok(ring.x >= row.x + row.width - 0.5 && Math.abs((ring.y + ring.height / 2) - (row.y + row.height / 2)) < 1, `the update button follows the account row (${JSON.stringify({ row, ring })})`);
        // A version that is out but not downloaded: one click asks the app to download and restart.
        await page.evaluate(() => window.emitUpdate({state:"available",version:"0.2.5"}));
        await page.waitForFunction(() => document.querySelector(".sidebar-app-update")?.getAttribute("data-state") === "available");
        assert.equal(await update.getAttribute("title"), "Update to 0.2.5");
        await update.click();
        await page.waitForFunction(() => window.installCount === 2);
        // Downloading: the rim fills clockwise with the progress; the button does nothing while it runs.
        await page.evaluate(() => window.emitUpdate({state:"downloading",version:"0.2.5",progress:0.4}));
        await page.waitForFunction(() => document.querySelector(".sidebar-app-update")?.getAttribute("data-state") === "downloading");
        assert.equal(await update.getAttribute("title"), "Downloading update");
        await page.waitForFunction(() => Math.abs(parseFloat(getComputedStyle(document.querySelector(".sidebar-app-update-ring")).strokeDashoffset) - 0.6) < 0.01);
        assert.equal(await update.isDisabled(), true);
        await page.evaluate(() => window.emitUpdate({state:"downloading",version:"0.2.5"}));
        await page.waitForFunction(() => Math.abs(parseFloat(getComputedStyle(document.querySelector(".sidebar-app-update-ring")).strokeDashoffset) - 1) < 0.01, null, { timeout: 3000 });
        await page.evaluate(() => window.emitUpdate({state:"installing",version:"0.2.5"}));
        await page.waitForFunction(() => document.querySelector(".sidebar-app-update")?.getAttribute("data-state") === "installing");
        assert.equal(await update.isDisabled(), true);
        assert.equal(await page.evaluate(() => window.installCount), 2);
        for (const state of ["idle", "checking", "waiting_idle", "error"]) {
          await page.evaluate(state => window.emitUpdate({state,version:null}), state);
          await update.waitFor({state:"detached"});
        }
        await page.evaluate(() => { window.rejectInstall = true; window.emitUpdate({state:"downloaded",version:"0.2.5"}); });
        await update.click();
        await page.getByRole("alert").waitFor();
        assert.equal(await page.getByRole("alert").innerText(), "Could not install the update.");
        await page.evaluate(() => window.unmountAccount());
        await page.waitForFunction(() => window.unsubscribeCount === 1);
      }
      await context.close();
    }
  } finally { await browser.close(); }
}
console.log("PASS: account menu, hosting addresses and native update states (Chromium + WebKit)");
