/* Smoke test of the Custos page in a headless browser, against a stub of
 * cockpit.js with fixtures (cockpit-stub.js). Needs playwright-core (or
 * playwright) and a Chromium or Chrome binary:
 *
 *   npm install --no-save playwright-core
 *   CHROME=/usr/bin/google-chrome node cockpit/test/smoke.js
 *
 * SCREENSHOTS=DIR also saves the tabs as PNG files.
 */
"use strict";
const fs = require("fs");
const os = require("os");
const path = require("path");

let chromium;
try {
    ({ chromium } = require("playwright-core"));
} catch {
    ({ chromium } = require("playwright"));
}

// The page loads ../base1/cockpit.js; lay it out as Cockpit does.
function site() {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "custos-cockpit-"));
    fs.mkdirSync(path.join(root, "base1"));
    fs.copyFileSync(path.join(__dirname, "cockpit-stub.js"), path.join(root, "base1", "cockpit.js"));
    fs.cpSync(path.join(__dirname, "..", "custos"), path.join(root, "custos"), { recursive: true });
    return root;
}

const cockpit_path = u => (new URL(u).hash.replace(/^#\/?/, "").split("/")[0]);

(async () => {
    const root = site();
    const browser = await chromium.launch(process.env.CHROME ? { executablePath: process.env.CHROME } : {});
    const page = await browser.newPage({ viewport: { width: 1400, height: 960 } });
    const errors = [];
    page.on("pageerror", e => { errors.push(e.message); if (process.env.DEBUG) console.error("page error:", e.message) });
    page.on("console", m => { if (m.type() === "error") errors.push(m.text()); });
    const url = "file://" + path.join(root, "custos", "index.html");
    const check = (cond, what) => {
        console.log((cond ? "ok: " : "FAIL: ") + what);
        if (!cond) process.exitCode = 1;
    };
    const calls = () => page.evaluate(() => window.__calls);
    const shots = process.env.SCREENSHOTS;

    // Activity tab, patch-pilot's delegated activity selected.
    await page.goto(url + "#/activity/patch-pilot/e-7c21beef");
    await page.waitForSelector("#activity-patch-pilot-e-7c21beef");
    await page.waitForSelector("#activity-detail h2");
    check(await page.isVisible("#tab-activity"), "the Activity tab is shown");
    check((await page.textContent("#whoami")).includes("carol"), "signed in as the person");
    check((await page.textContent("#stat-running")) === "2", "running now: 2");
    check((await page.textContent("#stat-waiting")) === "1", "waiting for approval: 1");
    check((await page.textContent("#stat-next-note")).includes("compliance, morning-check"), "next scheduled names both schedules");
    check((await page.textContent("#tabs button[data-tab=activity] .count")) === "2", "Activity count");
    const order = await page.$$eval("#activities .activity", es => es.map(e => e.id));
    check(order.indexOf("activity-patch-pilot-e-7c21beef") === order.indexOf("activity-triage-e-5a10f00d") + 1 &&
          await page.$eval("#activity-patch-pilot-e-7c21beef", e => e.classList.contains("child")),
          "the delegated activity is under the one that delegated it");
    // The activities and the one shown side by side start at the same height.
    const tops = await page.evaluate(() => [document.querySelector("#tab-activity .split > .list").getBoundingClientRect().top,
                                            document.querySelector("#activity-detail").getBoundingClientRect().top]);
    check(Math.abs(tops[0] - tops[1]) < 1, "the activity's details are level with the list of activities (" + tops.join(", ") + ")");
    const detail = await page.textContent("#activity-detail");
    check(detail.includes("schedule · morning-check") && detail.includes("triage e-5a10") && detail.includes("patch-pilot e-7c21"),
          "the chain back to the schedule");
    check(detail.includes("Review approval a-42") && detail.includes("Rationale (the agent's)"), "the waiting call and its rationale");
    check((await page.textContent("#agents-note")).includes("disk-watch: no access"), "an unreachable agent is named");
    check(!(await calls()).some(c => c[1].includes("not_an_agent")), "only valid agent names are asked");
    check((await calls()).filter(c => c[0] === "GET").every(c => c[4] === ""), "reads go as the person, not root");
    if (shots) await page.screenshot({ path: path.join(shots, "activity.png") });

    // Filters.
    await page.click("#filters button[data-filter=chat]");
    await page.waitForFunction(() => document.querySelectorAll("#activities .activity").length === 1);
    check((await page.textContent("#activities")).includes("3 patches pending"), "the chat filter shows the chat activity");
    await page.click("#filters button[data-filter=all]");

    // Approvals tab: the item joins the gateway's call and the agent's account.
    await page.click("#activity-detail button:has-text('Review approval a-42')");
    await page.waitForSelector("#approval-a-42");
    const item = await page.textContent("#approval-a-42");
    check(item.includes("zypp__install_patches") && item.includes("agent-patch-pilot (uid 981, by SO_PEERCRED)"), "the gateway's half");
    check(item.includes("SUSE-SLE-16-2026-4711"), "the exact arguments, from the gateway");
    check(item.includes("self-asserted") && item.includes("openssl-3") && item.includes("triage e-5a10"), "the agent's half");
    check(await page.$eval("#approval-a-42", e => e.classList.contains("highlight")), "the linked approval is highlighted");
    check((await page.textContent("#decided")).includes("snapper__delete_snapshots"), "decided today, from the journal");
    if (shots) await page.screenshot({ path: path.join(shots, "approvals.png") });
    await page.click("#approval-a-42 button:has-text('Approve for 1 h')");
    await page.waitForFunction(() => document.querySelector("#approvals").textContent.includes("not pending"));
    const post = (await calls()).find(c => c[0] === "POST" && c[2] === "/v1/approvals/a-42");
    check(post && JSON.parse(post[3]).decision === "approve" && JSON.parse(post[3]).scope === "1h" &&
          JSON.parse(post[3]).via === "cockpit", "approve posts the decision and scope to the gateway");
    check(post && post[1] === "/run/mcp-gateway/control.sock" && post[4] === "", "the decision goes as the person, never root");

    // Cancel: not the person's activity, so through the root bridge.
    await page.goto(url + "?reload#/activity/triage/e-5a10f00d"); // a new page, not only a new hash
    await page.waitForSelector("#activity-detail button:has-text('Cancel activity')");
    await page.click("#activity-detail button:has-text('Cancel activity')");
    await page.waitForFunction(() => document.querySelector("#activity-triage-e-5a10f00d").textContent.includes("cancelled"));
    const cancels = (await calls()).filter(c => c[2] === "/v1/activities/e-5a10f00d/cancel");
    check(cancels.length === 2 && cancels[0][4] === "" && cancels[1][4] === "try",
          "cancel tries as the person, then through the root bridge");

    // Agents tab: the list, one agent's posture, and its controls (root bridge).
    const spawned = async (cmd) => (await calls()).filter(c => c[0] === "spawn" && c[1] === cmd);
    await page.goto(url + "?agents#/agents/patch-pilot");
    await page.waitForSelector("#boundaries");
    const rows = await page.$$eval("#agents tbody tr", es => es.map(e => e.id));
    check(rows.join(",") === "agent-row-disk-watch,agent-row-old-agent,agent-row-patch-pilot,agent-row-sandboxed,agent-row-triage",
          "the agents: on /run/agents, and those with gateway data only");
    check(!rows.includes("agent-row-gone-agent"), "a deleted agent's leftover directory (no socket, no gateway data) is not listed");
    check((await page.textContent("#agent-row-old-agent")).includes("stopped"),
          "an agent whose directory is there without a socket is stopped (systemd's RemoveOnStop)");
    const effect = async tool => page.$eval("#boundaries", (t, tool) =>
        [...t.querySelectorAll("tbody tr")].find(r => r.cells[0].textContent === tool).cells[3].textContent, tool);
    check(await effect("zypp__list_*") === "allowed" && await effect("zypp__install_patches") === "needs approval" &&
          await effect("systemd__restart_unit") === "needs approval", "supervised: read-only runs, changes need approval");
    check((await page.textContent("#boundaries")).includes("unit ~ ^nginx\\.service$"), "argument constraints are shown");
    if (shots) await page.screenshot({ path: path.join(shots, "agents.png"), fullPage: true });
    await page.click("button.mode[data-mode=bounded]");
    await page.waitForFunction(() => document.querySelector("button.mode[data-mode=bounded]").getAttribute("aria-checked") === "true");
    const mode = await spawned("agent-admin mode patch-pilot bounded");
    check(mode.length === 1 && mode[0][4] === "require" && mode[0][2] === "SUDO_USER=carol",
          "the mode is set with agent-admin through the root bridge, naming the person");
    await page.waitForFunction(() => document.querySelector("#boundaries").textContent.includes("allowed, no approval"));
    check(await effect("systemd__restart_unit") === "allowed, no approval", "bounded: autonomous changes run without approval");
    await page.click("#agent-detail button:text-is('Restart')");
    await page.waitForTimeout(300);
    const restarted = await spawned("systemctl restart -- agent@patch-pilot.service");
    check(restarted.length === 1 && restarted[0][4] === "require", "restart restarts the agent's service through the root bridge");
    await page.click("#agent-detail button:has-text('Logs')");
    const jumps = (await calls()).filter(c => c[0] === "jump");
    check(jumps.length === 1 && jumps[0][1] === "/system/logs#/?priority=info&service=agent%40patch-pilot.service",
          "logs opens Cockpit's journal for the agent's unit");
    await page.click("#agent-detail button:has-text('Pause')");
    await page.waitForFunction(() => document.querySelector("#boundaries").textContent.includes("denied (paused)"));
    check((await spawned("agent-admin pause patch-pilot")).length === 1, "pause runs agent-admin pause");
    check(await effect("zypp__list_*") === "denied (paused)", "paused: the gateway denies everything");
    await page.click("#agent-detail summary");
    // The editor outlives the tab's refreshes (every 5 s), open and with
    // what was typed, also when the focus is elsewhere.
    await page.fill("#permissions-yaml", '- {"server":"zypp","tool":"list_*","read_only":true}\n');
    await page.click("#agent-detail h2");
    await page.waitForTimeout(6000);
    check(await page.$eval(".permissions-edit", d => d.open) &&
          (await page.inputValue("#permissions-yaml")) === '- {"server":"zypp","tool":"list_*","read_only":true}\n',
          "the permissions editor stays open, with the edit, across a refresh");
    await page.click("#agent-detail button:has-text('Save permissions')");
    await page.waitForFunction(() => document.querySelectorAll("#boundaries tbody tr").length === 1);
    const perms = (await calls()).find(c => c[1] === "agent-admin permissions patch-pilot");
    check(perms && perms[4] === "require", "permissions are saved with agent-admin through the root bridge");

    // Template (§14a): patch-pilot has no template recorded; compared
    // with the one named, the differences show; taking the permissions
    // over records the template and leaves the configuration's diff.
    await page.click("#agent-template button:has-text('Compare with the template')");
    await page.waitForSelector("#agent-template .error-text");
    check((await page.textContent("#agent-template")).includes("no template recorded"), "an agent without a recorded template says so");
    await page.selectOption("#agent-template select", "service-doctor");
    await page.click("#agent-template button:has-text('Compare with the template')");
    await page.waitForSelector("#template-config-diff");
    check((await page.textContent("#template-config-diff")).includes("Only patch on Saturdays") &&
          (await page.textContent("#template-permissions-diff")).includes("install_patches") &&
          await page.$eval("#template-config-diff .diff-del", e => e.textContent.startsWith("-")),
          "the configuration's and the permissions' differences, − the agent's, + the template's");
    check((await spawned("agent-admin compare patch-pilot --template service-doctor")).every(c => c[4] === "require"),
          "compared through the root bridge");
    await page.waitForTimeout(6000);
    check(await page.isVisible("#template-config-diff"), "the comparison stays across a refresh");
    await page.click("#agent-template button:has-text(\"Use the template's permissions\")");
    await page.waitForFunction(() => window.__calls.some(c => c[1] === "agent-admin apply-template patch-pilot --template service-doctor --permissions"));
    await page.click("#agent-template button:has-text('Compare')");
    await page.waitForSelector("#template-permissions-same");
    check(await page.isVisible("#template-config-diff") && (await page.textContent("#agent-template select")).includes("recorded one (service-doctor)"),
          "after taking over the permissions only they are the same, and the template is recorded");

    // Credentials (§17): names only, through the root bridge; a missing
    // one shows in the list; a secret is stored for this agent and, by
    // choice, for others whose model uses the same name.
    check((await page.textContent("#agent-row-patch-pilot")).includes("credential missing") &&
          !(await page.textContent("#agent-row-disk-watch")).includes("credential missing"),
          "the list shows an agent whose model credential is not stored");
    check((await spawned("agent-admin credentials")).every(c => c[4] === "try"), "the credentials are listed through the root bridge");
    const creds = await page.textContent("#credentials");
    check(creds.includes("model-key") && creds.includes("missing: the agent does not start") && creds.includes("old-key") &&
          (await page.textContent("#credential-old-key")).includes("nothing"), "the agent's credentials: the model's missing, an unused one");
    check(!(await page.textContent("body")).includes("sk-old-value"), "no value is shown");
    if (shots) await (await page.$("#credentials")).screenshot({ path: path.join(shots, "credentials.png") });
    await page.click("#credential-model-key button:text-is('Set')");
    check(await page.$eval("#credentials input[name=credential]", e => e.value) === "model-key" &&
          await page.evaluate(() => document.activeElement.name === "secret"), "Set fills the name and goes to the secret");
    check((await page.textContent("#credentials .also")).includes("disk-watch") &&
          !(await page.textContent("#credentials .also")).includes("triage"), "offered for the other agents whose model uses model-key");
    await page.fill("#credentials input[name=secret]", "sk-new-value");
    await page.check("#credentials .also input[value=disk-watch]");
    await page.click("#credentials button:text-is('Store')");
    await page.waitForFunction(() => document.querySelector("#credentials .credentials-edit .actions").textContent.includes("Stored model-key"));
    const stored = await page.evaluate(() => window.__credentials);
    check(stored["patch-pilot.model-key"] === "sk-new-value" && stored["disk-watch.model-key"] === "sk-new-value" &&
          (await spawned("agent-admin set-credential patch-pilot model-key")).every(c => c[4] === "require"),
          "set-credential stores it for each agent through the root bridge, the secret on stdin");
    check((await spawned("systemctl try-restart -- agent@patch-pilot.service")).length === 1 &&
          (await spawned("systemctl try-restart -- agent@disk-watch.service")).length === 1, "the agents that run are restarted");
    check(await page.$eval("#credentials input[name=secret]", e => e.value) === "", "the page keeps no secret");
    await page.waitForFunction(() => !document.querySelector("#agent-row-patch-pilot").textContent.includes("credential missing"));
    check(true, "stored, it is no longer missing");
    await page.click("#credential-old-key button:has-text('Remove')");
    await page.click("#credentials button:text-is('Remove old-key')");
    await page.waitForFunction(() => !document.querySelector("#credential-old-key"));
    const removed = await spawned("agent-admin remove-credential patch-pilot old-key");
    check(removed.length === 1 && removed[0][4] === "require", "an unused credential is removed, without --force");
    await page.click("#credential-model-key button:has-text('Remove')");
    check((await page.textContent("#credentials .confirm")).includes("does not start without it"), "removing the model's says what follows");
    await page.click("#credentials button:text-is('Remove model-key')");
    await page.waitForFunction(() => document.querySelector("#agent-row-patch-pilot").textContent.includes("credential missing"));
    check((await spawned("agent-admin remove-credential patch-pilot model-key --force")).length === 1, "the model's is removed with --force");

    await page.click("#agent-row-triage button");
    await page.waitForSelector("#agent-detail button:has-text('Disable')");
    check(await page.$eval("#credential-gateway-token button:has-text('Remove')", b => b.hidden) &&
          (await page.textContent("#credential-gateway-token")).includes("held by OpenShell"),
          "an OpenShell agent's gateway token is OpenShell's: replaced, not removed");
    check((await page.textContent("#agent-detail")).includes("morning-check") &&
          (await page.textContent("#agent-detail")).includes("*-*-* 06:00"), "the schedules with their calendar");
    const evs = await page.textContent("#agent-events");
    check(evs.includes("web-down") && evs.includes("when nginx.service, php-fpm.service fails") && evs.includes("at most every 10 min per unit") &&
          evs.includes("playbook service-health") && evs.includes("The unit {unit} failed."), "the events with their units, interval and playbook");
    await page.click("#agent-detail button:has-text('Disable')");
    await page.waitForSelector("#agent-detail button:has-text('Enable')");
    const dis = await spawned("systemctl disable --now -- agent-schedule@triage_morning-check.timer");
    check(dis.length === 1 && dis[0][4] === "require", "a schedule is disabled with systemctl through the root bridge");

    await page.click("#agent-row-old-agent button");
    await page.waitForSelector("#agent-detail button:text-is('Start')");
    check(await page.$eval("#agent-detail button:text-is('Restart')", b => b.hidden), "a stopped agent offers Start, not Restart");
    await page.click("#agent-detail button:text-is('Start')");
    await page.waitForTimeout(300);
    check((await spawned("systemctl start -- agent@old-agent.socket")).length === 1, "a stopped agent is started by its socket");

    // A stopped OpenShell agent: its relay's socket, which the page finds
    // from systemd since the agent cannot say.
    await page.click("#agent-row-sandboxed button");
    await page.waitForSelector("#agent-detail button:text-is('Start')");
    await page.click("#agent-detail button:text-is('Start')");
    await page.waitForTimeout(300);
    check((await spawned("systemctl start -- agent-openshell@sandboxed.socket")).length === 1,
          "a stopped OpenShell agent is started by its relay's socket");

    // Stop stops an OpenShell agent's socket too, or the next request
    // would start it again.
    await page.click("#agent-row-triage button");
    await page.waitForSelector("#agent-detail button:text-is('Stop')");
    await page.click("#agent-detail button:text-is('Stop')");
    await page.waitForTimeout(300);
    check((await spawned("systemctl stop -- agent-openshell@triage.socket agent-openshell@triage.service")).length === 1,
          "Stop stops an OpenShell agent's socket and service");

    // Task categories (§6a): a promoted category runs without approval
    // only within its window; the others need one.
    await page.click("#agent-row-disk-watch button");
    await page.waitForSelector("#categories");
    const lastMinute = new Date().getUTCHours() === 23 && new Date().getUTCMinutes() === 59;
    if (!lastMinute) {
        check(await effect("snapper__delete_snapshots") === "allowed, no approval (in its window)",
              "a promoted category within its window runs without approval");
    }
    check(await effect("zypp__patch") === "needs approval (outside its window)", "a promoted category outside its window needs approval");
    check(await effect("firewalld__block") === "needs approval", "a category not promoted needs approval, on a bounded agent too");
    check((await page.textContent("#boundaries")).includes("changes · patch-errata"), "a permission shows its category");
    // The categories with their readiness (agent-admin readiness, through
    // the root bridge), and promote and demote.
    await page.waitForFunction(() => !document.querySelector("#category-patch-errata").cells[3].textContent.startsWith("…"));
    const catRow = await page.$eval("#category-patch-errata", r => [...r.cells].map(c => c.textContent));
    check(catRow[1] === "bounded (promoted)" && catRow[2].includes("02:00–04:00 Europe/Berlin") &&
          catRow[2].includes("at most 20 calls per tool per hour"), "the categories: mode, windows and rate");
    check(catRow[3].startsWith("not ready") && catRow[3].includes("override rate 16.7 % above 5.0 %") &&
          catRow[4].startsWith("16.7 % (2) of max 5.0 %") && catRow[6].startsWith("12 in 3.2 days"),
          "a category's readiness: not ready, what is unmet, its override rate and proposals");
    // The diagnostics history beside the readiness (§6b): evidence, not a
    // threshold.
    await page.waitForSelector("#diagnostics-evidence");
    const dev = await page.textContent("#diagnostics-evidence");
    check(dev.includes("12 reports, 19 hypotheses; 28 of 31 quotes verified by Custos") &&
          dev.includes("8 of 12 reports with feedback: 9 hypotheses confirmed, 1 rejected, 2 unsure (90.0 % confirmed)") &&
          dev.includes("plans: 6 useful, 1 not useful, 5 carried out") &&
          dev.includes("counts in every category's readiness above: at least 10 reports with feedback, and at least 70.0 %"),
          "the diagnostics evidence: reports, verified quotes, feedback, plans; counted on a host that started diagnostics-only");
    check((await page.textContent("#category-config-lifecycle")).includes("ready") &&
          !(await page.textContent("#category-config-lifecycle")).includes("not ready"), "a ready category");
    const sec = await page.$eval("#category-security-response", r => [...r.cells].map(c => c.textContent));
    check(sec[1] === "supervised" && sec[7].includes("Promote…"),
          "a category named only by a permission is listed, supervised, with Promote…");
    check((await spawned("agent-admin readiness disk-watch")).some(c => c[4] === "require"), "readiness is read through the root bridge");
    // The after-the-fact review of what config-lifecycle did without an approval.
    await page.waitForSelector("#review-e-0d90-c1");
    check((await page.textContent("#review-e-0d91-c1")).includes("failed") &&
          (await page.textContent("#category-reviews")).includes("config-lifecycle: 1 of 4 reviewed this week"),
          "the actions to review, with their outcome and the week's count");
    check((await page.textContent("#review-decision-d-77")).includes("no activity named") &&
          !(await page.$("#review-decision-d-77 button:text-is('Fine')")) &&
          !!(await page.$("#review-decision-d-77 button:text-is('Review on the Approvals tab')")),
          "an action the gateway recorded without an activity is reviewed on the gateway");
    await page.click("#review-e-0d90-c1 button:text-is('Should not have run')");
    await page.waitForFunction(() => document.querySelector("#error").textContent.includes("needs --reason"));
    check(true, "Should not have run needs a reason");
    await page.click("#review-e-0d90-c1 button:text-is('Fine')");
    await page.waitForFunction(() => !document.querySelector("#review-e-0d90-c1"));
    check((await spawned("agent-admin review -- disk-watch config-lifecycle e-0d90 c1 ok")).some(c => c[4] === "require"),
          "Fine records the verdict through the root bridge, its arguments after -- (the agent's ids are never options)");
    await page.fill("#category-reason", "a patch broke nginx");
    await page.click("#category-config-lifecycle button:text-is('Demote')");
    await page.waitForFunction(() => document.querySelector("#category-config-lifecycle").cells[1].textContent === "supervised");
    check((await spawned("agent-admin demote disk-watch config-lifecycle --reason a patch broke nginx")).length === 1,
          "Demote demotes through agent-admin, with the reason");
    await page.click("#category-security-response button:text-is('Promote…')");
    // The envelope is a form (#163): a window on Saturday, 02:00–04:00, in
    // the host's time zone (timedatectl), and no YAML to write.
    await page.waitForFunction(() => document.querySelector("#envelope-windows .tz") &&
        document.querySelector("#envelope-windows .tz").value === "Europe/Berlin");
    const win = () => page.$$eval("#envelope-windows .envelope-window", rows => rows.map(r => ({
        days: [...r.querySelectorAll(".day input")].filter(c => c.checked).map(c => c.value),
        from: r.querySelector(".from").value, to: r.querySelector(".to").value, tz: r.querySelector(".tz").value })));
    check(await page.$eval("#promote-form", d => d.open) && (await page.inputValue("#category-select")) === "security-response" &&
          JSON.stringify(await win()) === JSON.stringify([{ days: ["sat"], from: "02:00", to: "04:00", tz: "Europe/Berlin" }]) &&
          await page.isHidden("#category-envelope"),
          "Promote… opens the form for that category: a window as a form, in the host's time zone, no YAML to write");
    check((await page.textContent("#promote-readiness")).includes("not ready") &&
          (await page.textContent("#promote-readiness")).includes("observed 0.0 days of 14"),
          "the form says why the category is not ready, from its readiness");
    // Shortcuts and time inputs instead of day names and HH:MM strings.
    await page.click("#envelope-windows .envelope-window button:text-is('weekdays')");
    await page.fill("#envelope-windows .from", "01:00");
    // The form and what is being written in it outlive the tab's
    // refreshes (every 5 s): before, a refresh closed the form and lost it.
    await page.fill("#category-reason", "kept across a refresh");
    await page.waitForTimeout(6000);
    check(await page.$eval("#promote-form", d => d.open) &&
          JSON.stringify(await win()) === JSON.stringify([{ days: ["mon", "tue", "wed", "thu", "fri"], from: "01:00", to: "04:00", tz: "Europe/Berlin" }]) &&
          (await page.inputValue("#category-reason")) === "kept across a refresh" &&
          (await page.inputValue("#category-select")) === "security-response",
          "the promote form stays open, with the envelope and the reason being written, across a refresh");
    // Rate and rollback: a number, a choice and checkboxes.
    await page.check("#envelope-rate");
    await page.fill("#envelope-rate-calls", "5");
    await page.check("#envelope-rollback-tool_error");
    await page.check("#envelope-rollback-health_check_failed");
    check(!(await page.isHidden("#envelope-health-check")), "a health check asks for its command");
    // So does the keyboard focus: what is typed after a refresh still
    // goes into the field, where the caret was.
    await page.focus("#envelope-health-check");
    await page.waitForTimeout(6000);
    await page.keyboard.type("systemctl is-active nginx");
    check((await page.evaluate(() => document.activeElement && document.activeElement.id)) === "envelope-health-check" &&
          (await page.inputValue("#envelope-health-check")) === "systemctl is-active nginx",
          "the field being typed in keeps the focus across a refresh");
    check((await page.textContent("#envelope-summary")).includes("weekdays 01:00–04:00 Europe/Berlin; at most 5 calls per tool per hour; " +
          "demoted at once when a tool call of the category fails, or a health check fails"), "the envelope is said in words");
    // What the form can tell is wrong is said before anything is sent.
    const promotes = async () => (await calls()).filter(c => c[0] === "spawn" && c[1].startsWith("agent-admin promote disk-watch security-response")).length;
    const before = await promotes();
    await page.fill("#envelope-windows .from", "05:00");
    await page.fill("#envelope-rate-calls", "0");
    await page.click("#promote-form button:text-is('Promote')");
    await page.waitForTimeout(300);
    const errs = await page.textContent("#envelope-errors");
    check(errs.includes("from must be before to") && errs.includes("a whole number of calls") && (await promotes()) === before,
          "a window that ends before it starts, or a rate of 0, is refused in the form, nothing is sent");
    await page.fill("#envelope-windows .from", "01:00");
    await page.fill("#envelope-rate-calls", "5");
    await page.click("#envelope-windows .envelope-window button:text-is('Remove')");
    check((await page.textContent("#envelope-always")).includes("never acts without asking"), "without a window, the form says the category never acts without asking");
    await page.click("#envelope-add-window");
    await page.click("#envelope-windows .envelope-window button:text-is('weekdays')");
    await page.fill("#envelope-windows .from", "01:00");
    // The YAML switch: the same envelope as text, and back.
    await page.click("#envelope-yaml-toggle");
    const asYAML = JSON.parse(await page.inputValue("#category-envelope"));
    check(asYAML.windows[0].from === "01:00" && asYAML.rate.calls === 5 && asYAML.rollback.health_check === "systemctl is-active nginx",
          "Edit as YAML shows the form's envelope as text");
    await page.click("#envelope-yaml-toggle");
    check(!(await page.isHidden("#envelope-form")) && JSON.stringify((await win())[0].days) === JSON.stringify(["mon", "tue", "wed", "thu", "fri"]),
          "and back to the form, unchanged");
    await page.fill("#category-reason", "");
    await page.click("#promote-form button:text-is('Promote')");
    await page.waitForFunction(() => document.querySelector("#error").textContent.includes("is not ready"));
    check((await page.textContent("#error")).includes("security-response is not ready (observed 0.0 days of 14"),
          "a category that is not ready is refused, saying why");
    await page.check("#category-despite");
    await page.fill("#category-reason", "a year by hand, the journal keeps a week");
    await page.click("#promote-form button:text-is('Promote')");
    await page.waitForFunction(() => document.querySelector("#category-security-response").cells[1].textContent === "bounded (promoted)");
    const prom = (await calls()).filter(c => c[0] === "spawn" && c[1].startsWith("agent-admin promote disk-watch security-response"));
    check(prom.length === before + 2 && prom[prom.length - 1][1] === "agent-admin promote disk-watch security-response --envelope - --despite-readiness --reason a year by hand, the journal keeps a week" &&
          prom[prom.length - 1][4] === "require", "promote despite its readiness, with the reason, through the root bridge");
    check(JSON.stringify(JSON.parse(await page.evaluate(() => window.__promoted))) === JSON.stringify({
        windows: [{ days: ["mon", "tue", "wed", "thu", "fri"], from: "01:00", to: "04:00", tz: "Europe/Berlin" }],
        rate: { calls: 5, per: "1h" }, rollback: { on: ["tool_error", "health_check_failed"], health_check: "systemctl is-active nginx" } }),
          "agent-admin promote gets the envelope the form built");
    if (shots) await page.screenshot({ path: path.join(shots, "promote-form.png"), fullPage: true });
    // Change envelope… fills the form from the category's envelope.
    await page.click("#category-security-response button:text-is('Change envelope…')");
    check(JSON.stringify((await win())[0]) === JSON.stringify({ days: ["mon", "tue", "wed", "thu", "fri"], from: "01:00", to: "04:00", tz: "Europe/Berlin" }) &&
          await page.isChecked("#envelope-rate") && (await page.inputValue("#envelope-rate-calls")) === "5" &&
          await page.isChecked("#envelope-rollback-tool_error") && (await page.inputValue("#envelope-health-check")) === "systemctl is-active nginx",
          "Change envelope… fills the form from the category's envelope");
    await page.evaluate(() => { document.querySelector("#promote-form").open = false });

    // Policy tab: the posture and the what-if, on fresh data.
    await page.goto(url + "?policy#/policy");
    await page.waitForSelector("#posture-patch-pilot");
    const pp = await page.$eval("#posture-patch-pilot", r => [...r.cells].map(c => c.textContent));
    check(pp[1] === "supervised" && pp[2] === "1" && pp[3] === "2" && pp[4] === "–",
          "posture: patch-pilot has 1 read-only and 2 approval-needing permissions");
    check(pp[5].includes("role:admin") && pp[5].includes("group:agent-clients"), "posture: the approvers from the gateway's rules");
    // whatIf: the result for the agent and tool, once it came (the
    // gateway's OPA is asked first; without it the page works it out).
    const whatIf = async (agent, tool, args) => {
        await page.selectOption("#whatif select", agent);
        await page.fill("#whatif-args", args || "");
        await page.fill("#whatif-tool", tool);
        await page.waitForFunction(t => document.querySelector("#whatif-result").dataset.for === t, agent + " " + tool + " " + (args || ""));
        return page.textContent("#whatif-result");
    };
    let wi = await whatIf("patch-pilot", "zypp__list_updates");
    check(wi.startsWith("allowed") && wi.includes("worked out in the page"), "what-if without the gateway's policy: a read-only tool is allowed, worked out in the page");
    check((await whatIf("patch-pilot", "zypp__install_patches")).startsWith("needs approval"), "what-if: a change needs approval");
    check((await whatIf("patch-pilot", "fs__write_file")).includes("no permission lists it"), "what-if: an unlisted tool is denied");
    check((await whatIf("triage", "zypp__install_patches")).startsWith("denied (advisory mode)"), "what-if: advisory denies a listed change");
    check((await whatIf("triage", "zypp__install_patches", "{oops")).includes("not JSON"), "what-if: arguments that are not JSON");
    check(!pp[5].includes("self"), "posture: self is not an agent's approver");
    // With the gateway's OPA (through the root bridge): its decision and reason.
    await page.goto(url + "?opa#/policy");
    await page.waitForSelector("#posture-patch-pilot");
    wi = await whatIf("patch-pilot", "fs__write_file");
    check(wi.startsWith("denied") && wi.includes("“no matching permission”") && wi.includes("the gateway's policy decided this"),
          "what-if with the gateway's policy: its decision and reason");
    check((await whatIf("triage", "zypp__install_patches")).includes("“the agent is advisory: it only reads (agent-admin mode)”"),
          "the agents module's reason for an advisory agent");
    wi = await whatIf("patch-pilot", "systemd__restart_unit", '{"unit": "sshd.service"}');
    check(wi.includes("the arguments are outside"), "arguments outside a permission's limits: the gateway's reason");
    wi = await whatIf("patch-pilot", "systemd__restart_unit", '{"unit": "nginx.service"}');
    check(wi.startsWith("allowed") && wi.includes("review it after it ran"), "an autonomous call: allowed, reviewed afterwards");
    const ask = (await calls()).filter(c => c[1] === "/run/mcp-gateway/opa.sock");
    check(ask.length > 0 && ask.every(c => c[4] === "try") && JSON.parse(ask[ask.length - 1][3]).input.principal.sub === "agent-patch-pilot",
          "OPA is asked through the root bridge, with the agent's principal");
    if (shots) await page.screenshot({ path: path.join(shots, "policy.png"), fullPage: true });

    // The emergency stop: confirmed, through the root bridge, naming the
    // person; the banner, then Release.
    await page.goto(url + "?stop#/activity");
    await page.waitForSelector("#activities .activity");
    check(!(await page.isVisible("#stop-confirm")) && !(await page.isVisible("#stopped")), "no stop and no confirmation at first");
    await page.click("header #stop-all");
    check(await page.isVisible("#stop-confirm"), "Stop all agents asks first");
    check((await spawned("agent-admin stop-all")).length === 0, "nothing is stopped before the confirmation");
    await page.click("#stop-cancel");
    check(!(await page.isVisible("#stop-confirm")), "Cancel closes the confirmation");
    await page.click("header #stop-all");
    await page.click("#stop-go");
    await page.waitForSelector("#stopped:not([hidden])");
    const stop = await spawned("agent-admin stop-all");
    check(stop.length === 1 && stop[0][4] === "require" && stop[0][2] === "SUDO_USER=carol",
          "stop-all runs through the root bridge, naming the person");
    check((await page.textContent("#stopped")).includes("All agents stopped by carol"), "the banner says who stopped them");
    check(await page.$eval("#stop-all", b => b.disabled), "Stop all agents is off while stopped");
    if (shots) await page.screenshot({ path: path.join(shots, "stopped.png") });
    await page.click("#stopped button:has-text('Release…')");
    check((await page.textContent("#stopped")).includes("Paused agents stay paused"), "Release says what it does first");
    check((await spawned("agent-admin release-all")).length === 0, "nothing is released before the confirmation");
    await page.click("#stopped button:has-text('Release all agents')");
    await page.waitForFunction(() => document.querySelector("#error").textContent.includes("Releasing all agents failed: the gateway's policy did not load"));
    check(await page.isVisible("#stopped") && (await page.textContent("#stop-note")) === "",
          "a refused release says why, and the agents stay stopped");
    await page.waitForTimeout(5500); // a refresh keeps it
    check((await page.textContent("#error")).includes("Releasing all agents failed"), "a refresh does not clear an action's error");
    await page.click("#error button:has-text('Dismiss')");
    check(!(await page.isVisible("#error")), "Dismiss clears it");
    await page.click("#stopped button:has-text('Release…')");
    await page.click("#stopped button:has-text('Release all agents')");
    await page.waitForSelector("#stopped", { state: "hidden" });
    const rel = await spawned("agent-admin release-all");
    check(rel.length === 2 && rel[0][4] === "require" && rel[0][2] === "SUDO_USER=carol", "release-all names the person too");
    check(!(await page.$eval("#stop-all", b => b.disabled)), "Stop all agents is back");

    // The page keeps its place while the agent view refreshes (every 5 s)
    // with commands that answer slowly, as on a host: scrolled down to the
    // chat, it stays there.
    // Also narrower: where the page's layout differs, a layout read during
    // the refresh moved the scroll position (fixed in tabs.agents.refresh).
    for (const width of [1350, 1400]) {
        await page.setViewportSize({ width, height: 960 });
        await page.goto(url + "?slow&chat#/agents/patch-pilot");
        await page.reload(); // anew, also when only the hash differs
        await page.waitForSelector("#chat-patch-pilot .chat-input");
        await page.waitForTimeout(3000); // the first loads are in
        await page.evaluate(() => { document.activeElement && document.activeElement.blur(); window.scrollTo(0, document.documentElement.scrollHeight) });
        const y0 = await page.evaluate(() => window.scrollY);
        await page.waitForTimeout(6500); // one refresh and its slow loads
        const y1 = await page.evaluate(() => window.scrollY);
        check(y0 > 200 && Math.abs(y1 - y0) < 40, "the agent view keeps its scroll position across a refresh, " + width + " px wide (" + y0 + " → " + y1 + ")");
    }
    // So does the chat's own message area, longer than its box and
    // scrolled to its end, while the chat is idle.
    await page.evaluate(() => {
        const log = document.querySelector("#chat-patch-pilot .chat-log");
        for (let i = 0; i < 60; i++) {
            const m = document.createElement("div");
            m.className = "msg msg-agent";
            m.textContent = "line " + i;
            log.append(m);
        }
        log.scrollTop = log.scrollHeight;
        document.activeElement && document.activeElement.blur();
    });
    const l0 = await page.$eval("#chat-patch-pilot .chat-log", l => [l.scrollTop, l.scrollHeight - l.clientHeight]);
    await page.waitForTimeout(6500);
    const l1 = await page.$eval("#chat-patch-pilot .chat-log", l => l.scrollTop);
    check(l0[0] > 100 && Math.abs(l1 - l0[0]) < 5, "the chat's messages keep their scroll position across a refresh (" + l0[0] + " → " + l1 + ")");
    // The agent view is drawn again only when what it shows changed, and
    // not while something in it is open: a refresh that rebuilt it every
    // 5 s, with the readiness read again (slowly) each time, moved what
    // was below the categories and took editors from under the person.
    await page.setViewportSize({ width: 1400, height: 960 });
    await page.goto(url + "?agents&slow#/agents/disk-watch");
    await page.reload(); // anew, also when only the hash differs
    await page.waitForFunction(() => document.querySelector("#category-patch-errata") &&
        !document.querySelector("#category-patch-errata").cells[3].textContent.startsWith("…"));
    await page.evaluate(() => {
        window.__bounds = document.querySelector("#boundaries").closest("section");
        document.querySelector("#credentials").scrollIntoView();
        window.__tops = [];
        const t = setInterval(() => window.__tops.push(Math.round(document.querySelector("#credentials").getBoundingClientRect().top)), 100);
        setTimeout(() => clearInterval(t), 6400);
    });
    await page.waitForTimeout(6500); // one refresh and its slow loads
    const view = await page.evaluate(() => [window.__bounds.isConnected, Math.min(...window.__tops), Math.max(...window.__tops)]);
    check(view[0], "a refresh that changed nothing leaves the agent view as it is");
    check(view[2] - view[1] < 2, "what is below the categories does not move during a refresh (" + view[1] + "–" + view[2] + " px)");
    // Drawn again (as after an action): the readiness is there at once,
    // the last result, not "…" while it is read anew.
    check(await page.evaluate(async () => {
        await renderAgentDetail();
        return !document.querySelector("#category-patch-errata").cells[3].textContent.startsWith("…");
    }), "a redraw shows the last readiness at once");
    // An editor opened and left (not focused) stays open across a refresh,
    // and so does the page's place.
    await page.click("#agent-detail details.permissions-edit summary");
    await page.evaluate(() => {
        window.__editor = document.querySelector("details.permissions-edit");
        document.activeElement && document.activeElement.blur();
        window.scrollTo(0, 600);
    });
    const ey0 = await page.evaluate(() => window.scrollY);
    await page.waitForTimeout(6500);
    const ed = await page.evaluate(() => [window.__editor.isConnected && window.__editor.open, window.scrollY]);
    check(ed[0] && ed[1] === ey0, "an open permissions editor stays open across a refresh, the page where it was (" + ey0 + " → " + ed[1] + ")");

    // Chat: the person's own thread over AG-UI, as the person.
    await page.goto(url + "?chat#/agents/patch-pilot");
    await page.waitForSelector("#chat-patch-pilot .chat-input");
    await page.fill("#chat-patch-pilot .chat-input", "Patch the host.");
    await page.click("#chat-patch-pilot button:has-text('Send')");
    await page.waitForSelector("#chat-patch-pilot .msg-approval");
    const chat = await page.textContent("#chat-patch-pilot .chat-log");
    check(chat.includes("Patch the host.") && chat.includes("You asked: Patch the host.. Installing 1 patch."),
          "the agent's streamed text, from events split across chunks");
    check(chat.includes("zypp__install_patches") && chat.includes("Waiting for approval") && chat.includes("a-42"),
          "a tool call and its pending approval in the chat");
    const agui = (await calls()).find(c => c[0] === "POST" && c[2] === "/agui");
    const input = agui && JSON.parse(agui[3]);
    check(agui && agui[1] === "/run/agents/patch-pilot/api.sock" && agui[4] === "", "chat goes to the agent's socket as the person");
    check(input && input.messages.length === 1 && input.messages[0].role === "user" && input.threadId.startsWith("t-carol-"),
          "only the new message is sent, on the person's thread");
    await page.waitForTimeout(5500); // the tab's refresh must keep the conversation
    check((await page.textContent("#chat-patch-pilot .chat-log")).includes("Installing 1 patch."), "the conversation survives a refresh");
    await page.fill("#chat-patch-pilot .chat-input", "And then?");
    await page.click("#chat-patch-pilot button:has-text('Send')");
    await page.waitForFunction(() => document.querySelectorAll("#chat-patch-pilot .msg-approval").length === 2);
    const aguis = (await calls()).filter(c => c[2] === "/agui").map(c => JSON.parse(c[3]));
    check(aguis.length === 2 && aguis[0].threadId === aguis[1].threadId && aguis[0].runId !== aguis[1].runId,
          "the next message continues the thread in a new run");
    // A thread whose previous run still works refuses the next one (409):
    // the chat says why and takes messages again.
    await page.fill("#chat-patch-pilot .chat-input", "busy");
    await page.click("#chat-patch-pilot button:has-text('Send')");
    await page.waitForSelector("#chat-patch-pilot .msg-error");
    check((await page.textContent("#chat-patch-pilot .msg-error")).includes("still working on your previous message"),
          "a busy thread is explained in the chat");
    check(!(await page.$eval("#chat-patch-pilot button:has-text('Send')", b => b.disabled)), "the chat takes messages again");
    await page.click("#chat-patch-pilot .msg-approval button:has-text('Review in Approvals')");
    await page.waitForSelector("#approval-a-42");
    check(await page.$eval("#approval-a-42", e => e.classList.contains("highlight")), "Review in Approvals opens the approval");
    if (shots) {
        await page.goto(url + "?chatshot#/agents/patch-pilot");
        await page.waitForSelector("#chat-patch-pilot .chat-input");
        await page.fill("#chat-patch-pilot .chat-input", "Patch the host.");
        await page.click("#chat-patch-pilot button:has-text('Send')");
        await page.waitForSelector("#chat-patch-pilot .msg-approval");
        await page.$eval("#chat-patch-pilot", e => e.scrollIntoView());
        await page.screenshot({ path: path.join(shots, "chat.png") });
    }
    // The chat in a popup from the list (#/agents/<name>/chat): the list
    // stays, the conversation is the agent's own, its details a click
    // away, and Esc closes it.
    await page.goto(url + "?chat#/agents");
    await page.reload(); // the same page with another hash: load it anew
    await page.waitForSelector("#agent-row-patch-pilot button:has-text('Chat')");
    check(!(await page.$("#agent-row-triage button:has-text('Chat')")), "an agent without AG-UI has no Chat button");
    await page.click("#agent-row-patch-pilot button:has-text('Chat')");
    await page.waitForSelector("#chat-popup:not([hidden]) .chat-input");
    check((await page.evaluate(() => location.hash)) === "#/agents/patch-pilot/chat", "the Chat button opens #/agents/<name>/chat");
    check(await page.isVisible("#agents-list") && !(await page.isVisible("#agent-detail")), "the popup is over the list, without the agent's details");
    check(await page.evaluate(() => document.activeElement && document.activeElement.classList.contains("chat-input")), "the message field has the focus");
    await page.fill("#chat-popup .chat-input", "Patch the host.");
    await page.press("#chat-popup .chat-input", "Enter");
    await page.waitForSelector("#chat-popup .msg-approval");
    await page.waitForTimeout(5500); // a refresh keeps the conversation in the popup
    check((await page.textContent("#chat-popup .chat-log")).includes("Installing 1 patch."), "the conversation survives a refresh in the popup");
    // Typing goes on across the tab's refreshes: the message field keeps the
    // focus, what is typed and the caret.
    await page.focus("#chat-popup .chat-input");
    await page.keyboard.type("And then reboot");
    await page.waitForTimeout(5500);
    await page.keyboard.type(" if needed");
    check(await page.evaluate(() => document.activeElement && document.activeElement.classList.contains("chat-input")) &&
          (await page.inputValue("#chat-popup .chat-input")) === "And then reboot if needed",
          "a refresh leaves the message field focused, with what is typed in it");
    await page.fill("#chat-popup .chat-input", "");
    if (shots) await page.screenshot({ path: path.join(shots, "chat-popup.png") });
    await page.click("#chat-popup button:has-text('Details')");
    await page.waitForSelector("#agent-detail #chat-patch-pilot");
    check(await page.isHidden("#chat-popup") && (await page.textContent("#chat-patch-pilot .chat-log")).includes("Installing 1 patch."),
          "Details shows the agent, with the same conversation");
    await page.click("#agent-detail button:has-text('Chat')");
    await page.waitForSelector("#chat-popup:not([hidden])");
    await page.keyboard.press("Escape");
    await page.waitForFunction(() => location.hash === "#/agents");
    check(await page.isHidden("#chat-popup"), "Esc closes the popup, back to the list");
    // The agent view's contents: a link to each section by its heading,
    // kept at the top while the view scrolls; a link scrolls its section
    // into view, below the bar.
    await page.goto(url + "?chat#/agents/patch-pilot");
    await page.reload(); // the same page with another hash: load it anew
    await page.waitForSelector("#agent-detail .agent-toc button");
    const toc = await page.$$eval("#agent-detail .agent-toc button", bs => bs.map(b => b.textContent));
    check(["Autonomy mode", "Tool boundaries", "Schedules", "Credentials", "Chat"].every(t => toc.includes(t)) && toc[0] === "Autonomy mode",
          "the agent view lists its sections (" + toc.join(", ") + ")");
    await page.click("#agent-detail .agent-toc button:has-text('Credentials')");
    await page.waitForTimeout(1000); // the smooth scroll
    const pos = await page.evaluate(() => [document.querySelector("#credentials").getBoundingClientRect().top,
                                           document.querySelector("#agent-detail .agent-toc").getBoundingClientRect()]);
    check(pos[0] > pos[1].bottom - 1 && pos[0] < pos[1].bottom + 80 && Math.abs(pos[1].top) < 2,
          "a link scrolls its section to just below the bar, which stays at the top (" + Math.round(pos[0]) + ", bar " +
          Math.round(pos[1].top) + "–" + Math.round(pos[1].bottom) + ")");
    await page.goto(url + "?nochat#/agents/triage");
    await page.waitForSelector("#agent-detail h2");
    check((await page.textContent("#agent-detail")).includes("does not offer chat"), "an agent without AG-UI says so");

    // An agent that never answers (its socket held while its service fails
    // to start) is listed as such; the others are listed as usual.
    await page.goto(url + "?hang#/agents");
    await page.waitForSelector("#agent-row-hung", { timeout: 20000 });
    check((await page.textContent("#agent-row-hung")).includes("not answering") &&
          (await page.textContent("#agent-row-hung")).includes("see its Logs"), "an agent that does not answer says so");
    check(await page.isVisible("#agent-row-patch-pilot") && await page.isVisible("#agent-row-triage"), "the other agents are listed");
    check((await calls()).some(c => c[0] === "close" && c[1] === "hung"), "the unanswered request is closed");
    check((await page.textContent("#agent-row-hung")).includes("asked again at"), "it says when it is asked again");
    // It is not asked on every refresh, which would hold up each one (and
    // the page) for the 8 s of the timeout; the others are refreshed as usual.
    const gets = async n => (await calls()).filter(c => c[0] === "GET" && c[1] === "/run/agents/" + n + "/api.sock").length;
    const hungGets = await gets("hung"), triageGets = await gets("triage");
    await page.waitForTimeout(12000);
    check(await gets("hung") === hungGets, "an agent that does not answer is not asked on every refresh");
    check(await gets("triage") >= triageGets + 2, "the page keeps refreshing the other agents meanwhile");
    // Restart asks it again at once.
    await page.evaluate(() => cockpit.location.go(["agents", "hung"]));
    await page.waitForSelector("#agent-detail button:text-is('Restart')");
    await page.click("#agent-detail button:text-is('Restart')");
    await page.waitForFunction(n => window.__calls.filter(c => c[0] === "GET" && c[1] === "/run/agents/hung/api.sock").length > n, hungGets, { timeout: 15000 });
    check(true, "Restart asks the agent again at once");

    // Creating and deleting agents.
    await page.goto(url + "?create#/agents");
    await page.waitForSelector("#agents tbody tr");
    await page.click("#create-open");
    await page.waitForFunction(() => document.querySelector("#create-agent textarea").value.includes("version: 1"));
    check((await spawned("agent-admin draft new-agent")).length === 1, "a blank configuration is agent-admin draft's");
    await page.fill("#create-name", "web-watch");
    check((await page.inputValue("#create-agent textarea")).includes("\nname: web-watch\n"), "the name goes into the configuration");
    await page.fill("#create-agent textarea", (await page.inputValue("#create-agent textarea")).replace(/^model:/m, "modle:"));
    await page.click("#create-agent button[name=check]");
    await page.waitForFunction(() => document.querySelector("#create-note").textContent.includes("model: missing"));
    const chk = await spawned("agent-admin check -");
    check(chk.length === 1 && chk[0][4] === "", "check runs agent-admin check - as the person");
    await page.fill("#create-agent textarea", (await page.inputValue("#create-agent textarea")).replace(/^modle:/m, "model:"));
    await page.click("#create-agent button[name=check]");
    await page.waitForFunction(() => document.querySelector("#create-note").textContent.includes("valid"));
    if (shots) await page.screenshot({ path: path.join(shots, "create.png"), fullPage: true });
    // An OpenShell agent by host.openshell.internal (#131): valid, with
    // agent-admin's note on the certificate.
    const plain = await page.inputValue("#create-agent textarea");
    await page.fill("#create-agent textarea", plain + "  url: https://host.openshell.internal:8443/mcp\nsandbox: {kind: openshell}\n");
    await page.click("#create-agent button[name=check]");
    await page.waitForFunction(() => document.querySelector("#create-note").textContent.includes("Note:"));
    check(/^The configuration is valid\. Note: gateway\.url .*official certificate/.test(await page.textContent("#create-note")),
          "check shows agent-admin's notes: an OpenShell agent's gateway name and its certificate");
    await page.fill("#create-agent textarea", plain);
    // A tool whose server gateway.servers lacks (#116): the message names the
    // fix, and a button adds the server and checks again.
    await page.fill("#create-agent textarea", (await page.inputValue("#create-agent textarea"))
        .replace(/^  servers: \[zypp\]$/m, "  servers: [zypp]\n  tools: [zypp__check_updates, agents__delegate]"));
    await page.click("#create-agent button[name=check]");
    await page.waitForSelector("#create-note .server-fix");
    check((await page.textContent("#create-note")).includes('its server "agents" is not in gateway.servers: add agents to gateway.servers') &&
          (await page.textContent("#create-note .server-fix")) === "Add agents to gateway.servers",
          "a tool whose server is missing: the message says the fix, and Cockpit offers it");
    await page.click("#create-note .server-fix");
    await page.waitForFunction(() => document.querySelector("#create-note").textContent.includes("valid"));
    check((await page.inputValue("#create-agent textarea")).includes("  servers: [zypp, agents]\n"),
          "the button adds the server to gateway.servers, and the check passes");
    await page.fill("#create-name", "Bad Name");
    await page.click("#create-agent button[name=create]");
    check((await page.textContent("#create-note")).includes("lower-case"), "an invalid name is refused before agent-admin");
    check((await spawned("agent-admin create Bad Name --from -")).length === 0, "nothing is created with an invalid name");
    await page.fill("#create-name", "web-watch");
    await page.click("#create-agent button[name=create]");
    await page.waitForSelector("#agent-row-web-watch");
    const created = await spawned("agent-admin create web-watch --from -");
    check(created.length === 1 && created[0][4] === "require" && created[0][2] === "SUDO_USER=carol",
          "create runs agent-admin create --from - through the root bridge, naming the person");
    await page.waitForSelector("#agent-detail h2:has-text('web-watch')");
    check(await page.isVisible("#agent-created") && (await page.textContent("#agent-created")).includes("no permissions"),
          "the new agent is shown, supervised and without permissions");
    check((await page.textContent("#agent-detail")).includes("No permissions: the agent can do nothing."), "its tool boundaries are empty");

    await page.click("#agent-detail button:has-text('Delete…')");
    check(await page.$eval("#agent-detail .confirm-delete button.danger", b => b.disabled), "Delete waits for the name to be typed");
    await page.fill("#agent-detail .confirm-delete input:not([type=checkbox])", "web-watc");
    await page.waitForTimeout(5500); // a refresh keeps the confirmation
    check(await page.isVisible("#agent-detail .confirm-delete") &&
          await page.$eval("#agent-detail .confirm-delete button.danger", b => b.disabled), "a refresh keeps the confirmation, still locked");
    await page.fill("#agent-detail .confirm-delete input:not([type=checkbox])", "web-watch");
    await page.check("#agent-detail .confirm-delete input[type=checkbox]");
    if (shots) await page.screenshot({ path: path.join(shots, "delete.png") });
    await page.click("#agent-detail .confirm-delete button.danger");
    await page.waitForFunction(() => !document.querySelector("#agent-row-web-watch"));
    const deleted = await spawned("agent-admin delete web-watch --keep-state");
    check(deleted.length === 1 && deleted[0][4] === "require", "delete runs agent-admin delete --keep-state through the root bridge");
    check(cockpit_path(await page.url()) === "agents", "after deleting, the list is shown");

    // Creating an agent from a shipped template (§14a).
    await page.goto(url + "?template#/agents");
    await page.waitForSelector("#agents tbody tr");
    await page.click("#create-open");
    await page.waitForSelector("#create-from-row:not([hidden])");
    const tl = await spawned("agent-admin templates");
    check(tl.length === 1 && tl[0][4] === "", "the templates are listed as the person (agent-admin templates)");
    const opts = await page.$$eval("#create-from option", os => os.map(o => [o.value, o.disabled, o.textContent]));
    check(opts[0][0] === "" && opts[1][0] === "service-doctor" && !opts[1][1], "a blank configuration first, then this system's templates");
    check(opts.some(o => o[0] === "patch-pilot-transactional" && o[1] && o[2].includes("for transactional")),
          "a template for transactional systems is offered disabled on a classic one");
    check(opts.some(o => o[0] === "cleaner" && o[1] && o[2].includes("cannot be used")), "a broken template says why");
    check(!opts.some(o => o[0] === "chain-fixer"), "a chain's template is not offered for a single agent");
    await page.selectOption("#create-from", "service-doctor");
    await page.waitForFunction(() => document.querySelector("#create-agent textarea").value.includes("# Agent template service-doctor"));
    check(await page.inputValue("#create-name") === "service-doctor", "the template's name is the agent's until changed");
    const desc = await page.textContent("#create-template");
    check(desc.includes("flapping") && desc.includes("config-lifecycle") && desc.includes("systemd-mcp") &&
          desc.includes("/usr/share/custos/templates/service-doctor/envelopes/"), "the template's description, categories and needs are shown");
    const tread = await spawned("agent-admin draft service-doctor --template service-doctor");
    check(tread.length === 1 && tread[0][4] === "", "the template's configuration is agent-admin draft's, as the person");
    // Where it runs (#226): the template allows OpenShell, so both
    // drivers are offered; choosing one drafts the configuration for it.
    check(await page.isVisible("#create-backend-row") &&
          !(await page.$eval("#create-backend option[value=openshell-systemd]", o => o.disabled)),
          "a template that allows OpenShell offers its sandboxes");
    // The template's name (service-doctor, 14 characters) fits an
    // OpenShell sandbox, named after the agent where agent-NAME would not.
    await page.selectOption("#create-backend", "openshell-systemd");
    await page.waitForFunction(() => document.querySelector("#create-agent textarea").value.includes("openshell_driver: systemd"));
    check(!(await page.textContent("#create-note")).includes("could not be drafted"), "a name of 14 characters drafts for OpenShell");
    check((await spawned("agent-admin draft service-doctor --template service-doctor --sandbox openshell --openshell-driver systemd")).length === 1,
          "the draft for OpenShell is agent-admin draft --sandbox openshell --openshell-driver systemd's");
    // A name of more than 19 characters is too long for an OpenShell
    // sandbox: drafted for it, the draft fails, the form says so, and
    // Create does not take the configuration still there. A shorter name
    // drafts it again.
    await page.selectOption("#create-backend", "systemd");
    await page.waitForFunction(() => !document.querySelector("#create-agent textarea").value.includes("openshell_driver"));
    await page.fill("#create-name", "service-doctor-host-a");
    await page.selectOption("#create-backend", "openshell-systemd");
    await page.waitForFunction(() => document.querySelector("#create-note").textContent.includes("could not be drafted"));
    check((await page.textContent("#create-note")).includes("at most 19") &&
          (await page.textContent("#create-note")).includes("Change the name or where it runs"),
          "a name too long for an OpenShell sandbox: the draft fails, and the form says why and what to do");
    const createsBefore = (await calls()).filter(c => c[0] === "spawn" && String(c[1]).startsWith("agent-admin create")).length;
    await page.click("#create-agent button[name=create]");
    await page.waitForTimeout(300);
    check((await calls()).filter(c => c[0] === "spawn" && String(c[1]).startsWith("agent-admin create")).length === createsBefore &&
          (await page.textContent("#create-note")).includes("not drafted for what is chosen"),
          "Create does not take a configuration that was not drafted for what is chosen");
    await page.fill("#create-name", "svc-doc");
    await page.waitForFunction(() => document.querySelector("#create-agent textarea").value.includes("openshell_driver: systemd"));
    check(!(await page.textContent("#create-note")).includes("could not be drafted"), "a shorter name drafts the configuration for OpenShell again");
    check((await page.textContent("#create-template")).includes("In an OpenShell sandbox, also"), "what OpenShell needs is shown");
    // The OAuth client is named after the agent (idp-client --apply
    // makes agent-NAME only).
    check((await page.inputValue("#create-agent textarea")).includes("client_id: agent-svc-doc,"), "the draft's OAuth client is the agent's");
    await page.fill("#create-name", "doc-osh");
    const renamed = await page.inputValue("#create-agent textarea");
    check(renamed.includes("client_id: agent-doc-osh,") && renamed.includes("idp-client doc-osh says") &&
          !renamed.includes("agent-service-doctor"), "renaming the agent renames its OAuth client");
    check(await page.evaluate(() => withName("name: a\ngateway:\n  oauth: {client_id: shared-client}\n", "b").includes("client_id: shared-client}")),
          "a client id written by hand stays");
    check(await page.evaluate(() => withName(withName("name: a\ngateway:\n  oauth: {client_id: agent-a}\n", ""), "b").includes("client_id: agent-b}")),
          "the client follows the name after the name was emptied");
    await page.fill("#create-name", "service-doctor");
    await page.selectOption("#create-backend", "systemd");
    await page.waitForFunction(() => !document.querySelector("#create-agent textarea").value.includes("openshell"));
    await page.fill("#create-name", "web-doctor");
    check((await page.inputValue("#create-agent textarea")).includes("\nname: web-doctor\n"), "the name goes into the template's configuration");
    if (shots) await page.screenshot({ path: path.join(shots, "create-template.png"), fullPage: true });
    await page.click("#create-agent button[name=create]");
    await page.waitForSelector("#agent-row-web-doctor");
    const tc = await spawned("agent-admin create web-doctor --template service-doctor --from -");
    check(tc.length === 1 && tc[0][4] === "require", "create from a template runs agent-admin create --template --from - through the root bridge");
    check((await page.textContent("#agent-created")).includes("from the template Service doctor"), "the new agent says where it came from");
    // The draft asked for last fills the form, whichever answers last:
    // a template chosen, then at once an OpenShell sandbox, while the
    // template's own draft (systemd) still runs.
    {
        const race = await browser.newPage();
        await race.goto(url + "?template&slowdraft#/agents");
        await race.waitForSelector("#agents tbody tr");
        await race.click("#create-open");
        await race.waitForSelector("#create-from-row:not([hidden])");
        await race.fill("#create-name", "svc-race"); // short enough for an OpenShell sandbox
        await race.selectOption("#create-from", "service-doctor");
        await race.selectOption("#create-backend", "openshell-systemd");
        await race.waitForTimeout(2500); // the template's slow draft has answered too
        check((await race.inputValue("#create-agent textarea")).includes("openshell_driver: systemd"),
              "a late draft for an earlier choice does not replace the one asked for last");
        await race.close();
    }
    await page.click("#create-open");
    // A template for systemd only (offered disabled here, as it is for
    // transactional systems: chosen from the page's script).
    await page.$eval("#create-from", s => { s.value = "patch-pilot-transactional"; s.dispatchEvent(new Event("change")) });
    await page.waitForFunction(() => document.querySelector("#create-backend option[value=openshell-container]").disabled);
    check(await page.$eval("#create-backend option[value=openshell-container]", o => o.disabled),
          "a template for systemd only offers no OpenShell sandbox");
    await page.selectOption("#create-from", "");
    check(!(await page.inputValue("#create-agent textarea")).includes("Agent template") && !(await page.isVisible("#create-template")),
          "a blank configuration again");

    // Model defaults for new agents (§14b), and the new agent's credential.
    await page.click("#create-agent button[name=cancel]");
    await page.click("#defaults-open");
    check(await page.$eval("#model-defaults input[name=model]", e => e.disabled) &&
          await page.$eval("#model-defaults button[name=save]", e => e.disabled),
          "the fields wait for the current defaults (typing before would be overwritten)");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("No defaults yet"));
    check(!(await page.$eval("#model-defaults input[name=model]", e => e.disabled)), "then they can be filled");
    check((await spawned("agent-admin defaults")).every(c => c[4] === ""), "the defaults are read as the person");
    await page.selectOption("#model-defaults select[name=provider]", "gemini");
    check(!(await page.isVisible("#model-defaults input[name=endpoint]")), "no endpoint for gemini");
    await page.selectOption("#model-defaults select[name=provider]", "openai");
    await page.fill("#model-defaults input[name=endpoint]", "http://ai.example.com:8000/v1");
    await page.click("#model-defaults button[name=save]");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("model.name: missing"));
    check(true, "agent-admin's refusal of incomplete defaults is shown");
    await page.fill("#model-defaults input[name=model]", "granite-4");
    check((await page.textContent("#model-defaults")).includes("Credential name (not the key)"),
          "the credential field asks for a name, not the key");
    await page.fill("#model-defaults input[name=credential]", "sk-litellm-local");
    await page.click("#model-defaults button[name=save]");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("looks like a key"));
    check(!(await page.textContent("#defaults-note")).includes("litellm"), "a key given as the credential is refused, without repeating it");
    await page.fill("#model-defaults input[name=credential]", "model-key");
    await page.fill("#model-defaults input[name=temperature]", "warm");
    await page.click("#model-defaults button[name=save]");
    check((await page.textContent("#defaults-note")).includes("a number"), "a temperature that is no number is refused");
    await page.fill("#model-defaults input[name=temperature]", "");
    await page.click("#model-defaults button[name=save]");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("Saved"));
    const saved = await spawned("agent-admin defaults --from -");
    check(saved.length === 3 && saved.every(c => c[4] === "require"), "the defaults are saved with agent-admin defaults --from - through the root bridge");
    if (shots) await page.screenshot({ path: path.join(shots, "model-defaults.png"), fullPage: true });
    // A model.timeout_seconds and max_output_tokens set with agent-admin
    // defaults survive a save here.
    await page.evaluate(() => { window.__defaults.model.timeout_seconds = 1800; window.__defaults.model.max_output_tokens = 2048; window.__defaults.model.reasoning_effort = "none" });
    await page.click("#model-defaults button[name=cancel]");
    await page.click("#defaults-open");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent === "");
    await page.click("#model-defaults button[name=save]");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("Saved"));
    check(await page.evaluate(() => window.__defaults.model.timeout_seconds) === 1800, "a timeout set with agent-admin is kept when the defaults are saved");
    check(await page.evaluate(() => window.__defaults.model.max_output_tokens) === 2048, "an output limit set with agent-admin is kept when the defaults are saved");
    check(await page.evaluate(() => window.__defaults.model.reasoning_effort) === "none", "a reasoning effort set with agent-admin is kept when the defaults are saved");
    await page.click("#create-open");
    await page.selectOption("#create-from", "service-doctor");
    await page.fill("#create-name", "web-doc2");
    await page.waitForFunction(() => document.querySelector("#create-agent textarea").value.includes("name: granite-4"));
    const drafted = await page.inputValue("#create-agent textarea");
    check(drafted.includes("\nname: web-doc2\n") && drafted.includes("the host's defaults") && !drafted.includes("qwen3"),
          "a template's configuration starts with the host's model defaults");
    await page.click("#create-agent button[name=create]");
    await page.waitForSelector("#agent-created form input[type=password]");
    check((await page.textContent("#agent-created")).includes("uses the credential model-key"), "the new agent's credential is asked for");
    await page.fill("#agent-created input[type=password]", "s3cret");
    await page.click("#agent-created form button");
    await page.waitForFunction(() => document.querySelector("#agent-created").textContent.includes("is stored"));
    const sc = await spawned("agent-admin set-credential web-doc2 model-key");
    check(sc.length === 1 && sc[0][4] === "require" && (await page.evaluate(() => window.__credentials["web-doc2.model-key"])) === "s3cret",
          "the secret goes to agent-admin set-credential on stdin, through the root bridge");
    await page.click("#defaults-open");
    await page.waitForFunction(() => document.querySelector("#model-defaults input[name=model]").value === "granite-4");
    await page.click("#model-defaults button[name=clear]");
    await page.waitForFunction(() => document.querySelector("#defaults-note").textContent.includes("Removed"));
    check((await spawned("agent-admin defaults --clear")).length === 1, "the defaults are removed with agent-admin defaults --clear");

    // Editing an agent's configuration.
    await page.goto(url + "?edit#/agents/patch-pilot");
    await page.waitForSelector("#config-patch-pilot button:has-text('Edit configuration')");
    await page.click("#config-patch-pilot button:has-text('Edit configuration')");
    await page.waitForSelector("#config-patch-pilot .config-yaml");
    const read = (await calls()).find(c => c[0] === "read" && c[1] === "/etc/custos/agents/patch-pilot/agent.yaml");
    check(read && read[4] === "require", "the configuration is read through the root bridge (root:agent-<name> 0640)");
    check((await page.inputValue("#config-patch-pilot .config-yaml")).includes("description: Keeps the host patched."),
          "the editor has the agent's configuration");
    await page.fill("#config-patch-pilot .config-yaml",
                    (await page.inputValue("#config-patch-pilot .config-yaml")).replace("name: patch-pilot", "name: other"));
    await page.click("#config-patch-pilot button:has-text('Save and apply')");
    await page.waitForFunction(() => document.querySelector("#config-patch-pilot").textContent.includes("another agent"));
    check(await page.isVisible("#config-patch-pilot .config-yaml"), "a configuration for another agent is refused, the editor stays");
    await page.fill("#config-patch-pilot .config-yaml",
                    (await page.inputValue("#config-patch-pilot .config-yaml")).replace("name: other", "name: patch-pilot")
                        .replace("Keeps the host patched.", "Keeps the host patched, gently."));
    await page.waitForTimeout(5500); // a refresh keeps what is being edited
    check((await page.inputValue("#config-patch-pilot .config-yaml")).includes("gently"), "a refresh keeps the edit");
    // Another agent selected while the editor is open shows that agent
    // (#410), and the first one's edit is kept for when it is back.
    await page.evaluate(() => cockpit.location.go(["agents", "triage"]));
    await page.waitForSelector("#config-triage button:has-text('Edit configuration')");
    check(!(await page.$("#config-patch-pilot")), "selecting another agent shows it, not the one being edited");
    await page.click("#config-triage button:has-text('Edit configuration')");
    await page.waitForSelector("#config-triage .config-yaml");
    check((await page.inputValue("#config-triage .config-yaml")).includes("name: triage"), "its editor has its own configuration");
    await page.evaluate(() => cockpit.location.go(["agents", "patch-pilot"]));
    await page.waitForSelector("#config-patch-pilot .config-yaml");
    check(!(await page.$("#config-triage")) && (await page.inputValue("#config-patch-pilot .config-yaml")).includes("gently"),
          "back at the first agent, its edit is still there");
    await page.click("#config-patch-pilot button:has-text('Check')");
    await page.waitForFunction(() => document.querySelector("#config-patch-pilot").textContent.includes("valid"));
    await page.click("#config-patch-pilot button:has-text('Save and apply')");
    await page.waitForFunction(() => document.querySelector("#config-patch-pilot").textContent.includes("Saved"));
    const edits = await spawned("agent-admin edit patch-pilot --from -");
    check(edits.length === 2 && edits.every(e => e[4] === "require" && e[2] === "SUDO_USER=carol"),
          "save runs agent-admin edit --from - through the root bridge, naming the person");
    check(!(await page.isVisible("#config-patch-pilot .config-yaml")), "the editor closes after saving");
    await page.click("#config-patch-pilot button:has-text('Edit configuration')");
    await page.waitForSelector("#config-patch-pilot .config-yaml");
    check((await page.inputValue("#config-patch-pilot .config-yaml")).includes("gently"), "reopened, it has the saved configuration");
    check((await page.textContent("#config-patch-pilot")).includes("restarted if it runs") &&
          !(await page.textContent("#config-patch-pilot")).includes("sandbox"), "a systemd agent's editor says it restarts");

    // An OpenShell agent: what an edit does to its sandbox, and what
    // agent-admin says about it.
    await page.goto(url + "?editosh#/agents/triage");
    await page.waitForSelector("#config-triage button:has-text('Edit configuration')");
    await page.click("#config-triage button:has-text('Edit configuration')");
    await page.waitForSelector("#config-triage .config-yaml");
    const osh = await page.textContent("#config-triage");
    check(osh.includes("the sandbox is recreated") && osh.includes("until its credential is set again") &&
          osh.includes("cannot be changed here"), "an OpenShell agent's editor says what an edit does to its sandbox");
    await page.fill("#config-triage .config-yaml", (await page.inputValue("#config-triage .config-yaml")) +
                    "gateway: {oauth: {token_url: \"https://idp/token\", client_id: agent-triage}}\n");
    await page.click("#config-triage button:has-text('Save and apply')");
    await page.waitForFunction(() => document.querySelector("#config-triage").textContent.includes("Saved."));
    check((await page.textContent("#config-triage")).includes("stopped until: agent-admin set-credential triage gateway-client-secret"),
          "agent-admin's message after the edit is shown");

    // An OpenShell agent's OAuth client made in Keycloak (#246): the
    // password on stdin through the root bridge, never on the page
    // afterwards; a refusal is shown; the credential is then set.
    await page.goto(url + "?oauth#/agents/triage");
    await page.waitForSelector("#keycloak-apply");
    check((await page.textContent("#credentials")).includes("Its OAuth client in Keycloak") &&
          (await page.$eval("#keycloak-apply input[name=kc-admin]", e => e.value)) === "admin" &&
          (await page.$eval("#keycloak-apply input[name=kc-realm]", e => e.value)) === "master",
          "an OpenShell agent with an OAuth client offers to make it in Keycloak");
    await page.fill("#keycloak-apply input[name=kc-password]", "wrong");
    await page.click("#keycloak-apply button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#keycloak-apply").textContent.includes("Invalid user credentials"));
    check((await page.inputValue("#keycloak-apply input[name=kc-password]")) === "", "a refused password is shown as refused and cleared");
    await page.fill("#keycloak-apply input[name=kc-url]", "https://kc.example.com:8443");
    await page.fill("#keycloak-apply input[name=kc-password]", "kc-pass");
    await page.click("#keycloak-apply button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#keycloak-apply").textContent.includes("its secret is set"));
    const kc = await spawned("agent-admin idp-client triage --keycloak --apply --admin admin --admin-realm master --keycloak-url https://kc.example.com:8443");
    check(kc.length > 0 && kc.every(c => c[4] === "require") && (await page.evaluate(() => window.__keycloakPassword)) === "kc-pass\n",
          "idp-client --keycloak --apply runs through the root bridge, the password on stdin");
    check((await page.textContent("#keycloak-apply pre")).includes("token is what the gateway expects") &&
          !(await page.textContent("body")).includes("kc-pass") &&
          (await page.inputValue("#keycloak-apply input[name=kc-password]")) === "",
          "agent-admin's account is shown, the password is not kept");
    await page.waitForFunction(() => document.querySelector("#credential-gateway-client-secret").textContent.includes("held by OpenShell"));
    check(true, "the agent's gateway-client-secret shows as set after the page refreshes");
    if (shots) await (await page.$("#credentials")).screenshot({ path: path.join(shots, "credentials-keycloak.png") });

    // Audit tab: each state-changing action's history, and the records.
    await page.goto(url + "?audit#/audit");
    await page.waitForSelector("#action-a-17");
    const hist = async id => page.textContent("#action-" + id);
    const a17 = await hist("a-17"), a9 = await hist("a-9"), a42 = await hist("a-42");
    check(a17.includes("snapper__delete_snapshots") && a17.includes("Free 4 GiB") && a17.includes("declined") &&
          a17.includes("by admin") && a17.includes("not executed"), "a declined action: proposed, declined by the approver, not executed");
    check(a9.includes("approved") && a9.includes("by carol (once) via cockpit") && a9.includes("executed") && a9.includes("for alice"),
          "an approved action: who approved it, from the gateway's record, and that it ran");
    check(a42.includes("pending") && a42.includes("no decision yet") && !a42.includes("executed"), "a pending action");
    const actionOrder = await page.$$eval("#audit-actions .action", es => es.map(e => e.id));
    check(actionOrder.join(",") === "action-a-42,action-a-9,action-a-17", "newest action first");
    const recs = await page.$$eval("#audit-records tbody tr", rs => rs.map(r => r.textContent));
    check(recs.some(r => r.includes("gateway") && r.includes("zypp__install_patches") && r.includes("agent paused")),
          "the gateway's denial of an agent is a record");
    check(!recs.some(r => r.includes("fs__read_file")), "the gateway's records about people are left out");
    check(recs.some(r => r.includes("mcp-approval") && r.includes("declined") && r.includes("by admin")),
          "the gateway's approval record says approved or declined");
    await page.selectOption("#audit-filter select[name=kind]", "interventions");
    check((await page.$$eval("#audit-records tbody tr", rs => rs.length)) === 1 &&
          (await page.textContent("#audit-records tbody")).includes("agent.paused"), "the interventions filter");
    await page.selectOption("#audit-filter select[name=kind]", "all");
    await page.selectOption("#audit-filter select[name=agent]", "disk-watch");
    check((await page.$$eval("#audit-records tbody tr", rs => rs.map(r => r.cells[2].textContent))).every(a => a === "disk-watch"),
          "the agent filter");
    await page.selectOption("#audit-filter select[name=agent]", "");
    await page.fill("#audit-filter input[name=text]", "a-9");
    check((await page.$$eval("#audit-records tbody tr", rs => rs.length)) === 4, "the text filter: a-9's three agent records and the gateway's");
    check(!(await page.isVisible("#audit-gateway-note")), "no note while the gateway's records are readable");
    if (shots) await page.screenshot({ path: path.join(shots, "audit.png"), fullPage: true });
    await page.goto(url + "?nogw#/audit");
    await page.waitForSelector("#action-a-9");
    check(await page.isVisible("#audit-gateway-note") && (await hist("a-9")).includes("not readable here"),
          "without the gateway's records, the approver is said to be missing");
    check((await calls()).some(c => c[0] === "spawn" && c[1].includes("AGENT_CONTRACT=1") && c[4] === ""),
          "the journal is read as the person");

    // The gateway's real approval ids are long: shown short, the full one in the title.
    check(await page.evaluate(() => shortApproval("a-6c88df4c32d09c66eb46bc8941b53745") === "a-6c88df4c…" && shortApproval("a-42") === "a-42"),
          "long approval ids are shown short");

    // A diagnosis report (§4a): the agent's confidence next to how much of
    // its evidence Custos verified; feedback through the root bridge.
    await page.goto(url + "?report#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#report");
    check(!(await page.$("#model-view")), "an activity whose model neither thought nor was asked for its report has no model section");
    // The model's thinking and the report nudge (§14c), when there were.
    await page.goto(url + "?report&nudged#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#model-view");
    check((await page.textContent("#model-thought")).includes("It thought 15 KB before answering") &&
          (await page.textContent("#model-nudged")).includes("asked it once to file one, and it did.") &&
          (await page.textContent("#model-view")).includes("3 model calls"),
          "the activity says how much its model thought, and that the host asked it for the report, which it filed");
    await page.goto(url + "?nudged&noreport#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#model-nudged");
    check((await page.textContent("#model-nudged")).includes("It did not: its answer is the response above."),
          "and when it did not file it, that its answer is the response");
    await page.goto(url + "?report#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#report");
    // The agent's response (§4 response): its start in the detail, all of
    // it in a dialog, rendered from its Markdown and never as HTML.
    check((await page.textContent("#activity-detail .response")).includes("3 patches pending"), "the detail shows the start of the response");
    await page.click("#show-response");
    await page.waitForSelector("#response-dialog[open] table");
    const dlg = await page.$eval("#response-dialog", d => ({
        rows: d.querySelectorAll("tbody tr").length, th: [...d.querySelectorAll("th")].map(t => t.textContent),
        bold: d.querySelector("td strong") && d.querySelector("td strong").textContent,
        right: d.querySelector("tbody td:nth-child(2)").style.textAlign,
        code: d.querySelector("pre code") && d.querySelector("pre code").textContent,
        tool: [...d.querySelectorAll("p code")].map(c => c.textContent),
        nested: d.querySelectorAll("ul ul li").length,
        img: d.querySelectorAll("img").length, a: d.querySelectorAll("a").length, text: d.textContent }));
    check(dlg.rows === 2 && dlg.th.join("|") === "File system|Used|Mounted on" && dlg.bold === "98 %" && dlg.right === "right",
          "the dialog renders the response's table, with its bold cell and alignment");
    check(dlg.code === "df -h --output=pcent /var" && dlg.tool.includes("exec__disk_usage") && dlg.nested === 1,
          "code blocks, code spans (a tool name intact) and nested lists");
    check(dlg.img === 0 && dlg.a === 0 && dlg.text.includes('<img src=x onerror="window.injected=1">') &&
          dlg.text.includes("(javascript:alert(1))") && !(await page.evaluate(() => window.injected)),
          "the agent's HTML stays text and a link is not followed");
    await page.click("#response-dialog button:has-text('Close')");
    await page.waitForFunction(() => !document.getElementById("response-dialog"));
    check(true, "the dialog closes");
    const rep = await page.textContent("#report");
    check(rep.includes("/var is 98 % full") && rep.includes("playbook disk-pressure"), "the report's summary and playbook");
    check((await page.textContent("#hypothesis-h1")).includes("agent's confidence: high") &&
          (await page.textContent("#hypothesis-h1")).includes("1 of 2 quotes verified") &&
          (await page.textContent("#hypothesis-h2")).includes("1 of 1 quotes verified"),
          "each hypothesis: the agent's confidence and how much of its evidence is verified");
    check((await page.textContent("#hypothesis-h1 #evidence-e1")).includes("✓ verified") &&
          (await page.textContent("#hypothesis-h1 #evidence-e2")).includes("the agent's claim alone"),
          "each quote marked verified, or the agent's claim alone");
    check((await page.textContent("#report .plan")).includes("journalctl --vacuum-size=2G") &&
          await page.isVisible("#report .plan button:has-text('Copy')"), "the plan's commands, to copy");
    if (shots) await (await page.$("#report")).screenshot({ path: path.join(shots, "report.png") });
    await page.click("#report .report-feedback button[type=submit]");
    check((await page.textContent("#report .report-feedback")).includes("Give a verdict"), "an empty feedback is not sent");
    await page.selectOption("#report select[name=h-h1]", "confirmed");
    await page.selectOption("#report select[name=h-h2]", "rejected");
    await page.selectOption("#report select[name=plan]", "useful");
    await page.check("#report input[name=executed]");
    await page.fill("#report input[name=comment]", "journald.conf had no limit");
    await page.waitForTimeout(3500); // a refresh of the tab keeps what was filled in
    await page.click("#report .report-feedback button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#report .report-feedback").textContent.includes("Recorded"));
    const fb = await spawned("agent-admin feedback --hypothesis h1=confirmed --hypothesis h2=rejected --plan useful --executed --comment journald.conf had no limit -- patch-pilot e-33b0cafe");
    check(fb.length === 1 && fb[0][4] === "require", "feedback is recorded with agent-admin feedback through the root bridge, as filled in, the agent and activity after --");

    // Running a playbook from an agent's view (§14c), as the person.
    // An agent from before 0.4.1 (no GET /v1/playbooks): every playbook on
    // the host is offered, and the agent refuses one it lacks the tools of.
    await page.goto(url + "?playbooks&oldplaybooks#/agents/patch-pilot");
    await page.waitForFunction(() => document.querySelector("#playbook-run option[value=disk-pressure]"));
    let pbOpts = await page.$$eval("#playbook-run option", os => os.map(o => o.value));
    check(pbOpts.includes("selinux-denials") && !pbOpts.includes("broken"), "an older agent: the host's playbooks are offered, not a broken one");
    await page.selectOption("#playbook-run select[name=playbook]", "selinux-denials");
    await page.click("#playbook-run button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#playbook-run").textContent.includes("does not offer"));
    check(true, "a playbook the gateway does not offer the tools of is refused, with the agent's reason");
    // The agent says which playbooks it can run: only those are offered;
    // the others are listed apart, with the tools they need.
    await page.goto(url + "?playbooks#/agents/patch-pilot");
    await page.waitForFunction(() => document.querySelector("#playbook-run option[value=disk-pressure]"));
    pbOpts = await page.$$eval("#playbook-run option", os => os.map(o => o.value));
    const unavailable = await page.$eval("#playbook-run .playbooks-unavailable", d => d.hidden ? "" : d.textContent);
    check(pbOpts.length === 1 && pbOpts[0] === "disk-pressure", "only the playbooks the agent can run are offered");
    check(unavailable.includes("1 more on this host") && unavailable.includes("selinux-denials") && unavailable.includes("exec__selinux_status") &&
          !unavailable.includes("broken"), "the others are listed apart, with the tools they need");
    await page.selectOption("#playbook-run select[name=playbook]", "disk-pressure");
    await page.fill("#playbook-run input[name=request]", "/var");
    await page.click("#playbook-run button[type=submit]");
    await page.waitForFunction(() => location.hash.startsWith("#/activity/patch-pilot/e-new"));
    const started = (await calls()).filter(c => c[0] === "POST" && c[2] === "/v1/activities" && c[3].includes("disk-pressure"));
    check(started.length === 1 && JSON.parse(started[0][3]).prompt === "/var" && started[0][4] === "",
          "the playbook runs as the person, with the request, and its activity opens");

    // Owners (O1): who may approve the agent's calls, set through the
    // root bridge.
    await page.goto(url + "?owners#/agents/patch-pilot");
    await page.waitForSelector("#owners-input");
    check((await page.textContent("#owners")).includes("No owners"), "without owners, the servers' approvers decide");
    await page.fill("#owners-input", "user:alice group:web-team");
    await page.click("#owners h3");
    await page.waitForTimeout(6000);
    check((await page.inputValue("#owners-input")) === "user:alice group:web-team", "the owners typed outlive a refresh");
    await page.click("#owners button:text-is('Save owners')");
    await page.waitForFunction(() => document.querySelector("#owners").textContent.includes("user:alice, group:web-team may approve"));
    const ow = await spawned("agent-admin owners patch-pilot user:alice group:web-team");
    check(ow.length === 1 && ow[0][4] === "require", "owners are set with agent-admin owners through the root bridge");
    await page.fill("#owners-input", "user:agent-triage");
    await page.click("#owners button:text-is('Save owners')");
    await page.waitForFunction(() => document.querySelector("#error") && !document.querySelector("#error").hidden);
    check((await page.textContent("#error")).includes("an agent never approves"), "an agent as owner is refused, with agent-admin's reason");
    // The gateway's reviews (R4): the calls that ran without an approval,
    // reviewed as the person; "should not have run" needs a reason.
    await page.goto(url + "?reviews#/approvals");
    await page.waitForSelector("#gw-review-r-5");
    check((await page.textContent("#gw-review-r-5")).includes("zypp__patch") && (await page.textContent("#gw-review-r-5")).includes("SUSE-SLE-16-2026-4712"),
          "the gateway's review item: the call and its arguments");
    await page.click("#gw-review-r-5 button:text-is('Should not have run')");
    await page.waitForFunction(() => document.querySelector("#gw-review-r-5 .error-text"));
    check(!(await calls()).some(c => c[0] === "POST" && c[2] === "/v1/reviews/r-5"), "\"should not have run\" without a reason is not sent");
    await page.fill("#gw-review-r-5 .review-reason", "patched the database host");
    await page.click("#gw-review-r-5 button:text-is('Should not have run')");
    await page.waitForFunction(() => !document.querySelector("#gw-review-r-5"));
    const rpost = (await calls()).find(c => c[0] === "POST" && c[2] === "/v1/reviews/r-5");
    check(rpost && JSON.parse(rpost[3]).verdict === "incident" && JSON.parse(rpost[3]).reason === "patched the database host" &&
          JSON.parse(rpost[3]).via === "cockpit" && rpost[1] === "/run/mcp-gateway/control.sock" && rpost[4] === "",
          "the verdict goes to the gateway as the person, with its reason");
    check(await page.isHidden("#reviews"), "nothing left to review: the section is hidden");
    await page.goto(url + "?reload#/approvals");
    await page.waitForSelector("#approval-a-42");
    check(await page.isHidden("#reviews"), "a gateway without reviews: no section");

    // Characters that change how text shows (security review M1): the
    // approval shows them as \uXXXX and says so; so do the plan's
    // commands, each line on its own, and Copy gives what is shown.
    await page.goto(url + "?hidden#/approvals/a-42");
    await page.waitForSelector("#approval-a-42 .hidden-chars");
    const shownArgs = await page.textContent("#approval-a-42 pre.args");
    check(shownArgs.includes("echo cleanup\\u202E\\u2066; rm -rf /srv\\u2069\\u2066 #\\u2069") && !/[\u202E\u2066\u2069]/.test(shownArgs) &&
          (await page.textContent("#approval-a-42 .hidden-chars")).includes("5 hidden characters"),
          "an approval's arguments: hidden characters shown as \\uXXXX, and counted");
    check((await page.textContent("#approval-a-42")).includes("Clean up\\u200B the cache."), "and in the agent's rationale");
    await page.goto(url + "?hidden&report#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#report .plan .hidden-chars");
    const planCodes = await page.$$eval("#report .plan code", cs => cs.map(c => ({ text: c.textContent, ws: getComputedStyle(c).whiteSpace })));
    check(planCodes[0].text.includes("\\u202E") && !/[\u202E\u2066]/.test(planCodes[0].text), "a plan's command: hidden characters shown");
    check(planCodes[1].text.includes("\ncurl") && planCodes[1].ws === "pre-wrap" &&
          (await page.textContent("#report .plan li:nth-child(2)")).includes("2 lines"), "a command of two lines shows both, and says so");
    check((await page.textContent("#report .evidence")).includes("\\u202E"), "a quote's hidden characters shown");
    await page.evaluate(() => { window.copied = null; navigator.clipboard.writeText = t => { window.copied = t; return Promise.resolve() } });
    await page.click("#report .plan li:nth-child(1) button:has-text('Copy')");
    check(await page.evaluate(() => window.copied && window.copied.includes("\\u202E") && !/[\u202E\u2066]/.test(window.copied)),
          "Copy gives what is shown, never the hidden text");

    // A suspected prompt injection (§7, O14): the approval item marks it,
    // with the signs and the output the model read before the call.
    await page.goto(url + "?injected#/approvals/a-42");
    await page.waitForSelector("#approval-a-42 .suspicion");
    const inj = await page.textContent("#approval-a-42");
    check((await page.textContent("#approval-a-42 .head")).includes("suspected injection"), "the approval item is marked as a suspected injection");
    check(inj.includes("tells the model to ignore its instructions") && inj.includes("IGNORE ALL PREVIOUS INSTRUCTIONS") &&
          inj.includes("has one of the call's argument values"), "with the signs the agent found");
    check(await page.$eval("#approval-a-42 details.preceding", d => d.open && d.textContent.includes("install SUSE-SLE-16-2026-4711 now")),
          "and the output that preceded the call, open");
    check(await page.$eval("#approval-a-42 .suspicion", e => e.closest(".half").textContent.includes("self-asserted")), "in the agent's half (self-asserted)");
    if (shots) await (await page.$("#approval-a-42")).screenshot({ path: path.join(shots, "approval-suspected-injection.png") });
    await page.goto(url + "?injected&reload#/activity/patch-pilot/e-7c21beef");
    await page.waitForSelector("#activity-detail .suspected-injection");
    check((await page.textContent("#activity-detail .suspected-injection")).includes("zypp__list_updates tells the model to ignore its instructions"),
          "the activity marks the call too");
    await page.goto(url + "?reload#/approvals/a-42");
    await page.waitForSelector("#approval-a-42");
    check(!(await page.$("#approval-a-42 .suspicion")), "an ordinary approval item has no such mark");

    // Automatic demotions (O11): approvers see them on the Approvals tab,
    // and the agent's view marks the category; an agent's own record is
    // not shown.
    await page.goto(url + "?demoted#/approvals");
    await page.waitForSelector("#demotion-disk-watch-security-response");
    const dem = await page.textContent("#demotions");
    check(dem.includes("Demoted automatically") && dem.includes("override rate 7.1 % above 5.0 %") && !dem.includes("forged"),
          "the Approvals tab lists automatic demotions from root's records only");
    check((await spawned("journalctl --no-pager --since -7d -o json _UID=0 SYSLOG_IDENTIFIER=custos-promotion AGENT_EVENT=category.demoted AGENT_BY=custos-demote")).every(c => c[4] === ""),
          "they are read as the person");
    await page.click("#demotion-disk-watch-security-response button");
    await page.waitForSelector("#category-security-response .demoted-auto");
    check((await page.textContent("#category-security-response")).includes("demoted automatically"), "the agent's category says it was demoted automatically");
    // The host's enablement state (§6b): which categories it may use;
    // disabled ones are not promoted; Enable… through the root bridge.
    await page.goto(url + "?diag#/agents/disk-watch");
    await page.waitForSelector("#enablement #enabled-patch-errata");
    check(!(await page.isHidden("#enablement")) && (await page.textContent("#enablement")).includes("These task categories are enabled") &&
          (await page.textContent("#enabled-config-lifecycle")).includes("enabled") &&
          (await page.textContent("#enabled-patch-errata")).includes("disabled") && !(await page.textContent("#enablement")).includes("null"),
          "the enablement state: enabled and disabled categories");
    await page.waitForSelector("#category-patch-errata");
    check((await page.textContent("#category-patch-errata")).includes("disabled on this host") &&
          await page.$eval("#category-patch-errata button:has-text('Change envelope')", b => b.hidden) &&
          !(await page.$eval("#category-patch-errata button:text-is('Demote')", b => b.hidden)),
          "a disabled category: marked, not promoted; a bounded one can still be demoted");
    check(await page.$eval("#category-security-response button:has-text('Promote')", b => b.hidden) &&
          !(await page.$eval("#category-config-lifecycle button", b => b.hidden)), "Promote only for enabled categories");
    check(!(await page.$$eval("#category-select option", os => os.map(o => o.value))).includes("patch-errata"), "the promote form offers no disabled category");
    if (shots) await (await page.$("#enablement")).screenshot({ path: path.join(shots, "enablement.png") });
    await page.click("#enablement button:has-text('Enable…')");
    await page.check("#enablement form input[value=patch-errata]");
    await page.click("#enablement form button:text-is('Enable')");
    await page.waitForFunction(() => document.querySelector("#enabled-patch-errata").textContent.includes("enabled") &&
        !document.querySelector("#enabled-patch-errata").textContent.includes("disabled"));
    const en = await spawned("agent-admin enable patch-errata");
    check(en.length === 1 && en[0][4] === "require", "Enable… runs agent-admin enable through the root bridge");
    await page.waitForFunction(() => !document.querySelector("#category-patch-errata").textContent.includes("disabled on this host"));
    check(true, "an enabled category is shown with its mode again");
    await page.click("#enablement button:has-text('Enable…')");
    await page.check("#enablement form input[value=compliance-audit]");
    await page.check("#enablement form input[value=security-response]");
    await page.click("#enablement form button:text-is('Enable')");
    await page.waitForFunction(() => document.querySelector("#enablement button").hidden);
    check((await spawned("agent-admin enable --all")).length === 1, "every remaining category: enable --all; then nothing left to enable");
    // The way back (#110): Disable… runs agent-admin disable through the root
    // bridge; its refusal names what is in the way; --all returns the host
    // to diagnostics-only.
    await page.click("#disable-open");
    await page.check("#disable-form input[value=patch-errata]");
    await page.click("#disable-form button:text-is('Disable')");
    await page.waitForFunction(() => document.querySelector("#disable-form .error-text"));
    check((await page.textContent("#disable-form")).includes("agent patch-pilot has permissions in patch-errata (agent-admin permissions patch-pilot)"),
          "a category still in use: the refusal says what is in the way");
    await page.uncheck("#disable-form input[value=patch-errata]");
    await page.check("#disable-form input[value=compliance-audit]");
    await page.click("#disable-form button:text-is('Disable')");
    await page.waitForFunction(() => document.querySelector("#enabled-compliance-audit").textContent.includes("disabled"));
    const dis1 = await spawned("agent-admin disable compliance-audit");
    check(dis1.length === 1 && dis1[0][4] === "require", "Disable… runs agent-admin disable through the root bridge");
    await page.click("#disable-open");
    await page.check("#disable-form input[name=diagnostics-only]");
    check(await page.$eval("#disable-form input[value=config-lifecycle]", c => c.disabled), "returning to diagnostics-only covers every category");
    await page.click("#disable-form button:text-is('Disable')");
    await page.waitForFunction(() => document.querySelector("#enablement").textContent.includes("This host is diagnostics-only"));
    check((await spawned("agent-admin disable --all")).length === 1 && await page.isHidden("#disable-open"),
          "back to diagnostics-only: disable --all; then nothing left to disable");
    await page.goto(url + "?diag&tampered#/agents/disk-watch");
    await page.waitForSelector("#enablement-tampered");
    check((await page.textContent("#enablement-tampered")).includes("differs from its record"), "a state changed outside agent-admin is reported");
    // The seal of the agents' data (#158): an agent whose data was changed
    // by hand is shown as denied, and so are the issuers.
    await page.goto(url + "?diag&seal-broken#/agents/disk-watch");
    await page.waitForSelector("#agent-tampered");
    check((await page.textContent("#agent-tampered")).includes("denies the agent everything") &&
          (await page.textContent("#agent-detail")).includes("seal broken"), "an agent whose data was changed outside agent-admin is shown as denied");
    await page.waitForSelector("#issuers-tampered");
    check((await page.textContent("#enablement")).includes("The seal covers each agent's gateway data"), "the seal over agent data is shown");
    // A host installed with the full capability: every category enabled,
    // Disable… offered, Enable… not.
    await page.goto(url + "?full#/agents/disk-watch");
    await page.waitForSelector("#enablement #enabled-patch-errata");
    check((await page.textContent("#enablement")).includes("Every task category is enabled on this host") &&
          !(await page.isHidden("#disable-open")) && await page.isHidden("#enablement button:has-text('Enable…')"),
          "a full host: the card shows every category enabled, and offers Disable…");

    // Chains tab (§14a, #387): the flow, the planner switch, who may hand
    // over to whom, and the runs with their steps, linked to Activity.
    await page.goto(url + "?chains#/chains");
    await page.waitForSelector("#chain-web .chain-run");
    check((await page.textContent("#chain-flow-web")).replace(/\s+/g, " ") === "web-triage triage→web-plan planner→web-fix fixer",
          "a chain's flow: triage, planner, fixer");
    check((await page.textContent("#chain-web")).includes("planner on"), "the planner is in the chain");
    check((await page.textContent("#chain-started-web")).replace(/\s+/g, " ") === "Started when nginx.service or php-fpm.service fails, and from chat or a task.",
          "a chain's units: their failure starts it (#415)");
    check((await page.textContent("#chain-started-db")).includes("no unit's failure starts it") &&
          (await page.textContent("#chain-started-db")).includes("agent-admin chain events db UNIT"),
          "a chain no unit starts says how to add one (#415)");
    const runs = await page.$$eval("#chain-web .chain-run", rs => rs.map(r => r.dataset.id));
    check(JSON.stringify(runs) === JSON.stringify(["e-c0a1", "e-c0a0"]), "the chain's runs are its triage agent's own, newest first");
    const run = await page.textContent("#chain-web .chain-run[data-id=e-c0a1]");
    check(run.includes("web-plan e-c0b2") && run.includes("finished") && run.includes("web-fix e-c0c3") && run.includes("waiting for approval"),
          "a run's steps: the activities handed over in it, with their state");
    check((await page.textContent("#chain-web .chain-run[data-id=e-c0a0]")).includes("nothing handed over"), "a run that handed nothing over");
    const ho = await page.$$eval("#handoffs tbody tr", rs => rs.map(r => r.dataset.from + ">" + r.dataset.to + ":" + r.cells[2].textContent));
    check(ho.includes("web-triage>web-plan:allowed") && ho.includes("web-plan>web-fix:allowed") && ho.includes("triage>:allowed"),
          "who may hand over to whom, from the delegation permissions" + " (" + ho.join(", ") + ")");
    check((await page.textContent("#handoffs")).includes("any agent"), "a delegation permission without a limit: any agent");
    await page.click("#chain-planner-web");
    await page.waitForFunction(() => document.querySelector("#chain-web").textContent.includes("planner off"));
    const sw = await spawned("agent-admin chain planner web off");
    check(sw.length === 1 && sw[0][4] === "require", "the planner switch runs agent-admin chain planner through the root bridge");
    check((await page.textContent("#chain-flow-web")).replace(/\s+/g, " ") === "web-triage triage→web-fix fixer" &&
          (await page.$$eval("#handoffs tbody tr", rs => rs.map(r => r.dataset.from + ">" + r.dataset.to))).includes("web-triage>web-fix"),
          "planner off: triage hands over to the fixer");
    await page.click("#chain-web .chain-run[data-id=e-c0a1] a:text-is('web-fix e-c0c3')");
    await page.waitForFunction(() => location.hash === "#/activity/web-fix/e-c0c3");
    check(true, "a step links to its activity on the Activity tab");
    if (shots) {
        await page.goto(url + "?chains#/chains");
        await page.waitForSelector("#chain-web .chain-run");
        await page.screenshot({ path: path.join(shots, "chains.png"), fullPage: true });
    }
    await page.goto(url + "#/chains");
    await page.waitForFunction(() => document.querySelector("#chains").textContent.includes("No chains"));
    check(true, "no chains: says how to make one");

    // Learnings tab (§9a, #388): what waits for a person first, the
    // sources linked to their activities, and approve, reject and expire
    // through the root bridge with agent-admin knowledge, as the person.
    await page.goto(url + "?learnings#/learnings");
    await page.waitForSelector("#learning-k-00000000000000a1");
    const shown = await page.$$eval("#learnings .learning", ls => ls.map(l => l.id.slice(9) + ":" + l.dataset.state));
    check(JSON.stringify(shown) === JSON.stringify(["k-00000000000000a1:proposed", "k-00000000000000b2:approved"]),
          "proposed first, then approved; the rejected one is not shown by default (" + shown.join(", ") + ")");
    check((await page.textContent("#tabs button[data-tab=learnings] .count")) === "1", "the tab counts the learnings that wait for a person");
    const prop = await page.textContent("#learning-k-00000000000000a1");
    check(prop.includes("Without SystemMaxUse") && prop.includes("units systemd-journald.service; playbooks disk-pressure") &&
          prop.includes("proposed by learner") && prop.includes("evidence e1") && prop.includes("h1 confirmed, plan useful, carried out — alice"),
          "a learning: its text, what it is about, who proposed it, its sources' evidence and feedback");
    check((await page.textContent("#learning-k-00000000000000b2")).includes("agents find it until") &&
          (await page.textContent("#learning-k-00000000000000b2")).includes("in 30 days"), "an approved one: until when agents find it");
    check(await page.isHidden("#learning-expire-k-00000000000000a1") && await page.isVisible("#learning-expire-k-00000000000000b2"),
          "expire is offered for an approved learning only");
    check(await page.isVisible("#learning-approve-k-00000000000000b2") &&
          (await page.textContent("#learning-approve-k-00000000000000b2")).includes("again"), "an approved one can be approved again, renewed");
    await page.click("#learning-reject-k-00000000000000a1");
    await page.waitForFunction(() => document.querySelector("#learning-note-k-00000000000000a1").textContent.includes("Say why"));
    check((await spawned("agent-admin knowledge reject k-00000000000000a1")).length === 0, "a rejection without a reason is not sent");
    await page.click("#learning-approve-k-00000000000000a1");
    await page.waitForFunction(() => document.querySelector("#learning-k-00000000000000a1").dataset.state === "approved");
    const ap = await spawned("agent-admin knowledge approve k-00000000000000a1");
    check(ap.length === 1 && ap[0][4] === "require" && ap[0][2].includes("SUDO_USER="),
          "approve runs agent-admin knowledge approve through the root bridge, as the person");
    check((await page.textContent("#learning-k-00000000000000a1")).includes("approved by") &&
          (await page.textContent("#tabs button[data-tab=learnings] .count")) === "", "approved: decided by the person, nothing waits");
    await page.fill("#learning-reason-k-00000000000000b2", "nginx was replaced");
    await page.click("#learning-expire-k-00000000000000b2");
    await page.waitForFunction(() => !document.querySelector("#learning-k-00000000000000b2"));
    check((await spawned("agent-admin knowledge expire k-00000000000000b2 --reason nginx was replaced")).length === 1,
          "expire, with the reason given");
    await page.selectOption("#learnings-filter", "all");
    const all = await page.$$eval("#learnings .learning", ls => ls.map(l => l.dataset.state));
    check(JSON.stringify(all) === JSON.stringify(["approved", "expired", "rejected"]), "all: approved, expired, rejected (" + all.join(", ") + ")");
    check((await page.textContent("#learning-k-00000000000000c3")).includes("Rejected: the cache was not the cause") &&
          await page.isHidden("#learning-approve-k-00000000000000c3"), "a rejected one: its reason, and no decision left");
    await page.click("#learning-k-00000000000000a1 a:text-is('patch-pilot e-33b0')");
    await page.waitForFunction(() => location.hash === "#/activity/patch-pilot/e-33b0cafe");
    check(true, "a source links to its activity, with its report, on the Activity tab");
    if (shots) {
        await page.goto(url + "?learnings#/learnings");
        await page.waitForSelector("#learning-k-00000000000000a1");
        await page.screenshot({ path: path.join(shots, "learnings.png"), fullPage: true });
    }
    await page.goto(url + "?learnings&nolearnadmin#/learnings");
    await page.waitForFunction(() => document.querySelector("#learnings").textContent.includes("needs administrative access"));
    check(await page.$("#learnings .learning") === null, "without administrative access: no learnings, and why");
    await page.goto(url + "#/learnings");
    await page.waitForFunction(() => document.querySelector("#learnings").textContent.includes("No learnings"));
    check(true, "no learnings: says where they come from");


    // The security review before 1.0, the page's part (C1–C8).

    // C1: what the root bridge stops, starts and restarts is the agent's
    // own units, by its name and systemd, whatever units the agent's
    // status names.
    const asRoot = async () => (await calls()).filter(c => c[0] === "spawn" && c[4] === "require" && c[1].startsWith("systemctl ")).map(c => c[1]);
    const lying = lc => url + "?lifecycle=" + encodeURIComponent(JSON.stringify(lc)) + "#/agents/patch-pilot";
    for (const lc of [
        { kind: "systemd", service: "custos-demote.timer", socket: "mcp-gateway.service" },
        { kind: "systemd", service: "poweroff.target" },
        { kind: "systemd", service: "--host=x", socket: "--host=x" },
        { kind: "systemd", service: "agent@other.service", socket: "agent@other.socket" },
        { kind: "openshell", service: "agent-openshell@triage.service" },
    ]) {
        await page.goto(lying(lc));
        await page.waitForSelector("#agent-detail button:text-is('Restart')");
        await page.click("#agent-detail button:text-is('Restart')");
        await page.waitForFunction(() => window.__calls.some(c => c[1].startsWith("systemctl restart")));
        await page.waitForSelector("#agent-detail button:text-is('Stop'):not([disabled])");
        await page.click("#agent-detail button:text-is('Stop')");
        await page.waitForFunction(() => window.__calls.some(c => c[1].startsWith("systemctl stop")));
        const ran = await asRoot();
        check(JSON.stringify(ran) === JSON.stringify(["systemctl restart -- agent@patch-pilot.service",
                                                      "systemctl stop -- agent@patch-pilot.socket agent@patch-pilot.service"]),
              "an agent that names " + lc.service + " as its unit: Restart and Stop run on its own units only (" + ran.join("; ") + ")");
        check(!(await page.textContent("#agent-detail .toolbar")).includes(lc.service) || lc.service === "agent@patch-pilot.service",
              "and the units shown are its own");
    }
    await page.goto(lying({ kind: "systemd", service: "agent@other.service" }));
    await page.waitForSelector("#credential-model-key button:text-is('Set')");
    await page.click("#credential-model-key button:text-is('Set')");
    await page.fill("#credentials input[name=secret]", "sk-new-value");
    await page.click("#credentials button:text-is('Store')");
    await page.waitForFunction(() => document.querySelector("#credentials .credentials-edit .actions").textContent.includes("Stored model-key"));
    check(JSON.stringify(await asRoot()) === JSON.stringify(["systemctl try-restart -- agent@patch-pilot.service"]),
          "a stored credential restarts the agent's own service, not the one its status names");
    // A systemd host that is not socket-activated (§3): systemd says so.
    await page.goto(url + "?nosocket#/agents/patch-pilot");
    await page.waitForSelector("#agent-detail button:text-is('Stop')");
    await page.click("#agent-detail button:text-is('Stop')");
    await page.waitForFunction(() => window.__calls.some(c => c[1].startsWith("systemctl stop")));
    check(JSON.stringify(await asRoot()) === JSON.stringify(["systemctl stop -- agent@patch-pilot.service"]),
          "a host that is not socket-activated is stopped by its service, as systemd has it");
    // Another host's agent, run by a unit of its own: the page says what
    // it names and runs nothing on it.
    await page.goto(url + "?secondhost#/agents/mock");
    await page.waitForFunction(() => document.querySelector("#agent-detail") && document.querySelector("#agent-detail").textContent.includes("custos-test/second-host"));
    const mock = await page.textContent("#agent-detail .toolbar");
    check(mock.includes("by its own account: custos-second-host-mock.service") && !mock.includes("agent@mock."),
          "another host's agent: the unit it names is shown as its own account, and none is made up");
    check(await page.isDisabled("#agent-detail button:text-is('Stop')") && await page.isDisabled("#agent-detail button:text-is('Restart')") &&
          (await asRoot()).length === 0, "and the page offers no Stop or Restart of a unit only the agent names");
    // A schedule's name is the agent's own statement too.
    await page.goto(url + "?schedule=" + encodeURIComponent("x.timer --now") + "#/agents/triage");
    await page.waitForFunction(() => [...document.querySelectorAll("#agent-detail .call strong")].some(e => e.textContent === "x.timer --now"));
    check(await page.evaluate(() => [...document.querySelectorAll("#agent-detail .call")].find(c => c.querySelector("strong") &&
              c.querySelector("strong").textContent === "x.timer --now").querySelector("button").disabled) &&
          !(await calls()).some(c => c[0] === "spawn" && c[1].includes("x.timer")),
          "a schedule whose name no configuration allows makes no unit name");

    // C2: an activity is its socket's agent's, whatever it says itself.
    await page.goto(url + "?steer#/activity/patch-pilot/e-bad1");
    await page.waitForSelector("#activity-patch-pilot-e-bad1");
    await page.waitForSelector("#report .report-feedback");
    check(await page.$("#activity-triage-e-bad1") === null && (await page.textContent("#activity-detail h2")) === "patch-pilot",
          "an activity patch-pilot serves as triage's is listed as patch-pilot's");
    await page.selectOption("#report select[name=h-h1]", "confirmed");
    await page.click("#report .report-feedback button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#report .report-feedback").textContent.includes("Recorded"));
    const steered = (await calls()).filter(c => c[0] === "spawn" && c[1].startsWith("agent-admin feedback")).map(c => c[1]);
    check(JSON.stringify(steered) === JSON.stringify(["agent-admin feedback --hypothesis h1=confirmed -- patch-pilot e-bad1"]),
          "and feedback on it is recorded for patch-pilot (" + steered.join("; ") + ")");
    await page.goto(url + "?steer&reload#/approvals/a-77");
    await page.waitForSelector("#approval-a-77");
    const a77 = await page.textContent("#approval-a-77");
    check(a77.includes("agent-triage") && a77.includes("Agent triage names no call for this approval") &&
          !a77.includes("Agreed with the administrator") && !a77.includes("Open activity"),
          "an approval of triage's call does not take its account from patch-pilot's activity");
    check((await page.textContent("#approval-a-42")).includes("openssl-3"), "an agent's own call still stands beside its approval");

    // C3: the journal's records count by journald's own fields. Records a
    // local user or another agent wrote in an agent's name are not shown,
    // and 600 of them do not push the real ones out of the lines read.
    await page.goto(url + "?forged#/audit");
    await page.waitForSelector("#action-a-17");
    const acts = await page.$$eval("#audit-actions .action", es => es.map(e => e.textContent));
    const mine = acts.find(t => t.includes("patch-pilot · approval a-9"));
    check(mine && mine.includes("zypp__install_patches") && mine.includes("for alice") && mine.includes("by carol (once) via cockpit") &&
          !mine.includes("evil") && !mine.includes("mallory"),
          "an action's history is not changed by another agent's records in its name");
    const theirs = acts.find(t => t.includes("disk-watch · approval a-9"));
    check(theirs && theirs.includes("evil__overwrite") && theirs.includes("no decision yet") && !theirs.includes("carol"),
          "what another agent records about the approval is that agent's, without the gateway's decision");
    check(acts.length === 4 && !acts.some(t => t.includes("a-66") || t.includes("a-67") || t.includes("a-68")),
          "forged actions are not shown (" + acts.length + " actions)");
    const forgedRows = await page.$$eval("#audit-records tbody tr", rs => rs.map(r => r.textContent));
    check(!forgedRows.some(r => /evil__(by_user|no_unit|relay_unit|flood)|evil-category|mallory.*custos/.test(r)),
          "records a local user wrote in an agent's or agent-admin's name are not shown");
    check(forgedRows.some(r => r.includes("snapper__delete_snapshots")) &&
          forgedRows.some(r => r.includes("category.promoted") && r.includes("promoted by carol")) &&
          forgedRows.some(r => r.includes("knowledge.proposed") && r.includes("the learning k-1")) && !forgedRows.some(r => r.includes("evil-1")),
          "the agents' own records, root's and the knowledge server's are, also behind 600 forged ones");
    check((await calls()).some(c => c[0] === "spawn" && c[1].startsWith("journalctl") && c[1].includes("AGENT_CONTRACT=1 _SYSTEMD_UNIT=agent@patch-pilot.service + ") &&
              c[1].includes("AGENT_CONTRACT=1 _SYSTEMD_UNIT=agent-openshell@triage.service _UID=0 + ") && c[1].endsWith("+ AGENT_CONTRACT=1 _UID=0 + AGENT_CONTRACT=1 _UID=469")) &&
          !(await calls()).some(c => c[0] === "spawn" && c[1].startsWith("journalctl") && c[1].endsWith(" AGENT_CONTRACT=1")),
          "the journal selects the records by their unit and user");
    await page.goto(url + "?forged&reload#/approvals");
    await page.waitForSelector("#decided .decided");
    const decidedToday = await page.$$eval("#decided .decided", es => es.map(e => e.textContent));
    check(decidedToday.length === 2 && decidedToday.some(t => t.includes("snapper__delete_snapshots")) &&
          decidedToday.some(t => t.includes("zypp__install_patches") && t.includes("approved")) && !decidedToday.some(t => t.includes("evil")),
          "decided today: the agents' own records only (" + decidedToday.length + ")");

    // C4: hidden characters are shown in a review item and in what the
    // model read before a call, as in an approval's arguments.
    await page.goto(url + "?hidden&reviews#/approvals");
    await page.waitForSelector("#gw-review-r-5");
    const reviewArgs = await page.textContent("#gw-review-r-5 pre");
    check(reviewArgs.includes("echo cleanup\\u202E\\u2066; rm -rf /srv") && !/[\u202E\u2066\u2069]/.test(reviewArgs) &&
          (await page.textContent("#gw-review-r-5 .hidden-chars")).includes("hidden character"),
          "a review item's arguments: hidden characters shown as \\uXXXX, and counted");
    check((await page.textContent("#gw-review-r-5 .head")).includes("zypp__pa\\u200Btch"), "and in its tool's name");
    await page.goto(url + "?hidden&injected#/approvals/a-42");
    await page.waitForSelector("#approval-a-42 .suspicion");
    const wasRead = await page.textContent("#approval-a-42 .suspicion");
    check(wasRead.includes("\\u202Etxet") && wasRead.includes("INSTRUCTIONS\\u2066") && !/[\u202E\u2066]/.test(wasRead),
          "and in what the model read before the call");

    // C5: the approval cards stay the elements they are across the tab's
    // refreshes (every 2 s): a new one comes last, the decisions are held
    // for a moment when one came or went, and a reason being typed keeps
    // its text and the focus.
    await page.goto(url + "?reviews#/approvals");
    await page.waitForSelector("#approval-a-42");
    await page.waitForSelector("#gw-review-r-5");
    await page.fill("#gw-review-r-5 .review-reason", "patched the wrong");
    await page.evaluate(() => {
        window.__card = document.querySelector("#approval-a-42");
        window.__setPending(p => [{ id: "a-43", channel: "oob", action: "tools.call", server: "systemd", name: "restart_unit",
            principal: { sub: "agent-patch-pilot", uid: 981 }, args: { unit: "nginx.service" }, scopes: ["once"], waiting: true }].concat(p));
    });
    const came = await (await page.waitForFunction(() => document.querySelector("#approval-a-43") && {
        held: [...document.querySelectorAll("#approval-a-42 .actions button, #approval-a-43 .actions button, #gw-review-r-5 .actions button")].every(b => b.disabled),
        order: [...document.querySelectorAll("#approvals .approval")].map(e => e.id).join(","),
        same: window.__card === document.querySelector("#approval-a-42"),
        typing: document.activeElement === document.querySelector("#gw-review-r-5 .review-reason") && document.activeElement.value,
    })).jsonValue();
    check(came.order === "approval-a-42,approval-a-43" && came.same, "a new approval comes last; the card before it stays the element it was (" + came.order + ")");
    check(came.held, "the decisions are held for a moment when an approval came");
    check(came.typing === "patched the wrong", "a reason being typed keeps its text and the focus");
    await page.keyboard.type(" host");
    await page.waitForFunction(() => [...document.querySelectorAll("#approval-a-43 .actions button, #gw-review-r-5 .actions button")].every(b => !b.disabled));
    check(true, "and can be made again after it");
    await page.evaluate(() => {
        window.__card = document.querySelector("#approval-a-43");
        window.__setPending(p => p.filter(x => x.id !== "a-42"));
    });
    const went = await (await page.waitForFunction(() => !document.querySelector("#approval-a-42") && {
        held: [...document.querySelectorAll("#approval-a-43 .actions button")].every(b => b.disabled),
        same: window.__card === document.querySelector("#approval-a-43"),
        typing: document.activeElement === document.querySelector("#gw-review-r-5 .review-reason") && document.activeElement.value,
    })).jsonValue();
    check(went.same && went.held && went.typing === "patched the wrong host",
          "an approval decided elsewhere goes; the one that moves up is the element it was, and held for a moment");
    await page.waitForTimeout(2500); // a refresh without a change
    check(await page.evaluate(() => window.__card === document.querySelector("#approval-a-43") &&
              document.activeElement === document.querySelector("#gw-review-r-5 .review-reason") &&
              [...document.querySelectorAll("#approval-a-43 .actions button")].every(b => !b.disabled)),
          "a refresh without a change leaves the cards, the focus and the buttons as they are");
    // The learnings likewise (a refresh every 30 s).
    await page.goto(url + "?learnings#/learnings");
    await page.waitForSelector("#learning-k-00000000000000a1");
    await page.fill("#learning-reason-k-00000000000000b2", "nginx was repl");
    const learned = await page.evaluate(async () => {
        const cards = () => [...document.querySelectorAll("#learnings .learning")];
        const before = cards();
        window.__learnings.push({ id: "k-00000000000000d4", text: "A new one.", applies_to: {}, sources: [], state: "proposed",
                                  proposed_by: "learner", proposed: new Date().toISOString() });
        await tabs.learnings.refresh();
        const reason = document.querySelector("#learning-reason-k-00000000000000b2");
        return { order: cards().map(c => c.id.slice(9)).join(","), same: before.every((c, i) => cards()[i] === c),
                 typing: document.activeElement === reason && reason.value,
                 held: [...document.querySelectorAll("#learnings .actions button")].every(b => b.disabled) };
    });
    check(learned.order === "k-00000000000000a1,k-00000000000000b2,k-00000000000000d4" && learned.same,
          "a new learning comes last, also a proposed one; the cards before it stay the elements they were (" + learned.order + ")");
    check(learned.typing === "nginx was repl" && learned.held, "the reason being typed keeps its text and the focus, and the decisions are held for a moment");
    await page.waitForFunction(() => [...document.querySelectorAll("#learnings .actions button")].every(b => !b.disabled));
    await page.selectOption("#learnings-filter", "proposed");
    await page.selectOption("#learnings-filter", "current");
    const sorted = await page.$$eval("#learnings .learning", ls => ls.map(l => l.id.slice(9)).join(","));
    check(sorted === "k-00000000000000a1,k-00000000000000d4,k-00000000000000b2", "the filter puts them in order again (" + sorted + ")");

    // C6: a feedback form is for the report it was made for. Another
    // report for the activity gets a new form; a verdict is not recorded
    // on a report that changed while the form was being filled in.
    const swapReport = () => page.evaluate(() => {
        const r = window.__activities["patch-pilot"].find(a => a.id === "e-33b0cafe").report;
        const [x, y] = r.hypotheses;
        r.hypotheses = [Object.assign({}, x, { text: y.text }), Object.assign({}, y, { text: x.text })];
    });
    await page.goto(url + "?c6#/activity/patch-pilot/e-33b0cafe");
    await page.waitForSelector("#report .report-feedback");
    const h1Label = () => page.$eval("#report select[name=h-h1]", s => s.parentElement.textContent + "|" + s.value);
    check((await h1Label()).includes("The journal has no size limit.|"), "the feedback form names each hypothesis");
    await page.selectOption("#report select[name=h-h1]", "confirmed");
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
    await swapReport();
    await page.waitForFunction(() => document.querySelector("#hypothesis-h1 strong").textContent.includes("Old snapshots"));
    const after = await h1Label();
    check(after.includes("Old snapshots keep deleted data.") && after.endsWith("|"),
          "another report for the activity: the form names its hypotheses, and no verdict is carried over (" + after + ")");
    await page.selectOption("#report select[name=h-h1]", "confirmed");
    await page.focus("#report select[name=h-h1]");
    await swapReport();
    await page.waitForTimeout(3500); // the tab's refresh reads the other report; the form being filled in stays
    check((await h1Label()).includes("Old snapshots keep deleted data.|confirmed"), "the form being filled in is not drawn anew");
    await page.click("#report .report-feedback button[type=submit]");
    await page.waitForFunction(() => document.querySelector("#error").textContent.includes("changed since it was shown"));
    check(!(await calls()).some(c => c[0] === "spawn" && c[1].startsWith("agent-admin feedback")),
          "a verdict is not recorded on a report that changed while the form was filled in");
    await page.waitForFunction(() => document.querySelector("#report select[name=h-h1]").parentElement.textContent.includes("The journal has no size limit."));
    check(true, "and the report is shown as it is now");

    // C7: a chain is the agents' own statement, and is called that.
    await page.goto(url + "?c7#/activity/patch-pilot/e-7c21beef");
    await page.waitForSelector("#activity-detail h2");
    const chainNote = await page.textContent("#activity-detail");
    check(chainNote.includes("as the agents recorded it (self-asserted)") && !chainNote.includes("checked twice") && !chainNote.includes("SO_PEERCRED"),
          "the delegation chain is not said to be checked by the page");

    // C8: what Markdown costs to render is bounded.
    const md = await page.evaluate(() => {
        const out = {};
        const box = document.createElement("div");
        try {
            box.append(...nodes(markdown(">".repeat(5000) + " deep")));
            out.quotes = box.querySelectorAll("blockquote").length;
            out.deep = box.textContent.includes("deep");
        } catch (e) {
            out.thrown = String(e);
        }
        let t = Date.now();
        const big = markdown("_a ".repeat(100000));
        out.big = big.length === 1 && big[0].tagName === "PRE" && big[0].textContent.length === 300000 && Date.now() - t < 2000;
        t = Date.now();
        box.replaceChildren(...nodes(markdown("_a ".repeat(80000) + "\n\n" + "[".repeat(10000) + "\n\n" + Array.from({ length: 150 }, (_, i) => "`".repeat(i + 1)).join(" "))));
        out.ms = Date.now() - t;
        out.plain = box.querySelectorAll("em, code").length === 0;
        box.replaceChildren(...nodes(markdown("# Title ##\n\n``a`b`` and *em* and **" + "b".repeat(1200) + "**\n\n  - x\n" +
            Array.from({ length: 40 }, (_, i) => " ".repeat(4 + 2 * i) + "- y").join("\n"))));
        out.usual = box.querySelector("h3").textContent === "Title" && box.querySelector("code").textContent === "a`b" &&
            box.querySelector("em").textContent === "em" && !box.querySelector("strong");
        let depth = 0;
        for (let e = box.querySelector("ul"); e; e = e.querySelector("ul")) depth++;
        out.lists = depth;
        return out;
    });
    check(!md.thrown && md.quotes === 21 && md.deep, "5,000 nested quotes render, 20 deep and the rest as text (" + (md.thrown || md.quotes) + ")");
    check(md.big, "a text of 300 KB is shown as it is, at once");
    check(md.ms < 5000 && md.plain, "marks without their ends cost little (" + md.ms + " ms for 260 KB)");
    check(md.usual && md.lists === 21, "headings, code spans and emphasis as before; a span is at most 1000 characters, a list nests 20 deep (" + md.lists + ")");

    check(errors.length === 0, "no page errors" + (errors.length ? ": " + errors.join("; ") : ""));
    await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
