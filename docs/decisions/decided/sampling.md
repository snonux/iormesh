# Sampling

Part of [Decided](../decided.md). The narrated form is
[sampling.md](../../sampling.md).

- **#86 A busy session records plain reads and writes as exact sums
  past an event budget, and a merge stays bounded.** A server with
  480,000 calls a second made 3.6 million events in 8 seconds. The
  tracer kept up on a fast host, but `iormeshctl build` took 89
  seconds for them: an hour of such a trace could not be merged.
  - *The map is never sampled.* Processes, connections, opens and
    everything else the graph rests on are recorded as before. Only
    calls that move data are held back, and never dropped: the
    kernel adds them to a sum per process, descriptor and syscall. Usual
    trace sampling loses the rest and estimates totals; here they
    stay exact.
  - *A budget, not a percentage, by default.* The right percentage
    depends on the load, which nobody knows before. 2000 events per
    second keep all of a normal service's calls, and bound a host's
    day to 173 million events. 10,000, the first choice, kept the
    tracer cheap but not the merge: 864 million a day.
  - *Connections are picked whole, by the hash of their initial
    sequence number and a 10-second slot.* Two hosts need the same
    choice without talking to each other, or no picked call has its
    other end. The hash is taken from the number both see, also
    through NAT. The slot lets every long connection have its turn.
  - *Errors and slow calls are recorded at any share.* They are few
    and are what people look for. The kernel knows both only when the
    call returns, so a held call is judged then. A receive is not
    judged by its time: it waits for the peer.
  - *The kernel brakes by itself.* User space sees a flood a second
    late, and a ring of 16 MiB fills in less. At half full
    every plain call goes to the sums, errors too.
  - *Rejected:* dropping in user space (the cost and the loss are
    before it); sampling whole requests (a syscall tracer does not
    know where one starts); sampling UDP (each datagram may name a
    new peer).

  The merge's half of it:

  - *Segments are decoded by hand, by column*, as they are written
    (task ee4). parquet-go's reflection was 85% of a build. The
    tests hold the reader to the library's, event by event.
  - *A file's row groups are decoded on up to four cores* and handed
    on in order, so every pass gains and none changes its result.
  - *A connection keeps at most 16,384 records per direction for
    the clock bounds.* It kept one per call, so memory grew with the
    trace. Both ends keep the same stretches of the byte stream, so a
    kept receive finds its send. Sums and proofs still count every
    record.
  - *A build of a GiB or more says how long it takes* and names
    `-last`, instead of being silent.
