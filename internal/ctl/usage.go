package ctl

import (
	"fmt"
	"io"
)

// The full usage text iormeshctl help all prints, held to every subcommand and flag by
// TestUsageNamesEverySubcommandAndFlag. It is data, not code: four
// constants, one per section, so usage stays a one-line function (task
// qk4). They are constants, not an embedded file, because
// TestCtlPrintsAreTerminalSafe (internal/buildgate) passes a constant
// printed through fmt as it is, while a variable would have to go through
// safe, which quotes text holding newlines.

// usageSynopsis is the one-line synopsis of each subcommand.
const usageSynopsis = `usage:
  iormeshctl add -project NAME (-pattern GLOB | -listen-port N) [-java] [-stacks] [-home DIR] [-registry FILE]
                 HOST [TRACER-FLAG...]
  iormeshctl rm [-project NAME] [-registry FILE] [-store DIR] [-force] [K8S] HOST|POD
  iormeshctl collect [-project NAME]... [-registry FILE] [-store DIR] [-db FILE] [K8S] [HOST|POD...]
  iormeshctl deploy [-project NAME] [-registry FILE] [-dist DIR] [-key FILE] [-restart] [-at-once N]
                    [K8S] [-image IMG] [-selinux-type TYPE] [-selinux-level LEVEL]
                    [-attach-timeout D] (HOST|POD... | -all)
  iormeshctl bootstrap [-apply] [-registry FILE] [-dist DIR] [-key FILE] [-arch ARCH]
                       HOST...
  iormeshctl status [-project NAME]... [-registry FILE] [K8S] [HOST|POD...]
  iormeshctl ensure [-project NAME]... [-registry FILE] [-store DIR] [HOST|POD...]
  iormeshctl list [-registry FILE]
  iormeshctl source [-project NAME] [-rm] [-registry FILE] [DIR...]
  iormeshctl build [-project NAME]... [-store DIR] [-db FILE] [-builds DIR] [-routes FILE]
                   [-registry FILE] [-namespace NS] [-from T] [-to T] [-last DUR] [-resolve-dns]
  iormeshctl prune -older-than DUR [-project NAME]... [-store DIR] [-db FILE] [-apply]
  iormeshctl refresh [-project NAME]... [-registry FILE] [-store DIR] [-db FILE] [-builds DIR]
                     [-routes FILE] [-resolve-dns] [K8S] [HOST|POD...]
  iormeshctl show [VIEW] [-project NAME]... [-store DIR] [-db FILE] [-builds DIR] [-json] [-unresolved]
                  [-namespace NS] [-windowed]
      VIEW: summary (default) | services | edges | health | conversations
            | sequence [ID] | thread [SERVICE/THREAD] | processes
            | code [FUNCTION] | report
  iormeshctl open [-project NAME]... [-store DIR] [-db FILE] [-builds DIR]
                  [-namespace NS] [-windowed]
  iormeshctl live [-project NAME]... [-registry FILE] [-store DIR] [-db FILE] [-builds DIR]
                  [-routes FILE] [-resolve-dns] [-dist DIR] [-key FILE] [-no-open]
  iormeshctl tui [-project NAME]... [-store DIR] [-db FILE] [-builds DIR]
                 [-namespace NS] [-windowed] [-registry FILE] [-web] [-no-open]
                 [-dist DIR] [-key FILE] [-routes FILE] [-resolve-dns] (needs a terminal)
  iormeshctl expand [-project NAME]... [-registry FILE] [-store DIR] [-db FILE] [-hops N] [-json]
                    [-apply [-dist DIR] [-key FILE]]
  iormeshctl query [-project NAME]... [-store DIR] [-db FILE] [-from T] [-to T]
                   [-window-segments] [-host GLOB] [-app GLOB] [-thread GLOB]
                   [-conn ID [-follow]] [-file GLOB] [-method GLOB] [-ref REF]
                   [-event KIND] [-pid PID] [-identity-summary]
                   [-auth-type SCHEME] [-auth-outcome OUTCOME]
                   [-errno NAME|N] [-otel-trace ID] [-frames] [-max-bytes N]
  iormeshctl services [list] [-db FILE] [-project NAME] [-paths]
  iormeshctl services edges [-db FILE] [-project NAME] [-from NAME]
  iormeshctl services name [-db FILE] [-port N] HOST-GLOB SERVICE
  iormeshctl services rules [-db FILE]
  iormeshctl services unname [-db FILE] RULE-ID
  iormeshctl routes discover [-registry FILE] [-cluster NAME] [-namespace NS]... [-db FILE]
                            [-ingress-service NS/NAME]
  iormeshctl verify [-key FILE] FILE...      (FILE.minisig next to each)
  iormeshctl sign -key SECRET-KEY [-version V] (DIR | -identity-rules FILE)
  iormeshctl keygen -key SECRET-KEY [-pub PUBLIC-KEY]
  iormeshctl completion [-no-descriptions] bash|zsh|fish|powershell
  iormeshctl version
`

