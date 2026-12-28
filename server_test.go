package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/matchmaterial-theoretical-vs-actual/internal/recon"
)

type harness struct {
	t    *testing.T
	srv  *httptest.Server
	path string
}

func newHarness(t *testing.T) *harness {
	path := filepath.Join(t.TempDir(), "book.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Date(2026, 12, 29, 9, 0, 0, 0, time.Local) }
	srv := httptest.NewServer(NewServer(store, fstest.MapFS{"index.html": {Data: []byte("ok")}}, clock))
	t.Cleanup(srv.Close)
	return &harness{t: t, srv: srv, path: path}
}

func (h *harness) do(method, path, ctype, body string, out any) int {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (h *harness) json(method, path, body string, out any) int {
	return h.do(method, path, "application/json", body, out)
}

func (h *harness) ok(method, path, body string) {
	h.t.Helper()
	var e map[string]any
	if code := h.json(method, path, body, &e); code != 200 {
		h.t.Fatalf("%s %s %s: %d %v", method, path, body, code, e)
	}
}

func (h *harness) refused(method, path, body string) string {
	h.t.Helper()
	var e map[string]any
	if code := h.json(method, path, body, &e); code == 200 {
		h.t.Fatalf("%s %s %s was accepted", method, path, body)
	}
	msg, _ := e["error"].(string)
	return msg
}

func TestWholeJobThroughTheAPI(t *testing.T) {
	h := newHarness(t)
	h.ok("PUT", "/api/element", `{"name":"Slab S1","floor":"1st floor"}`)
	h.ok("PUT", "/api/project", `{"name":"Test site","bagKg":"50"}`)
	h.ok("POST", "/api/entry", `{"kind":"theory","element":"E1","material":"concrete","quantity":"12.6","unit":"m3","basis":"BOQ 5.3"}`)
	h.ok("POST", "/api/derive-cement", `{"element":"E1","kgPerM3":"320","basis":"M20 site-mixed"}`)
	// no allowance yet: the report must refuse a verdict
	h.ok("POST", "/api/entry", `{"kind":"issue","element":"E1","material":"cement","quantity":"85","unit":"bag","date":"2026-12-20","ref":"IS-1"}`)
	var rep recon.Report
	h.json("GET", "/api/report", "", &rep)
	if rep.Lines[0].Status != recon.NoAllowance {
		t.Fatalf("status %s before any allowance", rep.Lines[0].Status)
	}
	h.ok("POST", "/api/allowance", `{"class":"cement","wastage":"0","over":"3","under":"3","source":"CPWD GCC 2023 Sch F"}`)
	h.json("GET", "/api/report", "", &rep)
	// 12.6 m3 x 320 kg = 4,032 kg; upper 4,032 x 1.03 = 4,152.96 kg; 85 bags x 50 = 4,250 kg -> over by 97.04 kg
	l := rep.Lines[0]
	if l.Theory != 4_032_000 || l.Upper != 4_152_960 || l.Issued != 4_250_000 || l.Status != recon.Over {
		t.Fatalf("cement line %+v", l)
	}
	if !strings.Contains(l.Why, "97.040 kg over") {
		t.Fatalf("why %q", l.Why)
	}
}

func TestAPIRefusals(t *testing.T) {
	h := newHarness(t)
	h.ok("PUT", "/api/element", `{"name":"Slab S1","floor":"1F"}`)
	if msg := h.refused("POST", "/api/entry", `{"kind":"issue","element":"E1","material":"cement","quantity":"1,5","unit":"kg","date":"2026-12-20"}`); !strings.Contains(msg, "1,5") {
		t.Errorf("decimal comma message %q", msg)
	}
	h.refused("POST", "/api/entry", `{"kind":"issue","element":"E1","material":"cement","quantity":"10","unit":"bag","date":"2026-12-20"}`)
	h.refused("POST", "/api/entry", `{"kind":"issue","element":"E1","material":"Steel 12 mm","quantity":"10","unit":"kg","date":"2026-12-20"}`)
	h.refused("POST", "/api/entry", `{"kind":"issue","element":"E7","material":"cement","quantity":"10","unit":"kg","date":"2026-12-20"}`)
	h.refused("POST", "/api/entry", `{"kind":"issue","element":"E1","material":"cement","quantity":"10","unit":"kg","date":"2026-12-30"}`)
	h.refused("POST", "/api/allowance", `{"class":"cement","wastage":"0","over":"","under":"3","source":"x"}`)
	h.refused("POST", "/api/allowance", `{"class":"timber","wastage":"0","over":"1","under":"3","source":"x"}`)
	h.refused("PUT", "/api/project", `{"name":"x","bagKg":"500"}`)
	h.refused("PUT", "/api/element", `{"name":"slab s-1","floor":"1 F"}`)
	if code := h.do("POST", "/api/entry", "text/plain", `{"kind":"receipt"}`, nil); code == 200 {
		t.Error("a non-JSON write was accepted")
	}
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/entry", strings.NewReader(`{"kind":"receipt","material":"cement","quantity":"1","unit":"kg","date":"2026-12-01","ref":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin write answered %d", res.StatusCode)
	}
	if _, err := os.Stat(h.path); err != nil {
		t.Fatal("the element was not saved")
	}
	var book bookResponse
	h.json("GET", "/api/book", "", &book)
	if len(book.Entries) != 0 {
		t.Fatalf("refused writes left %d entries", len(book.Entries))
	}
}

func TestDryImportKeepsNothing(t *testing.T) {
	h := newHarness(t)
	file := "element,floor,material,dia_mm,quantity,unit\nSlab S1,1F,steel,10,100,kg\nBeam B1,1F,steel,12,50,kg\n"
	var res recon.ImportResult
	if code := h.do("POST", "/api/import?dry=1&basis=BBS+A", "text/csv", file, &res); code != 200 || res.Applied || len(res.NewElements) != 2 {
		t.Fatalf("dry run %d %+v", code, res)
	}
	var st stateResponse
	h.json("GET", "/api/state", "", &st)
	if len(st.Elements) != 0 || len(st.Theory) != 0 {
		t.Fatal("a dry run changed the book")
	}
	if code := h.do("POST", "/api/import?basis=BBS+A", "text/csv", file, &res); code != 200 || !res.Applied {
		t.Fatalf("import %d %+v", code, res)
	}
	h.json("GET", "/api/state", "", &st)
	if len(st.Elements) != 2 || len(st.Theory) != 2 {
		t.Fatalf("after import %+v", st)
	}
	var bad map[string]any
	if code := h.do("POST", "/api/import?basis=x", "text/csv", "element,floor,material,quantity,unit\nS9,1F,cement,\"80,50\",kg\n", &bad); code != 400 {
		t.Fatalf("bad import answered %d", code)
	}
}
