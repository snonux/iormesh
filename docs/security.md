# Security & scope

The decisions it cites are in [decisions.md](decisions.md).

## Parts

This file is the index: each part below is its own file. Read the summaries,
then open only the part you need.

- [Access and trust boundaries](security/access.md) — read-only tracing, SSH,
  the registry, hostile servers and trace text, the live controller,
  command drafts, saved workspaces, host keys and expansion.
- [Signed tracer binary and sudo](security/sudoers.md) — bootstrap, signing,
  upgrade, deploy/status/ensure, what the tracer allows and refuses under sudo,
  the root-only file that lets confined sessions follow local peers, and what
  the checks give for a home other than `/opt/iormesh`.
- [The Java agent](security/java-agent.md) — the untrusted spool, live and late
  attach.
- [Trace data](security/trace-data.md) — bounded sessions, metadata only,
  redaction, the trace directory, sensitive traces, reverse DNS, prune
  and [caller identities](security/trace-data.md#caller-identities).
- [Following local peers](security/following.md) — what a local user
  can make a following session (`iormesh run`'s default on a host,
  and a deployed one where root allows it) do, and the limit on each.
- [Kubernetes](security/kubernetes.md) — the tracer pod's privileges, SELinux,
  scoping, staging, kubectl, the image, collection.
