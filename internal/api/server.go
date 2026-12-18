// Package api implements the Docking REST, SSE, and WebSocket HTTP server.
package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/rahbut/docking/internal/config"
	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/ratelimit"
	"github.com/rahbut/docking/internal/scanner"
	"github.com/rahbut/docking/internal/stacks"
)

const sessionCookieName = "docking_session"

// Server holds shared backend dependencies for HTTP handlers.
type Server struct {
	Config    *config.Config
	Store     *db.Store
	Ops       *operations.Manager
	Scheduler *UpdateScheduler
	Scanner   *scanner.Runner
	Providers map[string]docker.EnvironmentProvider
	Hubs      map[string]*docker.EventHub
	StaticFS  fs.FS
	Version   string
	BuildTime string
	BootID    string

	bootIDMu   sync.Mutex
	envCacheMu sync.RWMutex
	envCache   map[string]db.Environment
}

func (s *Server) bootID() string {
	s.bootIDMu.Lock()
	defer s.bootIDMu.Unlock()
	if s.BootID == "" {
		s.BootID = uuid.NewString()
	}
	return s.BootID
}

func (s *Server) buildInfo() BuildInfo {
	return BuildInfo{
		Version:       s.Version,
		BuildTime:     s.BuildTime,
		BootID:        s.bootID(),
		IsContainer:   stacks.IsSelfContainer(),
		SelfStackName: stacks.SelfStackName(),
	}
}

