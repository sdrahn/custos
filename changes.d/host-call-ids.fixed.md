- A model that repeats its tool-call IDs, as some OpenAI-compatible
  servers and chat templates do ("0", "call_0"), no longer gets an
  earlier call's result for a later call. Every tool call now has an ID
  the host gives it, so its own progress token and idempotency key at
  mcp-gateway; before, mcp-gateway answered a repeated identical call
  from the first one's result, or refused a different one, and the
  history sent back to the model paired the results with the wrong
  calls.
