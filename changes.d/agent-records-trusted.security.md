- `agent-admin readiness`, the demotion evaluator, the review queue and
  `agent-admin feedback` count an agent's journal records only when
  journald's trusted fields say the agent wrote them (its unit
  `agent@<name>.service`, or its OpenShell relay). Before, any local
  user could write records in an agent's name that counted toward its
  readiness for promotion, or offer a forged report for feedback.