// usageCommands is the paragraph on the default paths and what each
// subcommand does beyond its synopsis.
const usageCommands = `
All of iormeshctl's files lie in one directory, ~/.iormesh, or the one the
environment variable IORMESH_HOME names (docs/decisions.md #79): the
registry servers.yaml, the pinned release key minisign.pub, the service
database services.db, the trace store store/ (<project>/<host>/) and the
build outputs builds/ (<project>[+<project>...]/graph.json, model.json,
report.json and sites/<run>/index.html, one site folder per run, kept until
deleted). The flags win over it. dist/ defaults to ./dist. add -home names
the directory that holds everything of the tracer on that host (default
/opt/iormesh); IORMESH_HOME does not change it. add -java turns on the
Java agent: it adds the -spool and -agent a project needs, in that home.
add -stacks records the function, file and line behind each call of Go,
Rust, C, C++, Python, Ruby and Bash programs (it adds -native-stacks).
source names the directories on this machine that hold a project's source
code; without DIR it lists them, with -rm it forgets them. The next build
finds the traced functions in it: show code prints the calls a process
made its I/O from, show code FUNCTION (a glob) those functions with their
callers and source, and open and tui show the same. The source is read
here only, and copied into the build's model.json and site.
open prints the newest site's
path and opens it with xdg-open (open on macOS) when there is one.
deploy only upgrades a tracer already installed on the host
(docs/decisions.md #1); deploy -all takes every registered
host and pod entry. bootstrap is the first install of registered
hosts: it prints the exact steps (for -arch, default amd64) and contacts
nothing, or with -apply runs them over ssh with sudo -n. iormeshctl needs
the SSH user to have sudo without a password on every host, and never
creates, changes or removes a sudoers file (docs/decisions.md #78).
sign -identity-rules FILE signs one reviewed PROJECT.identity file. sign
signs the release builds in DIR (an unpacked release archive or dist/)
with your own minisign secret key (mode 0600, password from
$IORMESH_MINISIGN_PASSWORD or the terminal, never echoed), each at
-version (default this iormeshctl's), which must be its own stamp;
verify, deploy and bootstrap then accept them under your pinned key.
keygen makes that key pair without a terminal: the secret key at -key,
encrypted with $IORMESH_MINISIGN_PASSWORD (required, not empty), the
public key at -pub (default the pinned key path), both new files 0600,
missing directories 0700; it never replaces a file and never prints the
password or the secret key.
completion prints the script that completes subcommands, flags, projects,
hosts and other values with TAB. fish: iormeshctl completion fish >
~/.config/fish/completions/iormeshctl.fish; bash (needs the bash-completion
package): source <(iormeshctl completion bash) in ~/.bashrc; zsh:
source <(iormeshctl completion zsh) in ~/.zshrc, after compinit.
status asks every target's tracer (sudo iormesh status, or
iormesh ready -status in a pod) and prints one row per project; list
prints the registry. ensure, per host (every registered host and pod
entry without HOST|POD), starts again every session that ended on its own (duration,
targets gone, error, reboot, crash), never one stopped with iormesh
stop, then collects; a disk_limit end restarts only once the collect
emptied its ready/. It never upgrades and starts no project the host
never ran, so it is safe from a timer (docs/architecture.md). In a pod
entry's pods it starts the next debug tracer, as deploy does, where
the last one was killed (a non-zero exit), never one that exited 0
(stopped on purpose), then collects. collect without HOST collects every registered host; rm
stops, syncs off and uninstalls before it unregisters, and refuses to
uninstall over traces it could not sync unless -force. build (and
refresh, which is collect then build) merges every project in the store
without -project and exits 1 when it had to leave a damaged segment
out. Both commands ask the local resolver for peer names by default.
Use -resolve-dns=false to skip lookups and ignore the DNS cache.
tui -web shares the live controller. W opens activity and the private URL.
live runs status and refresh on startup and every minute until Ctrl-C.
Its private local URL allows deployment to registered hosts. Keep it
private. Use -no-open to print the URL without opening the browser.
show, open and tui read a build and
never the segments: -project picks the build of exactly those projects
(default: of every project in the store, which -store names), as build
-project wrote it; -db is accepted and unused. build -namespace NS
keeps only the sessions of pods in Kubernetes namespace NS (and the
services and edges their connections make) and writes
<project>[+<project>...]@NS/, which show, open and tui -namespace NS
read. build -from, -to (T as query's) or -last DUR builds only the
segments whose time range overlaps that window, into
<project>[+<project>...][@NS]~window/, which show, open and tui
-windowed read (its site and TUI title name the window); the full
build stays. Its services and edges are
the connections seen in the window (a connection open across it shows
its whole lifetime), not the database's whole history. prune lists the
store's segment files whose range ended more than DUR ago and deletes them only
with -apply, which first has the service database forget them (their
request counts, and the connections seen only in them; naming rules stay)
and deletes nothing when that fails; it never touches a file it cannot
parse as a segment, a dot file or a symlink, and nothing is ever pruned on
its own. -ref on query is a
conversation step's ref from show sequence. expand lists the unresolved peers of the
store's merged mesh against the registry's expand: allowlist, hop limit
(-hops, default 1) and max_nodes; it contacts no server and deploys
nothing unless -apply, which registers each candidate (one per address,
bound to its listening port) and deploys to it as deploy does; one
-apply is one round: refresh and expand -apply again for the next.
query -identity-summary counts caller identities and prefers incoming
observations when both ends are traced. Filter by scheme with -auth-type
and by outcome with -auth-outcome. Use -event auth for the raw events.

query reads the store as build does and writes the matching
events as schema NDJSON, at most -max-bytes (default 1 MiB) of it; a cut
slice ends in a truncation record. T is RFC 3339, YYYY-MM-DDTHH:MM:SS[.frac]
UTC, or HH:MM:SS[.frac] UTC on the one UTC date the store's segments
start on — refused when they start on more than one, for build and
query alike: give the date then; -to is exclusive. query echoes the
resolved window on stderr. A window is exact: query reads the whole
store and cuts the events to it. -window-segments reads only the
segments whose range overlaps the window, as build -from/-to does —
faster on a large store, not exact: an event inside it
written over a minute after -to is missed, a connection opened before
those segments keeps its host-local id, and -app, -file and -follow see
only them. Filters AND; -event takes a schema kind, -errno a Linux errno
name or number, -otel-trace a W3C trace id. The GLOBs are Go path.Match
patterns: '*' stops at '/', so -file matches the whole path
('/tmp/*/billing.crt', not '*billing.crt*'); a -file glob that matched
no path but a path's last element says so on stderr. java.stack holds
method ids; -frames ends each line with a Java stack in java_frames, its
frames (class#method(file:line), innermost first) from the methods tables,
an id they lack as method#ID; such a line is a schema event plus that one
member. A line with a stack of another language ends in code_frames
instead, function(file:line); -method matches those functions too.
`

