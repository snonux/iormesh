# Runbook for a shared live mesh

Use this when an operator wants to work in the browser or keep a
terminal and browser in sync. Follow the workflow in
[SKILL.md](../SKILL.md) and
[chapter 7](../../../guide/07-read-the-mesh.md).

## Choose the session

1. Check the installed controller with `iormeshctl tui -h`. Look
   for `-web`. Older release archives can predate the live controller.
2. Agree on the projects and controller. A live session checks tracer
   status, moves finished segments and builds immediately and every
   minute. By default it asks the controller's resolver for peer names.
   Use `-resolve-dns=false` to skip this. For a saved build alone use
   `iormeshctl open` or read `iormeshctl show`.
3. If the TUI is already serving the project, press `W` there and
   reuse its URL. Keep the URL off shared screens and out of messages
   and logs. Otherwise, in the operator's terminal, start one of

   ```sh
   iormeshctl tui -web -project shop -dist ./dist
   iormeshctl live -project shop -dist ./dist
   ```

   Use the actual signed directory. Add `-no-open` to suppress the
   browser launch. Without a project filter the controller can
   collect from the whole registry.

## Use the control center

Press `Ctrl+K` for actions and `:` for the command catalogue. From
**Hosts** use **Host commands** to prefill the host and project.
Search by command name. Down enters results. Use `j/k` to move,
`l` to open, `h` to go back and `i` to edit a field. Press `G`
to reach review. Read the quoted command and the indicated scope.
Use Escape to step back through menus and local view changes. It
cannot cancel a submitted job or revert a shared controller change.

- With **Run now**, review the result under **Activity**. Output is
  limited to the last 16 KiB. Use the CLI for complete exports.
- With **Send for terminal review**, tell the operator which fields
  to check. Press `W` then `v` in the TUI to inspect the draft or
  `x` to discard it. Review advanced fields too. A draft grants no
  approval. Keep passwords in the terminal.
- With **Copy command**, inspect the quoted line before using it
  locally. This is also how to start a separate controller session.

## Investigate a missing service

- Press `H` in the browser. Note the check time, state, version and
  ready count. `J` asks again without collecting. A stale browser or
  an old build cannot establish what is running.
- In the app mesh, note the busiest unknown destinations and the
  called ports on incoming lines. Use `p` to expand, `s` for one
  **Unknown**, and `b` for individual IPs. Check **local** details
  for the host. A DNS label leaves the call unresolved.
- Press `E` for observed destinations. Filter by caller, IP, name
  or port. DNS is a hint. Check the registry and the service owner's
  evidence before proposing a name. Workspace labels are local to
  the view. A database rule affects other builds and projects.
- Press `Ctrl+K` for collection by project or host. The confirmation
  names the scope. `A` shows the job and its output. Check for partial
  collection and use `U` for a pending build.
- For a stopped registered tracer, review the project, host, selector,
  flags and signed build. Apply the same host-change approval as for
  CLI deployment. Leave first installation and pod deployment to the
  respective runbooks. A missing name alone never warrants deployment.
- Press `T` to compare with the earlier build. Compare the same
  project set. Record any losses or incomplete coverage alongside
  the result. Return to live before taking an action.

## Leave it in a known state

Save the layout with `W` in the browser. Report the project set,
update interval and whether the controller is paused or running.
For a long session follow
[chapter 9](../../../guide/09-tracing-for-days.md).
To stop the UI, quit the TUI with `q` or interrupt `live` with Ctrl+C.
This leaves tracer sessions alone. Use the separate
[cleanup procedure](../../../guide/09-tracing-for-days.md#clean-up)
if requested.

## Check an application caller

When identity data is available, select the line and read coverage
before interpreting an account. Use `(` for scheme and `)` for outcome.
A claim alone proves no check. Look at missing rules and observations
without connections before explaining an empty list. Keep names and
IDs out of shared reports. To enable collection, follow the
[one-host trial](../../iormesh-identity/references/trial.md) with the
operator's reviewed rules. Compare counts to the application's request log.
