package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/matchmaterial-theoretical-vs-actual/internal/recon"
)

// maxBodyBytes caps every request body. A baseline file of thousands of rows
// is well inside it.
const maxBodyBytes = 4 << 20

// Server is the local web interface and its JSON API over one Store. The
// interface is served from the binary and talks only to /api on the same
// loopback address.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock; tests pass a fixed one.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/report", s.handleReport)
	s.mux.HandleFunc("GET /api/book", s.handleBook)
	s.mux.HandleFunc("GET /api/report.csv", s.handleReportCSV)
	s.mux.HandleFunc("GET /api/book.csv", s.handleBookCSV)
	s.mux.HandleFunc("PUT /api/project", s.handleProject)
	s.mux.HandleFunc("PUT /api/element", s.handleElement)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	s.mux.HandleFunc("POST /api/derive-cement", s.handleDerive)
	s.mux.HandleFunc("POST /api/allowance", s.handleAllowance)
	s.mux.HandleFunc("POST /api/import", s.handleImport)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A write must come from this tool's own page, not from another site the
	// browser has open: a cross-site form post carries no JSON content type.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeError(w, http.StatusForbidden, errors.New("writes are accepted only from this tool's own page"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type stateResponse struct {
	Today      string               `json:"today"`
	DataFile   string               `json:"dataFile"`
	Project    recon.Project        `json:"project"`
	Elements   []recon.Element      `json:"elements"`
	Materials  []recon.MaterialInfo `json:"materials"`
	Classes    []recon.Class        `json:"classes"`
	Presets    []recon.Preset       `json:"presets"`
	Allowances any                  `json:"allowances"`
	LookAlikes []string             `json:"lookAlikes"`
	Theory     []recon.Entry        `json:"theory"` // baselines in force, for the forms
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: s.now().Format("2006-01-02"), DataFile: s.store.Path(),
		Materials: recon.AllMaterials(), Classes: recon.Classes, Presets: recon.Presets(), Theory: []recon.Entry{}}
	s.store.Read(func(b *recon.Book) {
		rep := recon.Build(b)
		out.Project = b.Project
		out.Elements = append([]recon.Element{}, b.Elements...)
		out.Allowances = rep.Allowances
		out.LookAlikes = rep.LookAlikes
		for _, e := range b.Effective() {
			if e.Kind == recon.KindTheory {
				out.Theory = append(out.Theory, e)
			}
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	var rep recon.Report
	s.store.Read(func(b *recon.Book) { rep = recon.Build(b) })
	writeJSON(w, http.StatusOK, rep)
}

type bookResponse struct {
	Entries      []recon.Entry   `json:"entries"`
	SupersededBy map[int]int     `json:"supersededBy"`
	Elements     []recon.Element `json:"elements"`
}

func (s *Server) handleBook(w http.ResponseWriter, r *http.Request) {
	var out bookResponse
	s.store.Read(func(b *recon.Book) {
		out.Entries = append([]recon.Entry{}, b.Entries...)
		out.SupersededBy = b.SupersededBy()
		out.Elements = append([]recon.Element{}, b.Elements...)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleReportCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="variance-report.csv"`)
	s.store.Read(func(b *recon.Book) { _ = recon.WriteReportCSV(w, recon.Build(b)) })
}

func (s *Server) handleBookCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="site-book.csv"`)
	s.store.Read(func(b *recon.Book) { _ = recon.WriteBookCSV(w, b) })
}

// ---------- writes ----------

type projectRequest struct {
	Name  string `json:"name"`
	BagKg string `json:"bagKg"` // blank = not set
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	var in projectRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var bag recon.Qty
	if strings.TrimSpace(in.BagKg) != "" {
		q, err := recon.ParseQty(in.BagKg)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if q < 1_000 || q > 100_000 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("a cement bag of %s kg is outside 1 to 100 kg: check the figure", q))
			return
		}
		bag = q
	}
	if len(in.Name) > 200 {
		writeError(w, http.StatusBadRequest, errors.New("the project name is too long"))
		return
	}
	if err := s.store.Write(func(b *recon.Book) error {
		b.Project = recon.Project{Name: strings.TrimSpace(in.Name), BagKg: bag}
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleElement(w http.ResponseWriter, r *http.Request) {
	var in recon.Element
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved recon.Element
	if err := s.store.Write(func(b *recon.Book) error {
		var err error
		saved, err = b.PutElement(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type entryRequest struct {
	Kind       recon.Kind     `json:"kind"`
	Element    string         `json:"element"`
	Material   recon.Material `json:"material"`
	Quantity   string         `json:"quantity"`
	Unit       string         `json:"unit"`
	Date       string         `json:"date"`
	Ref        string         `json:"ref"`
	Party      string         `json:"party"`
	Basis      string         `json:"basis"`
	Supersedes int            `json:"supersedes"`
	Reason     string         `json:"reason"`
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in entryRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved recon.Entry
	if err := s.store.Write(func(b *recon.Book) error {
		e := recon.Entry{Kind: in.Kind, Element: in.Element, Material: in.Material, Date: in.Date,
			Ref: in.Ref, Party: in.Party, Basis: in.Basis, Supersedes: in.Supersedes, Reason: in.Reason}
		if in.Kind != recon.KindVoid {
			q, entered, err := recon.ToCanonical(in.Material, in.Quantity, in.Unit, b.Project.BagKg)
			if err != nil {
				return err
			}
			e.Qty, e.Entered = q, entered
		}
		var err error
		saved, err = b.Append(e, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type deriveRequest struct {
	Element string `json:"element"`
	KgPerM3 string `json:"kgPerM3"`
	Basis   string `json:"basis"`
	Reason  string `json:"reason"`
}

func (s *Server) handleDerive(w http.ResponseWriter, r *http.Request) {
	var in deriveRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	kg, err := recon.ParseQty(in.KgPerM3)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if kg > 1_000_000 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%s kg of cement in a cubic metre is not possible: check the figure", kg))
		return
	}
	var saved recon.Entry
	if err := s.store.Write(func(b *recon.Book) error {
		e, err := b.DeriveCement(in.Element, kg, in.Basis, in.Reason)
		if err != nil {
			return err
		}
		saved, err = b.Append(e, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

type allowanceRequest struct {
	Class   recon.Class `json:"class"`
	Wastage string      `json:"wastage"`
	Over    string      `json:"over"`
	Under   string      `json:"under"`
	Source  string      `json:"source"`
}

func (s *Server) handleAllowance(w http.ResponseWriter, r *http.Request) {
	var in allowanceRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var a recon.Allowance
	for _, f := range []struct {
		name string
		raw  string
		to   *int64
	}{{"wastage", in.Wastage, &a.WastageBP}, {"over", in.Over, &a.OverBP}, {"under", in.Under, &a.UnderBP}} {
		bp, err := recon.ParsePercent(f.raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s: %w", f.name, err))
			return
		}
		*f.to = bp
	}
	a.Source = in.Source
	var saved recon.Entry
	if err := s.store.Write(func(b *recon.Book) error {
		var err error
		saved, err = b.Append(recon.Entry{Kind: recon.KindAllowance, Class: in.Class, Allowance: &a}, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// handleImport reads a baseline CSV. With dry=1 it reports what the file would
// do and keeps nothing, so the operator sees every new element and every
// revised baseline before committing to it.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is too large to import: %w", err))
		return
	}
	dry, _ := strconv.ParseBool(r.URL.Query().Get("dry"))
	basis := r.URL.Query().Get("basis")
	var res recon.ImportResult
	var importErr error
	if dry {
		s.store.Read(func(b *recon.Book) {
			res, importErr = b.Clone().ImportTheory(strings.NewReader(string(body)), basis, s.now())
		})
		res.Applied = false
	} else {
		err := s.store.Write(func(b *recon.Book) error {
			res, importErr = b.ImportTheory(strings.NewReader(string(body)), basis, s.now())
			return importErr
		})
		if err != nil && importErr == nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if importErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": importErr.Error(), "result": res})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("send JSON")
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
