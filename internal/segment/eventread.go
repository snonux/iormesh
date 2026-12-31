package segment

import (
	"errors"
	"fmt"
	"io"

	parquetgo "github.com/parquet-go/parquet-go"

	"git.buetow.org/iormesh/internal/schema"
)

// eventReader decodes an events file's rows by hand, a column at a time,
// as eventColumns writes them (decision #86). parquet-go's own reader
// goes through reflection for each of an event's 82 columns, null or
// not, which was 85% of a build: 5 us per event and pass, five passes.
// Most columns of a syscall event are null for a whole page, and those
// cost nothing here. TestEventReaderMatchesLibrary holds it to the
// library's reader, event by event.
//
// The events it fills point into slabs that are never reused, and hold
// strings of their own, as the library's do.
type eventReader struct {
	groups []parquetgo.RowGroup
	left   int // rows of the open row group not read yet
	cols   [numEventColumns]cursor

	str  slab[string]
	flag slab[bool]
	i32  slab[int32]
	u32  slab[uint32]
	u16  slab[uint16]
	i64  slab[int64]
	u64  slab[uint64]
	java slab[schema.Java]
	http slab[schema.HTTP]
	otel slab[schema.Otel]
	pod  slab[schema.Pod]
	auth slab[schema.Auth]
}

// maxEventReaders bounds the readers of one file: past four, what the
// caller does with the events is the slower half.
const maxEventReaders = 4

// newEventReaders returns the opener of a file for up to n readers, which
// share out its row groups in turn (streamRows).
func newEventReaders(n int) func(*parquetgo.File) ([]rowReader[schema.Event], error) {
	return func(pf *parquetgo.File) ([]rowReader[schema.Event], error) {
		groups := pf.RowGroups()
		out := make([]rowReader[schema.Event], max(1, min(n, maxEventReaders, len(groups))))
		for i := range out {
			r, err := newEventReader(pf)
			if err != nil {
				return nil, err
			}
			for g := i; g < len(groups); g += len(out) {
				r.groups = append(r.groups, groups[g])
			}
			out[i] = r
		}
		return out, nil
	}
}

