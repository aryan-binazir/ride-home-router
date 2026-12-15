package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/web"
)

func TestPlannerBrowserContainment(t *testing.T) {
	browser := os.Getenv("BROWSER_TEST_BINARY")
	if browser == "" {
		t.Skip("BROWSER_TEST_BINARY is not set")
	}
	renderer := loadEmbeddedTemplates(t)
	view := IndexPageView{ActivePage: ActivePageHome, ActivityLocations: []models.ActivityLocation{{ID: 1, Name: "Youth Center", Address: "1 Main St"}}}
	for i := range 1000 {
		view.Participants = append(view.Participants, models.Participant{ID: int64(i + 1), Name: fmt.Sprintf("Rider %d", i), Address: "1 Main St"})
	}
	for i := range 220 {
		view.Drivers = append(view.Drivers, models.Driver{ID: int64(i + 1), Name: fmt.Sprintf("Driver %d", i), Address: "2 Main St", VehicleCapacity: 4})
	}
	for i, name := range []string{"Youth club - 40 riders", "Friday program - 80 riders", "Community day - 300 riders", "Triangle gathering - 500 riders", "Durham neighbors", "Chapel Hill neighbors", "Raleigh neighbors"} {
		view.Labels = append(view.Labels, models.Label{ID: int64(i + 1), Name: name})
	}
	var page bytes.Buffer
	if err := renderer.Render(&page, "index.html", view); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		//nolint:gosec // Names are fixed test assets below.
		b, e := os.ReadFile(filepath.Join("../../web/static", name))
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	var routePage bytes.Buffer
	results := RouteResultsView{
		ActivityLocation: &view.ActivityLocations[0], RouteTime: "18:30", SessionID: "test", Mode: "dropoff",
	}
	for i := range 4 {
		results.Routes = append(results.Routes, models.CalculatedRoute{
			Driver: &view.Drivers[i], EffectiveCapacity: 4, Stops: []models.RouteStop{{Participant: &view.Participants[i]}},
		})
		results.Timings = append(results.Timings, RouteTiming{Status: "missing_key", Message: "Timings need the Google Maps key. Ask an administrator."})
	}
	results.Timings[0] = RouteTiming{Status: timingStale, Message: messageTimingsStale}
	results.Timings[1] = RouteTiming{Status: timingMeasured, Route: &results.Routes[1]}
	if err := renderer.Render(&routePage, "route_results", results); err != nil {
		t.Fatal(err)
	}
	routeJSON, err := json.Marshal(routePage.String())
	if err != nil {
		t.Fatal(err)
	}
	html := strings.ReplaceAll(page.String(), ` onerror="document.documentElement.classList.add('planner-load-failed')"`, "")
	for _, name := range []string{"css/style.css", "css/editors.css", "css/planner.css"} {
		html = strings.ReplaceAll(html, `<link rel="stylesheet" href="`+web.AssetURL(name)+`">`, "<style>"+read(name)+"</style>")
	}
	html = strings.ReplaceAll(html, `<script src="`+web.AssetURL("js/navigation.js")+`" defer></script>`, "")
	html = strings.Replace(html, "</body>", "<script>"+read("js/navigation.js")+"</script></body>", 1)
	for _, name := range []string{"event-planner.js", "ui.js"} {
		html = strings.ReplaceAll(html, `<script src="`+web.AssetURL("js/"+name)+`" defer></script>`, "<script>"+read("js/"+name)+"</script>")
	}
	html = strings.ReplaceAll(html, `<script src="`+web.AssetURL("js/htmx.min.js")+`"></script>`, "<script>"+read("js/htmx.min.js")+"</script>")
	html = strings.ReplaceAll(html, `<script src="`+web.AssetURL("js/auth.js")+`" defer></script>`, "")
	for _, size := range [][2]int{{821, 850}, {844, 390}, {1000, 850}, {1440, 1100}, {1780, 940}, {2000, 1500}, {390, 844}, {320, 568}, {820, 1024}, {3840, 2160}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "rhr-layout-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			script := `<pre id="qa-result" style="position:fixed;display:none"></pre><script>
window.addEventListener('load',()=>{
 const errors=[]; const check=(ok,msg)=>{if(!ok)errors.push(msg)};
 const wide=innerWidth>=821;
 const strip=document.querySelector('.ios-status-bar');
 if (navigator.standalone && /iPhone/.test(navigator.userAgent)) {
  check(strip?.offsetHeight===11 && strip.offsetWidth===innerWidth && strip.getBoundingClientRect().top===0,'missing iOS status bar strip');
  if (strip) {
   const style=getComputedStyle(strip);
   check(style.position==='fixed' && style.backgroundClip==='text' && !strip.textContent && style.pointerEvents==='none','status bar strip must be invisible and non-interactive');
  }
 } else check(!strip?.offsetHeight,'status bar strip visible outside iOS standalone');

 const time=document.getElementById('route-time');
 const mode=document.querySelector('.route-options .radio-group');
 const label=document.getElementById('route-time-label');
 for(const text of ['Depart activity location at','Arrive at activity location by']) {
  label.textContent=text;
  const timeBox=time.getBoundingClientRect(), modeBox=mode.getBoundingClientRect();
  if(modeBox.left>=timeBox.right || modeBox.right<=timeBox.left) {
   check(Math.abs(timeBox.top-modeBox.top)<1,'route time and mode tops misaligned: '+text);
   check(Math.abs(timeBox.bottom-modeBox.bottom)<1,'route time and mode bottoms misaligned: '+text);
  } else check(timeBox.bottom<=modeBox.top || modeBox.bottom<=timeBox.top,'stacked route controls overlap: '+text);
  for(const control of [time,mode]) {
   const box=control.getBoundingClientRect(), panel=document.querySelector('.route-options').getBoundingClientRect();
   check(box.left>=panel.left && box.right<=panel.right,'route control outside panel: '+text);
  }
 }

 for(const kind of ['participants','drivers']) {
  const dialog=document.getElementById(kind+'-dialog');
  check(dialog instanceof HTMLDialogElement && !dialog.open,kind+' modal initially closed');
  const launch=document.querySelector('[onclick*="'+kind+'-dialog"]');
  check(launch.getBoundingClientRect().height>0,kind+' picker button visible');
  launch.click();
  const box=dialog.getBoundingClientRect();
  check(dialog.open && box.left>=0 && box.right<=innerWidth && box.top>=0 && box.bottom<=innerHeight,kind+' modal contained');
  check(dialog.querySelector('.roster-dialog-body').scrollHeight>dialog.querySelector('.roster-dialog-body').clientHeight,kind+' roster scrolls');
  const input=dialog.querySelector('input[type=checkbox]'); input.checked=true; input.dispatchEvent(new Event('change',{bubbles:true}));
  dialog.querySelector('.roster-dialog-footer button').click();
  check(!dialog.open && input.checked && input.form.id==='event-form',kind+' selection retained in event form');
 }

 const fits=selector=>{
  for(const element of document.querySelectorAll(selector)) {
   check(element.scrollWidth<=element.clientWidth+1,element.className+' overflows '+element.clientWidth);
  }
 };
 const nav=document.getElementById('primary-navigation'),sheet=document.getElementById('nav-sheet');
 const signOut=nav.querySelector('[data-sign-out]');
 check(!signOut.hidden && signOut.checkVisibility({visibilityProperty:true})===wide,'desktop sign out must render before authentication loads');
 const checkSheet=(button,links)=>{
  button.click();
  check(sheet.matches(':modal') && sheet.contains(document.activeElement),'navigation did not open modally');
  const destinations=[...sheet.querySelectorAll('a')].filter(a=>a.offsetWidth).map(a=>a.pathname);
  check(destinations.join()===links.join(),'wrong destinations: '+destinations);
  check(sheet.getBoundingClientRect().bottom<=innerHeight,'sheet offscreen');
  sheet.querySelector('button').click();
  check(!sheet.open && document.activeElement===button,'navigation did not restore focus');
 };
 const roster=['/participants','/drivers','/labels','/activity-locations','/vans'];
 const disclosure=nav.querySelector('.roster-menu'),tab=disclosure.querySelector('summary');
 const banner=document.querySelector('#event-form .ride-hero');
 if(wide){
  check(nav.offsetHeight && nav.getBoundingClientRect().top===0,'desktop navigation moved');
  check(document.querySelector('.ride-grid').getBoundingClientRect().top===document.querySelector('.appbar').getBoundingClientRect().bottom,'desktop banner still takes space');
  tab.click();
  check(nav.querySelector('.roster-menu a').offsetWidth,'desktop roster did not open');
  document.querySelector('.ride-panel h2').click();
  check(!nav.querySelector('details').open,'desktop roster stayed open');
 }else{
  const bar=nav.getBoundingClientRect();
  check(bar.bottom===innerHeight-16,'tabs must float above the bottom');
  check(bar.left>0 && Math.abs(bar.left-(document.documentElement.clientWidth-bar.right))<1,'tabs need equal side gaps');
  check(parseFloat(getComputedStyle(document.querySelector('.app-shell')).paddingBottom)>=innerHeight-bar.top,'page does not reserve space for tabs');
  const tabs=[...nav.children].filter(el=>el.offsetWidth);
  check(tabs.length===4 && tabs.every(el=>el.offsetWidth>=44 && el.offsetHeight>=44),'expected four tappable tabs');
  check(banner.offsetHeight>0 && banner.offsetHeight<=96,'mobile planner banner missing or too tall');
  tab.click();
  const popup=disclosure.querySelector('div').getBoundingClientRect();
  check(disclosure.open && popup.top>=0 && popup.bottom<bar.top && popup.left>=0 && popup.right<=innerWidth,'roster must fit above tabs');
  check([...disclosure.querySelectorAll('a')].filter(a=>a.offsetWidth).map(a=>a.pathname).join()===roster.join(),'wrong mobile roster links');
  for(const item of tabs){
   const box=item.getBoundingClientRect();
   check(item.contains(document.elementFromPoint(box.x+box.width/2,box.y+box.height/2)),'roster blocks a tab');
  }
  tab.click();
  check(!disclosure.open,'second tap did not close roster');
  tab.click();
  document.elementFromPoint(10,10).click();
  check(!disclosure.open,'outside tap did not close roster');
  window.scrollTo(0,document.documentElement.scrollHeight);
  check(document.getElementById('calculate-btn').getBoundingClientRect().bottom<=nav.getBoundingClientRect().top,'tabs cover calculate');
  window.scrollTo(0,0);
 }
 fits('html,.appbar,.ride-panel,.ride-ticket,.route-options,.choose-people');
 if(wide)check(document.documentElement.scrollHeight===innerHeight,'planner extends below viewport');
 const meter=document.getElementById('seat-meter'), track=meter.querySelector('.seat-meter-track');
 const checkMeter=(text,percent,fill,state)=>{
  check(document.getElementById('seat-meter-text').textContent===text,'wrong seat count for '+text);
  check(document.getElementById('seat-meter-percent').textContent===percent,'wrong percentage for '+text);
  check(meter.dataset.state===state,'wrong capacity state for '+text);
  check(track.offsetWidth>0 && Math.abs(track.firstElementChild.offsetWidth-track.offsetWidth*fill)<1,'wrong fill for '+text);
  check(meter.offsetHeight<=24 && meter.scrollWidth<=meter.clientWidth,'seat meter wrapped or overflowed for '+text);
 };
 checkMeter('1 / 4 seats','25%',.25,'ok');
 const riders=document.querySelectorAll('.participant-checkbox'), drivers=document.querySelectorAll('.driver-checkbox');
 const selectPeople=(riderCount,driverCount)=>{
  riders.forEach((input,i)=>input.checked=i<riderCount);
  drivers.forEach((input,i)=>input.checked=i<driverCount);
  drivers[0].dispatchEvent(new Event('change',{bubbles:true}));
 };
 selectPeople(276,75);
 checkMeter('276 / 300 seats','92%',.92,'ok');
 selectPeople(299,75);
 checkMeter('299 / 300 seats','<100%',299/300,'ok');
 selectPeople(300,75);
 checkMeter('300 / 300 seats','100%',1,'ok');
 selectPeople(301,75);
 checkMeter('301 / 300 seats','>100%',1,'short');
 selectPeople(315,75);
 checkMeter('315 / 300 seats','105%',1,'short');
 selectPeople(1,0);
 checkMeter('Choose drivers to add seats','',0,'short');
 selectPeople(1,1);
 const target=document.querySelector('#results-section'), xhr={};
 document.body.dispatchEvent(new CustomEvent("htmx:beforeRequest",{detail:{xhr,elt:document.getElementById("calculate-btn")}}));
 target.innerHTML=ROUTE_HTML;
 const routeHeader=target.querySelector('.ride-hero');
 check((getComputedStyle(routeHeader).backgroundImage!=='none')===!wide,'route banner must be mobile only');
 check(routeHeader.querySelector('.ride-back').offsetHeight && routeHeader.querySelector('time').offsetHeight,'missing route controls or time');
 const menu=target.querySelector('.results-menu');
 if(wide)check(!menu.offsetWidth && nav.offsetHeight,'desktop results navigation changed');
 else{
  const actions=target.querySelector('.handoff-actions');
  check(!nav.offsetHeight && actions.getBoundingClientRect().bottom===innerHeight,'results must replace tabs');
  check(menu.offsetWidth>=44 && actions.offsetHeight<=72,'expected one mobile action row');
  fits('.handoff-actions,.handoff-actions button');
  checkSheet(menu,['/','/history','/settings',...roster]);
 }
 target.querySelector('.results-body').insertAdjacentHTML('afterbegin','<div style="height:20000px">Long route list</div>');
 fits('html,.ride-board,.route-card,.car-heading,.route-footer,.stop-item,.ride-toolbar');
 const cards=[...target.querySelectorAll('.route-card')];
 const timings=cards[0].querySelector('.route-timings');
 const stopsTop=cards[0].querySelector('.ride-stops').offsetTop;
 timings.replaceChildren(cards[1].querySelector('.leg-distances').cloneNode(true));
 check(cards[0].querySelector('.ride-stops').offsetTop===stopsTop,'timings refresh moved the stops');
 if(innerWidth>=1700)check(cards.every(card=>card.offsetTop===cards[0].offsetTop),'four routes no longer fit in a row');
 if(innerWidth>=790) {
  const actions=cards[0].querySelectorAll('.route-footer button');
  check(actions[0].offsetTop===actions[2].offsetTop,'preview wrapped');
 } else {
  cards[1].querySelector('.car-toggle').click();
  check(!cards[0].querySelector('.car-body').offsetHeight && cards[1].querySelector('.car-body').offsetHeight,'mobile accordion did not switch drivers');
 }
 check(!document.getElementById('event-form').getClientRects().length,'form still visible after calculation');
 const date=target.querySelector('[name="event_date"]'), notes=target.querySelector('[name="notes"]'), save=target.querySelector('button[type="submit"]');
 document.body.dispatchEvent(new CustomEvent('htmx:afterSwap',{detail:{target,xhr}}));
 setTimeout(()=>{
  if(wide)check(scrollY===0,'document scrolled after calculate: '+scrollY);
  target.querySelector('.route-card').scrollIntoView();
  target.querySelector('.handoff-actions [data-session-action="save"]').click();
  const panel=document.getElementById('save-event-panel');
  check(panel.open && panel.getBoundingClientRect().width<=innerWidth,'save dialog did not fit');
  const spinner=panel.querySelector('#save-loading'), saveTop=save.getBoundingClientRect().top;
  spinner.classList.add('htmx-request');
  check(spinner.offsetWidth && save.getBoundingClientRect().top===saveTop,'save indicator moved the dialog');
  spinner.classList.remove('htmx-request');
  date.focus();
  check(date.labels.length===1&&notes.labels.length===1,'save labels must identify their fields');
  check(Math.abs(date.getBoundingClientRect().height-notes.getBoundingClientRect().height)<1,'notes height differs from date');
  check(Math.abs(date.getBoundingClientRect().height-save.getBoundingClientRect().height)<1,'save height differs from date');
  fits('#save-event-panel,.save-event-fields');
  if(wide) {check(scrollY===0,'document scrolled on focus/save: '+scrollY);check(document.querySelector('.results-scroll').scrollTop>0,'results did not scroll');check(document.querySelector('.appbar').getBoundingClientRect().top===0,'header offscreen');}
  panel.close();
  target.querySelector('.ride-back').click();
  if(!wide)check(nav.offsetHeight && !menu.offsetHeight,'edit plan did not restore tabs');
  const back=document.getElementById('back-to-routes');
  check(back.offsetHeight>0 && document.activeElement===banner.querySelector('h1'),'edit plan lost back button or heading focus');
  const previous=time.value;
  time.value=previous==='17:45'?'18:00':'17:45';
  time.dispatchEvent(new Event('change',{bubbles:true}));
  check(back.textContent.includes('Discard changes'),'silent discard');
  time.value=previous;
  time.dispatchEvent(new Event('change',{bubbles:true}));
  check(back.textContent.includes('Back to routes'),'unchanged edit treated as dirty');
  back.click();
  check(target.getClientRects().length>0,'return to routes failed');
  if(!wide)check(!nav.offsetHeight && menu.offsetHeight,'return to routes did not restore menu');
  document.querySelector('#qa-result').textContent=errors.length?errors.join('; '):'PASS';
 },300);
});</script>`
			script = strings.Replace(script, "ROUTE_HTML", string(routeJSON), 1)
			fixture := html
			if size[0] == 390 || size[0] == 320 {
				fixture = strings.Replace(html, "<head>", fmt.Sprintf(`<head><script>
Object.defineProperties(navigator, {userAgent: {value: 'iPhone'}, standalone: {value: %t}});
</script>`, size[0] == 390), 1)
			}
			end := strings.LastIndex(fixture, "</body>")
			file := filepath.Join(dir, "fixture.html")
			if err := os.WriteFile(file, []byte(fixture[:end]+script+fixture[end:]), 0o600); err != nil {
				t.Fatal(err)
			}
			out := runBrowserCDP(t, browser, file, fmt.Sprint(size[0]), fmt.Sprint(size[1]), "#qa-result")
			if out != "PASS" {
				t.Fatalf("layout regression: %s", out)
			}
		})
	}
}

func runBrowserCDP(t *testing.T, browser, target, width, height, selector string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	//nolint:gosec // Fixed test runner; browser is an explicit test-only executable.
	cmd := exec.CommandContext(ctx, "node", "../../web/static/js/frontend-browser.test.js", "--browser-cdp", browser, target, width, height, selector)
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("browser: %v: %s", err, stderr.String())
	}
	return string(out)
}
