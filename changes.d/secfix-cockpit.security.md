- Cockpit: **Stop**, **Start** and **Restart** of an agent, and the
  restart after storing a credential, run on the agent's own units
  (`agent@<name>` or `agent-openshell@<name>`, as systemd has them).
  Before, the page took the unit names from the agent's own
  `/v1/status`, so a compromised agent could have an administrator stop
  or start any unit. For an agent of another host implementation, run
  by a unit of its own, the page shows the unit it names and offers no
  **Stop** or **Restart**.
- Cockpit: an activity is listed under the agent whose socket served
  it. Before, an agent could serve activities under another agent's
  name, so that feedback, a cancellation or the agent's account beside
  an approval went to the wrong agent.
- Cockpit: the *Audit* tab and *Decided today* show only journal
  records that journald attributes to an agent's unit, to root, to the
  knowledge server's account or to the gateway. Before, any local user
  could write records that showed up there, and enough of them to push
  the real ones out. Records of an agent that another host
  implementation runs in a unit of its own are not shown there.
- Cockpit: hidden and direction-changing characters are shown as
  `\uXXXX` also in a review item's arguments and tool name and in what
  the model read before a call, as they were in an approval's
  arguments.
- Cockpit: the cards of the *Approvals* and *Learnings* tabs stay in
  place when the tab refreshes: a new one comes last, and the buttons
  are held for half a second when a card came or went. Before, every
  refresh drew all cards anew, so a click could land on another call
  than the one aimed at, and a refresh took the focus from a reason
  being typed.
- Cockpit: the feedback form of a diagnosis report is made anew when
  the agent serves another report for the activity, and a verdict is
  not recorded when the report changed while the form was filled in.
  Before, a verdict could land on a hypothesis other than the one read.
- Cockpit: an activity's delegation chain is said to be the agents' own
  record. Before, the page said each link was checked twice, which it
  does not check itself.
- Cockpit: rendering an agent's response is bounded: a response longer
  than 256 KiB is shown as plain text, quotes and lists nest 20 deep,
  and a code span, link, bold or emphasis is at most 1000 characters.
  Before, a response could freeze the page or fail to render.
- Cockpit says "never (no window)" for a promoted category whose
  envelope has no window, where it said "always" or "at any time": the
  gateway's policy lets such a category act only with an approval, and
  `agent-admin promote` refuses the envelope.
