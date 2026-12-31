package site

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Drive the actual keyboard and click handlers in both site variants. The
// extra script is covered by the test page's CSP just like the explorer.
func TestBrowserEscape(t *testing.T) {
	bin := browser(t)
	m := sampleModel("")
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live=%t", live), func(t *testing.T) {
			js, css, policy := appJS, siteCSS, csp
			if live {
				b, err := LivePage(m, 3)
				if err != nil {
					t.Fatal(err)
				}
				js = string(inline(t, b, "<script>", "</script>"))
				css += liveCSS
				policy = strings.Replace(policy, "connect-src 'none'", "connect-src 'self'", 1)
			}
			b, err := page(m, js+"\n"+escapeChecks, css, policy)
			if err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write(b)
			})
			mux.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"Revision\":3,\"Hosts\":[{\"Target\":\"one\"},{\"Target\":\"two\"}]}\n\n")
			})
			mux.HandleFunc("GET /forms", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `[{"Name":["query"],"Title":"Search","Fields":[{"Label":"Name","Source":1}]}]`)
			})
			mux.HandleFunc("GET /history", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `["demo"]`)
			})
			mux.HandleFunc("GET /history/demo", func(w http.ResponseWriter, _ *http.Request) {
				WriteLiveData(w, b)
			})
			mux.HandleFunc("GET /data", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Revision", "3")
				WriteLiveData(w, b)
			})
			mux.HandleFunc("POST /", func(_ http.ResponseWriter, r *http.Request) {
				t.Errorf("undo sent a command to %s", r.URL.Path)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			dom := browseURL(t, bin, srv.URL+"/#/mesh/svc/0")
			const result = `<pre id="escape-result">`
			_, got, ok := strings.Cut(dom, result)
			if !ok || !strings.HasPrefix(got, "ok</pre>") {
				t.Errorf("Escape checks did not pass: %.300s", got)
			}
		})
	}
}

const escapeChecks = `
window.addEventListener('load',async function () {
  const result=document.createElement('pre');
  result.id='escape-result';
  const query=s=>document.querySelector(s);
  const key=k=>document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:k,bubbles:true,cancelable:true}));
  const esc=()=>key('Escape');
  const want=(ok,what)=>{ if(!ok) { throw new Error(what); } };
  async function until(fn,what) {
    for(let i=0;i<100;i++) {
      if(fn()) {return;}
      await new Promise(resolve=>setTimeout(resolve,10));
    }
    throw new Error(what);
  }
  try {
    const start=location.hash;
    esc(); want(location.hash===start,'empty history left deep link');
    const before=query('#filters').hidden;
    key('F');key('Q');esc();
    want(query('#filters').hidden!==before,'filters restored too soon');
    esc();want(query('#filters').hidden===before,'filters did not return');
    if(before){key('F');}
    const input=query('#filters input');
    const type=value=>{input.value=value;input.dispatchEvent(new Event('input',{bubbles:true}));};
    input.focus();type('pay');key('Enter');
    input.focus();type('d');type('db');esc();
    want(input.value==='pay','previous nonempty filter');
    esc();want(input.value==='','first filter');
    key('c');want(query('[data-key=c]').textContent.includes('Whole mesh'),'enter walk');
    key('d');esc();
    want(!query('#detail').hidden && query('[data-key=c]').textContent.includes('Whole mesh'),'undo inside walk');
    esc();want(location.hash===start && !query('[data-key=c]').textContent.includes('Whole mesh'),'leave walk');
    key('j');esc();want(location.hash===start,'pending selection');
    key('b');key('j');esc();esc();want(location.hash===start,'undo grouping and selection');
    key('w');want(query('#detail').contains(document.activeElement),'enter details');
    esc();want(!query('#detail').contains(document.activeElement),'leave details');
    query('[data-tab=health]').click();
    await until(()=>!query('.canvas'),'enter health');
    key('?');esc();want(!query('dialog[open]') && location.hash==='#/health','help');
    esc();want(location.hash===start && query('.canvas'),'back from tab');
    key('V');
    const tab=query('[data-tab=health]');
    tab.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true}));
    tab.focus();tab.dispatchEvent(new MouseEvent('click',{bubbles:true,detail:1}));
    await until(()=>!query('.canvas'),'second tab visit');
    esc();want(query('#view').hidden && !query('#detail').hidden,'details only');
    esc();want(!query('#view').hidden,'one undo per click');
    const canvas=query('.canvas'), g=canvas.querySelector('g');
    const initial=g.getAttribute('transform');
    for(let i=0;i<3;i++){canvas.dispatchEvent(new WheelEvent('wheel',{deltaY:-1,bubbles:true,cancelable:true}));}
    want(initial!==g.getAttribute('transform'),'wheel');
    esc();want(query('.canvas g').getAttribute('transform')===initial,'continuous zoom');
    if(query('.live-bar')){
      const metric=()=>query('[data-key=M]').textContent;
      const label=metric();
      key('M');key('B');esc();
      want(metric()!==label,'line width undone too soon');
      esc();want(metric()===label,'line width');
      key('A');esc();want(query('.activity').hidden,'activity');
      await until(()=>!query('[data-key=H]').disabled,'hosts loaded');
      key('H');query('.live-list button:nth-child(2)').click();
      esc();want(query('.live-list button').getAttribute('aria-pressed')==='true','previous host');
      query('.live-item button').click();
      await until(()=>query('dialog[open] .live-choices button'),'host commands');
      esc();want(query('.live-hosts[open]'),'return to hosts');
      esc();want(!query('dialog[open]'),'leave hosts');
      key(':');await until(()=>query('.live-choices button'),'commands');
      const search=query('.live-body input');
      search.value='quer';search.dispatchEvent(new Event('input'));
      query('.live-choices button').click();
      want(query('.command-fields'),'open form');
      esc();await until(()=>query('dialog[open] .live-choices button'),'back from form');
      want(query('.live-body input').value==='quer','restore menu query');
      esc();want(!query('dialog[open]'),'leave commands');
      key('T');await until(()=>query('.timeline-controls button'),'timeline');
      query('.timeline-controls button').click();
      await until(()=>!query('.live-banner').hidden,'historical build');
      esc();await until(()=>query('.live-banner').hidden && location.hash===start,'return from history');
      key('T');await until(()=>query('.timeline-controls button'),'timeline comparison');
      query('.timeline-controls button:nth-of-type(2)').click();
      await until(()=>!query('.live-banner').hidden,'compare');
      esc();await until(()=>query('.live-banner').hidden,'clear comparison');
    }
    result.textContent='ok';
  }catch(e){result.textContent=String(e)+' at '+location.hash;}
  document.body.appendChild(result);
});
`