// usagePods is the paragraph on Kubernetes targets (docs/milestones.md M7).
const usagePods = `
POD is a registry pods: entry, <cluster>/<namespace>/<pod> or
<cluster>/<namespace>/<selector>; K8S is -context CTX -namespace NS,
overriding the entry's (-context may only restate its cluster's; rm
and a collect or refresh of every target take neither). A selector
reaches every running pod it matches; each pod is collected into
<project>/pod-<uid>/, pinned in the host pins beside -db. deploy
starts a debug container (iormesh run -linger) in each prepared pod,
or checks a sidecar, with the pinned image; rm collects a pod entry
once more and unregisters it, leaving its tracer running.
-selinux-type and -selinux-level set a minimal-profile debug tracer's
SELinux type and MCS level over the registry's (empty omits the field).
`

// usageRoutes is the paragraph on the route map (decision #15).
const usageRoutes = `
The route map (decision #15) is ~/.iormesh/routes.yaml (fqdn ->
ingress -> service -> workload, and services with their ClusterIPs and
endpoints), private like the registry; routes discover reads a
registered cluster's Ingresses, Traefik IngressRoutes, Services,
EndpointSlices, pods and ReplicaSets with kubectl get (read-only) into
routes-discovered.json beside the database. build reads both, the file
winning, and prints the routed edges; it never runs kubectl.
`

// usage prints the full usage text to w. fmt.Fprint puts no space
// between two string operands, so the sections join as written.
func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, usageSynopsis, usageCommands, usagePods, usageRoutes)
}
