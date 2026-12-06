# Decided — one seeding per round, beside the trace loop

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It settles what
[#45](local-peers.md) left for later ("Sockets are seeded once per
round, off the trace loop if that is free of races"; "Not changed:
where the seeding runs and how often").

- **#54 One seeding per round, beside the trace loop** — task mq4,
  2026-12-03. Decided before the code, after the measurement below.

  **What it settles.** A process the session takes on while it runs
  (a followed peer, #45; a port's new owner, #23) may hold sockets
  already, so the session seeds them (#35):
  `bpf.Tracer.SeedSockets` runs the activation pass (#51), the
  listener pass and the socket pass, three iterators over every task
  of the tracer's PID namespace, the last two over every open file.
  Until #54 the trace loop ran that walk itself, once for each call
  that took a process on: once per round of lookups (task hr4), but
  once per record of a batch that took a peer on, and once per holder
  when a port's owner came back as several processes. Meanwhile the
  loop read no record.
  - *Measured* (`TestSeedPassCost`, root, on this laptop, Linux 7.3,
    about 1540 tasks, 2026-12-03): with a target, a `sleep` of the
    test's own, holding 2n loopback sockets, one pass took 2.3 to
    3.6 ms for n = 0, 2.8 to 5.0 ms for n = 500 and 7.6 to 13.5 ms
    for n = 2000; the first pass, which seeds them all, is in that
    range too. Each pass reads the whole host's file table, so a
    host with more files pays more, whoever holds them.
  - *Passes per round* (unit tests, on 45c2db3): three peers taken on
    in one batch of records, three passes; three new owners of a port
    in one look at it, three passes; and while a pass ran, the loop
    polled nothing (`TestFollowSeedsOncePerBatch`,
    `TestPortSeedsOncePerRound`, `TestSeedingBesideLoop`).

  **The rule.**
  - *A round* is one turn of the trace loop: one batch of records,
    one collection of finished lookups, or one tick (the retried
    peers, a port's new owners). Every take-on of a round only notes
    that it needs a seeding. At the end of the round the loop asks
    for one seeding for all of them.
  - *One seeding at a time, beside the loop.* The seeding runs on a
    goroutine of its own, `SeedSockets` as before. If one runs when a
    round asks, the request waits; all requests that wait share one
    seeding, which starts as soon as the running one has ended. So at
    most one seeding runs and at most one waits: there is at most one
    seeding per round that takes a process on, never two at once, and
    never more than back to back. No minimum gap is kept between two
    (constructions, below).
  - *Where the loop waits.* Only at three points, where it waited
    before too: at the session's start, which seeds the start targets
    before the ready file; before the drain switch (#53); and at the
    session's end, before the tracer closes. There it waits for the
    running seeding and runs the waiting one, so at most two passes.
    A port session that does not follow has no switch: if a signal or
    the duration ends it while one pass runs and another waits, the
    waiting one starts only at the end, after the drain stopped
    reading, so its records are lost to `Close`, uncounted (task qs4).
    Its sockets still come through `FinalSockets`.
  - *The lines.* A followed peer's line (#45, task hr4) is printed by
    the loop once a seeding that began after the peer's take-on has
    ended: the plain form if it worked, else the error, then the
    second form. What the line means is unchanged. A take-on whose
    error ends the session gets the second form at once and asks for
    nothing, as before; peers of earlier rounds still get their
    seeding at the end. *Amended 2026-12-04 (task 4s4):* the line
    about a port's new owner or socket-activated service (#23),
    `port P: following new owner pid N`, came before its seeding.
    Its owner may hold connections opened before (a client's pool),
    and whoever waits for the line and then ends one could close it
    before the seeding saw it, as with a peer. It now means what a
    peer's line means and comes the same way: once a seeding that
    began after its take-on has ended, else after the error as
    `port P: following new owner pid N, but connections it had open
    may be missing`; an error that ends the session at the take-on
    gives that form at once. No seeding was added: the owners of one
    look at the port still share the round's one. Not changed: a
    followed peer that becomes the owner (#48, `moveHolder`) gets
    its line at once, as nothing is seeded for it then; its own
    seeding is the one its peer line waited for, which may still
    run. *Amended 2026-12-04 (task 7t4):* so that owner's line now
    waits too: if its peer line still waits for its seeding (queued,
    or covered by the running pass), the owner line joins it, right
    after it, with the form of that seeding's result; only if the
    peer line is out already does it come at once. No seeding was
    added for it.

  **Races, and what decides each.**

  | race | result |
  | --- | --- |
  | a socket opens during a pass | its connect or accept registers it, or the walk does; the update is `BPF_NOEXIST`, so one entry and at most one snapshot more, as before (#35) |
  | a socket closes before or during the pass | not seeded, as before (#45, "What stays lost") |
  | the owner exits during the pass | the walk finds no file of it; an activation record may come after its exit record, as #51 allows |
  | the loop takes a process on while a pass runs | that pass may seed it or not; the waiting one does, and only that one prints its line |
  | the drain switch | the loop waits for the running seeding and runs the waiting one before it sets the switch; after the switch nothing asks (`takePeers` returns at the drain, a port's owners are looked for only before it). So no pass runs across the barrier, and #53's iterator row does not rest on the iterators' RCU section |
  | the first part's mark (#45) | a pass may run beside it; that mark is about the targets' own records, and the targets have ended and hold no files |
  | ring order | the pass's records take their places where the kernel reserves them, as before; the session never assumed they came right after its call, and #51 puts a process's activation record before its snapshots |
  | two iterators attach at once (a held fork record's activation pass on the loop, a seeding beside it) | libbpfgo's `AttachIter` appends every link to the module's list without a lock (`prog.go`), so the tracer attaches each iterator once, under a lock of its own, and every pass reads a fresh instance of that link (task vt4: an attach per pass left a dead link in the list each time); `seed_listen_map` stays under the seeding's lock |
  | the tracer closes | the session waits for the seeding first (its end, above) |

  How long a short connection has to close before it is seeded: a
  round's first take-on is seeded after the rest of its batch was
  handled (at most 255 records), where before its pass began at once.
  Every further take-on of that round starts sooner than before, by
  one pass for each take-on before it, and a take-on of a later round
  waits at most for the running pass, for which the loop itself had
  waited before. The loss stays uncounted, as #45 says.

  **Constructions compared.**
  - *A pass per take-on, on the loop* (until #54): N passes for N
    take-ons of a round, and the loop stands for each. Replaced.
  - *One pass per round, on the loop*: seeds once, but the loop still
    stands for a pass per round, here up to 13.5 ms with 4000
    sockets, and longer on a host with more files. Not enough.
  - *A goroutine that runs a pass per request*: a pass starts at
    once, but a batch with three take-ons gets two passes, one at the
    first take-on and one for the other two. Not chosen.
  - *A minimum gap between passes*: it would bound the CPU further,
    but every peer would be seeded later, so more short connections
    would close unseen. Not chosen: the walk costs the CPU of one
    pass at a time at most, which the loop spent before.
  - *A walk of the new processes only*: the task iterators take a pid
    only since upstream Linux 6.1, above iormesh's floor of 5.12
    (#50); whether el9 has it backported was not checked. Not built.
  - *Chosen:* one pass per round, beside the loop, at most one
    running and one waiting.

  **Not changed.** The activation pass a held fork record asks for
  (`ActivationPassFor`, #51) still runs on the loop, once per such
  record; it is one iterator of the three. libbpfgo keeps every
  iterator link in its module's list until the tracer closes, a few
  hundred bytes for each pass, as before.

  **Tests** (task mq4): the three above, which failed on 45c2db3;
  `TestSeedPassCost` measures. Unchanged and passing:
  `TestFollowSeededBeforeLine` (root) and `followseed_test.go`, the
  order of insert, seeding and line.
