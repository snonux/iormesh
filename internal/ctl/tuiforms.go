package ctl

import (
	"slices"

	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/shellcomp"
	"git.buetow.org/iormesh/internal/tui"
)

// The control center's table (decision #89): every subcommand as a form,
// grouped and ordered as the overview (help.go) lists them. Labels and
// helps are written for a person who does not know the flag; what the
// flag's own help says is one `SUBCMD -h` away. TestFormsCoverEveryFlag
// holds the table to the command table and the flag sets, so a new
// subcommand or flag cannot stay out of the TUI.

// The menu's headings.
const (
	groupSetUp   = "Set up a host"
	groupTrace   = "Trace"
	groupLook    = "Look at the mesh"
	groupGrow    = "Grow and tidy it"
	groupRelease = "Release files"
	groupHelp    = "Help"
)

// Fields several forms share. The paths are folded: they are filled in
// from the tui's own flags, and hardly anyone else changes them.
func registryField() tui.Field {
	return tui.Field{Flag: "registry", Label: "Registry file", Help: "The file that lists the hosts.",
		Default: "~/.iormesh/servers.yaml", Advanced: true}
}

func storeField() tui.Field {
	return tui.Field{Flag: "store", Label: "Trace store", Help: "The directory the collected traces are in.",
		Default: "~/.iormesh/store", Advanced: true}
}

func dbField() tui.Field {
	return tui.Field{Flag: "db", Label: "Service database", Help: "The file that holds the services and their names.",
		Default: "~/.iormesh/services.db", Advanced: true}
}

func buildsField() tui.Field {
	return tui.Field{Flag: "builds", Label: "Build directory", Help: "The directory the built meshes are in.",
		Default: "~/.iormesh/builds", Advanced: true}
}

func dnsField() tui.Field {
	return tui.Field{Flag: "resolve-dns", Label: "Look up DNS names", Kind: tui.Bool, DefaultOn: true,
		Help: "Send peer IPs to the local resolver. Cache names beside the database for the site and TUI."}
}

func routesField() tui.Field {
	return tui.Field{Flag: "routes", Label: "Route map", Help: "A file that says which Ingress leads where.",
		Default: "routes.yaml beside the registry", Advanced: true}
}

func distField() tui.Field {
	return tui.Field{Flag: "dist", Label: "Release directory", Default: "./dist", Advanced: true,
		Help: "The directory with the signed tracer builds, from where the TUI was started."}
}

func pinnedKeyField() tui.Field {
	return tui.Field{Flag: "key", Label: "Public key", Default: "~/.iormesh/minisign.pub", Advanced: true,
		Help: "The public key the builds must be signed with."}
}

// projectsField takes several projects, projectField one.
func projectsField(help string) tui.Field {
	return tui.Field{Flag: "project", Label: "Projects", Kind: tui.Words, Source: tui.SourceProjects,
		Help: help, Default: "all projects"}
}

func projectField(help, empty string) tui.Field {
	return tui.Field{Flag: "project", Label: "Project", Source: tui.SourceProjects, Help: help, Default: empty}
}

func targetsField(help, empty string) tui.Field {
	return tui.Field{Label: "Hosts", Kind: tui.Words, Source: tui.SourceTargets, Help: help, Default: empty}
}

// k8sFields are -context and -namespace of the commands that reach pods.
func k8sFields() []tui.Field {
	return []tui.Field{
		{Flag: "context", Label: "kubectl context", Advanced: true, Default: "the registered cluster's",
			Help: "Only for pod entries."},
		{Flag: "namespace", Label: "Pod namespace", Advanced: true, Default: "the entry's",
			Help: "Only for pod entries."},
	}
}

func fields(fs ...tui.Field) []tui.Field { return fs }

func with(fs []tui.Field, more ...tui.Field) []tui.Field { return slices.Concat(fs, more) }

// tuiCommands is the whole table.
func tuiCommands() []tui.Command {
	return slices.Concat(setUpForms(), traceForms(), lookForms(), growForms(), releaseForms(), helpForms())
}

