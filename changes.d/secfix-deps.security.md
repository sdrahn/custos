- The OpenTelemetry SDK that comes with the agent host is 1.47.0, which
  fixes GO-2026-6974 (an attribute length limit could be bypassed).
  It was the one reachable vulnerability the build accepted, until Go
  1.26; none is accepted now.
