package dashboard

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

//go:embed static/*
var staticFS embed.FS

const (
	defaultSince           = SincePeriod
	defaultChatLimit       = 200
	DefaultPort            = 8765
	dashboardRequestHeader = "X-AI-Toolkit"
	dashboardRequestValue  = "dashboard"
	maxCuseJobOutput       = 8192
)

// ServeOpts configures the local dashboard server.
type ServeOpts struct {
	DBPath   string
	Port     int
	CusePath string
}

// Serve binds 127.0.0.1 on the configured port, prints a clickable URL, and blocks until ctx is done.
func Serve(ctx context.Context, opts ServeOpts) error {
	st, err := Open(opts.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	h := newHandler(st, opts)
	h.baseCtx = ctx

	port, err := resolveListenPort(opts.Port)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("dashboard port %d is already in use (close the other dashboard or change dashboard_port in ~/.cursor/ai-toolkit/catalog.json): %w", port, err)
	}
	baseURL := "http://" + ln.Addr().String() + "/?since=" + defaultSince
	fmt.Println(baseURL)

	srv := &http.Server{Handler: h.router()}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// resolveListenPort maps catalog/dashboard opts to a TCP port.
func resolveListenPort(port int) (int, error) {
	if port == 0 {
		return DefaultPort, nil
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid dashboard_port %d in catalog.json (use 1–65535, or omit for default %d)", port, DefaultPort)
	}
	return port, nil
}

// NewRouter returns a Chi router for tests.
func NewRouter(st *Store) http.Handler {
	return NewHandler(st, ServeOpts{})
}

// NewHandler returns a Chi router for tests with full handler options.
func NewHandler(st *Store, opts ServeOpts) http.Handler {
	return newHandler(st, opts).router()
}

func newHandler(st *Store, opts ServeOpts) *handler {
	return &handler{
		store:            st,
		dbPath:           opts.DBPath,
		cusePathOverride: opts.CusePath,
		baseCtx:          context.Background(),
		runner:           defaultCuseRunner,
		job:              cuseJobView{Status: "idle"},
	}
}

func (h *handler) router() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.serveIndex)
	r.Get("/api/summary", h.serveSummary)
	r.Get("/api/chats/{id}", h.serveChat)
	r.Post("/api/cuse", h.serveCuseStart)
	r.Get("/api/cuse/status", h.serveCuseStatus)
	return r
}

type cuseRunner func(ctx context.Context, path string, args []string) ([]byte, error)

func defaultCuseRunner(ctx context.Context, path string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	return cmd.CombinedOutput()
}

