# Caller identity

Use this when an application knows the service account behind a request
but the TCP connection only tells you where it came from. It works with
Java libraries you can describe by exact method signature. It is off by
default. Start with one incoming request handler on a trial host.

Read [what goes into a trace](security/trace-data.md#caller-identities)
first. Treat a rules file like application code. Keep company rules
outside this repository. Never point a rule at a credential or a header.

For a new library, follow the
[library runbook](skills/iormesh-identity/references/library.md).
It includes a fillable template and a script for checking multiple
deployments. The [trial runbook](skills/iormesh-identity/references/trial.md)
covers rollout, troubleshooting and rollback.

## Try it locally

From a built checkout on Linux, run the synthetic example.

```sh
mage identityTest
rules=docs/skills/iormesh-identity/assets/demo.identity
bin/iormesh identity-check -rules "$rules" \
  -classpath agent/build/identity/demo.jar
bin/iormesh identity-check -rules "$rules" \
  -classpath agent/build/identity/fat.jar
```

The [example rules](skills/iormesh-identity/assets/demo.identity)
cover two versions of the same library. Look for `display: not used here`
in the first and `alternate: not used here` in the second. The first
can give only an opaque subject for a bearer call. The second can also
give a name.

## Write the rules

Use one UTF-8 file of up to 64 KiB with up to 128 uniquely named blocks.
Indent settings. A `#` starts a comment.

```text
version 1
scope request
  direction in
  method demo.Library handle (Ldemo/Library$Request;)V
  socket arg0.socket
  http-method arg0.getMethod()
  http-path arg0.getUri()

observe caller
  direction in
  method demo.Library$Signed <init> (Ldemo/Library$Request;)V
  outcome claimed
  type this.getScheme()
  type-map SIGNED=signed-header TOKEN=bearer BASIC=basic
  user this.getUser()
```

- A `scope` encloses one request or one attempt. Use the actual socket
  or both `local` and `remote` socket addresses. A forwarded address can
  name an entirely different host. If none are available, omit them.
  The optional HTTP fields describe the request.
- An `observe` contributes to the innermost open scope of the same
  direction on that thread. An incoming handler can make an outgoing
  call. A callback on a different thread cannot complete the observation.
  A constructor contributes only on successful return.
- Give the binary class name, method and JVM descriptor. Use `javap -s`
  on your library. Repeat `method` for alternative signatures across
  versions. Each exact target can appear only once. Use `optional` on
  its own line for a helper or front end some deployments lack.
- For `direction in`, use `outcome claimed` for an account read and
  `outcome checked` only for a check that signals failure by throwing.
  Repeat `rejected-on demo.Library$Denied` for refusal exceptions.
  Subclasses count. A method returning false still returned normally,
  so it is unsuitable as a check. Use `direction out` with `outcome sent`
  on the method that adds the identity. Wrap each retry separately.
- Supply `type` as a path or a constant such as `"bearer"`. A
  `type-map` normalizes scheme names. Use `user` for a readable name
  and `subject` for a stable ID. A later nonempty value replaces an
  earlier value of the same kind within the scope and scheme.
- Paths start at `this`, `return` or a zero-based argument such as
  `arg1`. Up to twelve steps may follow. Use `.field` for a field,
  `.getter()` for a public zero-argument getter and `["sub"]` for a
  string key in a map. For example, `return.getPayload()["sub"]`.
  Text values can be strings, enum names or UTF-8 byte arrays. A null
  stops the path. Other types and throwing accessors count as failures.
  The agent resolves accessors lazily. Module access can still prevent
  a private field read.

## Check the deployed jars

```sh
iormesh identity-check -rules shop.identity -classpath 'app.jar:lib.jar'
```

This reads declarations without running classes. It handles fat and
nested jars. The first declaration wins, multi-release overrides are
skipped and the archive budget is 512 MiB including expansion. Check
each deployed variant separately. A rule needs one fitting alternative.
A required mismatch gives `broken` and a failing exit status. Check the
reported descriptors. An unmatched optional rule says `not used here`.
A result of `fits` does not prove a method runs or its getter is safe.

## Enable on one host

For a local session, add `-identity-rules /opt/iormesh/lib/shop.identity`
to the usual `iormesh run` with `-spool` and `-agent`. Live attachment
requires the same mount namespace. For a preloaded agent, add
`,identity=/opt/iormesh/lib/shop.identity` to its `spool=...` options
and specify the same file on the tracer. See [Java attach](java-attach.md).

For a controller-managed project named `shop`, put `shop.identity`
beside the signed agent in your deployment directory. Sign the rules
separately with the pinned release key and matching release version.

```sh
iormeshctl sign -key /path/to/release.key -identity-rules dist/shop.identity
```

Include `-identity-rules /opt/iormesh/lib/shop.identity` in the
project's registry flags alongside the Java options. Use the installed
home if different. The regular deploy verifies and ships the pair of
rules and signature. Both the project basename and version must match.
Use `deploy -restart` to refresh a session whose flags have stayed the
same. A session restart alone cannot change a running agent's rules.
Restart the application JVM to change or remove its hooks.

Compare counts with the application's own request log before rolling
out. Check available rules, outcome and connection coverage in
[the views](visualization/view-model.md#caller-identities). At JVM
exit, check the agent's counters for missed scopes, failed extractions,
withheld values and dropped schemes. An absent scope cannot emit events.
Check the agent's unapplied rule list and offline check even if there
are no rows. A short stack can omit the handler entirely.