// Router builds the chi HTTP router with API routes and embedded SPA fallback.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(s.requestLogger)

	// Health endpoint (also at /health for container healthcheck compatibility)
	r.Get("/health", s.handleHealth)

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/health", s.handleHealth)

		// Public auth routes
		api.Route("/auth", func(ar chi.Router) {
			ar.Get("/status", s.handleAuthStatus)
			ar.With(s.rejectInAgentMode, s.rateLimitMiddleware(ratelimit.LoginLimiter)).Post("/setup", s.handleSetup)
			ar.With(s.rejectInAgentMode, s.rateLimitMiddleware(ratelimit.LoginLimiter)).Post("/login", s.handleLogin)
			ar.Post("/logout", s.handleLogout)
			ar.With(s.rejectInAgentMode, s.rateLimitMiddleware(ratelimit.LoginLimiter)).Post("/webauthn/login/begin", s.handleWebAuthnLoginBegin)
			ar.With(s.rejectInAgentMode, s.rateLimitMiddleware(ratelimit.LoginLimiter)).Post("/webauthn/login/finish", s.handleWebAuthnLoginFinish)

			ar.Group(func(authed chi.Router) {
				authed.Use(s.requireAuth)
				authed.Get("/me", s.handleMe)
				authed.Get("/tokens", s.handleListAPITokens)
				authed.Post("/tokens", s.handleCreateAPIToken)
				authed.Delete("/tokens/{id}", s.handleDeleteAPIToken)
				authed.Get("/passkeys", s.handleListPasskeys)
				authed.Delete("/passkeys/{id}", s.handleDeletePasskey)
				authed.Post("/webauthn/register/begin", s.handleWebAuthnRegisterBegin)
				authed.Post("/webauthn/register/finish", s.handleWebAuthnRegisterFinish)
			})
		})

		// Authenticated API routes
		api.Group(func(pr chi.Router) {
			pr.Use(s.requireAuth)

			pr.Get("/environments", s.handleListEnvironments)
			pr.Post("/environments", s.handleCreateEnvironment)
			pr.Post("/environments/test", s.handleTestNewEnvironment)
			pr.Put("/environments/{id}", s.handleUpdateEnvironment)
			pr.Delete("/environments/{id}", s.handleDeleteEnvironment)
			pr.Post("/environments/{id}/test", s.handleTestEnvironment)

			pr.Route("/fleet", func(fr chi.Router) {
				fr.Get("/overview", s.handleFleetOverview)
				fr.Post("/check-all-updates", s.handleFleetCheckAllUpdates)
			})

			pr.Get("/audit", s.handleListAuditLogs)
			pr.Get("/settings", s.handleGetSettings)
			pr.Put("/settings", s.handleUpdateSettings)

			// Legacy local operation routes (kept as aliases alongside env-scoped routes)
			pr.Route("/operations", func(or chi.Router) {
				or.Get("/", s.handleListOperations)
				or.Get("/{opId}", s.handleGetOperation)
				or.Get("/{opId}/stream", s.handleStreamOperation)
			})

			pr.Route("/environments/{envId}", func(er chi.Router) {
				er.Use(s.proxyRemoteEnv)

				er.Get("/overview", s.handleOverview)
				er.Get("/snapshot", s.handleEnvSnapshot)
				er.Get("/events", s.handleEnvEventsSSE)

				er.Route("/operations", func(or chi.Router) {
					or.Get("/", s.handleListOperations)
					or.Get("/{opId}", s.handleGetOperation)
					or.Get("/{opId}/stream", s.handleStreamOperation)
				})

				er.Route("/stacks", func(sr chi.Router) {
					sr.Get("/", s.handleListStacks)
					sr.Post("/", s.handleCreateStack)
					sr.Post("/composerize", s.handleComposerize)
					sr.Post("/check-all-updates", s.handleCheckAllStackUpdates)
					sr.Get("/{name}", s.handleGetStack)
					sr.Put("/{name}", s.handleUpdateStack)
					sr.Delete("/{name}", s.handleDeleteStack)
					sr.Post("/{name}/check-updates", s.handleCheckStackUpdates)
					sr.Get("/{name}/security", s.handleGetStackSecurity)
					sr.Post("/{name}/scan", s.handleScanStack)
					sr.Post("/{name}/safe-update", s.handleStackSafeUpdate)
					sr.Post("/{name}/{action}", s.handleStackAction)
				})

				er.Route("/containers", func(cr chi.Router) {
					cr.Get("/", s.handleListContainers)
					cr.Get("/{id}", s.handleInspectContainer)
					cr.Delete("/{id}", s.handleRemoveContainer)
					cr.Patch("/{id}/resources", s.handleUpdateContainerResources)
					cr.Post("/{id}/{action}", s.handleContainerAction)
					cr.Get("/{id}/logs", s.handleContainerLogs)
					cr.Get("/{id}/exec", s.handleContainerExecWS)
					cr.Get("/{id}/files", s.handleGetContainerFiles)
					cr.Put("/{id}/files", s.handlePutContainerFiles)
					cr.Delete("/{id}/files", s.handleDeleteContainerFiles)
				})

				er.Route("/images", func(ir chi.Router) {
					ir.Get("/", s.handleListImages)
					ir.Post("/pull", s.handlePullImage)
					ir.Post("/prune", s.handlePruneImages)
					ir.Get("/{id}", s.handleInspectImage)
					ir.Delete("/{id}", s.handleRemoveImage)
					ir.Post("/{id}/scan", s.handleScanImage)
				})

				er.Route("/security", func(secr chi.Router) {
					secr.Get("/status", s.handleSecurityStatus)
					secr.Post("/scanner/pull", s.handlePullScannerImage)
					secr.Get("/policy", s.handleGetSecurityPolicy)
					secr.Put("/policy", s.handleUpdateSecurityPolicy)
					secr.Get("/scans", s.handleListCVEScans)
					secr.Post("/scan-all", s.handleScanAllImages)
					secr.Get("/scans/{digest}", s.handleGetCVEScan)
					secr.Get("/scans/{digest}/export", s.handleExportCVEScan)
				})

				er.Route("/volumes", func(vr chi.Router) {
					vr.Get("/", s.handleListVolumes)
					vr.Post("/", s.handleCreateVolume)
					vr.Post("/prune", s.handlePruneVolumes)
					vr.Get("/{name}", s.handleInspectVolume)
					vr.Delete("/{name}", s.handleRemoveVolume)
					vr.Get("/{name}/files", s.handleGetVolumeFiles)
					vr.Put("/{name}/files", s.handlePutVolumeFiles)
					vr.Delete("/{name}/files", s.handleDeleteVolumeFiles)
				})

				er.Route("/networks", func(nr chi.Router) {
					nr.Get("/", s.handleListNetworks)
					nr.Post("/", s.handleCreateNetwork)
					nr.Post("/prune", s.handlePruneNetworks)
					nr.Get("/{id}", s.handleInspectNetwork)
					nr.Delete("/{id}", s.handleRemoveNetwork)
					nr.Post("/{id}/connect", s.handleConnectNetwork)
					nr.Post("/{id}/disconnect", s.handleDisconnectNetwork)
				})
			})
		})
	})

	// Embedded SPA static files + client-side route fallback
	if s.StaticFS != nil {
		r.NotFound(s.serveSPA)
	}

	return r
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"agentMode": s.isAgentMode(),
		"version":   s.Version,
		"buildTime": s.BuildTime,
		"bootId":    s.bootID(),
		"time":      time.Now().UTC(),
	})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	logs, err := s.Store.SearchAuditLogs(r.Context(), db.AuditFilter{
		Query:         r.URL.Query().Get("q"),
		EnvironmentID: r.URL.Query().Get("environmentId"),
		ResourceType:  r.URL.Query().Get("resourceType"),
		Outcome:       r.URL.Query().Get("outcome"),
		Limit:         150,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	info, _ := provider.Info(ctx)
	containers, _ := provider.ListContainers(ctx, true)
	stackList, _ := provider.ListStacks(ctx)
	updateSummary, _ := s.Store.GetAllStackUpdateSummary(ctx, provider.ID())

	var runningStacks, exitedStacks, updatesAvailable int
	for _, st := range stackList {
		switch st.Status {
		case "running":
			runningStacks++
		case "exited":
			exitedStacks++
		}
		if updateSummary[st.Name] {
			updatesAvailable++
		}
	}

	var unhealthyCount int
	for _, c := range containers {
		if c.Health == "unhealthy" {
			unhealthyCount++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"host":  info,
		"build": s.buildInfo(),
		"counts": map[string]int{
			"stacksTotal":        len(stackList),
			"stacksRunning":      runningStacks,
			"stacksExited":       exitedStacks,
			"containersTotal":    len(containers),
			"containersRunning":  info.ContainersRunning,
			"containersStopped":  info.ContainersStopped,
			"containersUnhealthy": unhealthyCount,
			"updatesAvailable":   updatesAvailable,
		},
	})
}

func (s *Server) getProvider(w http.ResponseWriter, r *http.Request) (docker.EnvironmentProvider, bool) {
	envID := chi.URLParam(r, "envId")
	if envID == "" {
		envID = "local"
	}
	p, ok := s.Providers[envID]
	if !ok {
		writeError(w, http.StatusNotFound, "environment not found")
		return nil, false
	}
	return p, true
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "endpoint not found")
		return
	}

	if s.isAgentMode() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Docking headless agent mode — connect from your primary Docking instance.\n"))
		return
	}

	cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if cleanPath == "" {
		cleanPath = "index.html"
	}

	// Serve direct asset if it exists
	if f, err := s.StaticFS.Open(cleanPath); err == nil {
		info, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServer(http.FS(s.StaticFS)).ServeHTTP(w, r)
			return
		}
	}

	// SPA fallback to index.html
	indexBytes, err := fs.ReadFile(s.StaticFS, "index.html")
	if err != nil {
		http.Error(w, "UI not built yet. Run `make build-web` or use Vite dev server.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(indexBytes)
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if !strings.HasPrefix(r.URL.Path, "/assets/") {
			log.Debug().
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Int("status", ww.Status()).
				Dur("dur", time.Since(start)).
				Msg("http")
		}
	})
}

func (s *Server) rateLimitMiddleware(lim *ratelimit.IPRateLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r)
			if !lim.Allow(ip) {
				writeError(w, http.StatusTooManyRequests, "rate limit exceeded, please try again shortly")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) recordAudit(ctx context.Context, r *http.Request, envID, resourceType, resourceID, action, outcome string) {
	var userID *int64
	username := ""
	if u := currentUser(ctx); u != nil {
		if u.ID > 0 {
			id := u.ID
			userID = &id
		}
		username = u.Username
	}
	_ = s.Store.InsertAuditLog(ctx, db.AuditLog{
		ActorUserID:   userID,
		ActorUsername: username,
		IPAddress:     clientIP(r),
		EnvironmentID: envID,
		ResourceType:  resourceType,
		ResourceID:    resourceID,
		Action:        action,
		Outcome:       outcome,
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
