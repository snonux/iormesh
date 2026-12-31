package agentspool

// Losses counts every record the agent meant to deliver that did not
// arrive, cumulative over this reader's session (decision #60: the
// agent's drops since the ring was last read empty, see Ring.Losses), in
// the shape of bpf.Losses so the correlator can turn deltas into drop
// events (docs/output-contract.md: loss is recorded, never silent).
type Losses struct {
	// Dropped* are records the agent did not write because the reader
	// was a whole ring behind (counted by the agent in the header, per
	// type). A dropped Thread or Stack is retried by the agent, so each
	// failed attempt counts; DroppedStacks also counts the sightings of
	// stacks past the agent's table cap, whose frames are never written.
	DroppedBrackets, DroppedStacks, DroppedThreads, DroppedWatermarks uint64
	// DroppedHooks are hook-table rows the agent could not write at
	// install; that hook's brackets then cannot be joined.
	DroppedHooks uint64
	// DroppedHTTP are HTTP records (task 3b4): requests the agent saw
	// but could not deliver. Once any is lost, the joiner stops numbering
	// that JVM's requests (req_seq), which would shift silently.
	DroppedHTTP uint64
	// DroppedDNS are DNS records (task wd4): host-to-address mappings the
	// agent saw but could not deliver; the agent does not resend them.
	DroppedDNS uint64
	// DroppedClasses are CLASS records (task fe4): the agent retries one
	// when a later new stack names the class, so each failed attempt
	// counts; a frame whose class never arrived has no class_id.
	DroppedClasses uint64
	DroppedAuth    uint64
	// DroppedOther is the per-type counters of types this reader does
	// not know (a newer agent would bump Version first; kept for honesty).
	DroppedOther uint64
	// DroppedBytes is the bytes of all dropped records.
	DroppedBytes uint64
	// Abandoned are records whose fill threw inside the agent (e.g. a
	// StackOverflowError in the target's thread); they were turned into
	// padding.
	Abandoned uint64
	// Unknown and Malformed arrived but could not be decoded: a type
	// this reader does not know, or a body that breaks the format.
	Unknown, Malformed uint64
}

// Dropped is every record the agent dropped, all types.
func (l Losses) Dropped() uint64 {
	return l.DroppedBrackets + l.DroppedStacks + l.DroppedThreads + l.DroppedWatermarks +
		l.DroppedHooks + l.DroppedHTTP + l.DroppedDNS + l.DroppedClasses + l.DroppedAuth + l.DroppedOther
}

// Total is every lost record, agent- and reader-side.
func (l Losses) Total() uint64 {
	return l.Dropped() + l.Abandoned + l.Unknown + l.Malformed
}

// counters is the agent's loss counters as the header holds them, from
// offDropped on: the per-type drops, dropped bytes, abandoned.
type counters [counterWords]uint64

// counters loads the agent's loss counters now.
func (r *Ring) counters() counters {
	var c counters
	for i := range c {
		c[i] = r.word(offDropped + 8*i)
	}
	return c
}

// mark is what the last reader to empty the ring left at offMark.
func (r *Ring) mark() counters {
	var c counters
	for i := range c {
		c[i] = r.word(offMark + 8*i)
	}
	return c
}

// storeMark records c, the counters read before a drain that emptied
// the ring, as the mark (decision #60). Every record the agent dropped
// before c was read would have sat at or before the head the drain
// reached, so this reader would have consumed it: it is this reader's
// loss (its session lagged), never the next reader's.
func (r *Ring) storeMark(c counters) {
	for i, v := range c {
		r.storeWord(offMark+8*i, v)
	}
}

// takeBase sets the drops this session does not count, at its first Take:
// the mark of the last reader that emptied the ring, so a later session
// does not report an earlier one's drops, nor stop its req_seq for them.
// What the agent dropped since that mark counts: a reader gone, the
// agent kept writing until the ring was full and dropped the rest, and
// those records sat among the ones this session reads (they still take
// their req_seq). A mark word past its counter is not the agent's own
// past (the traced user can write the header) and counts from zero. A
// Take after a Give keeps the first base, so the session's count goes on
// and also holds the drops of the session it handed the ring to.
func (r *Ring) takeBase() error {
	if r.based {
		return nil
	}
	base, now := r.mark(), r.counters()
	for i := range base {
		if base[i] > now[i] {
			base[i] = 0
		}
	}
	r.base, r.based = base, true
	return nil
}

// agentLosses adds the agent's header counters since the session's base
// to l.
func (r *Ring) agentLosses(l Losses) Losses {
	c := r.counters()
	for i := range c {
		c[i] -= min(c[i], r.base[i])
	}
	l.DroppedBrackets = c[typeBracket]
	l.DroppedStacks = c[typeStack]
	l.DroppedThreads = c[typeThread]
	l.DroppedWatermarks = c[typeWatermark]
	l.DroppedHooks = c[typeHook]
	l.DroppedHTTP = c[typeHTTP]
	l.DroppedDNS = c[typeDNS]
	l.DroppedClasses = c[typeClass]
	l.DroppedAuth = c[typeAuth]
	// PAD and the slots past the last known type: no agent of this
	// format counts there, but a count would still be a loss.
	l.DroppedOther = c[typePad]
	for t := typeAuth + 1; t < droppedSlots; t++ {
		l.DroppedOther += c[t]
	}
	l.DroppedBytes = c[droppedSlots]
	l.Abandoned = c[droppedSlots+1]
	return l
}