func setUpForms() []tui.Command {
	return []tui.Command{
		{Name: []string{"add"}, Group: groupSetUp, Title: "Add a host", Hosts: true,
			Help: "Registers a host and what to trace on it. Nothing is contacted or installed yet.",
			Fields: fields(
				tui.Field{Label: "Host", Required: true, Source: tui.SourceTargets,
					Help: "The name you reach it by with ssh, such as app1 or admin@app1.example.org."},
				tui.Field{Flag: "project", Label: "Project", Required: true, Source: tui.SourceProjects,
					Help: "A name for what belongs together, such as shop. Hosts of one mesh share it."},
				tui.Field{Flag: "pattern", Label: "Command line", Default: "goes by the port",
					Help: "Which processes to trace: a pattern that fits their whole command line, such as *orders*. " +
						"Fill in this or the port below."},
				tui.Field{Flag: "listen-port", Label: "Or listens on port", Default: "goes by the command line",
					Help: "Trace whichever process listens on this TCP port, instead of a pattern."},
				tui.Field{Flag: "java", Label: "It is a Java program", Kind: tui.Bool,
					Help: "Also records which Java code made each call."},
				tui.Field{Flag: "stacks", Label: "Record its code", Kind: tui.Bool,
					Help: "Also records which function and line made each call: Go, Rust, C, C++, Python, Ruby, Bash."},
				tui.Field{Flag: "home", Label: "Directory on the host", Advanced: true, Default: "/opt/iormesh",
					Help: "Where the tracer and its traces live on that host."},
				tui.Field{Label: "Tracer flags", Kind: tui.Words, Advanced: true, Default: "none",
					Help: "Extra flags for iormesh run on the host, such as -duration 24h."},
				registryField())},
		{Name: []string{"bootstrap"}, Group: groupSetUp, Title: "Install the tracer (the first time)", Hosts: true,
			Help: "Lists the steps that install the signed tracer over ssh. Nothing happens until you go ahead " +
				"with them; they need sudo without a password there.",
			Apply:   "apply",
			Confirm: "Install the tracer on these hosts, with sudo?",
			Fields: fields(
				tui.Field{Label: "Hosts", Kind: tui.Words, Source: tui.SourceTargets, Required: true,
					Help: "Registered hosts, one or more."},
				tui.Field{Flag: "apply", Label: "Go ahead at once", Kind: tui.Bool,
					Help: "Installs right away instead of listing the steps first."},
				tui.Field{Flag: "arch", Label: "CPU", Kind: tui.Choice, Choices: []string{"amd64", "arm64"},
					Default: "read from the host, amd64 in the list", Advanced: true, Help: "The hosts' CPU."},
				distField(), pinnedKeyField(), registryField())},
		{Name: []string{"deploy"}, Group: groupSetUp, Title: "Start tracing, or upgrade the tracer", Hosts: true,
			Help: "Brings the tracer on the hosts up to date and starts their projects. " +
				"What already runs unchanged is left alone.",
			Fields: with(with(fields(
				targetsField("One or more, or switch on every host below.", "none"),
				tui.Field{Flag: "all", Label: "Every host", Kind: tui.Bool,
					Help: "All that are registered, instead of the ones above."},
				projectField("Start only this project.", "every project of the hosts"),
				tui.Field{Flag: "restart", Label: "Restart what runs", Kind: tui.Bool,
					Help: "Also restarts a project that already runs with the same settings."},
				tui.Field{Flag: "at-once", Label: "Hosts at a time", Default: "8", Advanced: true,
					Help: "How many hosts to work on at once."},
				distField(), pinnedKeyField(), registryField()), k8sFields()...),
				tui.Field{Flag: "image", Label: "Pod tracer image", Default: "the registered one", Advanced: true,
					Help: "Only for pod entries: the tracer's image, pinned by digest."},
				tui.Field{Flag: "attach-timeout", Label: "Pod attach timeout", Default: k8s.DefaultAttachTimeout.String(),
					Advanced: true, Help: "Only for pod entries: how long a tracer may take to attach, such as 5m."},
				tui.Field{Flag: "selinux-type", Label: "Pod SELinux type", Default: "the registered one",
					Advanced: true, Help: "Only for pod entries."},
				tui.Field{Flag: "selinux-level", Label: "Pod SELinux level", Default: "the registered one",
					Advanced: true, Help: "Only for pod entries."})},
		{Name: []string{"list"}, Group: groupSetUp, Title: "Print the registered hosts",
			Help:   "The registry as a table: hosts, projects, what they trace. 8 shows the same, with their state.",
			Fields: fields(registryField())},
		{Name: []string{"source"}, Group: groupSetUp, Title: "Say where the source code is",
			Help: "Names the directories on this machine that hold a project's source, so that 0 can show the code " +
				"of the traced functions and open it in your editor. Rebuild the mesh to see it.",
			Fields: fields(
				projectField("Whose source it is.", "lists what is named"),
				tui.Field{Label: "Directories", Kind: tui.Words, Default: "lists what is named",
					Help: "Such as ~/src/shop, one or more."},
				tui.Field{Flag: "rm", Label: "Forget them", Kind: tui.Bool,
					Help: "Takes these directories back, or all of the project's. No file is touched."},
				registryField())},
		{Name: []string{"rm"}, Group: groupSetUp, Title: "Remove a host", Hosts: true,
			Help: "Stops tracing, collects what is left, uninstalls the tracer and forgets the host. " +
				"With a project, only that one goes.",
			Confirm: "Stop and remove it?",
			Fields: with(fields(
				tui.Field{Label: "Host", Required: true, Source: tui.SourceTargets, Help: "The host to remove."},
				projectField("Remove only this project of it.", "the whole host"),
				tui.Field{Flag: "force", Label: "Even if traces are lost", Kind: tui.Bool,
					Help: "Uninstalls even when the last traces cannot be collected. They are gone then."},
				storeField(), registryField()), k8sFields()...)},
	}
}

