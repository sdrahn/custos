- `agent-admin COMMAND --help` prints the help only with `--help` (or
  `-h`) right after the command's name; elsewhere it is an error, and
  `agent-admin review` refuses an activity or call id that is not one.
  Cockpit's review buttons ("Fine", "Should not have run") and the
  report's feedback pass the agent's ids after `--`, and the readiness
  ignores a progress token whose parts are not ids. Before, an agent
  could name an activity `-h`, and Cockpit reported a review or feedback
  as recorded while agent-admin had only printed its help and nothing
  was recorded (a "Should not have run" did not demote the category).
