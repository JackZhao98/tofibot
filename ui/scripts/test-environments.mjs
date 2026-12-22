// Settings > Environments (docs/design/environments.md E1, E2, E7-E9): one list of environments, controls only from `actions`,
// the E2B add dialog, Use for Bots and Disconnect behind a confirmation, the Mac app's one "Remote control this Mac" switch with its
// this-Mac row (no pairing code, no "Your Mac" menu item), and /settings/devices landing on this page. Mounts the real SettingsShell + SettingsPages in a Vite fixture with every /api/* call stubbed
// (synthetic data only). Needs PLAYWRIGHT_MODULE.
//   ENVIRONMENTS_SHOTS=<dir>  also saves screenshots.
import assert from "node:assert/strict";
import { viteCacheDir } from "./lib/vite-cache.mjs";
import {mkdtemp, mkdir, readFile, rm, writeFile} from "node:fs/promises";
import {basename, dirname, join} from "node:path";
import {fileURLToPath, pathToFileURL} from "node:url";

const ui = dirname(dirname(fileURLToPath(import.meta.url)));
if (!process.env.PLAYWRIGHT_MODULE) { console.log("SKIP: PLAYWRIGHT_MODULE is not set"); process.exit(0); }
const {chromium} = await import(pathToFileURL(process.env.PLAYWRIGHT_MODULE));
const {createServer} = await import("vite");
const {default: react} = await import("@vitejs/plugin-react");
const shots = process.env.ENVIRONMENTS_SHOTS;
if (shots) await mkdir(shots, {recursive: true});

