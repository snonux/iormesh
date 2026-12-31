package site

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/viewmodel"
)

func TestBrowserUnknownPeers(t *testing.T) {
	bin := browser(t)
	m := appModel(t)
	m.AppEdges = nil
	connect := func(ip, host string, port uint16, count int64) {
		m.AppEdges = append(m.AppEdges, viewmodel.AppEdge{
			From: "web", To: ip, External: true, Conns: count, Unresolved: count,
			Targets: []viewmodel.AppTarget{{Port: port, Host: host, Conns: count, Unresolved: count}},
		})
	}
	connect("127.0.0.1", "alpha", 2003, 5)
	connect("::1", "beta", 2003, 5)
	for i := 1; i <= 9; i++ {
		connect(fmt.Sprintf("192.0.2.%d", i), "", 6379, 1)
	}
	for i := range 11 {
		connect("2001:db8::1", "", uint16(8000+i), 1)
	}
	connect("198.51.100.1", "", 443, 5)
	m.DNSNames = map[string]string{"198.51.100.1": "<b>db</b>"}
	b, err := page(m, liveMeshJS+"\n"+appJS+"\n"+unknownChecks, siteCSS, csp)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), IndexName)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	dom := browseURL(t, bin, "file://"+path+"#/mesh/app/b1")
	_, got, ok := strings.Cut(dom, `<pre id="peer-result">`)
	if !ok || !strings.HasPrefix(got, "ok</pre>") {
		t.Errorf("unknown peers: %.500s", got)
	}
}

const unknownChecks = `
window.addEventListener('load',async function () {
  const result=document.createElement('pre');
  result.id='peer-result';
  const main=document.querySelector('main');
  const has=s=>main.textContent.includes(s);
  const key=k=>document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:k,bubbles:true,cancelable:true}));
  const want=(ok,what)=>{ if(!ok) { throw new Error(what); } };
  try {
    want(has('Local to each host · alpha, beta'),'loopback scope');
    want(has('<b>db</b>:443') && !Array.from(main.querySelectorAll('b')).some(b=>b.textContent==='db'),'DNS label');
    want(has('9 addresses:6379') && has('other unknown (4 destinations)'),'pool or cap');
    want(has('31 of 35 unknown destination connections'),'coverage');
    key('p');
    want(has('[2001:db8::1]:8010') && has('192.0.2.9:6379') && !has('other unknown'),'expand');
    key('Escape');
    want(has('other unknown (4 destinations)'),'undo expand');
    key('s');
    want(has('web → Unknown') && has('35 connections') && has('35 unresolved'),'combine');
    key('Escape');
    want(has('9 addresses:6379'),'undo combine');
    const edge=(to,n)=>({from:'web',to,external:true,targets:[{edge:0,port:80,conns:n,unresolved:n}]});
    const rows=[edge('192.0.2.1',90),edge('192.0.2.2',9),edge('192.0.2.3',1)];
    rows[0].targets[0].hostname='db.local';
    const graph=appGraph({app_edges:rows,edges:[{to:'test'}]});
    const busy=graph.view('busy');
    want(busy.summary.covered===90 && busy.summary.count===2 && busy.names.some(n=>n.label==='db.local:80'),'90% cutoff');
    for (const mode of ['busy','all','one']) {
      const edges=graph.view(mode).edges;
      for (const field of ['conns','unresolved']) {
        want(edges.reduce((n,e)=>n+e[field],0)===100,mode+' '+field);
      }
    }
    const older=edge('store',3);
    older.external=false;
    older.from='(untraced)';
    const ports=edge('192.0.2.5',5);
    ports.targets[0].address='192.0.2.5:80';
    ports.targets.push({edge:0,address:'192.0.2.5:443',port:443,conns:4,unresolved:4});
    const model={app_edges:[older,ports],edges:[{to:'test'}]};
    let apps=appGraph(model);
    const ui={byApp:()=>true,apps:()=>apps,appView:()=>apps.view('busy'),model:()=>model,
      mesh:{},hostsOfService:()=>[],appLabel:id=>apps.nodes.get(id).label,
      resetApps:m=>{apps=appGraph(m);}};
    const live=createLiveMesh(ui,{past:()=>true,ask:async ()=>'billing'});
    const find=label=>ui.appView().names.find(n=>n.label===label);
    want(find('untraced callers')?.outgoing===3,'legacy caller');
    const actions=live.actionList(find('192.0.2.5:443').name);
    await actions.find(([label])=>label==='Rename or assign application')[1]();
    want(find('billing')?.incoming===4 && find('192.0.2.5:80')?.incoming===5,'workspace port scope');
    result.textContent='ok';
  } catch(e) {result.textContent=e.message+' '+main.textContent.slice(0,400);}
  document.body.appendChild(result);
});`
