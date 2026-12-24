package types

// SampleSummary in an RwAggregateEvent's Reserved field marks the sums of
// calls the sampling held back (internal/c/sample.c, IORMESH_SAMPLE_SUMMARY,
// decision #86). A hot loop's record (rwagg.c) has 0 there.
const SampleSummary uint32 = 1