func traceForms() []tui.Command {
	return []tui.Command{
		{Name: []string{"status"}, Group: groupTrace, Title: "Ask the hosts for their state",
			Help: "One line per host and project: is it tracing, since when, how much is there to collect. " +
				"8 shows the same.",
			Fields: with(fields(targetsField("Ask only these.", "every host"),
				projectsField("Ask only about these."), registryField()), k8sFields()...)},
		{Name: []string{"refresh"}, Group: groupTrace, Title: "Collect the traces and rebuild the mesh", Build: true, Hosts: true,
			Help: "Fetches what the hosts traced since the last time and builds the mesh from it. " +
				"The one to run again and again.",
			Fields: with(fields(targetsField("Collect only from these; the mesh is built from all there is.", "every host"),
				projectsField("Collect and build only these."),
				storeField(), dbField(), buildsField(), routesField(), registryField(), dnsField()), k8sFields()...)},
		{Name: []string{"collect"}, Group: groupTrace, Title: "Only collect the traces", Hosts: true,
			Help: "Fetches what the hosts traced, without building the mesh.",
			Fields: with(fields(targetsField("Collect only from these.", "every host"),
				projectsField("Collect only these."),
				storeField(), dbField(), registryField()), k8sFields()...)},
		{Name: []string{"build"}, Group: groupTrace, Title: "Only rebuild the mesh, or a part of it", Build: true,
			Help: "Builds the mesh from collected traces and looks up peer names by default. " +
				"With a time window it builds only that part, beside the full one.",
			Fields: fields(projectsField("Build only these."),
				tui.Field{Flag: "last", Label: "Only the last", Default: "everything",
					Help: "How far back, such as 30m or 2h."},
				tui.Field{Flag: "from", Label: "Or from", Default: "the start",
					Help: "A time in UTC: 14:30:00, or 2026-01-31T14:30:00."},
				tui.Field{Flag: "to", Label: "To", Default: "the end", Help: "A time in UTC, as above."},
				tui.Field{Flag: "namespace", Label: "Only this namespace", Default: "everything", Advanced: true,
					Help: "Only the pods of this Kubernetes namespace."},
				storeField(), dbField(), buildsField(), routesField(), registryField(), dnsField())},
		{Name: []string{"ensure"}, Group: groupTrace, Title: "Restart what stopped by itself, and collect", Hosts: true,
			Help: "Starts tracing again where it ended by itself (a reboot, a crash, its time was up), " +
				"never where you stopped it, then collects. Made to run from a timer.",
			Fields: fields(targetsField("Look only at these.", "every host"),
				projectsField("Look only at these."), storeField(), registryField())},
	}
}

