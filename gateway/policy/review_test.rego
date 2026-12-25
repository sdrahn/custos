# Which calls the gateway's approvers review after they ran (mcp-gateway's
# review obligation, R4): a bounded category's autonomous calls, no others.
package mcp.authz_review_test

import data.mcp.authz
import rego.v1

pp := {"sub": "agent-patch-pilot", "uid": 990, "groups": ["agent-patch-pilot"], "transport": "unix", "session_id": "s1"}

call(principal, server, tool) := {
	"principal": principal, "action": "tools.call",
	"resource": {"server": server, "kind": "tool", "name": tool}, "args": {}, "grants": [],
}

agents(cat_mode) := {"patch-pilot": {
	"mode": "supervised",
	"permissions": [
		{"server": "zypp", "tool": "list_*", "read_only": true, "category": "patch-errata"},
		{"server": "zypp", "tool": "patch", "category": "patch-errata"},
		{"server": "systemd", "tool": "restart_unit", "category": "config-lifecycle"},
		{"server": "fs", "tool": "write_file"},
	],
	"categories": {"patch-errata": {"mode": cat_mode, "envelope": {"windows": [{"days": ["sat"], "from": "02:00", "to": "04:00"}]}}},
}}

# A Saturday, 03:00 UTC: inside the category's window.
sat_0300 := time.parse_rfc3339_ns("2026-11-07T03:00:00Z")

review(agents, principal, server, tool) := d.obligations.review if {
	d := authz.decision with input as call(principal, server, tool)
		with data.mcp.agents as agents
		with data.mcp.rbac.bindings as {"users": {}, "groups": {}}
		with time.now_ns as sat_0300
}

decision(agents, server, tool) := d if {
	d := authz.decision with input as call(pp, server, tool)
		with data.mcp.agents as agents
		with data.mcp.rbac.bindings as {"users": {}, "groups": {}}
		with time.now_ns as sat_0300
}

test_bounded_autonomous_call_is_reviewed if {
	d := decision(agents("bounded"), "zypp", "patch")
	d.effect == "allow"
	d.obligations.review == true
}

test_others_are_not if {
	# Read-only, asked for (supervised category, other category), and
	# without a category.
	not decision(agents("bounded"), "zypp", "list_updates").obligations.review
	not decision(agents("supervised"), "zypp", "patch").obligations.review
	not decision(agents("bounded"), "systemd", "restart_unit").obligations.review
	not decision(agents("bounded"), "fs", "write_file").obligations.review
}

test_outside_the_window_asks_and_is_not_reviewed if {
	a := {"patch-pilot": object.union(agents("bounded")["patch-pilot"], {"categories": {"patch-errata": {
		"mode": "bounded",
		"envelope": {"windows": [{"days": ["sat"], "from": "02:00", "to": "04:00"}]},
	}}})}
	d := authz.decision with input as call(pp, "zypp", "patch")
		with data.mcp.agents as a
		with data.mcp.rbac.bindings as {"users": {}, "groups": {}}
		with time.now_ns as time.parse_rfc3339_ns("2026-11-04T10:00:00Z") # a Wednesday
	d.effect == "ask"
	not d.obligations.review
}

test_people_are_not_reviewed if {
	alice := {"sub": "alice", "groups": ["wheel"], "transport": "unix", "session_id": "s1"}
	not review(agents("bounded"), alice, "zypp", "patch")
}

# A permission that names a server only is one for each of its tools
# (agent-admin permissions accepts it): its calls are reviewed as well.
server_only(perm) := {"patch-pilot": object.union(agents("bounded")["patch-pilot"], {"permissions": [perm]})}

wanted(a, server, tool) if {
	authz.review_wanted with input as call(pp, server, tool)
		with data.mcp.agents as a
		with data.mcp.rbac.bindings as {"users": {}, "groups": {}}
		with time.now_ns as sat_0300
}

test_permission_without_a_tool_is_reviewed if {
	a := server_only({"server": "zypp", "category": "patch-errata"})
	wanted(a, "zypp", "patch")
	wanted(a, "zypp", "confirm_install")
}

test_permission_without_a_tool_names_its_server_only if {
	not wanted(server_only({"server": "zypp", "category": "patch-errata"}), "systemd", "restart_unit")

	# Read-only, and without a category: no review, as with a tool.
	not wanted(server_only({"server": "zypp", "category": "patch-errata", "read_only": true}), "zypp", "patch")
	not wanted(server_only({"server": "zypp"}), "zypp", "patch")
}
