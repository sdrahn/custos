- `agent-admin chat` shows control characters in what the agent sends
  (its text, tool names, approval links, error messages) in Go's quoted
  form, such as `\x1b`, and puts a `\` in front of a line of the agent's
  text that would look like one of the chat's own notes (two blanks and
  `[`). Before, they were printed as they came: an agent, or a tool's
  output it repeated, could send escape sequences to the terminal of
  whoever ran the chat (rewrite or hide lines, set the window title,
  write the clipboard) and forge lines such as `[approval] … approved`.
