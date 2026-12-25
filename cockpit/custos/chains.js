/* Chains tab (§14a): the host's agent chains before they run: the order
 * the work is handed over in, whether the planner is in it (switched
 * through the root bridge with agent-admin chain planner), who may hand
 * over to whom by the agents' delegation permissions (§9), the units
 * whose failure starts it (§15), and each
 * chain's recent runs with their steps, linked to the Activity tab.
 * Everything here is from agent-admin and the agents' control API.
 */
"use strict";

const RUNS_SHOWN = 5;

/* loadChains is agent-admin chains: as the person, then through the
 * root bridge where the files are not readable for the person. null if
 * neither can read them. */
async function loadChains() {
    for (const superuser of [undefined, "try"]) {
        try {
            return JSON.parse(await cockpit.spawn(["agent-admin", "chains"], { superuser, err: "message" }));
        } catch {
            // next way, or none
        }
    }
    return null;
}

/* delegateTarget is the agent a delegation permission names: its
 * argument limit ^name$ (as agent-admin writes it), the limit itself
 * for another pattern, or "any agent" without one. */
function delegateTarget(p) {
    const re = p.args && p.args.agent;
    if (!re) return { any: true, text: "any agent" };
    const m = /^\^([a-z0-9-]+)\$$/.exec(re);
    return m ? { agent: m[1], text: m[1] } : { text: re, pattern: true };
}

/* handOffs is every delegation permission on the host: who may hand
 * over to whom, and what the gateway decides for it (§6). */
function handOffs() {
    if (!state.posture) return [];
    const out = [];
    for (const [name, data] of Object.entries(state.posture.agents)) {
        for (const p of data.permissions || []) {
            if (!globRe(p.server).test("agents") || !globRe(p.tool || "*").test("delegate")) continue;
            out.push({ from: name, to: delegateTarget(p), effect: permEffect(p, data, state.posture.control) });
        }
    }
    return out.sort((x, y) => x.from.localeCompare(y.from) || x.to.text.localeCompare(y.to.text));
}

const ROLE_TEXT = { triage: "triage", planner: "planner", fixer: "fixer" };

function roleOf(chain, agent) {
    const role = Object.keys(chain.agents).find(r => chain.agents[r] === agent);
    return ROLE_TEXT[role] || role || "";
}

function activityLink(a, text) {
    return el("a", { href: "#/activity/" + a.agent + "/" + a.id, class: "mono",
        onclick: ev => { ev.preventDefault(); cockpit.location.go(["activity", a.agent, a.id]); } },
        text || a.agent + " " + shortId(a.id));
}

/* chainRuns are the chain's recent runs: activities its triage agent
 * started itself (it is their root), newest first, each with the
 * activities handed over in it. */
function chainRuns(chain) {
    const triage = chain.agents.triage;
    const runs = state.activities.filter(a => a.agent === triage && (!a.root || (a.root.agent === triage && a.root.activity === a.id)))
        .sort((x, y) => String(y.started).localeCompare(String(x.started)));
    return runs.slice(0, RUNS_SHOWN).map(run => ({
        run,
        // The root is the activity's own statement: only the chain's
        // agents are taken at their word.
        steps: state.activities.filter(a => a !== run && Object.values(chain.agents).includes(a.agent) &&
                                            a.root && a.root.agent === triage && a.root.activity === run.id)
            .sort((x, y) => String(x.started).localeCompare(String(y.started))),
    }));
}

function flowView(name, chain) {
    const box = el("div", { class: "chain", id: "chain-flow-" + name });
    chain.order.forEach((agent, i) => {
        if (i > 0) box.append(el("span", { class: "sep" }, "→"));
        box.append(el("span", { class: "badge" }, agent, el("span", { class: "muted" }, " " + roleOf(chain, agent))));
    });
    if (chain.order.length === 0) box.append(el("span", { class: "muted" }, "Its triage agent is gone."));
    return box;
}

/* startedBy says what starts the chain: the units whose failure starts
 * its triage (its events, §15; agent-admin chain events), and chat or a
 * task, which always can. Nothing from an agent-admin that does not say. */
