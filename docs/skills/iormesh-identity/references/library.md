# Map a Java library to caller identity rules

Use this runbook to fill in a project's rules from approved local jars.
Work on Linux with the iormesh tracer binary and the JDK's `jar` and
`javap`. These steps read class declarations without launching the
application. Use the actual deployed builds. A recorded stack can omit
the handler and cannot tell you a method's descriptor or semantics.

## 1. Prepare a private draft

Set `skill` to this skill's directory. The example uses a checkout.
Choose a fresh location outside the repository. Copy an existing reviewed
file instead of the template when extending coverage.

```sh
skill="$PWD/docs/skills/iormesh-identity"
umask 077
work=$(mktemp -d)
cp "$skill/assets/PROJECT.identity.in" "$work/shop.identity"
printf 'Draft in %s\n' "$work"
```

The [template](../assets/PROJECT.identity.in) deliberately fails validation
until filled. The [complete example](../assets/demo.identity) doubles as
the test input for the Java agent and the tracer.

## 2. Find the boundaries

Ask the library owner which method encloses one request and where the
library exposes the account. In an approved source tree, follow that
call path. Record one row per method and deployed variant. The following
example uses the invented library built by `mage identityTest`.

```sh
cp1=agent/build/identity/demo.jar
cp2=agent/build/identity/fat.jar
jar tf "$cp1" | grep '^demo/'
javap -classpath "$cp1" -p -s demo.Library
javap -classpath "$cp1" -p -s 'demo.Library$Request'
javap -classpath "$cp1" -p -s 'demo.Library$Signed'
```

Copy the descriptor printed immediately below each method declaration.
Keep dots in the declaring class, slashes inside a descriptor,
the dollar sign for nested classes and the final return type. Quote
nested names in the shell. For a constructor write `<init>` in the
rules file. Arguments start at zero even on instance methods.

For separate jars, put dependencies on the same colon-separated
classpath in deployment order. For a fat jar, give the whole archive
to the checker. If `javap` cannot see the nested classes, use the
matching standalone library artifact or inspect a specific class file
in a private directory. Try the synthetic fat jar below.

```sh
unzip -p "$cp2" BOOT-INF/classes/demo/Library.class >"$work/Library.class"
javap -p -s "$work/Library.class"
```

## 3. Fill in the draft

For the example above, the completed template looks like this.

```text
version 1

scope request
  direction in
  method demo.Library handle (Ldemo/Library$Request;)V
  socket arg0.socket

observe caller
  direction in
  method demo.Library$Signed <init> (Ldemo/Library$Request;)V
  outcome claimed
  type this.getScheme()
  user this.getUser()
```

For your own library, replace both method lines, the socket path,
scheme and account path. Answer these questions before adding more.

- **Where is the request?** Pick the narrowest handler that contains
  the observation on the same thread. An asynchronous handoff breaks
  the link. Scope the receiving handler if it sees the identity there.
- **Which socket carries it?** Use the actual `java.net.Socket` or
  replace `socket` with both `local` and `remote` paths returning
  `InetSocketAddress` values. If neither is available, omit the
  endpoint fields. A forwarded address can identify an unrelated peer.
- **What can be read safely?** Start at `this`, `arg0`, another argument
  or `return`. Follow fields, public no-argument getters or string map
  keys. Use plain getters only. Check for network calls, mutation,
  blocking and sensitive values. End at a string, enum or UTF-8 byte
  array. Never select credentials, cookies, headers or raw tokens.
- **Is a check observable?** Start with `claimed`. Add a separate
  `checked` observation only when normal return means success. A boolean
  false return still counts as a normal return. List refusal exception
  classes with `rejected-on`. Other exceptions become `failed`. Include
  a later policy check if it can reject an already verified account.
- **Do the schemes agree?** Use a quoted constant for a single scheme
  or normalize an enum with `type-map SIGNED=signed-header TOKEN=bearer`.
  Use those exact names on later observations so they merge. The
  example's `check` block shows two signatures of the same check.
- **Is there only an ID?** Use `subject return.getPayload()["sub"]`
  only for a documented non-secret ID. Keep `user` empty until a
  safe display helper supplies it. Do not infer a name from another app.
- **Is it an outgoing request?** Use a separate `direction out` scope
  around one attempt and an outgoing observer with `outcome sent`.
  See `send`, `sign` and `wrapped` in the example. For a wrapper around
  several internal retries, a single observation covers the wrapper.
  An uncovered client contributes no identity.

Repeat `method` within one block for equivalent overloads. Each path
must make sense on every listed signature. Use separate blocks if
argument positions change. Each exact target can appear only once.
Use `optional` for intentionally absent helpers or front ends.

## 4. Check each deployment independently

```sh
export IORMESH_BIN="$PWD/bin/iormesh"
"$skill/scripts/check-variants.sh" \
  "$work/shop.identity" "$cp1" "$cp2"
```

With a release installation, put the tracer on PATH or set
`IORMESH_BIN` to its absolute path. Pass one classpath per deployment.
Here is an example with two releases of one application.

```sh
"$skill/scripts/check-variants.sh" "$work/shop.identity" \
  'v1/app.jar:v1/lib.jar' 'v2/service.jar'
```

The script runs the following check once per argument and returns
failure if any check failed.

```sh
iormesh identity-check -rules "$work/shop.identity" -classpath "$cp1"
```

- `fits` means the checker found a compatible declaration. It cannot
  prove a getter is safe or a method runs.
- `not used here` means an optional block did not fit. Confirm the
  helper or front end really is absent on that deployment.
- `broken` means stop before signing. Compare the actual descriptors
  with the draft, include missing dependencies and check argument
  positions, field types and public getter visibility. Run the entire
  matrix again. Combining different releases into one classpath can
  hide a mismatch because the first declaration wins.

Record the tested artifact versions, rule names, expected outcomes and
remaining gaps alongside the draft. Continue to the
[one-host trial](trial.md) after review.
