package site

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
)

var partID = regexp.MustCompile(`^part-(conversations|threads|processes|sources)-[0-9]+$`)

// WriteLiveData returns only the inert JSON from a generated site.
// Keep parts encoded until the browser opens their corresponding screen.
func WriteLiveData(w http.ResponseWriter, page []byte) {
	_, rest, ok := bytes.Cut(page, []byte(`<script type="application/json" id="model">`))
	head, rest, end := bytes.Cut(rest, []byte("</script>"))
	if !ok || !end || !json.Valid(head) {
		http.Error(w, "build data unavailable", http.StatusUnprocessableEntity)
		return
	}
	parts := map[string]string{}
	for {
		_, tail, found := bytes.Cut(rest, []byte(`<script type="application/json" class="part" id="`))
		if !found {
			break
		}
		id, tail, found := bytes.Cut(tail, []byte(`">`))
		block, next, closed := bytes.Cut(tail, []byte("</script>"))
		if !found || !closed || !partID.Match(id) || !json.Valid(block) {
			http.Error(w, "build part unavailable", http.StatusUnprocessableEntity)
			return
		}
		parts[string(id)] = string(block)
		rest = next
	}
	_ = json.NewEncoder(w).Encode(struct {
		Model json.RawMessage
		Parts map[string]string
	}{head, parts})
}
