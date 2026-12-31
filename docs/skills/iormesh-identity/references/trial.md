# Validate caller identity on one host

Start with a [checked draft](library.md). This example uses the `shop`
project on an already bootstrapped Linux host named `app1`, a Java app
and a controller with the same 0.10.0 release as the tracer and agent.
Substitute the approved host, project, paths and time window. Record
existing flags and keep the last reviewed rules and signature together
for rollback. No rule takes effect just by running the offline check.

## Before changing a host

Agree on which account fields may be collected, who may see the local
trace and how long it may be retained. The agent runs getters inside
the application. Treat rule changes as code changes. Review selectors,
module access and permissions. Stop if a value can be a secret.

Use the operator's usual signed release directory and pinned key. The
example assumes `work` names the private draft directory and the release
is in `dist`. Check the existing files before replacing anything. Run
the signing command at the operator's terminal. Never paste passwords
or private keys into a conversation.

```sh
cp "$work/shop.identity" dist/shop.identity
iormeshctl sign -key ~/.minisign/iormesh.key -identity-rules dist/shop.identity
iormeshctl verify dist/shop.identity
```

Check the project basename and signed version. Keep `shop.identity`
and `shop.identity.minisig` together. Both controller and tracer verify
the file. The installed file is readable by JVM users.

## Configure one canary

For a **new project** on the approved host, use the actual application
pattern. The tracer options come after the host name.

```sh
pattern='java -jar */shop.jar*'
iormeshctl add -project shop -pattern "$pattern" -java app1 \
  -duration 15m -identity-rules /opt/iormesh/lib/shop.identity
```

For an **existing project**, preserve its selector and flags. Edit only
the relevant entry in the controller registry, normally
`~/.iormesh/servers.yaml`. Retain the Java agent and spool flags and
add these two entries to its `flags` list.

```yaml
- -identity-rules
- /opt/iormesh/lib/shop.identity
```

Check the effective scope with `iormeshctl list`. Live attachment needs
a shared mount namespace. For a JVM preloaded with `-javaagent`, the
application owner must also add `,identity=/opt/iormesh/lib/shop.identity`
to its existing agent options and use the exact same file. Ensure the
rules are installed and readable before starting a preloaded JVM.

After approval, deploy only the selected project and host. A restart
interrupts the trace. It does not restart the application.

```sh
iormeshctl deploy -project shop -dist dist -restart app1
iormeshctl status -project shop app1
```

An installed agent retains the first rules it read. On a restart warning,
arrange an application restart with its owner. Changing even a comment
changes the digest. Wait for healthy service and matching configuration
before testing. Do not expand to other hosts on a mismatch.

## Compare expected and observed calls

Use the application's approved test traffic. Record the UTC window and
expected counts, including retries. Choose relevant cases from this list.

| Test case | Expected evidence |
| --- | --- |
| Open path with a declared user | `claimed` |
| Protected path with successful check | `verified` |
| Explicit denial, including a later policy check | `rejected` |
| A dependency fails during a check | `failed` |
| No account and complete incoming hooks | `none` |
| No evidence with a missing required hook | `unknown` |
| Client sends an identity | `sent` per observed attempt |

Wait for a segment to be published, then collect only from the trial host.
Set `from` and `to` to the actual RFC 3339 UTC bounds. The end is exclusive.

```sh
iormeshctl collect -project shop app1
iormeshctl build -project shop -resolve-dns=false
iormeshctl show health -project shop
iormeshctl query -project shop -host app1 -identity-summary \
  -from "${from:?set start UTC}" -to "${to:?set end UTC}"
```

For an unexpected row, narrow the raw query locally. Replace the scheme
and outcome as appropriate.

```sh
iormeshctl query -project shop -host app1 -event auth \
  -auth-type bearer -auth-outcome rejected -from "$from" -to "$to"
```

Compare with the application's own request counts for the same interval.
Each scheme counts separately. A merged connection prefers the incoming
side. Raw queries can show both ends. In the web mesh select a line or app
and use `(` for scheme and `)` for outcome. In the terminal, search service
or edge rows with `/`. Inspect **Called as** and **Calls as** separately.
Coverage counts connections with a name or ID. A reused connection can
carry many calls. A shared account does not identify a unique app.

## Resolve gaps before extending coverage

- **No rows** — verify the selected host, time, collected segments,
  Java agent, rules digest and handler execution. Review the agent's
  unapplied rule list at JVM exit. An unhooked scope emits nothing.
- **Unexpected claimed or unknown** — compare the deployed descriptor,
  loader and method path with the rule. Check missing rule names, a
  handoff to another thread and extraction failures. Keep required
  checks required. `none` is meaningful only for covered schemes.
- **ID without a name** — check the version's optional display helper.
  Preserve the opaque ID if that is all the library exposes.
- **Missing connection** — verify the real socket or local and remote
  addresses. Without them the join needs one unambiguous platform-thread
  socket inside the span. Split retries into attempts where possible.
  Keep ambiguous observations with their process.
- **Unexpected values or overhead** — stop rollout. Inspect the agent's
  missed, failed, withheld and dropped counters at JVM exit, as well as
  trace losses. Never broaden a selector to a raw credential.

## Roll back

Restore the previous signed rules and registry flags, or remove the
identity option from the project and any preloaded JVM configuration.
Keep other tracing options intact. Redeploy that project on the same
host and coordinate an application restart to replace the first agent's
hooks. Verify status and inspect a fresh time window. Earlier traces and
builds retain account data until handled under the retention policy.