function startedBy(name, chain) {
    if (!chain.on_failure) return null;
    const units = chain.on_failure;
    return el("p", { id: "chain-started-" + name }, units.length
        ? ["Started when ", ...units.flatMap((u, i) => [i > 0 ? (i === units.length - 1 ? " or " : ", ") : "", el("span", { class: "mono" }, u)]),
            " fails, and from chat or a task."]
        : ["Started from chat or a task; no unit's failure starts it ",
            el("span", { class: "muted mono" }, "(agent-admin chain events " + name + " UNIT…)"), "."]);
}

function plannerSwitch(name, chain) {
    const on = chain.planner;
    const note = el("span", { class: "muted", id: "chain-note-" + name });
    const button = el("button", { id: "chain-planner-" + name }, on ? "Leave the planner out" : "Put the planner in");
    button.addEventListener("click", async () => {
        button.disabled = true;
        note.textContent = "";
        try {
            await admin(["chain", "planner", name, on ? "off" : "on"]);
            await tabs.chains.refresh();
        } catch (ex) {
            note.textContent = ex.message;
            note.className = "error-text";
            button.disabled = false;
        }
    });
    return el("p", null, el("span", { class: "badge " + (on ? "badge-ok" : "") }, on ? "planner on" : "planner off"), " ",
        el("span", { class: "muted" }, on
            ? "Triage hands over to the planner, which plans and snapshots; the fixer carries out the plan."
            : (chain.agents.planner ? "Triage hands over to the fixer directly; the planner agent stays, idle."
                : "Triage hands over to the fixer directly.")), " ", button, " ", note);
}

function runsView(chain) {
    const runs = chainRuns(chain);
    if (runs.length === 0) return el("p", { class: "muted" }, "No runs kept by its triage agent.");
    const body = el("tbody");
    for (const { run, steps } of runs) {
        const flow = el("div", { class: "chain" });
        steps.forEach((s, i) => {
            if (i > 0) flow.append(el("span", { class: "sep" }, "→"));
            flow.append(activityLink(s), " ", stateBadge(s.state));
        });
        if (steps.length === 0) flow.append(el("span", { class: "muted" }, "nothing handed over"));
        body.append(el("tr", { class: "chain-run", "data-id": run.id },
            el("td", null, activityLink(run)), el("td", null, stateBadge(run.state)),
            el("td", null, run.started ? relative(new Date(run.started)) : "–"), el("td", null, flow)));
    }
    return el("table", null, el("thead", null, el("tr", null, el("th", null, "Run"), el("th", null, "State"),
        el("th", null, "Started"), el("th", null, "Handed over"))), body);
}

function renderChains(chains) {
    const box = document.getElementById("chains");
    const names = chains ? Object.keys(chains).sort() : [];
    if (!chains) {
        box.replaceChildren(el("p", { class: "muted" }, "The chains cannot be read (agent-admin chains)."));
    } else if (names.length === 0) {
        box.replaceChildren(el("p", { class: "muted" }, "No chains. agent-admin chain create NAME makes one."));
    } else {
        box.replaceChildren(...names.map(name => {
            const chain = chains[name];
            return el("section", { class: "card", id: "chain-" + name },
                el("h2", null, "Chain " + name), flowView(name, chain), startedBy(name, chain) || "", plannerSwitch(name, chain),
                el("h3", null, "Recent runs"), runsView(chain));
        }));
    }

    const body = document.querySelector("#handoffs tbody");
    const rows = handOffs();
    body.replaceChildren(...(rows.length ? rows.map(h => el("tr", { "data-from": h.from, "data-to": h.to.agent || "" },
        el("td", null, h.from), el("td", { class: h.to.agent ? null : "mono" }, h.to.text),
        el("td", null, el("span", { class: "badge " + h.effect[1] }, h.effect[0]))))
        : [el("tr", null, el("td", { colspan: "3", class: "muted" },
            state.posture ? "No agent may hand over work." : "The agents' gateway data cannot be read (agent-admin show)."))]));
}

tabs.chains = {
    intervalMs: 10000,
    async refresh() {
        const [, chains] = await Promise.all([refreshState(), loadChains()]);
        renderChains(chains);
    },
};
