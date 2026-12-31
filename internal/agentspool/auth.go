package agentspool

import "git.buetow.org/iormesh/internal/schema"

// Auth shares only the socket, timing and Java context of HTTP records.
// It never advances an HTTP request sequence.
type Auth struct {
	Span     HTTP
	Evidence schema.Auth
}

func (Auth) isRecord() {}
func decodeAuth(rec []byte) (Record, error) {
	if len(rec) < 48 || le.Uint32(rec[36:]) != 11 {
		return nil, errMalformed
	}
	ss, err := decodeStrings(rec, 48, 11)
	if err != nil {
		return nil, err
	}
	h := HTTP{ExitMono: le.Uint64(rec[8:]), StackID: le.Uint64(rec[16:]), ThreadID: le.Uint64(rec[24:]), KTID: int32(le.Uint32(rec[32:])), StartMono: le.Uint64(rec[40:]), Local: ss[8], Remote: ss[9], Server: ss[0] == "in", Held: true}
	a := schema.Auth{Direction: ss[0], Type: ss[1], User: ss[2], Subject: ss[3], Outcome: ss[4], Method: ss[5], Path: ss[6], Rule: ss[7], Missing: ss[10]}
	if h.KTID < 0 || h.StartMono == 0 || h.StartMono > h.ExitMono || !a.Valid() {
		return nil, errMalformed
	}
	return Auth{Span: h, Evidence: a}, nil
}
