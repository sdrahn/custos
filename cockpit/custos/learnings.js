/* Learnings tab (CONTRACT.md §9a, #388): the learnings a learner proposed
 * through the gateway's server knowledge, with the activities they rest
 * on (linked to the Activity tab, where their reports are), their age and
 * expiry; a person approves, rejects or expires each one through the root
 * bridge with agent-admin knowledge, recorded with their name. The store
 * is the knowledge server's alone (/var/lib/custos/knowledge, 0700): it
 * is read as root, so the tab shows learnings to administrators only.
 */
"use strict";

const LEARNING_STATES = {
    proposed: ["proposed", "badge-waiting"],
    approved: ["approved", "badge-ok"],
    expired: ["expired", ""],
    rejected: ["rejected", "badge-bad"],
};
// The order shown: what waits for a person first, then what agents find.
const LEARNING_ORDER = ["proposed", "approved", "expired", "rejected"];

/* loadLearnings is agent-admin knowledge list through the root bridge:
 * { entries } or { error }. */
async function loadLearnings() {
    try {
        return { entries: JSON.parse(await native(cockpit.spawn(["agent-admin", "knowledge", "list"], { superuser: "require", err: "message" }))) };
    } catch (ex) {
        return { error: ex && ex.problem === "access-denied"
            ? "The learnings are kept by the knowledge server alone: reading them needs administrative access (turn it on in Cockpit's top bar)."
            : "The learnings cannot be read (agent-admin knowledge): " + (((ex && ex.message) || String(ex)).replace(/^agent-admin: /, "").trim()) };
    }
}

function learningActivityLink(src) {
    return el("a", { href: "#/activity/" + src.agent + "/" + src.activity, class: "mono",
        onclick: ev => { ev.preventDefault(); cockpit.location.go(["activity", src.agent, src.activity]); } },
        src.agent + " " + shortId(src.activity));
}

/* feedbackText is what the person's feedback on a source said. */
function feedbackText(f) {
    if (!f) return "no feedback";
    const parts = Object.entries(f.hypotheses || {}).sort().map(([h, v]) => h + " " + v);
    if (f.plan) parts.push("plan " + f.plan.replace(/_/g, " "));
    if (f.executed) parts.push("carried out");
    return (parts.join(", ") || "feedback") + " — " + (f.by || "?") + (f.at ? ", " + relative(f.at) : "");
}

function sourcesView(e) {
    return el("ul", { class: "learning-sources" }, ...(e.sources || []).map(src =>
        el("li", { "data-activity": src.activity }, learningActivityLink(src),
            src.evidence && src.evidence.length ? el("span", { class: "muted" }, " evidence " + src.evidence.join(", ")) : "",
            el("span", { class: "muted" }, "; " + feedbackText(src.feedback)))));
}

function appliesText(to) {
    const parts = [];
    if (to && to.units && to.units.length) parts.push("units " + to.units.join(", "));
    if (to && to.playbooks && to.playbooks.length) parts.push("playbooks " + to.playbooks.join(", "));
    return parts.join("; ") || "–";
}

/* datesText: when it was proposed, decided, and until when agents find it. */
function datesText(e) {
    const parts = ["proposed by " + e.proposed_by + " " + relative(e.proposed)];
    if (e.decided_by) parts.push(e.state + " by " + e.decided_by + (e.decided ? " " + relative(e.decided) : ""));
    if (e.state === "approved" && e.expires) parts.push("agents find it until " + when(e.expires) + " (" + relative(e.expires) + ")");
    if (e.state === "expired" && e.expires && new Date(e.expires) <= new Date()) parts.push("its approval lapsed " + relative(e.expires));
    return parts.join(" · ");
}

/* learningDecisionView: the buttons a learning's state allows, as agent-admin
 * knowledge does: approve (or renew) a proposed, approved or expired
 * one; reject any but a rejected one, with a reason; expire an approved
 * one. */
function learningDecisionView(e) {
    if (e.state === "rejected") return el("p", { class: "muted" }, "Rejected" + (e.reason ? ": " + e.reason : "") + ". Agents never find it.");
    const reason = el("input", { type: "text", id: "learning-reason-" + e.id, placeholder: "Why (needed to reject)", size: "40" });
    const note = el("span", { class: "muted", id: "learning-note-" + e.id });
    const buttons = [];
    const act = (verb, label) => {
        const b = el("button", { id: "learning-" + verb + "-" + e.id }, label);
        b.addEventListener("click", async () => {
            const why = reason.value.trim();
            if (verb === "reject" && !why) {
                note.textContent = "Say why you reject it.";
                note.className = "error-text";
                reason.focus();
                return;
            }
            buttons.forEach(x => { x.disabled = true; });
            note.textContent = "";
            try {
                await admin(["knowledge", verb, e.id, ...(why ? ["--reason", why] : [])]);
                await tabs.learnings.refresh();
            } catch (ex) {
                note.textContent = ex.message;
                note.className = "error-text";
                buttons.forEach(x => { x.disabled = false; });
            }
        });
        buttons.push(b);
    };
    act("approve", e.state === "approved" ? "Approve again (90 more days)" : "Approve");
    act("reject", "Reject");
    if (e.state === "approved") act("expire", "Expire");
    return el("p", { class: "actions" }, reason, " ", ...buttons.flatMap(b => [b, " "]), note);
}

function learningView(e) {
    const [text, cls] = LEARNING_STATES[e.state] || [e.state, ""];
    const said = visibleText(e.text);
    return el("section", { class: "card learning", id: "learning-" + e.id, "data-state": e.state },
        el("p", null, el("span", { class: "badge " + cls }, text), " ", el("span", { class: "mono muted" }, e.id)),
        el("p", { class: "learning-text" }, said.text, " ", hiddenMark(said)),
        el("p", { class: "muted" }, "About: " + appliesText(e.applies_to)),
        el("p", { class: "muted" }, datesText(e)),
        el("h3", null, "Rests on"), sourcesView(e),
        learningDecisionView(e));
}

function renderLearnings(res) {
    const box = document.getElementById("learnings");
    const filter = document.getElementById("learnings-filter").value;
    if (res.error) {
        setTabCount("learnings", 0);
        box.replaceChildren(el("p", { class: "muted" }, res.error));
        return;
    }
    const entries = res.entries || [];
    setTabCount("learnings", entries.filter(e => e.state === "proposed").length);
    const shown = entries.filter(e => filter === "all" ? true : filter === "current" ? e.state === "proposed" || e.state === "approved" : e.state === filter)
        .sort((x, y) => LEARNING_ORDER.indexOf(x.state) - LEARNING_ORDER.indexOf(y.state) || String(x.proposed).localeCompare(String(y.proposed)));
    if (shown.length === 0) {
        box.replaceChildren(el("p", { class: "muted" }, entries.length === 0
            ? "No learnings. A learner (agent-admin create learner --template learner) proposes them from the outcomes you confirmed."
            : "None shown here: " + entries.length + " learning" + (entries.length === 1 ? "" : "s") + " in other states."));
        return;
    }
    box.replaceChildren(...shown.map(learningView));
}

let lastLearnings = { entries: [] };

document.getElementById("learnings-filter").addEventListener("change", () => renderLearnings(lastLearnings));

tabs.learnings = {
    intervalMs: 30000,
    async refresh() {
        lastLearnings = await loadLearnings();
        renderLearnings(lastLearnings);
    },
};