// readFields are the flags that choose a build to read.
func readFields() []tui.Field {
	return fields(projectsField("The build of exactly these projects."),
		tui.Field{Flag: "windowed", Label: "The time window", Kind: tui.Bool,
			Help: "The last build of a time window, instead of the full one."},
		tui.Field{Flag: "namespace", Label: "Of this namespace", Default: "the whole mesh", Advanced: true,
			Help: "The build of one Kubernetes namespace."},
		storeField(), dbField(), buildsField())
}

func lookForms() []tui.Command {
	return []tui.Command{
		{Name: []string{"tui"}, Group: groupLook, Title: "Show another build here", Opens: true,
			Help: "Loads the mesh of other projects, of a time window or of a namespace into these screens.",
			Fields: with(readFields(), registryField(),
				tui.Field{Flag: "web", Kind: tui.Bool, Label: "Live web UI at startup", Help: "Use iormeshctl tui -web at startup."},
				tui.Field{Flag: "no-open", Kind: tui.Bool, Label: "Keep URL in terminal", Help: "Do not open a browser on startup."}, distField(), pinnedKeyField(), routesField(), dnsField())},
		{Name: []string{"open"}, Group: groupLook, Title: "Open the mesh in the browser",
			Help:   "Opens the graphical site of the last build, or prints where it is.",
			Fields: readFields()},
		{Name: []string{"live"}, Group: groupLook, Title: "Watch the mesh in the browser",
			Help: "Check hosts, collect and build every minute. Stop with x on the output screen. Keep the URL private.",
			Fields: fields(projectsField("Only check and refresh these projects."), dnsField(),
				tui.Field{Flag: "no-open", Kind: tui.Bool, Label: "Print URL only", Help: "Do not open the browser."},
				registryField(), storeField(), dbField(), buildsField(), routesField(), distField(), pinnedKeyField())},
		{Name: []string{"show"}, Group: groupLook, Title: "Print a view as text",
			Help: "The mesh as plain text or JSON, to read, search or save in a file.",
			Fields: with(fields(
				tui.Field{Label: "View", Kind: tui.Choice, Choices: showViews, Required: true, First: true,
					Help: "What to print."},
				tui.Field{Label: "Which one", First: true, Default: "sequence: the newest; thread, code: a list",
					Help: "Only for sequence (a conversation's ID), thread (SERVICE/THREAD) and code (a function)."},
				tui.Field{Flag: "json", Label: "As JSON", Kind: tui.Bool, Help: "For programs."},
				tui.Field{Flag: "unresolved", Label: "Only unresolved edges", Kind: tui.Bool,
					Help: "Only for edges: the ones whose other end is unknown."}), readFields()...)},
		queryForm(),
	}
}

func queryForm() tui.Command {
	adv := func(flag, label, help string) tui.Field {
		return tui.Field{Flag: flag, Label: label, Help: help, Default: "any", Advanced: true}
	}
	return tui.Command{Name: []string{"query"}, Group: groupLook, Title: "Search the raw events",
		Help: "Prints single recorded calls, one JSON object a line. All that is filled in must hold. " +
			"In a pattern * stands for anything but a slash.",
		Fields: fields(
			tui.Field{Flag: "host", Label: "Host", Default: "any", Help: "A pattern, such as app*."},
			tui.Field{Flag: "app", Label: "Program", Default: "any",
				Help: "A pattern for the program's name or for what the project traces."},
			tui.Field{Flag: "file", Label: "File", Default: "any",
				Help: "A pattern for the whole path, such as /var/lib/shop/*.json."},
			tui.Field{Flag: "method", Label: "Java method", Default: "any", Help: "A pattern such as *Orders#save."},
			tui.Field{Flag: "from", Label: "From", Default: "the start",
				Help: "A time in UTC: 14:30:00, or 2026-01-31T14:30:00."},
			tui.Field{Flag: "to", Label: "To", Default: "the end", Help: "A time in UTC, as above."},
			projectsField("Search only these."),
			adv("event", "Kind of event", "Such as openat, connect, http or auth."),
			adv("auth-type", "Identity scheme", "Match an exact application scheme, such as bearer."),
			adv("auth-outcome", "Identity outcome", "Choose claimed, verified, rejected, failed, sent, none or unknown."),
			tui.Field{Flag: "identity-summary", Label: "Count caller identities", Kind: tui.Bool, Advanced: true,
				Help: "Group by identity, scheme and outcome. Prefer the incoming side on a shared connection."},
			adv("errno", "Failed with", "An error's name or number, such as ENOENT."),
			adv("pid", "Process id", "A number."),
			adv("thread", "Thread", "A pattern for a Java thread's name, or a thread id."),
			adv("conn", "Connection", "A connection's id in the trace."),
			tui.Field{Flag: "follow", Label: "Follow the connection", Kind: tui.Bool, Advanced: true,
				Help: "With a connection: also what its threads did while they used it."},
			adv("ref", "One event", "The ref a step's detail names."),
			adv("otel-trace", "OpenTelemetry trace", "A trace id, 32 hex digits."),
			tui.Field{Flag: "frames", Label: "With Java stacks", Kind: tui.Bool, Advanced: true,
				Help: "Adds the Java code behind each call, in words."},
			tui.Field{Flag: "window-segments", Label: "Faster, less exact", Kind: tui.Bool, Advanced: true,
				Help: "With a time: reads only the files of that time, and may miss an event at its edges."},
			tui.Field{Flag: "max-bytes", Label: "At most bytes", Default: "1048576", Advanced: true,
				Help: "Where to cut the output off."},
			storeField(), dbField())}
}

