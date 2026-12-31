package site

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLiveDataBlocks(t *testing.T) {
	const head = `<script type="application/json" id="model">{"run":{}}</script>`
	const start = `<script type="application/json" class="part" id="part-threads-0">`
	for _, tail := range []string{"", start + `[{"id":7}]</script><script>unexpected()</script>`} {
		w := httptest.NewRecorder()
		WriteLiveData(w, []byte(head+tail))
		var got struct {
			Model json.RawMessage
			Parts map[string]string
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || string(got.Model) != `{"run":{}}` || got.Parts == nil {
			t.Fatal(w.Body)
		}
		if tail != "" && got.Parts["part-threads-0"] != `[{"id":7}]` {
			t.Fatal(got.Parts)
		}
	}
	for _, raw := range []string{"", head + start, head + start + `oops</script>`} {
		w := httptest.NewRecorder()
		WriteLiveData(w, []byte(raw))
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatal(raw, w.Code)
		}
	}
}