type cuseJobView struct {
	Action     string `json:"action,omitempty"`
	Status     string `json:"status"`
	StartedMs  int64  `json:"started_ms,omitempty"`
	FinishedMs int64  `json:"finished_ms,omitempty"`
	CusePath   string `json:"cuse_path,omitempty"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
}

type handler struct {
	store            *Store
	dbPath           string
	cusePathOverride string
	baseCtx          context.Context
	runner           cuseRunner
	jobMu            sync.Mutex
	job              cuseJobView
}

type cuseStartRequest struct {
	Action string `json:"action"`
}

type cuseStartResponse struct {
	Job   cuseJobView `json:"job"`
	Error string      `json:"error,omitempty"`
}

func (h *handler) serveCuseStart(w http.ResponseWriter, r *http.Request) {
	if h.runner == nil {
		writeJSON(w, http.StatusInternalServerError, cuseStartResponse{Error: "cuse runner not configured"})
		return
	}
	if r.Header.Get(dashboardRequestHeader) != dashboardRequestValue {
		writeJSON(w, http.StatusForbidden, cuseStartResponse{Error: "missing or invalid request header"})
		return
	}
	var req cuseStartRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, cuseStartResponse{Error: "invalid JSON body"})
		return
	}
	action := strings.TrimSpace(req.Action)
	if action != "usage" && action != "sync" {
		writeJSON(w, http.StatusBadRequest, cuseStartResponse{Error: `action must be "usage" or "sync"`})
		return
	}
	cusePath, err := h.resolveCuseBinary()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, cuseStartResponse{Error: err.Error()})
		return
	}

	h.jobMu.Lock()
	if h.job.Status == "running" {
		job := h.job
		h.jobMu.Unlock()
		writeJSON(w, http.StatusConflict, cuseStartResponse{Job: job})
		return
	}
	now := time.Now().UnixMilli()
	h.job = cuseJobView{
		Action:    action,
		Status:    "running",
		StartedMs: now,
		CusePath:  cusePath,
	}
	h.jobMu.Unlock()

	go h.runCuseJob(action, cusePath)

	writeJSON(w, http.StatusAccepted, cuseStartResponse{Job: h.snapshotJob()})
}

func (h *handler) serveCuseStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, cuseStartResponse{Job: h.snapshotJob()})
}

func (h *handler) snapshotJob() cuseJobView {
	h.jobMu.Lock()
	defer h.jobMu.Unlock()
	return h.job
}

func (h *handler) runCuseJob(action, cusePath string) {
	timeout := 4 * time.Minute
	args := []string{}
	if action == "sync" {
		timeout = 10 * time.Minute
		args = []string{"sync"}
		if h.dbPath != "" {
			args = append(args, "--db", h.dbPath)
		}
	}
	ctx, cancel := context.WithTimeout(h.baseCtx, timeout)
	defer cancel()

	out, err := h.runner(ctx, cusePath, args)
	finished := time.Now().UnixMilli()

	h.jobMu.Lock()
	defer h.jobMu.Unlock()
	h.job.Output = trimJobOutput(string(out))
	if err != nil {
		h.job.Status = "failed"
		h.job.Error = err.Error()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			h.job.Error = "cuse timed out"
		}
	} else {
		h.job.Status = "succeeded"
		h.job.Error = ""
	}
	h.job.FinishedMs = finished
}

func trimJobOutput(s string) string {
	if len(s) <= maxCuseJobOutput {
		return s
	}
	return s[len(s)-maxCuseJobOutput:]
}

func (h *handler) resolveCuseBinary() (string, error) {
	if h.cusePathOverride != "" {
		return h.cusePathOverride, nil
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		name := "cuse"
		if runtime.GOOS == "windows" {
			name = "cuse.exe"
		}
		candidate := filepath.Join(dir, name)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath("cuse"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("cuse binary not found (run toolkit update or put cuse on PATH)")
}

func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(staticFS, "static/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(content)
}

type billingSummary struct {
	PeriodStartMs int64    `json:"period_start_ms"`
	PeriodEndMs   int64    `json:"period_end_ms"`
	FetchedAtMs   int64    `json:"fetched_at_ms,omitempty"`
	AutoPercent   *float64 `json:"auto_percent,omitempty"`
	APIPercent    *float64 `json:"api_percent,omitempty"`
}

type summaryResponse struct {
	Models         []ModelRollupRow      `json:"models"`
	Chats          []ConversationSummary `json:"chats"`
	Reconciliation map[string]float64    `json:"reconciliation"`
	Billing        billingSummary        `json:"billing"`
	StartMs        int64                 `json:"start_ms"`
	EndMs          int64                 `json:"end_ms"`
	Error          string                `json:"error,omitempty"`
}

func (h *handler) serveSummary(w http.ResponseWriter, r *http.Request) {
	startMs, endMs, err := h.parseRequestRange(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, summaryResponse{Error: err.Error()})
		return
	}
	workspace := r.URL.Query().Get("workspace")

	var convFilter map[string]bool
	if workspace != "" {
		ids, err := h.store.ConversationIDsForWorkspace(workspace)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, summaryResponse{Error: err.Error()})
			return
		}
		convFilter = ids
	}
	models, err := h.store.ModelRollup(startMs, endMs, convFilter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, summaryResponse{Error: err.Error()})
		return
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ChargedCents > models[j].ChargedCents })

	chats, err := h.store.ConversationsInRange(startMs, endMs, workspace, defaultChatLimit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, summaryResponse{Error: err.Error()})
		return
	}
	recon, err := h.store.ReconciliationTotals(startMs, endMs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, summaryResponse{Error: err.Error()})
		return
	}
	billing, err := h.currentBillingSummary()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, summaryResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, summaryResponse{
		Models:         models,
		Chats:          chats,
		Reconciliation: recon,
		Billing:        billing,
		StartMs:        startMs,
		EndMs:          endMs,
	})
}

func (h *handler) currentBillingSummary() (billingSummary, error) {
	var empty billingSummary
	periodStart, periodEnd, err := h.store.BillingCycle()
	if err != nil {
		return empty, err
	}
	if periodStart == 0 || periodEnd == 0 {
		return empty, nil
	}
	alignedStart, alignedEnd, err := alignedBillingRange(periodStart, periodEnd, time.Now())
	if err != nil {
		return empty, err
	}
	out := billingSummary{PeriodStartMs: alignedStart, PeriodEndMs: alignedEnd}
	snap, err := h.store.UsageSnapshot()
	if err != nil {
		return out, err
	}
	if snap.PeriodStartMs == alignedStart && snap.PeriodEndMs == alignedEnd {
		out.FetchedAtMs = snap.FetchedAtMs
		out.AutoPercent = snap.AutoPercent
		out.APIPercent = snap.APIPercent
	}
	return out, nil
}

type chatDetailResponse struct {
	Conversation Conversation     `json:"conversation"`
	Turns        []Turn           `json:"turns"`
	Models       []ModelRollupRow `json:"models"`
	Error        string           `json:"error,omitempty"`
}

func (h *handler) serveChat(w http.ResponseWriter, r *http.Request) {
	idParam := chi.URLParam(r, "id")
	startMs, endMs, err := h.parseRequestRange(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, chatDetailResponse{Error: err.Error()})
		return
	}
	id := idParam
	if _, err := h.store.GetConversation(idParam); err != nil {
		resolved, err2 := h.store.FindConversationByPrefix(idParam)
		if err2 != nil {
			writeJSON(w, http.StatusNotFound, chatDetailResponse{Error: err2.Error()})
			return
		}
		id = resolved
	}
	conv, err := h.store.GetConversation(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, chatDetailResponse{Error: err.Error()})
		return
	}
	turns, err := h.store.TurnsForConversation(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, chatDetailResponse{Error: err.Error()})
		return
	}
	filter := map[string]bool{id: true}
	models, err := h.store.ModelRollup(startMs, endMs, filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, chatDetailResponse{Error: err.Error()})
		return
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ChargedCents > models[j].ChargedCents })
	writeJSON(w, http.StatusOK, chatDetailResponse{
		Conversation: conv,
		Turns:        turns,
		Models:       models,
	})
}

func (h *handler) parseRequestRange(r *http.Request) (startMs, endMs int64, err error) {
	since := r.URL.Query().Get("since")
	if since == "" {
		since = defaultSince
	}
	periodStart, periodEnd, err := h.store.BillingCycle()
	if err != nil {
		return 0, 0, err
	}
	return ParseTimeRange(since, time.Now(), periodStart, periodEnd)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
