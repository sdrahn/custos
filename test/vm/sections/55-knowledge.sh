# Learnings (CONTRACT.md §9a, #385): the gateway's server knowledge, run
# as custos-knowledge in mcpsrv_knowledge_t. A learner (kl) proposes from
# an outcome root confirmed; only approved learnings are found (kf); an
# agent without the permission (kn) is denied; SELinux denies nothing.

section Learnings
k_t0=$(date +%s)
cp /usr/share/custos/gateway/servers.d/knowledge.yaml /etc/mcp-gateway/servers.d/knowledge.yaml
check "the gateway offers the server knowledge" eventually 30 servers_have knowledge
check "custos-knowledge reads the journal (systemd-journal)" in_group custos-knowledge systemd-journal
check "its store is custos-knowledge's alone: /var/lib/custos/knowledge, 700" stat_is /var/lib/custos/knowledge custos-knowledge:custos-knowledge:700
for n in kl kf kn; do agent-admin delete "$n" >/dev/null 2>&1; done
agent-admin create kl --from "$(config kl "custos-test, knowledge")" >/dev/null
agent-admin create kf --from "$(config kf "custos-test, knowledge")" >/dev/null
agent-admin create kn --from "$(config kn "custos-test, knowledge")" >/dev/null
printf '%s\n' "- {server: custos-test, tool: probe, read_only: true}" "- {server: knowledge, tool: outcomes, read_only: true}" \
	"- {server: knowledge, tool: propose, read_only: true}" | agent-admin permissions kl >/dev/null
printf '%s\n' "- {server: knowledge, tool: search, read_only: true}" | agent-admin permissions kf >/dev/null
printf '%s\n' "- {server: custos-test, tool: probe, read_only: true}" | agent-admin permissions kn >/dev/null
check "the gateway lets kf search" eventually 20 bash -c "$(declare -f opa_decision opa_effect); [ \"\$(opa_effect kf search knowledge)\" = allow ]"
check "but not propose" bash -c "$(declare -f opa_decision opa_effect); [ \"\$(opa_effect kf propose knowledge)\" != allow ]"
check "and kn, without the permission, not search" bash -c "$(declare -f opa_decision opa_effect); [ \"\$(opa_effect kn search knowledge)\" != allow ]"

# kl's outcome: a report quoting the probe ("probe ok", verified).
a=$(run_activity kl "PROBE REPORT")
act=$(jq -r .id <<<"$a")
check "kl's activity reported" eventually 10 journal_has kl diagnosis.report ".AGENT_INVOCATION == \"$act\""
p=$(run_activity kl "PROPOSE kl $act")
check "a proposal is refused while no person confirmed the outcome" summary_has "$p" "no person confirmed the outcome"
agent-admin feedback kl "$act" --hypothesis h1=confirmed >/dev/null
p=$(run_activity kl "PROPOSE kl $act")
id=$(agent-admin knowledge list --state proposed | jq -r '[.[] | select(.proposed_by == "kl")][-1].id // empty')
check "with root's feedback, kl's learning is stored as proposed" test -n "$id"
[ -n "$id" ] || echo "    | kl: $(jq -r .summary <<<"$p" | head -c 400)"
check "it rests on kl's activity and root's feedback" bash -c \
	"agent-admin knowledge show '$id' | jq -e '.sources[0] | .activity == \"$act\" and .evidence == [\"e1\"] and .feedback.by == \"root\"' >/dev/null"
check "journal: knowledge.proposed, written by the server's account" eventually 10 bash -c \
	"journalctl -o json --all --no-pager --since '@$k_t0' SYSLOG_IDENTIFIER=custos-knowledge AGENT_EVENT=knowledge.proposed |
	 jq -e 'select(.AGENT_KNOWLEDGE == \"$id\" and .AGENT_NAME == \"kl\" and ._UID == \"$(id -u custos-knowledge)\")' >/dev/null"
if enforcing; then
	check "its file is labelled agent_knowledge_t" bash -c "ls -Z /var/lib/custos/knowledge/$id.json | grep -q agent_knowledge_t"
fi
# found_none <answer> <id>: the search answered, without an error, and
# not with the learning <id>. The runtime hands the tool's output on in
# JSON of its own, so it is not matched as it is.
found_none() { summary_has "$1" "done:" && ! summary_has "$1" '"error"' && ! summary_has "$1" "${2:-no learning was stored}"; }
s=$(run_activity kf "SEARCH custos-test.service")
check "kf finds no learning that is only proposed" found_none "$s" "$id"
found_none "$s" "$id" || echo "    | kf: $(jq -r .summary <<<"$s" | head -c 400)"
check "agent-admin knowledge approve" agent-admin knowledge approve "$id"
check "journal: knowledge.decided by root" eventually 10 bash -c \
	"journalctl -o json --all --no-pager --since '@$k_t0' AGENT_EVENT=knowledge.decided | jq -e 'select(.AGENT_KNOWLEDGE == \"$id\" and .AGENT_DECISION == \"approved\" and ._UID == \"0\")' >/dev/null"
s=$(run_activity kf "SEARCH custos-test.service")
# With no id, the placeholder keeps the check from passing.
check "approved, kf finds it" summary_has "$s" "${id:-no learning was stored}"
s=$(run_activity kn "SEARCH custos-test.service")
check "kn is not offered search" summary_has "$s" "not offered: knowledge__search"
check "a rejection needs a reason" not agent-admin knowledge reject "$id"
check "agent-admin knowledge expire" agent-admin knowledge expire "$id" --reason "functional test"
s=$(run_activity kf "SEARCH custos-test.service")
check "expired, kf no longer finds it" found_none "$s" "$id"
if enforcing; then
	k_avc=$(avc_since "$k_t0" | grep -E 'mcpsrv_knowledge_t|agent_knowledge_t|custos-knowled' || true)
	check "no SELinux denial for the knowledge server" test -z "$k_avc"
	[ -n "$k_avc" ] && sed 's/^/    | /' <<<"$k_avc" | head -20
else
	skip "no SELinux denial for the knowledge server (SELinux is not enforcing)"
fi
for n in kl kf kn; do agent-admin delete "$n" >/dev/null 2>&1; done
rm -f /etc/mcp-gateway/servers.d/knowledge.yaml