const fixture = await mkdtemp(join(ui, ".environments-"));
let server, browser;
try {
  const main = await readFile(join(ui, "src/main.tsx"), "utf8");
  const styles = [...main.matchAll(/^import "\.\/([\w/-]+\.css)";$/gm)].map(match => `import '../src/${match[1]}';`).join("");
  await writeFile(join(fixture, "index.html"), '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="root"></div><script type="module" src="./main.tsx"></script>');
  await writeFile(join(fixture, "main.tsx"), `${styles}
import React,{useEffect,useState} from 'react';import {createRoot} from 'react-dom/client';
import {i18nReady,setLanguage} from '../src/i18n';
import {TimezoneProvider} from '../src/UserTimezone';
import {OwnerSessionGate} from '../src/OwnerSession';
import {useAppearance} from '../src/InteractionSystem';
import {SettingsShell,type SettingsEntry,type SettingsTab} from '../src/SettingsShell';
import {SettingsPages} from '../src/settings/SettingsPages';
import {subscribeSettingsDeepLinks} from '../src/settings/deepLinks';
import {setComputerCapability} from '../src/computerCapability';
const query=new URLSearchParams(location.search);
setComputerCapability((query.get('computer')==='detached'?{backend:'none',available:false,host_backend:'kvm',capabilities:[],personal_computers:true}:{backend:'kvm',available:true,capabilities:['shell','files','browser','desktop','terminal','resources'],personal_computers:true}) as any);
const bots=[{id:'bot_research',name:'Research Bot',is_primary:true,archived:false,model:'default',reasoning_effort:'default'}] as any;
function Settings(){
 const appearance=useAppearance();
 const [tab,setTab]=useState<SettingsTab>((query.get('tab') as SettingsTab)||'general');
 const [entry,setEntry]=useState<SettingsEntry>({seq:0,view:(query.get('view') as any)||'page'});
 const openSettings=(next:SettingsTab,view:'home'|'page'='page')=>{setTab(next);setEntry(current=>({seq:current.seq+1,view}))};
 useEffect(()=>subscribeSettingsDeepLinks(next=>openSettings(next)),[]);
 return <div className="workspace"><div className="workspace-grid"><aside className="detail-pane visible" role="dialog" aria-modal="true"><SettingsShell tab={tab} onTab={setTab} onClose={()=>{}} entry={entry} renderPage={page=><SettingsPages page={page} bots={bots} timezone="America/Los_Angeles" usageBotId="" portabilityBotID="" onPortabilityFileConsumed={()=>{}} appearance={{preference:'light',choose:()=>{}}} extensionRefresh={0} slots={{codexRefresh:0,onCodexConfigured:()=>{},providersRefresh:0,onProvidersConfigured:()=>{},legacyArchive:null}} openTab={openSettings}/>}/></aside></div></div>;
}
void i18nReady.then(()=>setLanguage((query.get('lang') as any)||'en')).then(()=>createRoot(document.getElementById('root')!).render(<TimezoneProvider><OwnerSessionGate><Settings/></OwnerSessionGate></TimezoneProvider>));
`);
  server = await createServer({cacheDir: viteCacheDir(), configFile: false, root: ui, plugins: [react()], server: {host: "127.0.0.1", port: 0}, logLevel: "error"});
  await server.listen();
  const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
  browser = await chromium.launch({executablePath: process.env.TOFI_TEST_CHROME || undefined});

  const errors = [];
  const json = (route, status, body) => route.fulfill({status, contentType: "application/json", body: JSON.stringify(body)});
  const vm = (extra = {}) => ({id: "firecracker", kind: "vm", name: "", state: "ready", error_code: "", bot_computer: true, access: "all_bots", actions: ["configure"], ...extra});
  const e2b = (extra = {}) => ({id: "e2b", kind: "e2b", name: "", state: "asleep", error_code: "", bot_computer: false, access: "none", actions: ["use", "remove"], ...extra});
  const features = [{key:"browser",status:"connected"},{key:"desktop",status:"disconnected",code:"computer_offline"},{key:"files",status:"off"},{key:"shell",status:"off"}];
  const routingSettings = [
    {key:"environment_order_web",group:"environment",kind:"enum",default:"bot_computer",value:"bot_computer",source:"default",options:["bot_computer","mac"]},
    {key:"environment_order_app",group:"environment",kind:"enum",default:"this_mac",value:"this_mac",source:"default",options:["this_mac","bot_computer"]},
    {key:"environment_failover",group:"environment",kind:"bool",default:true,value:true,source:"default"},
  ];
  const mac = (extra = {}) => ({features,id: "mac_ab12", kind: "mac", name: "Jack's MacBook Pro", state: "online", error_code: "", platform: "darwin", last_seen: "2026-11-05T08:01:02Z", bot_computer: false, access: "allowed_on_mac", actions: ["disconnect"], ...extra});
  const body = (environments, add = {e2b: true, mac: true, vm_command: ""}, e2bState = null, policy = null) => ({environments, add, e2b: e2bState, ...(policy ? {policy} : {})});

  async function open(params = {}, {width = 1280, height = 800, theme = "light", desktop = false, bridgeless = false, state, member = false, rc, macDetail = false} = {}) {
    const context = await browser.newContext({viewport: {width, height}, colorScheme: theme});
    await context.addInitScript(({value, desktop, bridgeless}) => {
      try { localStorage.setItem("tofi:appearance", value); } catch {}
      if (desktop) {
        const off = () => () => {};
        window.__openedMacSettings = 0;
        window.__rc = {calls: [], listeners: new Set(), dialogAnswer: true,
          status: {enabled: false, paired: false, deviceID: null, name: "Studio MacBook", permissions: {screen: true, accessibility: true}, needsRelaunch: false, phase: "idle", botName: "", pausedUntil: null, hotkeyOk: true, reason: null},
          denied: [], failWith: null, onTurnOn: null};
        const rc = window.__rc, snap = () => JSON.parse(JSON.stringify(rc.status));
        const push = () => rc.listeners.forEach(listener => listener(snap()));
        rc.push = push;
        const bridge = {
          status: async () => { rc.calls.push(["status"]); return snap(); },
          // The macOS dialog is the main process's: the page only asks and gets {ok, code?, status}.
          set: async on => {
            rc.calls.push(["set", on]);
            if (on && rc.dialogAnswer === false) return {ok: false, code: "cancelled", status: snap()};
            if (on && rc.failWith) return {ok: false, code: rc.failWith, status: snap()};
            if (on) { Object.assign(rc.status, {enabled: true, paired: true, deviceID: "mac_ab12"}, rc.onTurnOn || {}); } else Object.assign(rc.status, {enabled: false, paired: false, deviceID: null, reason: null});
            return {ok: true, status: snap()};
          },
          authorize: async () => { rc.calls.push(["authorize"]); return {ok: true, status: snap()}; },
          stop: async () => { rc.calls.push(["stop"]); return {ok: true, status: snap()}; },
          relaunch: async () => { rc.calls.push(["relaunch"]); return {ok: true, status: snap()}; },
          deniedBots: async () => ({ok: true, bots: rc.denied.slice()}),
          undoDeny: async id => { rc.calls.push(["undoDeny", id]); rc.denied = rc.denied.filter(bot => bot.bot_id !== id); return {ok: true, bots: rc.denied.slice()}; },
          onStatus: listener => { rc.listeners.add(listener); return () => rc.listeners.delete(listener); }
        };
        window.tofiDesktop = {platform: "darwin", themePreference: value, onCommand: off, onWindowState: off, onFlushState: off, appearance: async () => {}, openDesktopSettings: async () => { window.__openedMacSettings++; }, readWorkspaceState: async () => ({}), writeWorkspaceState: async () => {}, remoteInputFocus: () => {}, startAccessibilityDrag: () => {}, requestMicrophoneAccess: async () => false, ...(bridgeless ? {} : {remoteControl: bridge, botBrowser: {status: async () => ({deviceID: rc.status.deviceID}), onStatus: () => () => {}}})};
      }
    }, {value: theme, desktop, bridgeless});
    const page = await context.newPage();
    page.on("pageerror", error => errors.push(`pageerror: ${error.message}`));
    const calls = [];
    const scenario = {environments: state?.environments ?? [vm(), e2b(), mac()], add: state?.add, e2bState: state?.e2bState ?? null, put: state?.put, move: state?.move, policy: state?.policy, upgrade: state?.upgrade ?? "ok", afterUpgrade: state?.afterUpgrade, pairing: {status: "pending"}, settings: structuredClone(routingSettings)};
    await page.route("**/*", async route => {
      const request = route.request(), url = new URL(request.url()), method = request.method(), path = url.pathname;
      if (url.origin !== origin) { await route.abort(); return; }
      if (!path.startsWith("/api/")) { await route.continue(); return; }
      const text = request.postData() ?? "";
      if (method !== "GET") calls.push(`${method} ${path}${text ? " " + text : ""}`);
      if (path === "/api/auth/session") return json(route, 200, {enabled: true, setup_required: false, authenticated: true, password_transport_allowed: true, multi_account: member, owner: {id: "acct_sample", username: "Ada Sample", email: "ada@example.test", role: member ? "user" : "owner"}});
      if (path === "/api/server-info") return json(route, 200, {service: "tofi", protocol_version: 1, instance_id: "0b1c2d3e-4f50-4a6b-8c7d-9e0f1a2b3c4d", auth: {mode: "owner"}});
      if (path === "/api/bots") return json(route, 200, {bots: [{id: "bot_research", name: "Research Bot", archived: false}]});
      if (path === "/api/automation-settings") {
        if (method === "PUT") { const values = JSON.parse(text).values; for (const item of scenario.settings) if (Object.hasOwn(values,item.key)) {item.value=values[item.key] ?? item.default;item.source=values[item.key] == null ? "default" : "stored";} }
        return json(route,200,{items:scenario.settings});
      }
      if (path === "/api/preferences") return json(route, 200, {timezone: "America/Los_Angeles", timezone_configured: true});
      if (path === "/api/environments" && method === "GET") return json(route, 200, {...body(scenario.environments, scenario.add, scenario.e2bState, scenario.policy), ...(scenario.move ? {move: scenario.move} : {})});
      if (path === "/api/environments/e2b" && method === "PUT") {
        const sent = JSON.parse(text);
        if (scenario.put === "invalid") return json(route, 400, {error: {code: "invalid_key", message: "E2B rejected the key"}});
        scenario.environments = [vm(), e2b({state: "preparing"}), mac()];
        scenario.e2bState = {configured: true, key_hint: "e2b_…" + sent.api_key.slice(-4), phase: "preparing", error_code: "", error: ""};
        return json(route, 200, body(scenario.environments, {e2b: false, mac: true, vm_command: ""}, scenario.e2bState));
      }
      if (path === "/api/environments/e2b/use" || path === "/api/environments/e2b" && method === "DELETE") {
        scenario.environments = method === "DELETE" ? [vm(), mac()] : [vm({bot_computer: false, access: "none", actions: ["use", "configure"]}), e2b({state: "ready", bot_computer: true, access: "all_bots", actions: ["wake", "remove"]}), mac()];
        return json(route, 200, body(scenario.environments));
      }
      if (path === "/api/computers/firecracker/upgrade" && method === "POST") {
        if (scenario.upgrade !== "ok") return json(route, scenario.upgrade === "computer_upgrade_failed" ? 502 : 409, {error: {code: scenario.upgrade, message: "upstream detail the page must not show"}});
        if (scenario.afterUpgrade) scenario.environments = scenario.afterUpgrade;
        return json(route, 202, {accepted: true});
      }
      if (path === "/api/computers/pairings" && method === "POST") {
        if (scenario.pairingError) return json(route, 429, {error: {code: "pairing_limit"}});
        return json(route, 201, {pairing_id: "pr_1", code: "sample_pairing_code_for_test", expires_at: new Date(Date.now() + (scenario.ttl ?? 300000)).toISOString()});
      }
      if (path === "/api/computers/pairings/pr_1") return json(route, 200, scenario.pairing);
      if (path === "/api/computers/mac_ab12" && method === "DELETE") { scenario.environments = scenario.environments.filter(item => item.kind !== "mac"); return json(route, 200, {}); }
      if (path === "/api/computer/resources") return json(route, 200, {current: {vcpus: 2, memory_mib: 4096, disk_gib: 20}, desired: {vcpus: 2, memory_mib: 4096, disk_gib: 20}, pending: false, state: "ready", host: {cpus: 8, memory_total_mib: 16384, memory_available_mib: 8192, disk_available_gib: 200}, limits: {max_vcpus: 4, max_memory_mib: 8192, max_disk_gib: 100}});
      if (path === "/api/admin/computer/state") return json(route, 200, {attached: true, id: "vm-1", kind: "vm", status: "attached", backend_available: true});
      return json(route, 200, {});
    });
    const query = new URLSearchParams({lang: "en", ...params});
    await page.goto(`${origin}/${basename(fixture)}/index.html?${query}`);
    await page.locator(".settings-shell").first().waitFor({timeout: 20000});
    if (rc) await page.evaluate(patch => { Object.assign(window.__rc.status, patch.status || {}); window.__rc.denied = patch.denied || []; window.__rc.push(); }, rc);
    // Devices: remote control, folders and the browser live in this Mac's detail view, opened from its row under My devices.
    if (macDetail) { await page.locator("[data-this-mac] button").click(); await page.locator('[data-mac-detail="this-mac"]').waitFor(); }
    return {page, calls, scenario, close: () => context.close(), rcCalls: () => page.evaluate(() => window.__rc.calls.filter(call => call[0] !== "status"))};
  }
  const rows = page => page.locator(".environments-page .env-row");
  const row = (page, id) => page.locator(`.environments-page .env-row[data-environment="${id}"]`);
  const names = page => page.$$eval(".environments-page .env-row .env-name-text", items => items.map(item => item.textContent));
  const buttons = (locator) => locator.locator("button[data-action]").evaluateAll(list => list.map(item => item.dataset.action));

  // Feature status and routing controls use the real badges, selects and switch.
  {
    const {page, calls, close} = await open({tab:"computer"});
    const macRow = row(page,"mac_ab12");
    await macRow.waitFor();
    // Devices: a Mac's row names what it is connected for (only the browser here); the feature badges are gone.
    assert.equal(await macRow.locator("[data-feature]").count(), 0);
    assert.match((await macRow.innerText()).replace(/\s+/g, " "), /Jack's MacBook Pro Browser/);
    for (const [key, label, choice] of [["environment_order_web","Preferred environment · Web","Mac"],["environment_order_app","Preferred environment · Mac app","Bot computer"]]) {
      const control = page.getByRole("combobox",{name:label});
      await control.click(); await page.getByRole("option",{name:choice,exact:true}).click();
      await page.waitForFunction(({key}) => document.querySelector(`[data-key="${key}"]`)?.dataset.source === "stored",{key});
      assert.ok(calls.some(call => call.includes(`"${key}"`)));
    }
    const toggle = page.getByRole("switch",{name:"Automatic environment failover"});
    // The switch flips when the save answers (as in test-automation-settings): click, then wait for the stored value.
    await toggle.click();
    await page.waitForFunction(() => document.querySelector('[data-key="environment_failover"]')?.dataset.source === "stored");
    assert.equal(await toggle.isChecked(), false);
    assert.ok(calls.some(call => call.includes('"environment_failover":false')));
    await close();
  }

  // ---- 1. The list: VM, E2B and a Mac, in that order; badge words, access lines, the Bot computer tag, controls from `actions` only.
  {
    const {page, close} = await open({tab: "computer"});
    await rows(page).first().waitFor();
    // One Bot computer is drawn; the idle E2B beside it is a note with Switch and Remove. The Mac is under My devices.
    assert.deepEqual(await names(page), ["Built-in VM", "Jack's MacBook Pro"]);
    assert.equal((await page.locator(".settings-page-title h2").textContent()).trim(), "Devices");
    assert.equal((await row(page, "firecracker").innerText()).replace(/\s+/g, " ").trim(), "Built-in VM Runs on this server Configure", "no tag, no access line, no Ready badge");
    assert.match((await page.locator(".env-spare").innerText()).replace(/\s+/g, " "), /E2B cloud computer is ready\. Switch Remove/);
    assert.match((await row(page, "mac_ab12").innerText()).replace(/\s+/g, " "), /Jack's MacBook Pro Browser/);
    assert.deepEqual(await buttons(row(page, "firecracker")), ["configure"]);
    assert.deepEqual(await buttons(page.locator(".env-spare")), ["use", "remove"]);
    await close();
  }

  // ---- 1b. The idle second computer says it updates by itself; there is no Upgrade button.
  {
    const {page, close} = await open({tab: "computer"}, {state: {environments: [vm(), e2b({guest_outdated: true, actions: ["use", "upgrade", "remove"]}), mac()]}});
    await page.locator(".env-spare").waitFor();
    // No Upgrade button: an outdated E2B computer updates by itself while idle and keeps its home folder.
    assert.deepEqual(await buttons(page.locator(".env-spare")), ["use", "remove"]);
    assert.equal(await page.locator(".env-spare [data-outdated]").count(), 1, "the outdated note is on the idle computer's line");
    assert.deepEqual(await buttons(row(page, "mac_ab12")), [], "disconnect sits in the row menu");
    assert.equal(await page.locator(".resource-grid").count(), 0, "the size grid is behind Configure");
    assert.equal(await page.locator(".computer-contents, .device-pairing-code, .environment-summary").count(), 0, "no old cards");
    assert.equal(await page.locator(".env-this-mac").count(), 0, "no This Mac card outside the desktop app");
    if (shots) await page.screenshot({path: join(shots, "list-1280.png")});
    await close();
  }

  // ---- 2. Actions come only from the server: a row without `actions` has no control, and the page offers what `add` allows.
  {
    const {page, close} = await open({tab: "computer"}, {state: {environments: [vm({actions: []}), e2b({state: "failed", error_code: "template_build_failed", actions: ["retry"]})], add: {e2b: false, mac: false, vm_command: ""}, e2bState: {configured: true, key_hint: "e2b_…a1b2", phase: "failed", error_code: "template_build_failed", error: "image pull denied"}}});
    await rows(page).first().waitFor();
    assert.deepEqual(await buttons(row(page, "firecracker")), []);
    assert.equal(await row(page, "firecracker").locator(".env-more").count(), 0);
    assert.deepEqual(await buttons(row(page, "e2b")), ["retry"]);
    assert.equal(await row(page, "e2b").locator('[data-error-code="template_build_failed"]').innerText(), "E2B couldn't build the computer image.", "a named reason, one line");
    assert.match(await row(page, "e2b").locator(".env-reason-detail").innerText(), /image pull denied/);
    assert.equal(await page.locator("[data-add]").count(), 0, "nothing to add");
    await close();
  }

  // ---- 3. Add environment: the menu follows `add`; E2B saves a key (invalid_key inline, then success), Use for Bots and Remove confirm first.
  {
    const {page, calls, scenario, close} = await open({tab: "computer"}, {state: {environments: [vm(), mac()], put: "invalid"}});
    await rows(page).first().waitFor();
    assert.deepEqual(await page.locator("[data-add]").evaluateAll(list => list.map(item => item.dataset.add)), ["e2b"], "only E2B can be added beside the VM; a Mac connects from the Mac");
    await page.locator('[data-add="e2b"]').click();
    const dialog = page.getByRole("dialog", {name: "Add E2B cloud computer"});
    await dialog.waitFor();
    assert.equal(await dialog.locator("input[type=password]").evaluate(node => document.activeElement === node), true, "focus lands on the key field");
    const link = dialog.getByRole("link", {name: "Get a key"});
    assert.equal(await link.getAttribute("href"), "https://e2b.dev/dashboard?tab=keys");
    assert.equal(await link.getAttribute("target"), "_blank");
    assert.match(await dialog.innerText(), /Billed per second by E2B\. Pauses when idle\./);
    assert.equal(await dialog.getByRole("button", {name: "Save"}).isDisabled(), true, "Save waits for a key");
    await dialog.locator("input[type=password]").fill("e2b_badkey");
    await dialog.getByRole("button", {name: "Save"}).click();
    await dialog.getByText("E2B didn't accept the API key.").waitFor();
    if (shots) await page.screenshot({path: join(shots, "e2b-dialog-error-1280.png")});
    assert.deepEqual(calls.filter(call => call.includes("/api/environments/e2b")), ['PUT /api/environments/e2b {"api_key":"e2b_badkey"}']);
    scenario.put = "ok";
    await dialog.getByRole("button", {name: "Use an existing template"}).click();
    await dialog.getByLabel("Template ID").fill("tpl_cli_1");
    await dialog.locator("input[type=password]").fill("e2b_goodkey9");
    await dialog.getByRole("button", {name: "Save"}).click();
    await dialog.waitFor({state: "detached"});
    assert.equal(calls.at(-1), 'PUT /api/environments/e2b {"api_key":"e2b_goodkey9","template_id":"tpl_cli_1"}');
    await row(page, "e2b").waitFor();
    assert.match((await row(page, "e2b").innerText()).replace(/\s+/g, " "), /Preparing/, "the E2B row shows preparing");
    assert.equal(await page.locator("[data-add]").count(), 0, "E2B is set up: nothing left to add");
    await close();
  }

  // ---- 4. Use for Bots confirms (running work finishes first) and only then POSTs; Remove confirms and DELETEs.
  {
    const {page, calls, close} = await open({tab: "computer"});
    await rows(page).first().waitFor();
    await page.locator(".env-spare").getByRole("button", {name: "Switch"}).click();
    const confirm = page.getByRole("alertdialog");
    await confirm.waitFor();
    assert.match(await confirm.innerText(), /The home folder moves over/);
    assert.equal(calls.length, 0, "nothing is sent before the confirmation");
    await confirm.getByRole("button", {name: "Cancel"}).click();
    await confirm.waitFor({state: "detached"});
    assert.equal(calls.length, 0, "Cancel sends nothing");
    await page.locator(".env-spare").getByRole("button", {name: "Switch"}).click();
    await page.getByRole("alertdialog").getByRole("button", {name: "Use for Bots"}).click();
    await page.getByRole("alertdialog").waitFor({state: "detached"});
    assert.deepEqual(calls, ["POST /api/environments/e2b/use"]);
    await page.locator('.env-row[data-environment="e2b"][data-bot-computer]').waitFor();
    assert.equal(await row(page, "firecracker").count(), 0, "the VM set aside is a note, not a row");
    // Remove, from the row menu.
    await row(page, "e2b").getByRole("button", {name: "More actions for E2B cloud computer"}).click();
    await page.getByRole("menuitem", {name: "Remove"}).or(page.locator(".env-menu button", {hasText: "Remove"})).first().click();
    await page.getByRole("alertdialog").getByRole("button", {name: "Remove"}).click();
    await page.getByRole("alertdialog").waitFor({state: "detached"});
    assert.equal(calls.at(-1), "DELETE /api/environments/e2b");
    await row(page, "e2b").waitFor({state: "detached"});
    await close();
  }

  // ---- 4b. A switch that moves the home folder: the confirmation says what moves; while it runs the page says so and
  //          offers no second switch; a failure names its reason and says the current computer is unchanged.
  {
    const {page, close} = await open({tab: "computer"});
    await rows(page).first().waitFor();
    await page.locator(".env-spare").getByRole("button", {name: "Switch"}).click();
    const confirm = page.getByRole("alertdialog");
    assert.match((await confirm.innerText()).replace(/\s+/g, " "), /The home folder moves over\. Installed apps and sign-ins don’t\./);
    await confirm.getByRole("button", {name: "Cancel"}).click();
    await close();
    const moving = await open({tab: "computer"}, {state: {move: {phase: "moving", target: "e2b", error_code: "", step: "copy", done: 52428800, total: 104857600}}});
    await moving.page.locator('.env-move[data-move="moving"]').waitFor();
    assert.match(await moving.page.locator(".env-move").innerText(), /Switching to E2B cloud computer[\s\S]*Copying 50 \/ 100 MB/, "the switch names its step and how far the copy is");
    assert.equal(await moving.page.locator(".env-spare").count(), 0, "no second Switch while a switch runs");
    await moving.close();
    const failed = await open({tab: "computer"}, {state: {move: {phase: "failed", target: "e2b", error_code: "target_disk_full"}}});
    await failed.page.locator('.env-move[data-move="failed"]').waitFor();
    assert.match((await failed.page.locator(".env-move").innerText()).replace(/\s+/g, " "), /The switch did not finish\. The current computer is unchanged\. The new computer doesn't have enough free space for the home folder\./);
    await failed.close();
  }

  // ---- 5. A Mac in the list (another Mac, or any Mac seen from a browser): Disconnect confirms, then DELETE /api/computers/{id}.
  {
    const {page, calls, close} = await open({tab: "computer"});
    await rows(page).first().waitFor();
    // Devices: the Mac row opens its detail view; another Mac there is read-only plus Disconnect.
    await row(page, "mac_ab12").getByRole("button", {name: "Jack's MacBook Pro"}).click();
    const detail = page.locator('[data-mac-detail="mac_ab12"]');
    await detail.waitFor();
    assert.deepEqual(await detail.locator("[data-cap]").evaluateAll(list => list.map(item => `${item.dataset.cap}:${item.dataset.on}`)), ["remote:false", "browser:true", "folders:false"]);
    await detail.getByRole("button", {name: "Disconnect"}).click();
    const confirm = page.getByRole("alertdialog");
    await confirm.waitFor();
    assert.equal(calls.length, 0);
    await confirm.getByRole("button", {name: "Disconnect"}).click();
    await confirm.waitFor({state: "detached"});
    assert.deepEqual(calls.filter(call => !call.startsWith("GET")), ["DELETE /api/computers/mac_ab12"]);
    await detail.waitFor({state: "detached"});
    await row(page, "mac_ab12").waitFor({state: "detached"});
    await close();
  }

  // ---- 6. Configure opens the size controls in a dialog; the host command item exists only with add.vm_command.
  {
    const {page, close} = await open({tab: "computer"}, {state: {environments: [], add: {e2b: true, mac: true, vm_command: "sudo tofi computer add kvm"}}});
    await page.locator('[data-add="vm"]').waitFor();
    assert.deepEqual(await page.locator("[data-add]").evaluateAll(list => list.map(item => item.dataset.add)), ["vm", "e2b"], "one row per kind, in the names the filled rows use");
    await page.locator('[data-add="vm"]').click();
    const dialog = page.getByRole("dialog", {name: "Add a Bot computer on this server"});
    assert.equal((await dialog.locator("[data-computer-command]").innerText()).trim(), "sudo tofi computer add kvm");
    await dialog.getByRole("button", {name: "Close"}).click();
    await close();
    const configured = await open({tab: "computer"});
    await rows(configured.page).first().waitFor();
    await row(configured.page, "firecracker").getByRole("button", {name: "Configure"}).click();
    await configured.page.locator(".resource-grid").waitFor();
    await configured.close();
  }

  // ---- 7. Remote control this Mac (Mac app with the bridge): one switch replaces the pairing code. The page only asks; the macOS dialog
  //         is the main process's. Turning on puts "This Mac" in the block above the list (not a second time in the list); off removes it.
  const RC = {
    title: "Remote control this Mac",
    off: "Bots can see the screen and use the mouse and keyboard. Actions with consequences ask you first.",
  };
  {
    const {page, close, rcCalls, calls} = await open({tab: "computer"}, {desktop: true, macDetail: true});
    const toggle = page.getByRole("switch", {name: RC.title});
    await toggle.waitFor();
    assert.equal(await toggle.isChecked(), false, "off until the person turns it on");
    assert.equal(await page.locator(".rc-block").getByText(RC.off).count(), 1);
    assert.equal(await page.locator('[data-environment="this-mac"]').count(), 0, "no this-Mac row while it is off");
    // No pairing code anywhere, no "Your Mac" add item, no Open Mac settings button, no pairing request.
    assert.equal(await page.locator('[data-add="mac"]').count(), 0, "no Your Mac add item: a Mac connects from the Mac");
    assert.equal(await page.getByRole("button", {name: "Open Mac settings"}).count(), 0);
    assert.equal(await page.getByRole("button", {name: "Connect this Mac"}).count(), 0);
    if (shots) await page.screenshot({path: join(shots, "rc-off-1280.png")});
    // Turn on: one set(true) call, then the this-Mac row; the server row of this same device is not listed again.
    await toggle.check();
    const mine = page.locator('[data-environment="this-mac"]');
    await mine.waitFor();
    assert.deepEqual(await rcCalls(), [["set", true]]);
    assert.match((await mine.innerText()).replace(/\s+/g, " "), /This Mac Studio MacBook/);
    // This Mac's features are on the Bot browser row (one place, whether or not remote control is on), not on this row.
    assert.equal(await mine.locator("[data-feature]").count(), 0);
    const browserRow = page.locator('[data-mac-detail] .settings-row-copy').filter({has: page.locator("strong", {hasText: /^Browser$/})});
    assert.deepEqual(await browserRow.locator("[data-feature]").evaluateAll(items => items.map(item => item.dataset.status)), ["connected","disconnected","off","off"]);
    assert.match((await browserRow.innerText()).replace(/\s+/g, " "), /Connected: Built-in browser Disconnected: Desktop control Off: Files, Commands/);
    assert.equal(await toggle.isChecked(), true);
    assert.equal(await page.locator(".rc-block").getByText("Actions with consequences still ask you first.", {exact: false}).count(), 1);
    assert.ok(!calls.some(call => call.includes("/pairings")), "the page never creates a pairing code");
    assert.equal(await page.getByText(/[A-Z0-9]{7}/).filter({hasText: /^7Q4K9M2$/}).count(), 0);
    if (shots) await page.screenshot({path: join(shots, "rc-on-1280.png")});
    // Off again: set(false), the row is gone.
    await toggle.uncheck();
    await mine.waitFor({state: "detached"});
    assert.deepEqual(await rcCalls(), [["set", true], ["set", false]]);
    await close();
  }

  // A cancel in the macOS dialog is silent and changes nothing; every failure has its own words and a role=alert.
  {
    const {page, close, rcCalls} = await open({tab: "computer"}, {desktop: true, macDetail: true});
    const toggle = page.getByRole("switch", {name: RC.title});
    await toggle.waitFor();
    await page.evaluate(() => { window.__rc.dialogAnswer = false; });
    await toggle.check({force: true}).catch(() => {});
    await page.waitForFunction(() => window.__rc.calls.some(call => call[0] === "set"));
    assert.equal(await toggle.isChecked(), false, "cancel: the switch stays off");
    assert.equal(await page.locator(".rc-note").count(), 0, "cancel: nothing is said");
    assert.equal(await page.locator('[data-environment="this-mac"]').count(), 0);
    await page.evaluate(() => { window.__rc.dialogAnswer = true; });
    const FAILURES = {
      no_session: "You're signed out. Sign in again, then try again.",
      personal_disabled: "This server doesn't offer personal computers.",
      rate_limited: "Too many attempts. Try again in a minute.",
      limit_reached: "This account has reached its Mac limit. Remove one first.",
      connection_changed: "The server changed. Turn it on again for the new one.",
      keychain_unavailable: "The Mac's keychain isn't available, so the connection can't be saved.",
      offline: "Can't reach the server. Check the connection and try again.",
      no_connection: "Connect to a server first.",
      permission_missing: "macOS access is still missing.",
      failed: "Couldn't connect this Mac. Try again.",
    };
    assert.equal(new Set(Object.values(FAILURES)).size, Object.keys(FAILURES).length, "every failure has its own sentence");
    for (const [code, text] of Object.entries(FAILURES)) {
      await page.evaluate(value => { window.__rc.failWith = value; }, code);
      await toggle.check({force: true}).catch(() => {});
      const alert = page.locator(".rc-note.is-error");
      await alert.waitFor();
      assert.equal((await alert.innerText()).trim(), text, `${code}: its own sentence`);
      assert.equal(await alert.getAttribute("data-failure"), code);
      assert.equal(await toggle.isChecked(), false, `${code}: the switch is back off`);
      assert.ok(!/upstream|ECONN|stack|code:/i.test(await alert.innerText()), `${code}: no server text`);
      await page.evaluate(() => { window.__rc.failWith = null; });
    }
    await close();
  }

  // The this-Mac row from the app's status: a named reason and at most one inline action; pushes update it.
  {
    const cases = [
      ["needs_accessibility", {permissions: {screen: true, accessibility: false}}, "Unavailable", "Still needs macOS Accessibility access.", "authorize", "Grant access", ["authorize"]],
      ["needs_screen", {permissions: {screen: false, accessibility: true}}, "Unavailable", "Still needs macOS Screen Recording access.", "authorize", "Grant access", ["authorize"]],
      ["needs_both", {permissions: {screen: false, accessibility: false}}, "Unavailable", "Still needs macOS Accessibility and Screen Recording access.", "authorize", "Grant access", ["authorize"]],
      ["needs_relaunch", {permissions: {screen: false, accessibility: true}, needsRelaunch: true}, "Unavailable", "Access is granted. Reopen Tofi to apply it.", "relaunch", "Reopen Tofi", ["relaunch"]],
      ["half_on", {}, "Unavailable", "Only part of remote control is on.", "turn_on_both", "Turn both on", ["set", true]],
      ["offline", {paired: false, deviceID: null}, "Unavailable", "Can't reach the server. Check the connection and try again.", "retry", "Try again", ["authorize"]],
      ["paused_stop", {phase: "paused"}, "Unavailable", "You stopped it. It resumes on its own.", null, null, null],
      ["connecting", {paired: false, deviceID: null}, "Unavailable", "Connecting to the server…", null, null, null],
    ];
    for (const [reason, patch, word, sentence, action, label, expected] of cases) {
      const {page, close, rcCalls} = await open({tab: "computer"}, {desktop: true, macDetail: true, rc: {status: {enabled: true, paired: true, deviceID: "mac_ab12", reason, ...patch}}});
      const mine = page.locator('[data-environment="this-mac"]');
      await mine.waitFor();
      assert.equal(await mine.getAttribute("data-reason"), reason);
      const text = (await mine.innerText()).replace(/\s+/g, " ");
      assert.ok(text.includes(word) && text.includes(sentence), `${reason}: "${text}"`);
      const buttonsIn = await mine.locator("button.rc-action").allInnerTexts();
      assert.deepEqual(buttonsIn, label ? [label] : [], `${reason}: at most one inline action`);
      if (action) {
        await mine.locator(`button[data-action="${action}"]`).click();
        await page.waitForFunction(() => window.__rc.calls.some(call => call[0] !== "status"));
        assert.deepEqual((await rcCalls())[0], expected, `${reason}: the action asks the app`);
      }
      if (reason === "needs_accessibility" && shots) await page.screenshot({path: join(shots, "rc-needs-accessibility-1280.png")});
      await close();
    }
    // A push makes the row change without a reload: in use, with Stop, then idle.
    const {page, close, rcCalls} = await open({tab: "computer"}, {desktop: true, macDetail: true, rc: {status: {enabled: true, paired: true, deviceID: "mac_ab12"}}});
    const mine = page.locator('[data-environment="this-mac"]');
    await mine.waitFor();
    assert.equal(await mine.locator("button.rc-action").count(), 0, "available: no action");
    await page.evaluate(() => { Object.assign(window.__rc.status, {phase: "active", botName: "Research Bot"}); window.__rc.push(); });
    await page.waitForFunction(() => document.querySelector('[data-environment="this-mac"]')?.dataset.state === "in_use");
    assert.match((await mine.innerText()).replace(/\s+/g, " "), /Used by Research Bot In use/);
    await mine.locator('button[data-action="stop"]').click();
    await page.waitForFunction(() => window.__rc.calls.some(call => call[0] === "stop"));
    await page.evaluate(() => { Object.assign(window.__rc.status, {phase: "idle", botName: "", hotkeyOk: false}); window.__rc.push(); });
    await page.waitForFunction(() => document.querySelector('[data-environment="this-mac"]')?.dataset.state === "available");
    assert.match(await mine.innerText(), /Another app holds the stop shortcut\. Use Stop on this row\./);
    assert.deepEqual(await rcCalls(), [["stop"]]);
    await close();
  }

  // Blocked Bots: a row in this Mac's detail view opens the list; a Bot can be allowed again (the app asks in its own dialog).
  //   The row's old menu (Files and local execution) is gone.
  {
    const {page, close, rcCalls} = await open({tab: "computer"}, {desktop: true, macDetail: true, rc: {status: {enabled: true, paired: true, deviceID: "mac_ab12"}, denied: [{bot_id: "bot_inbox", bot_name: "Inbox Bot"}]}});
    const mine = page.locator('[data-environment="this-mac"]');
    await mine.waitFor();
    assert.equal(await mine.getByRole("button", {name: "More actions for This Mac"}).count(), 0, "no menu on the this-Mac row");
    await page.getByRole("button", {name: "Blocked Bots (1)"}).click();
    const dialog = page.getByRole("dialog", {name: "Bots denied on this Mac"});
    await dialog.waitFor();
    assert.match(await dialog.innerText(), /Inbox Bot/);
    await dialog.getByRole("button", {name: "Allow again"}).click();
    await dialog.getByText("No Bot is denied.").waitFor();
    assert.deepEqual(await rcCalls(), [["undoDeny", "bot_inbox"]]);
    await dialog.getByRole("button", {name: "Close"}).click();
    await page.getByRole("button", {name: /Blocked Bots/}).waitFor({state: "detached"});
    await close();
  }

  // A server without personal computers: the switch is off and disabled, with the reason; a Mac app without the bridge (older) or a
  // browser shows no switch and the one paragraph about how to add a Mac.
  {
    const off = await open({tab: "computer"}, {desktop: true, macDetail: true, state: {add: {e2b: true, mac: false, vm_command: ""}}});
    const toggle = off.page.getByRole("switch", {name: RC.title});
    await toggle.waitFor();
    assert.equal(await toggle.isDisabled(), true);
    assert.match(await off.page.locator(".rc-note").innerText(), /This server doesn't offer personal computers\./);
    await off.close();
    for (const options of [{}, {desktop: true, bridgeless: true}]) {
      const plain = await open({tab: "computer"}, options);
      await rows(plain.page).first().waitFor();
      assert.equal(await plain.page.getByRole("switch", {name: RC.title}).count(), 0, "no switch without the bridge");
      assert.equal(await plain.page.locator(".rc-block").count(), 0);
      assert.deepEqual(await plain.page.locator('[data-add="mac"]').count(), 0);
      // In the Mac app (even an older one without the switch) this Mac is listed first: its folders live in its detail view.
      assert.deepEqual(await names(plain.page), options.desktop ? ["Built-in VM", "This Mac", "Jack's MacBook Pro"] : ["Built-in VM", "Jack's MacBook Pro"], "the paired Mac stays in the list");
      if (shots && !options.desktop) await plain.page.screenshot({path: join(shots, "rc-browser-1280.png")});
      await plain.close();
    }
  }

  // Only this explicit action issues a CLI code. Never pass it in the command,
  // in the status URL, in the desktop bridge, or through browser persistence.
  for (const desktop of [false, true]) {
    const {page, calls, scenario, close, rcCalls} = await open({tab: "computer"}, {desktop, width: desktop ? 1280 : 390});
    page.setDefaultTimeout(7000);
    const start = page.getByRole("button", {name: "Pair a local CLI assistant"});
    await start.waitFor();
    const posts = () => calls.filter(line => line === "POST /api/computers/pairings");
    assert.equal(posts().length, 0);
    const urls = [];
    page.on("request", request => urls.push(request.url()));
    await start.click();
    const dialog = page.getByRole("dialog", {name: "Pair a local CLI assistant"});
    const code = dialog.locator(".env-assistant-code");
    assert.equal(await code.innerText(), "sample_pairing_code_for_test");
    assert.equal(posts().length, 1);
    assert.equal(await dialog.locator("code").first().textContent(), "python3 scripts/local-assistant.py " + (desktop ? "SERVER_URL" : origin));
    assert.equal(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1), true, "pairing instructions wrap on the phone");
    await dialog.evaluate(node => Promise.all(node.getAnimations().map(animation => animation.finished.catch(() => {}))));
    for (const selector of ["h3", ".env-command", ".env-assistant-code", ".resource-restart-actions button"]) {
      assert.ok(await dialog.locator(selector).first().evaluate(node => {
        const box = node.getBoundingClientRect();
        return node.contains(document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2));
      }), `pairing ${selector} is clear of the settings header and scroll container`);
    }
    if (shots) await page.screenshot({path: join(shots, desktop ? "cli-assistant-app.png" : "cli-assistant-phone.png")});
    await dialog.getByRole("button", {name: "Close"}).click();
    await code.waitFor({state: "detached"});
    scenario.pairingError = true;
    await start.click();
    await dialog.getByText(/Too many pairing requests/).waitFor();
    scenario.pairingError = false;
    scenario.ttl = 1200;
    await dialog.getByRole("button", {name: "Get a new code"}).click();
    await code.waitFor();
    await dialog.getByText("This code expired.").waitFor();
    assert.equal(await code.count(), 0, "expired code is removed");
    assert.equal(posts().length, 3, "no background issuance");
    scenario.ttl = 300000;
    scenario.pairing = {status: "paired"};
    scenario.environments = [vm(), mac({name: "Local assistant", platform: "linux", features: [{key: "codex", status: "connected"}, {key: "claude", status: "connected"}]})];
    await dialog.getByRole("button", {name: "Get a new code"}).click();
    await dialog.getByText("Local assistant paired.").waitFor();
    assert.equal(await code.count(), 0, "used code is removed");
    assert.ok(urls.some(value => value.endsWith("/api/computers/pairings/pr_1")));
    assert.ok(urls.every(value => !value.includes("sample_pairing_code_for_test")));
    assert.ok(await page.evaluate(() => !JSON.stringify([localStorage,sessionStorage]).includes("sample_pairing_code_for_test")));
    await dialog.getByRole("button", {name: "Close"}).click();
    const helper = row(page, "mac_ab12");
    await helper.getByText("Codex · Claude Code").waitFor();
    await helper.getByRole("button", {name: "Local assistant"}).click();
    const detail = page.locator('[data-mac-detail="mac_ab12"]');
    await detail.locator('[data-cap="codex"][data-on="true"]').waitFor();
    assert.equal(await detail.locator('[data-cap="remote"]').count(), 0, "a CLI-only helper has no Mac control settings");
    assert.doesNotMatch(await detail.innerText(), /this Mac|that Mac/);
    if (desktop) assert.deepEqual(await rcCalls(), [], "pairing a CLI never enables remote control");
    await close();
  }
  {
    const {page, close} = await open({tab: "computer"}, {state: {add: {e2b: true, mac: false, vm_command: ""}}});
    await rows(page).first().waitFor();
    assert.equal(await page.locator(".env-assistant-link").count(), 0, "the server controls pairing availability");
    await close();
  }

  // Seven languages: every string the switch and the row use is in each catalog.
  {
    const LANGS = ["en", "zh-CN", "zh-TW", "ja", "ko", "de", "fr"];
    const catalogs = await Promise.all(LANGS.map(async lang => [lang, JSON.parse(await readFile(join(ui, "src/locales", lang, "computer.json"), "utf8")).environments.rc]));
    const flatten = (node, prefix = "") => Object.entries(node).flatMap(([key, value]) => typeof value === "object" ? flatten(value, `${prefix}${key}.`) : [[`${prefix}${key}`, value]]);
    const keys = flatten(catalogs[0][1]).map(([key]) => key);
    for (const code of ["no_session", "personal_disabled", "rate_limited", "limit_reached", "connection_changed", "keychain_unavailable", "offline", "no_connection", "permission_missing", "failed"]) assert.ok(keys.includes(`reason.${code}`), `a sentence for ${code}`);
    for (const [lang, catalog] of catalogs) {
      assert.deepEqual(flatten(catalog).map(([key]) => key), keys, `${lang}: same keys as English`);
      for (const [key, value] of flatten(catalog)) assert.ok(typeof value === "string" && value.trim(), `${lang}: ${key} is text`);
    }
    for (const [lang, catalog] of catalogs) {
      const sentences = flatten(catalog).filter(([key]) => key.startsWith("reason.")).map(([, value]) => value);
      assert.equal(new Set(sentences).size, sentences.length, `${lang}: no two reasons share a sentence`);
    }
  }

  // ---- 8. Old links: /settings/devices lands here, and the rail has no Other devices item.
  {
    const {page, close} = await open({tab: "devices"});
    await page.waitForFunction(() => document.querySelector('.settings-tabs [aria-current="page"]')?.dataset.tab === "computer");
    await rows(page).first().waitFor();
    assert.equal(await page.locator('.settings-tabs [data-tab="devices"]').count(), 0);
    await close();
  }

  // ---- 9. Organization policy (user groups): provided shows whose Bot computer it is and offers no key or switch; none says so
  //         and leaves only the Mac side, with no way to attach or add a computer. A server without a policy changes nothing.
  {
    // Provided, VM: the server drops use/remove and the E2B add; the row carries the organization mark.
    const provided = await open({tab: "computer"}, {state: {environments: [vm({actions: ["configure"]}), mac()], add: {e2b: false, mac: true, vm_command: ""}, policy: {mode: "provided", source: "organization", via: "vm"}}});
    await rows(provided.page).first().waitFor();
    assert.match((await row(provided.page, "firecracker").innerText()).replace(/\s+/g, " "), /^Built-in VM Managed by your organization Details$/);
    assert.deepEqual(await buttons(row(provided.page, "firecracker")), ["configure"], "only what the server allows: no Use for Bots, no Remove");
    assert.equal(await provided.page.locator("[data-add]").count(), 0, "no E2B to add while the organization provides the computer, and no Mac menu item");
    assert.equal(await provided.page.locator('[data-section="attach"]').count(), 0);
    if (shots) await provided.page.screenshot({path: join(shots, "policy-provided-1280.png")});
    await provided.close();

    // Provided, E2B, not attached yet: the page still says whose Bot computer it will be, with no control.
    const waiting = await open({tab: "computer"}, {state: {environments: [], add: {e2b: false, mac: true, vm_command: ""}, policy: {mode: "provided", source: "organization", via: "e2b"}}});
    await waiting.page.locator('.env-row[data-environment="organization"]').waitFor();
    assert.match((await waiting.page.locator('.env-row[data-environment="organization"]').innerText()).replace(/\s+/g, " "), /^E2B cloud computer Managed by your organization$/);
    assert.equal(await waiting.page.locator('.env-row[data-environment="organization"] button').count(), 0, "no controls on the organization's computer");
    assert.equal(await waiting.page.locator(".environments-page [data-computer-command]").count(), 0, "no 'how to add' guide");
    await waiting.close();

    // None: a banner, only the Mac, nothing to attach, the host command is not shown even to an administrator of this server.
    const none = await open({tab: "computer", computer: "detached"}, {state: {environments: [mac()], add: {e2b: false, mac: true, vm_command: ""}, policy: {mode: "none", source: "none"}}});
    await rows(none.page).first().waitFor();
    assert.match(await none.page.locator(".tb-empty").first().innerText(), /No Bot computer assigned/);
    assert.deepEqual(await names(none.page), ["Jack's MacBook Pro"]);
    assert.equal(await none.page.locator('[data-section="attach"]').count(), 0, "no way to attach a computer under 'none'");
    assert.ok(!/sudo tofi computer add kvm/.test(await none.page.locator(".environments-page").innerText()), "no host command under 'none'");
    if (shots) await none.page.screenshot({path: join(shots, "policy-none-1280.png")});
    await none.close();

    // Control: the same detached computer under 'host' (today's behavior) still offers Attach.
    const host = await open({tab: "computer", computer: "detached"}, {state: {environments: [mac()], add: {e2b: true, mac: true, vm_command: ""}, policy: {mode: "host", source: "own"}}});
    await rows(host.page).first().waitFor();
    await host.page.locator('[data-offer="vm"] .computer-attach').waitFor();
    assert.equal(await host.page.locator(".settings-banner").count(), 0, "no policy banner under 'host'");
    await host.close();
    console.log("PASS policy: provided names the organization with no key or switch, none leaves only the Mac side, host is unchanged");
  }

  // ---- 10. Upgrades and the organization's image (user groups slice 3): one component for the provided and the person's own E2B
  //          computer. A newer image is a note and an Upgrade behind a confirmation that names the file loss; below the server
  //          minimum the computer is failed and only Upgrade is offered; a building image says so; every code has its own words.
  {
    const orgPolicy = {mode: "provided", source: "organization", via: "e2b"};
    const orgState = (extra = {}) => ({configured: true, phase: "ready", template_phase: "ready", guest_outdated: false, ...extra});
    const orgE2b = (extra = {}) => e2b({state: "ready", bot_computer: true, access: "all_bots", actions: [], ...extra});
    const addNone = {e2b: false, mac: false, vm_command: ""};
    const flat = async locator => (await locator.innerText()).replace(/\s+/g, " ").trim();
    const OUTDATED = "New image available. Updates when idle.";

    // Outdated: a note that it updates by itself and keeps the home folder; no Upgrade button and no confirmation
    // (owner 2026-11-24). The person's own E2B computer is the same row.
    const outdated = await open({tab: "computer"}, {state: {environments: [orgE2b({guest_outdated: true, actions: ["upgrade"]})], add: addNone, e2bState: orgState({guest_outdated: true}), policy: orgPolicy}, member: true});
    await rows(outdated.page).first().waitFor();
    assert.equal(await rows(outdated.page).count(), 1, "the organization's computer is one row");
    assert.equal(await flat(row(outdated.page, "e2b").locator("[data-outdated]")), OUTDATED);
    assert.deepEqual(await buttons(row(outdated.page, "e2b")), [], "no Upgrade button");
    assert.ok(!/e2b_|…[A-Za-z0-9]{4}/.test(await outdated.page.locator(".environments-page").innerText()), "no key hint for the organization's computer");
    if (shots) await outdated.page.screenshot({path: join(shots, "image-outdated-1280.png")});
    await outdated.close();
    const own = await open({tab: "computer"}, {state: {environments: [vm({bot_computer: false, access: "none", actions: ["use"]}), orgE2b({guest_outdated: true, actions: ["wake", "upgrade", "remove"]})], e2bState: {configured: true, key_hint: "e2b_…a1b2", phase: "ready", error_code: "", error: "", template_phase: "ready", guest_outdated: true}}});
    await rows(own.page).first().waitFor();
    assert.equal(await flat(row(own.page, "e2b").locator("[data-outdated]")), OUTDATED);
    assert.deepEqual(await buttons(row(own.page, "e2b")), ["wake"], "Remove stays in the row menu; no Upgrade");
    await own.close();
    // Below the server minimum: failed, the named reason says it updates by itself; nothing to press.
    const required = await open({tab: "computer"}, {state: {environments: [orgE2b({state: "failed", error_code: "guest_outdated_required", guest_outdated: true, actions: ["upgrade"]})], add: addNone, e2bState: orgState({guest_outdated: true}), policy: orgPolicy}, member: true});
    await rows(required.page).first().waitFor();
    assert.match(await flat(row(required.page, "e2b")), /Failed/);
    assert.equal(await flat(row(required.page, "e2b").locator("[data-error-code]")), "Image no longer supported. Updates when idle.");
    assert.equal(await required.page.locator("[data-outdated]").count(), 0, "one sentence about the image, not two");
    assert.deepEqual(await buttons(row(required.page, "e2b")), []);
    await required.close();
    // An update in progress, and one that did not finish.
    const updating = await open({tab: "computer"}, {state: {environments: [orgE2b({guest_outdated: true})], add: addNone, e2bState: orgState({guest_outdated: true}), move: {phase: "moving", target: "e2b_update", error_code: ""}}});
    await updating.page.locator('.env-move[data-move="moving"]').waitFor();
    assert.match(await flat(updating.page.locator(".env-move")), /^Updating the E2B cloud computer…\s*Starting the computer…/);
    await updating.close();

    // The image is being built: a row that says so, with no duplicate "waiting" row and nothing to press; once a computer
    // exists a newer image being built is a note too.
    const building = await open({tab: "computer"}, {state: {environments: [e2b({state: "preparing", actions: []})], add: addNone, e2bState: orgState({phase: "preparing", template_phase: "preparing"}), policy: orgPolicy}, member: true});
    await rows(building.page).first().waitFor();
    assert.equal(await rows(building.page).count(), 1, "no second 'waiting' row beside the preparing computer");
    assert.match(await flat(row(building.page, "e2b")), /^E2B cloud computer Managed by your organization The computer image is being built\. This takes a few minutes\. Preparing$/);
    assert.ok(!/Not in use/.test(await flat(row(building.page, "e2b"))), "no 'Not in use' line on the organization's computer");
    assert.equal(await flat(row(building.page, "e2b").locator('[data-template="preparing"]')), "The computer image is being built. This takes a few minutes.");
    assert.equal(await row(building.page, "e2b").locator("button").count(), 0, "nothing to retry: the organization builds it once");
    if (shots) await building.page.screenshot({path: join(shots, "image-building-1280.png")});
    await building.close();
    const rebuilding = await open({tab: "computer"}, {state: {environments: [orgE2b()], add: addNone, e2bState: orgState({template_phase: "preparing"}), policy: orgPolicy}, member: true});
    await rows(rebuilding.page).first().waitFor();
    assert.equal(await flat(row(rebuilding.page, "e2b").locator('[data-template="preparing"]')), "A newer computer image is being built.");
    await rebuilding.close();

    // Every code has its own words (never the upstream text).
    const words = {
      org_resource_missing: /Your organization hasn't provisioned this computer\. Contact an administrator\./,
      not_ready: /The computer image isn't ready yet\. Try again in a few minutes\./,
      template_build_failed: /E2B couldn't build the computer image\./,
      image_missing: /The computer image isn't published yet\./,
      invalid_key: /E2B didn't accept the API key\./,
      e2b_unreachable: /Can't reach E2B right now\./,
      e2b_limit: /E2B account limit reached\./,
      guest_outdated_required: /no longer supported/,
    };
    for (const [code, pattern] of Object.entries(words)) {
      const view = await open({tab: "computer"}, {state: {environments: [orgE2b({state: "failed", error_code: code, actions: ["retry"]})], add: addNone, e2bState: orgState({phase: "failed"}), policy: orgPolicy}, member: true});
      await rows(view.page).first().waitFor();
      assert.match(await flat(row(view.page, "e2b").locator("[data-error-code]")), pattern, code);
      assert.ok(!/upstream detail/.test(await view.page.locator(".environments-page").innerText()));
      await view.close();
    }

    // The provided VM row: its action opens read-only details for a member (size, who sets it); no attach, no Adjust.
    const details = await open({tab: "computer"}, {state: {environments: [vm({actions: ["configure"]}), mac()], add: {e2b: false, mac: true, vm_command: ""}, policy: {mode: "provided", source: "organization", via: "vm"}}, member: true});
    await rows(details.page).first().waitFor();
    assert.deepEqual(await buttons(row(details.page, "firecracker")), ["configure"]);
    assert.equal(await row(details.page, "firecracker").getByRole("button", {name: "Configure"}).count(), 0, "a member does not configure the organization's computer");
    await row(details.page, "firecracker").getByRole("button", {name: "Details"}).click();
    const dialog = details.page.getByRole("dialog", {name: "Bot computer details"});
    await dialog.locator(".resource-grid").waitFor();
    assert.equal(await dialog.getByRole("button", {name: "Adjust"}).count(), 0, "read-only for a member");
    assert.equal(await dialog.locator(".resource-admin-note").count(), 1, "it says who sets the size");
    assert.equal(await dialog.locator(".computer-attach, [data-section='attach']").count(), 0);
    if (shots) await details.page.screenshot({path: join(shots, "provided-details-1280.png")});
    await dialog.getByRole("button", {name: "Done"}).click();
    await details.close();
    console.log("PASS upgrades: one component for provided and own E2B, the confirmation, the required upgrade, the building image, every code in words, provided details");
  }

  assert.deepEqual(errors, [], `page errors: ${errors.join("; ")}`);
  // ---- Screenshots (ENVIRONMENTS_SHOTS): the switch off, on with this Mac available, and this Mac missing Accessibility; 1280 and 390, light and dark.
  if (shots) {
    const states = {
      "switch-off": undefined,
      "switch-on": {status: {enabled: true, paired: true, deviceID: "mac_ab12"}},
      "missing-accessibility": {status: {enabled: true, paired: true, deviceID: "mac_ab12", reason: "needs_accessibility", permissions: {screen: true, accessibility: false}}},
    };
    for (const [name, rc] of Object.entries(states)) for (const theme of ["light", "dark"]) for (const width of [1280, 390]) {
      const view = await open({tab: "computer"}, {desktop: true, macDetail: true, width, height: width === 390 ? 844 : 800, theme, rc});
      if (rc) await view.page.locator('[data-environment="this-mac"]').waitFor();
      await view.page.waitForTimeout(600); // the switch finishes its slide
      await view.page.screenshot({path: join(shots, `env-p0-${name}-${width}-${theme}.png`)});
      await view.close();
    }
  }

  console.log("PASS environments: list, actions from the server, E2B add (invalid key, template, success), confirmations, Mac disconnect, configure, remote-control switch and this-Mac row, /settings/devices");
} finally {
  await browser?.close();
  await server?.close();
  await rm(fixture, {recursive: true, force: true});
}
