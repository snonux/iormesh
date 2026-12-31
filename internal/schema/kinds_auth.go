package schema

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// KindAuth records an opt-in application identity observation (#105).
const KindAuth = "auth"

type Auth struct {
	Direction string `json:"direction" parquet:"direction,dict"`
	Type      string `json:"type,omitempty" parquet:"type,dict"`
	User      string `json:"user,omitempty" parquet:"user,dict"`
	Subject   string `json:"subject,omitempty" parquet:"subject,dict"`
	Outcome   string `json:"outcome" parquet:"outcome,dict"`
	Method    string `json:"method,omitempty" parquet:"method,dict"`
	Path      string `json:"path,omitempty" parquet:"path,dict"`
	Rule      string `json:"rule" parquet:"rule,dict"`
	Missing   string `json:"missing,omitempty" parquet:"missing,dict"`
}

// A ring belongs to an application process. Check credential-like
// values again at the trust boundary, even with a matching rule digest.
var authCredential = regexp.MustCompile(`(?i)(^|\s)((bearer|basic)\s+|[a-z0-9_-]+[.][a-z0-9_-]+[.][a-z0-9_-]+($|\s))`)

// Valid checks the agent's bounded payload before admitting it to a trace.
func (a Auth) Valid() bool {
	if a.Rule == "" || (a.Direction != "in" && a.Direction != "out") {
		return false
	}
	for _, s := range []string{a.Type, a.User, a.Subject, a.Method, a.Path, a.Rule, a.Missing} {
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 256 || strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.ContainsAny(s, ". ") && authCredential.MatchString(s) {
			return false
		}
	}
	switch a.Outcome {
	case "none", "unknown":
		return (a.Outcome == "unknown" || a.Direction == "in" && a.Missing == "") && a.Type == "" && a.User == "" && a.Subject == ""
	case "claimed", "verified", "rejected", "failed":
		return a.Direction == "in" && a.Type != ""
	case "sent":
		return a.Direction == "out" && a.Type != ""
	}
	return false
}