// newEventReader finds the columns in the file. One the file lacks was
// appended to the schema after the file was written and reads as absent
// (docs/schema.md); one of another shape is an error.
func newEventReader(pf *parquetgo.File) (*eventReader, error) {
	r := &eventReader{}
	want := parquetgo.SchemaOf(schema.Event{})
	paths := want.Columns()
	for i, spec := range eventColumnSpecs {
		leaf, ok := want.Lookup(paths[i]...)
		if !ok {
			return nil, fmt.Errorf("no leaf column %s in the schema", spec.path)
		}
		var err error
		if r.cols[i], err = newCursor(pf.Schema(), spec, leaf); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Read fills rows, which must be zeroed, with the next events of one row
// group, each vetted: an event that is not good ends them, with its
// error. The vetting is done here, on the decoder's goroutine (streamRows), so that
// it costs the caller no time of its own.
func (r *eventReader) Read(rows []schema.Event) (n int, end bool, err error) {
	if n, err = r.fill(rows); err != nil {
		return 0, false, err
	}
	for i := range rows[:n] {
		if err := vetEvent(&rows[i]); err != nil {
			return i, false, err
		}
	}
	return n, r.left == 0, nil
}

// fill is Read without the vetting.
func (r *eventReader) fill(rows []schema.Event) (int, error) {
	for r.left == 0 {
		if len(r.groups) == 0 {
			return 0, io.EOF
		}
		chunks := r.groups[0].ColumnChunks()
		for i := range r.cols {
			if err := r.cols[i].open(chunks); err != nil {
				return 0, err
			}
		}
		r.left, r.groups = int(r.groups[0].NumRows()), r.groups[1:]
	}
	rows = rows[:min(len(rows), r.left)]
	for _, read := range []func([]schema.Event) error{r.envelope, r.args, r.javaHTTP, r.rare} {
		if err := read(rows); err != nil {
			return 0, err
		}
	}
	r.left -= len(rows)
	return len(rows), nil
}

// Close releases the open row group's pages.
func (r *eventReader) Close() error {
	var errs []error
	for i := range r.cols {
		errs = append(errs, r.cols[i].close())
	}
	return errors.Join(errs...)
}

// each, eachIn and list walk column col over rows (cursor.each and
// eachItem) and name it in the error. eachIn is for the first column of
// an optional object, which it makes with open.
func (r *eventReader) each(col int, rows []schema.Event, set func(*schema.Event)) error {
	return named(col, r.cols[col].each(rows, nil, set))
}

func (r *eventReader) eachIn(col int, rows []schema.Event, open, set func(*schema.Event)) error {
	return named(col, r.cols[col].each(rows, open, set))
}

func (r *eventReader) list(col int, rows []schema.Event, add func(*schema.Event)) error {
	return named(col, r.cols[col].eachItem(rows, add))
}

func named(col int, err error) error {
	if err != nil {
		return fmt.Errorf("column %s: %w", eventColumnSpecs[col].path, err)
	}
	return nil
}

// envelope reads the fields outside args and the optional objects.
func (r *eventReader) envelope(rows []schema.Event) error {
	c := &r.cols
	return errors.Join(
		r.each(colSchemaVersion, rows, func(ev *schema.Event) { ev.SchemaVersion = uint32(c[colSchemaVersion].int32()) }),
		r.each(colProject, rows, func(ev *schema.Event) { ev.Project = c[colProject].str() }),
		r.each(colSeq, rows, func(ev *schema.Event) { ev.Seq = uint64(c[colSeq].int64()) }),
		r.each(colBootNS, rows, func(ev *schema.Event) { ev.BootNS = uint64(c[colBootNS].int64()) }),
		r.each(colWallNS, rows, func(ev *schema.Event) { ev.WallNS = uint64(c[colWallNS].int64()) }),
		r.each(colHostID, rows, func(ev *schema.Event) { ev.HostID = c[colHostID].str() }),
		r.each(colPID, rows, func(ev *schema.Event) { ev.PID = uint32(c[colPID].int32()) }),
		r.each(colPIDInc, rows, func(ev *schema.Event) { ev.PIDInc = uint64(c[colPIDInc].int64()) }),
		r.each(colTID, rows, func(ev *schema.Event) { ev.TID = uint32(c[colTID].int32()) }),
		r.each(colComm, rows, func(ev *schema.Event) { ev.Comm = c[colComm].str() }),
		r.each(colEvent, rows, func(ev *schema.Event) { ev.Event = c[colEvent].str() }),
		r.each(colFD, rows, func(ev *schema.Event) { ev.FD = c[colFD].int32() }),
		r.each(colFDGen, rows, func(ev *schema.Event) { ev.FDGen = uint32(c[colFDGen].int32()) }),
		r.each(colRet, rows, func(ev *schema.Event) { ev.Ret = c[colRet].int64() }),
		r.each(colErr, rows, func(ev *schema.Event) { ev.Err = c[colErr].str() }),
		r.each(colLatencyNS, rows, func(ev *schema.Event) { ev.LatencyNS = uint64(c[colLatencyNS].int64()) }),
		r.each(colBytes, rows, func(ev *schema.Event) { ev.Bytes = uint64(c[colBytes].int64()) }),
		r.each(colConnID, rows, func(ev *schema.Event) { ev.ConnID = c[colConnID].str() }),
		r.each(colAttribution, rows, func(ev *schema.Event) { ev.Attribution = c[colAttribution].str() }),
		r.each(colStackID, rows, func(ev *schema.Event) { ev.StackID = r.u32.put(uint32(c[colStackID].int32())) }),
	)
}

// args reads the args object, whose fields are pointers: nil is null.
func (r *eventReader) args(rows []schema.Event) error {
	c := &r.cols
	return errors.Join(
		r.each(colArgsPath, rows, func(ev *schema.Event) { ev.Args.Path = r.str.put(c[colArgsPath].str()) }),
		r.each(colArgsNewPath, rows, func(ev *schema.Event) { ev.Args.NewPath = r.str.put(c[colArgsNewPath].str()) }),
		r.each(colArgsFlags, rows, func(ev *schema.Event) { ev.Args.Flags = r.u32.put(uint32(c[colArgsFlags].int32())) }),
		r.each(colArgsCmd, rows, func(ev *schema.Event) { ev.Args.Cmd = r.u32.put(uint32(c[colArgsCmd].int32())) }),
		r.each(colArgsOffset, rows, func(ev *schema.Event) { ev.Args.Offset = r.i64.put(c[colArgsOffset].int64()) }),
		r.each(colArgsLocalAddr, rows, func(ev *schema.Event) { ev.Args.LocalAddr = r.str.put(c[colArgsLocalAddr].str()) }),
		r.each(colArgsLocalPort, rows, func(ev *schema.Event) { ev.Args.LocalPort = r.u16.put(uint16(c[colArgsLocalPort].int32())) }),
		r.each(colArgsRemoteAddr, rows, func(ev *schema.Event) { ev.Args.RemoteAddr = r.str.put(c[colArgsRemoteAddr].str()) }),
		r.each(colArgsRemotePort, rows, func(ev *schema.Event) { ev.Args.RemotePort = r.u16.put(uint16(c[colArgsRemotePort].int32())) }),
		r.each(colArgsSockState, rows, func(ev *schema.Event) { ev.Args.SockState = r.str.put(c[colArgsSockState].str()) }),
		r.each(colArgsMarker, rows, func(ev *schema.Event) { ev.Args.Marker = r.str.put(c[colArgsMarker].str()) }),
		r.each(colArgsLost, rows, func(ev *schema.Event) { ev.Args.Lost = r.u64.put(uint64(c[colArgsLost].int64())) }),
		r.each(colArgsDropReason, rows, func(ev *schema.Event) { ev.Args.DropReason = r.str.put(c[colArgsDropReason].str()) }),
		r.each(colArgsEndReason, rows, func(ev *schema.Event) { ev.Args.EndReason = r.str.put(c[colArgsEndReason].str()) }),
		r.list(colArgsArgv, rows, func(ev *schema.Event) { ev.Args.Argv = append(ev.Args.Argv, c[colArgsArgv].str()) }),
		r.each(colArgsFD2, rows, func(ev *schema.Event) { ev.Args.FD2 = r.i32.put(c[colArgsFD2].int32()) }),
		r.each(colArgsFD2Gen, rows, func(ev *schema.Event) { ev.Args.FD2Gen = r.u32.put(uint32(c[colArgsFD2Gen].int32())) }),
		r.each(colArgsSignal, rows, func(ev *schema.Event) { ev.Args.Signal = r.i32.put(c[colArgsSignal].int32()) }),
		r.each(colArgsTargetPID, rows, func(ev *schema.Event) { ev.Args.TargetPID = r.u32.put(uint32(c[colArgsTargetPID].int32())) }),
		r.each(colArgsSenderPID, rows, func(ev *schema.Event) { ev.Args.SenderPID = r.u32.put(uint32(c[colArgsSenderPID].int32())) }),
		r.each(colArgsCount, rows, func(ev *schema.Event) { ev.Args.Count = r.u64.put(uint64(c[colArgsCount].int64())) }),
		r.each(colArgsSndUna, rows, func(ev *schema.Event) { ev.Args.SndUna = r.u32.put(uint32(c[colArgsSndUna].int32())) }),
		r.each(colArgsRcvNxt, rows, func(ev *schema.Event) { ev.Args.RcvNxt = r.u32.put(uint32(c[colArgsRcvNxt].int32())) }),
		r.each(colArgsBytesAcked, rows, func(ev *schema.Event) { ev.Args.BytesAcked = r.u64.put(uint64(c[colArgsBytesAcked].int64())) }),
		r.each(colArgsBytesReceived, rows, func(ev *schema.Event) { ev.Args.BytesReceived = r.u64.put(uint64(c[colArgsBytesReceived].int64())) }),
		r.each(colArgsTCPSeq, rows, func(ev *schema.Event) { ev.Args.TCPSeq = r.u32.put(uint32(c[colArgsTCPSeq].int32())) }),
		r.each(colArgsPattern, rows, func(ev *schema.Event) { ev.Args.Pattern = r.str.put(c[colArgsPattern].str()) }),
		r.each(colArgsParentPID, rows, func(ev *schema.Event) { ev.Args.ParentPID = r.u32.put(uint32(c[colArgsParentPID].int32())) }),
		r.each(colArgsParentInc, rows, func(ev *schema.Event) { ev.Args.ParentInc = r.u64.put(uint64(c[colArgsParentInc].int64())) }),
		r.each(colArgsSockSnapshot, rows, func(ev *schema.Event) { ev.Args.SockSnapshot = r.str.put(c[colArgsSockSnapshot].str()) }),
		r.each(colArgsBytesPartial, rows, func(ev *schema.Event) { ev.Args.BytesPartial = r.flag.put(c[colArgsBytesPartial].bool()) }),
		r.each(colArgsPeek, rows, func(ev *schema.Event) { ev.Args.Peek = r.flag.put(c[colArgsPeek].bool()) }),
		r.each(colArgsProgram, rows, func(ev *schema.Event) { ev.Args.Program = r.str.put(c[colArgsProgram].str()) }),
		r.each(colArgsUnsampled, rows, func(ev *schema.Event) { ev.Args.Unsampled = r.flag.put(c[colArgsUnsampled].bool()) }),
	)
}

// javaHTTP reads the objects the Java agent adds.
func (r *eventReader) javaHTTP(rows []schema.Event) error {
	c := &r.cols
	return errors.Join(
		r.eachIn(colJavaThread, rows, func(ev *schema.Event) { ev.Java = r.java.put(schema.Java{}) }, func(ev *schema.Event) { ev.Java.Thread = c[colJavaThread].str() }),
		r.list(colJavaStack, rows, func(ev *schema.Event) { ev.Java.Stack = append(ev.Java.Stack, uint64(c[colJavaStack].int64())) }),
		r.each(colJavaCarrier, rows, func(ev *schema.Event) { ev.Java.Carrier = c[colJavaCarrier].bool() }),
		r.eachIn(colHTTPMethod, rows, func(ev *schema.Event) { ev.HTTP = r.http.put(schema.HTTP{}) }, func(ev *schema.Event) { ev.HTTP.Method = c[colHTTPMethod].str() }),
		r.each(colHTTPScheme, rows, func(ev *schema.Event) { ev.HTTP.Scheme = c[colHTTPScheme].str() }),
		r.each(colHTTPHost, rows, func(ev *schema.Event) { ev.HTTP.Host = c[colHTTPHost].str() }),
		r.each(colHTTPPath, rows, func(ev *schema.Event) { ev.HTTP.Path = c[colHTTPPath].str() }),
		r.each(colHTTPStatus, rows, func(ev *schema.Event) { ev.HTTP.Status = uint16(c[colHTTPStatus].int32()) }),
		r.each(colHTTPReqSeq, rows, func(ev *schema.Event) { ev.HTTP.ReqSeq = uint32(c[colHTTPReqSeq].int32()) }),
		r.each(colHTTPVersion, rows, func(ev *schema.Event) { ev.HTTP.Version = c[colHTTPVersion].str() }),
		r.list(colHTTPReqHeaders, rows, func(ev *schema.Event) { ev.HTTP.ReqHeaders = append(ev.HTTP.ReqHeaders, c[colHTTPReqHeaders].str()) }),
		r.list(colHTTPRespHeaders, rows, func(ev *schema.Event) { ev.HTTP.RespHeaders = append(ev.HTTP.RespHeaders, c[colHTTPRespHeaders].str()) }),
		r.each(colHTTPReqBytes, rows, func(ev *schema.Event) { ev.HTTP.ReqBytes = r.u64.put(uint64(c[colHTTPReqBytes].int64())) }),
		r.each(colHTTPRespBytes, rows, func(ev *schema.Event) { ev.HTTP.RespBytes = r.u64.put(uint64(c[colHTTPRespBytes].int64())) }),
		r.each(colHTTPHeld, rows, func(ev *schema.Event) { ev.HTTP.Held = c[colHTTPHeld].bool() }),
	)
}

// rare reads the objects few events have.
func (r *eventReader) rare(rows []schema.Event) error {
	c := &r.cols
	return errors.Join(
		r.eachIn(colSessionBootID, rows, func(ev *schema.Event) { ev.Session = &schema.Session{} }, func(ev *schema.Event) { ev.Session.BootID = c[colSessionBootID].str() }),
		r.each(colSessionFQDN, rows, func(ev *schema.Event) { ev.Session.FQDN = c[colSessionFQDN].str() }),
		r.each(colSessionKernel, rows, func(ev *schema.Event) { ev.Session.Kernel = c[colSessionKernel].str() }),
		r.each(colSessionArch, rows, func(ev *schema.Event) { ev.Session.Arch = c[colSessionArch].str() }),
		r.list(colSessionFamilies, rows, func(ev *schema.Event) { ev.Session.Families = append(ev.Session.Families, c[colSessionFamilies].str()) }),
		r.eachIn(colOtelTraceID, rows, func(ev *schema.Event) { ev.Otel = r.otel.put(schema.Otel{}) }, func(ev *schema.Event) { ev.Otel.TraceID = c[colOtelTraceID].str() }),
		r.each(colOtelSpanID, rows, func(ev *schema.Event) { ev.Otel.SpanID = c[colOtelSpanID].str() }),
		r.eachIn(colDNSHost, rows, func(ev *schema.Event) { ev.DNS = &schema.DNS{} }, func(ev *schema.Event) { ev.DNS.Host = c[colDNSHost].str() }),
		r.list(colDNSAddrs, rows, func(ev *schema.Event) { ev.DNS.Addrs = append(ev.DNS.Addrs, c[colDNSAddrs].str()) }),
		r.eachIn(colPodNamespace, rows, func(ev *schema.Event) { ev.Pod = r.pod.put(schema.Pod{}) }, func(ev *schema.Event) { ev.Pod.Namespace = c[colPodNamespace].str() }),
		r.each(colPodName, rows, func(ev *schema.Event) { ev.Pod.Name = c[colPodName].str() }),
		r.each(colPodContainerID, rows, func(ev *schema.Event) { ev.Pod.ContainerID = c[colPodContainerID].str() }),
		r.eachIn(colAuthDirection, rows, func(ev *schema.Event) { ev.Auth = r.auth.put(schema.Auth{}) }, func(ev *schema.Event) { ev.Auth.Direction = c[colAuthDirection].str() }),
		r.each(colAuthType, rows, func(ev *schema.Event) { ev.Auth.Type = c[colAuthType].str() }),
		r.each(colAuthUser, rows, func(ev *schema.Event) { ev.Auth.User = c[colAuthUser].str() }),
		r.each(colAuthSubject, rows, func(ev *schema.Event) { ev.Auth.Subject = c[colAuthSubject].str() }),
		r.each(colAuthOutcome, rows, func(ev *schema.Event) { ev.Auth.Outcome = c[colAuthOutcome].str() }),
		r.each(colAuthMethod, rows, func(ev *schema.Event) { ev.Auth.Method = c[colAuthMethod].str() }),
		r.each(colAuthPath, rows, func(ev *schema.Event) { ev.Auth.Path = c[colAuthPath].str() }),
		r.each(colAuthRule, rows, func(ev *schema.Event) { ev.Auth.Rule = c[colAuthRule].str() }),
		r.each(colAuthMissing, rows, func(ev *schema.Event) { ev.Auth.Missing = c[colAuthMissing].str() }),
	)
}