func growForms() []tui.Command {
	return []tui.Command{
		{Name: []string{"expand"}, Group: groupGrow, Title: "Find more hosts to trace", Hosts: true,
			Help: "Lists the hosts that traced ones talk to and that the registry allows to add. " +
				"Nothing happens until you go ahead with the list.",
			Apply:   "apply",
			Confirm: "Register these hosts and start tracing on them?",
			Fields: fields(projectsField("Only from the connections of these."),
				tui.Field{Flag: "apply", Label: "Go ahead at once", Kind: tui.Bool,
					Help: "Registers the hosts and starts tracing there, without listing them first."},
				tui.Field{Flag: "hops", Label: "How far away", Default: "1", Advanced: true,
					Help: "How many steps from the hosts you added yourself."},
				tui.Field{Flag: "json", Label: "As JSON", Kind: tui.Bool, Advanced: true, Help: "For programs."},
				distField(), pinnedKeyField(), storeField(), dbField(), registryField())},
		{Name: []string{"services", "list"}, Group: groupGrow, Title: "List the services seen",
			Help: "Every address that was talked to, the ones without a name first.",
			Fields: fields(projectField("Only what this project saw.", "all projects"),
				tui.Field{Flag: "paths", Label: "With HTTP requests", Kind: tui.Bool, Help: "Also lists the requests of each."},
				dbField())},
		{Name: []string{"services", "edges"}, Group: groupGrow, Title: "List who talks to whom",
			Help: "From everything ever built, not only the last build.",
			Fields: fields(tui.Field{Flag: "from", Label: "Only from", Default: "everyone",
				Help: "What this service or program talks to."},
				projectField("Only what this project saw.", "all projects"), dbField())},
		{Name: []string{"services", "name"}, Group: groupGrow, Title: "Name a service",
			Help: "Gives an address a name that every later build uses. Rebuild the mesh to see it.",
			Fields: fields(
				tui.Field{Label: "Host pattern", Required: true,
					Help: "The host name or address the service runs on, such as db1.example.org or 10.0.0.*."},
				tui.Field{Label: "Service name", Required: true, Help: "What to call it, such as orders-db."},
				tui.Field{Flag: "port", Label: "Port", Default: "any", Help: "Only this port of the host."},
				dbField())},
		{Name: []string{"services", "rules"}, Group: groupGrow, Title: "List the names given",
			Help: "The naming rules, with the number to take one back by.", Fields: fields(dbField())},
		{Name: []string{"services", "unname"}, Group: groupGrow, Title: "Take a name back",
			Help: "Removes a naming rule. List the names given to find its number.",
			Fields: fields(tui.Field{Label: "Rule number", Required: true, Help: "The ID in the list of names given."},
				dbField())},
		{Name: []string{"routes", "discover"}, Group: groupGrow, Title: "Read a cluster's routes",
			Help: "Reads the Ingress and Service routes of a Kubernetes cluster with kubectl, changing nothing there. " +
				"The next build shows them.",
			Fields: fields(
				tui.Field{Flag: "cluster", Label: "Cluster", Default: "the only one", Help: "A registered cluster's name."},
				tui.Field{Flag: "namespace", Label: "Namespaces", Kind: tui.Words, Default: "the cluster's",
					Help: "One or more to read."},
				tui.Field{Flag: "ingress-service", Label: "Ingress service", Default: "none", Advanced: true,
					Help: "The ingress controller's own Service, NAMESPACE/NAME."},
				dbField(), registryField())},
		{Name: []string{"prune"}, Group: groupGrow, Title: "Delete old traces",
			Help:  "Lists the collected files older than you say. Nothing is deleted until you go ahead with the list.",
			Apply: "apply", Confirm: "Delete these traces for good?",
			Fields: fields(
				tui.Field{Flag: "older-than", Label: "Older than", Required: true, Help: "In hours, such as 720h for 30 days."},
				projectsField("Only of these."),
				tui.Field{Flag: "apply", Label: "Go ahead at once", Kind: tui.Bool,
					Help: "Deletes without listing first."},
				storeField(), dbField())},
	}
}

