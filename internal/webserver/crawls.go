package webserver

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/Patience-dot-devl/gocrawl/internal/crawldb"
	"github.com/Patience-dot-devl/gocrawl/internal/crawlrequest"
	"github.com/Patience-dot-devl/gocrawl/internal/report"
	"github.com/Patience-dot-devl/gocrawl/internal/runner"
)

// crawlRoutes registers the crawl job API plus the analyzer and explanation listings the
// New crawl form and the report view read.
func (s *Server) crawlRoutes() {
	s.mux.HandleFunc("GET /api/analyzers", s.handleListAnalyzers)
	s.mux.HandleFunc("GET /api/explanations", s.handleListExplanations)
	s.mux.HandleFunc("POST /api/crawls", s.handleStartCrawl)
	s.mux.HandleFunc("GET /api/crawls", s.handleListCrawls)
	s.mux.HandleFunc("GET /api/crawls/{id}", s.handleGetCrawl)
	s.mux.HandleFunc("POST /api/crawls/{id}/cancel", s.handleCancelCrawl)
	s.mux.HandleFunc("POST /api/crawls/{id}/pause", s.handlePauseCrawl)
	s.mux.HandleFunc("POST /api/crawls/{id}/resume", s.handleResumeCrawl)
	s.mux.HandleFunc("GET /api/crawls/{id}/export", s.handleExportCrawl)
}

func (s *Server) handleListAnalyzers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"analyzers": runner.ListAnalyzers()})
}

// handleListExplanations returns the same code -> what/impact/fix text the HTML report bakes
// in per issue, so the live report view can render identical explanations without duplicating
// internal/report/explanations.go in the frontend.
func (s *Server) handleListExplanations(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"explanations": report.Explanations()})
}

// startCrawlRequest is the POST /api/crawls body: the shared crawl params plus web-only
// options.
type startCrawlRequest struct {
	crawlrequest.Params
	Save bool `json:"save"`
	// LoginSession names a captured browser login (POST /api/login-sessions); its cookies
	// become the crawl's Cookie header. Web-only: not in crawlrequest.Params, so the MCP
	// tool never sees it.
	LoginSession string `json:"login_session,omitempty"`
}

func (s *Server) handleStartCrawl(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	var req startCrawlRequest
	if err := jsonv2.UnmarshalRead(r.Body, &req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("decoding request body: %w", err))
		return
	}
	cfg, seed, err := req.ToConfig()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.LoginSession != "" {
		if err := s.applyLoginSession(&cfg, seed, req.LoginSession, req.Cookie); err != nil {
			writeError(w, loginErrStatus(err), err)
			return
		}
	}
	// Compile the options now, so a configuration the crawl would reject (a bearer token next
	// to Basic Auth, a bad regex, a missing header profile) is a 400 here rather than a job
	// that fails a moment later.
	if _, err := cfg.ToOptions(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	ctl := runner.NewControl()
	job, ok := s.crawls.start(crawlJob{Seed: seed, MaxPages: cfg.Crawl.MaxPages, control: ctl}, cancel, s.maxRunning)
	if !ok {
		cancel()
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("%d crawls already running; wait for one to finish or cancel it", s.maxRunning))
		return
	}

	go func() {
		defer cancel()
		// A saved crawl also keeps its crawl database. It is an extra: when it cannot be
		// written, the crawl and its report go ahead without it.
		var db *crawldb.DB
		if req.Save {
			db, _ = s.store.CreateCrawlDB(seed)
		}
		runOpts := append(s.crawlRunOptions(job.ID, ctl), runner.WithCrawlDB(db, s.version))
		rep, runErr := runner.Run(ctx, cfg, seed, runOpts...)
		// Save before finishing, so a poller that sees the job finish also sees it persisted.
		var storeID string
		if runErr == nil && req.Save {
			if id, saveErr := s.store.Save(rep); saveErr == nil {
				storeID = id
				if db != nil {
					_, _ = s.store.AttachCrawlDB(id, db) // deletes the database itself on failure
					db = nil
				}
			}
		}
		if db != nil {
			_ = db.Remove()
		}
		s.crawls.finish(job.ID, runErr, func(d *crawlJob) {
			d.Report = rep
			d.StoreID = storeID
		})
	}()

	writeJSON(w, http.StatusAccepted, jobView(job))
}

func (s *Server) handleListCrawls(w http.ResponseWriter, _ *http.Request) {
	jobs := s.crawls.list()
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].StartedAt.After(jobs[k].StartedAt) })

	saved := make(map[string]bool, len(jobs))
	items := make([]crawlListItem, 0, len(jobs))
	for _, j := range jobs {
		if j.Data.StoreID != "" {
			saved[j.Data.StoreID] = true
		}
		items = append(items, jobListItem(j))
	}

	entries, err := s.store.List("")
	if err != nil {
		// The store error names the server's store path, which stays out of the response.
		writeError(w, http.StatusInternalServerError, errors.New("could not read the saved crawls: check that the crawl store is readable and try again"))
		return
	}
	for _, e := range entries {
		if saved[e.ID] {
			continue
		}
		items = append(items, crawlListItem{
			ID:             e.ID,
			Seed:           e.Seed,
			Status:         string(StatusDone),
			FinishedAt:     e.FinishedAt,
			PagesCrawled:   e.PagesCrawled,
			BySeverity:     e.BySeverity,
			Persisted:      true,
			StatusClasses:  savedClasses(e),
			SitemapTotal:   e.SitemapTotal,
			SitemapFetched: e.SitemapFetched,
			TapePreview:    e.TapePreview,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"crawls": items})
}

var errCrawlNotFound = errors.New("crawl not found")

func (s *Server) handleGetCrawl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tapeFrom, err := parseTapeFrom(r.URL.Query().Get("tape_from"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if view, ok := s.crawlView(id, tapeFrom); ok {
		writeJSON(w, http.StatusOK, view)
		return
	}
	rep, err := s.store.Load(id)
	if err != nil {
		// The store error names the server's store path and the id; neither belongs in a response.
		writeError(w, http.StatusNotFound, errCrawlNotFound)
		return
	}
	writeJSON(w, http.StatusOK, JobView{
		ID:        id,
		Seed:      rep.Seed,
		Status:    string(StatusDone),
		Persisted: true,
		Report:    rep,
	})
}

func (s *Server) handleCancelCrawl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.crawls.cancel(id) {
		writeError(w, http.StatusNotFound, fmt.Errorf("no running crawl with id %q", id))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExportCrawl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var rep *report.Report
	if job, ok := s.crawls.get(id); ok {
		// A live job answers for itself: it never falls through to the store, where its id
		// would look like an unknown crawl.
		rep = job.Data.Report
		if rep == nil {
			if job.Status == StatusError {
				writeError(w, http.StatusConflict, errors.New("crawl failed, so there is no report to export"))
			} else {
				writeError(w, http.StatusConflict, errors.New("crawl has not finished yet"))
			}
			return
		}
	} else {
		loaded, err := s.store.Load(id)
		if err != nil {
			writeError(w, http.StatusNotFound, errCrawlNotFound)
			return
		}
		rep = loaded
	}

	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}
	contentType, ext := exportContentType(format)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="gocrawl-report.%s"`, ext))
	if err := report.For(format).Write(w, rep); err != nil {
		writeError(w, http.StatusInternalServerError, err)
	}
}

func exportContentType(format string) (contentType, ext string) {
	switch format {
	case "csv":
		return "text/csv", "csv"
	case "html", "audit":
		return "text/html", "html"
	case "pdf":
		return "application/pdf", "pdf"
	default:
		return "application/json", "json"
	}
}
