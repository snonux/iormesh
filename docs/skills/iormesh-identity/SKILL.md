---
name: iormesh-identity
description: "Map a Java library to iormesh caller identity rules. Use for filling in PROJECT.identity, checking deployed jars and signatures, planning a trial, or diagnosing missing callers, checks and connection coverage."
---

# Configure Java caller identity

Use the [library runbook](references/library.md) for rule authoring and
the [trial runbook](references/trial.md) for validation or rollback.
Both work from a copy of this folder. The minimum version is 0.10.0.

## Start with the requested scope

- For offline work, establish the project, approved local jars by
  deployment, direction, intended schemes and allowed account fields.
  Reuse supplied facts. No host access is needed to draft rules.
- For an existing trace, establish the project, time window and which
  outputs may leave the machine. Keep identities and internal class names
  local unless the operator authorizes sharing. Use sanitized counts when
  the operator wants guidance only.
- Follow the main iormesh skill's approval procedure when using it.
  Separate local edits from signing, contacting hosts and JVM restarts.
  Do not turn a request for a draft into a deployment.

## Build evidence for each rule

Start with the [fillable template](assets/PROJECT.identity.in).
Use the [tested example](assets/demo.identity) to extend it. Preserve
existing reviewed blocks. Work outside the checkout on private files.
Record which jar and exact descriptor support each selector. If the
library cannot establish an outcome, leave the claim at its actual
strength. Never request headers, tokens, passwords or signing secrets.

Check every intended deployment with the
[variant checker](scripts/check-variants.sh). For a required mismatch,
report the failed block and available signatures. Resolve it from
declarations and documented semantics. Do not mark a check optional just
to make the command pass.

## Hand back the result

Give the local file path, a summary of changes, the check result per
deployment and the remaining uncertainties. Distinguish offline fits
from observed calls. For a trial, include counts by scheme and outcome,
coverage, missing hooks and unlinked observations. Explain any discrepancies
and give the rollback procedure. Stop at the agreed scope.