func releaseForms() []tui.Command {
	password := tui.Field{Label: "Password", Kind: tui.Secret, Default: "$" + signPasswordEnv,
		Help: "The secret key's password. It is not shown, stored or put on a command line."}
	return []tui.Command{
		{Name: []string{"keygen"}, Group: groupRelease, Title: "Make a signing key",
			Help: "Makes the pair of keys that you sign the tracer builds with. Needed once.",
			Fields: fields(
				tui.Field{Flag: "key", Label: "Secret key file", Required: true,
					Help: "Where to write the new secret key. It must not exist yet."},
				password,
				tui.Field{Flag: "pub", Label: "Public key file", Default: "~/.iormesh/minisign.pub", Advanced: true,
					Help: "Where to write the public key."})},
		{Name: []string{"sign"}, Group: groupRelease, Title: "Sign builds or caller identity rules",
			Help: "Choose one release directory or one reviewed project rules file.",
			Fields: fields(
				tui.Field{Label: "Directory", Default: "sign rules only", Help: "The unpacked release, such as ./dist. Leave blank when signing rules."},
				tui.Field{Flag: "identity-rules", Label: "Identity rules file", Default: "sign builds only", Help: "One reviewed PROJECT.identity file. Leave blank when signing builds."},
				tui.Field{Flag: "key", Label: "Secret key file", Required: true, Help: "The key you made for signing."},
				password,
				tui.Field{Flag: "version", Label: "Version", Default: "this iormeshctl's", Advanced: true,
					Help: "The version the builds must have."})},
		{Name: []string{"verify"}, Group: groupRelease, Title: "Check signatures",
			Help: "Checks that builds are signed with your key.",
			Fields: fields(tui.Field{Label: "Files", Kind: tui.Words, Required: true,
				Help: "The builds, such as dist/iormesh-linux-amd64."}, pinnedKeyField())},
	}
}

func helpForms() []tui.Command {
	return []tui.Command{
		{Name: []string{"completion"}, Group: groupHelp, Title: "Print a shell's TAB completion",
			Help: "A script that completes iormeshctl's commands with TAB. Save the output where your shell looks for it.",
			Fields: fields(
				tui.Field{Label: "Shell", Kind: tui.Choice, Choices: shellcomp.Shells, Required: true, Help: "Your shell."},
				tui.Field{Flag: "no-descriptions", Label: "Names only", Kind: tui.Bool,
					Help: "Completes without the short explanations."})},
		{Name: []string{"version"}, Group: groupHelp, Title: "Print this version", Help: "The version of this iormeshctl."},
		{Name: []string{"help"}, Group: groupHelp, Title: "Explain a command and its flags",
			Help: "What the shell command takes. ? explains the keys of these screens.",
			Fields: fields(tui.Field{Label: "Command", Kind: tui.Words, Default: "an overview",
				Help: "Such as deploy or services name; all prints everything."})},
	}
}
