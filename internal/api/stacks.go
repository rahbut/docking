package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/rahbut/docking/internal/db"
	"github.com/rahbut/docking/internal/docker"
	"github.com/rahbut/docking/internal/operations"
	"github.com/rahbut/docking/internal/stacks"
)

func (s *Server) handleListStacks(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	list, err := provider.ListStacks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if summary, err := s.Store.GetAllStackUpdateSummary(r.Context(), provider.ID()); err == nil {
		for _, st := range list {
			if hasUpd, ok := summary[st.Name]; ok {
				v := hasUpd
				st.UpdateAvailable = &v
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stacks": list})
}

type stackSaveRequest struct {
	Name        string `json:"name"`
	ComposeYAML string `json:"composeYaml"`
	ComposeENV  string `json:"composeEnv"`
	Deploy      bool   `json:"deploy"`
}

func (s *Server) handleCreateStack(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	var req stackSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	st, err := provider.SaveStack(r.Context(), req.Name, req.ComposeYAML, req.ComposeENV, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "stack", st.Name, "create", "ok")

	resp := map[string]any{"stack": st}
	if req.Deploy {
		op, err := provider.RunStackAction(s.Ops, st.Name, docker.StackActionDeploy, s.stackUpdateRefreshHook(provider, st.Name))
		if err == nil {
			resp["operationId"] = op.ID
		}
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleGetStack(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	st, err := provider.GetStack(r.Context(), name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "stack not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if cached, err := s.Store.GetStackImageUpdates(r.Context(), provider.ID(), name); err == nil && len(cached) > 0 {
		details := make(map[string]stacks.ServiceUpdateResult, len(cached))
		hasUpd := false
		for _, rec := range cached {
			details[rec.ServiceName] = stacks.ServiceUpdateResult{
				Image:           rec.Image,
				LocalDigest:     rec.LocalDigest,
				RemoteDigest:    rec.RemoteDigest,
				UpdateAvailable: rec.UpdateAvailable,
				Error:           rec.Error,
			}
			if rec.UpdateAvailable {
				hasUpd = true
			}
		}
		st.UpdateDetails = details
		st.UpdateAvailable = &hasUpd
	}

	writeJSON(w, http.StatusOK, map[string]any{"stack": st})
}

func (s *Server) handleUpdateStack(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	var req stackSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	st, err := provider.SaveStack(r.Context(), name, req.ComposeYAML, req.ComposeENV, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.pruneStaleStackImageUpdates(r.Context(), provider.ID(), name, st)
	s.recordAudit(r.Context(), r, provider.ID(), "stack", name, "save", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"stack": st})
}

func (s *Server) handleDeleteStack(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	op, err := provider.RunStackAction(s.Ops, name, docker.StackActionDelete, func(ctx context.Context) {
		_ = s.Store.DeleteStackImageUpdates(ctx, provider.ID(), name)
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "stack", name, "delete", "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

func (s *Server) handleStackAction(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	action := docker.StackAction(chi.URLParam(r, "action"))

	var onSuccess []func(ctx context.Context)
	switch action {
	case docker.StackActionDeploy,
		docker.StackActionPull,
		docker.StackActionUpdate:
		onSuccess = append(onSuccess, s.stackUpdateRefreshHook(provider, name))
	case docker.StackActionStop,
		docker.StackActionRestart,
		docker.StackActionDown:
	default:
		writeError(w, http.StatusBadRequest, "unsupported stack action")
		return
	}

	var (
		op  *operations.Operation
		err error
	)
	if (action == docker.StackActionDeploy || action == docker.StackActionUpdate) &&
		stacks.IsSelfContainer() &&
		name == stacks.SelfStackName() {
		op, err = s.runSelfStackAction(provider, name, action)
	} else {
		op, err = provider.RunStackAction(s.Ops, name, action, onSuccess...)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r.Context(), r, provider.ID(), "stack", name, string(action), "ok")
	writeJSON(w, http.StatusAccepted, map[string]any{"operationId": op.ID, "operation": op.Snapshot()})
}

type operationMetadataSetter interface {
	SetMetadata(any)
}

func (s *Server) beforeSelfRestartHook(providerID, stackName string, out io.Writer) func() {
	return func() {
		// Clear the cached update badge in SQLite before the sibling container
		// stops this process, so the new container starts cleanly without a stale badge.
		_ = s.Store.DeleteStackImageUpdates(context.Background(), providerID, stackName)

		meta := map[string]any{
			"selfUpdate": true,
			"stackName":  stackName,
			"bootId":     s.bootID(),
		}
		if setter, ok := out.(operationMetadataSetter); ok {
			setter.SetMetadata(meta)
		}
		if hub, ok := s.Hubs[providerID]; ok && hub != nil {
			hub.Broadcast("self.reloading", meta)
		}
	}
}

func (s *Server) runSelfStackAction(provider docker.EnvironmentProvider, name string, action docker.StackAction) (*operations.Operation, error) {
	st, err := provider.GetStack(context.Background(), name)
	if err != nil {
		return nil, err
	}
	op := s.Ops.Start(provider.ID(), name, string(action), func(ctx context.Context, out io.Writer) error {
		ctx = stacks.WithBeforeSelfRestart(ctx, s.beforeSelfRestartHook(provider.ID(), name, out))
		switch action {
		case docker.StackActionDeploy:
			return st.Deploy(ctx, out)
		case docker.StackActionUpdate:
			return st.Update(ctx, out)
		default:
			return fmt.Errorf("unsupported self stack action %q", action)
		}
	})
	return op, nil
}

func (s *Server) handleCheckStackUpdates(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.getProvider(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	results, err := provider.CheckStackUpdates(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hasUpdate := s.saveStackUpdateResults(r.Context(), provider.ID(), name, results)
	writeJSON(w, http.StatusOK, map[string]any{
		"updateAvailable": hasUpdate,
		"services":        results,
	})
}

func (s *Server) saveStackUpdateResults(ctx context.Context, envID, stackName string, results map[string]stacks.ServiceUpdateResult) bool {
	hasUpdate := false
	records := make([]db.ImageUpdateRecord, 0, len(results))
	for svcName, res := range results {
		if res.UpdateAvailable {
			hasUpdate = true
		}
		records = append(records, db.ImageUpdateRecord{
			EnvironmentID:   envID,
			StackName:       stackName,
			ServiceName:     svcName,
			Image:           res.Image,
			LocalDigest:     res.LocalDigest,
			RemoteDigest:    res.RemoteDigest,
			UpdateAvailable: res.UpdateAvailable,
			Error:           res.Error,
		})
	}
	_ = s.Store.ReplaceStackImageUpdates(ctx, envID, stackName, records)
	return hasUpdate
}

func (s *Server) stackUpdateRefreshHook(provider docker.EnvironmentProvider, name string) func(ctx context.Context) {
	return func(ctx context.Context) {
		checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if results, err := provider.CheckStackUpdates(checkCtx, name); err == nil {
			s.saveStackUpdateResults(checkCtx, provider.ID(), name, results)
		}
	}
}

func (s *Server) pruneStaleStackImageUpdates(ctx context.Context, envID, stackName string, st *stacks.Stack) {
	cached, err := s.Store.GetStackImageUpdates(ctx, envID, stackName)
	if err != nil || len(cached) == 0 {
		return
	}
	services, err := st.ServiceImages()
	if err != nil {
		return
	}
	kept := make([]db.ImageUpdateRecord, 0, len(cached))
	changed := false
	for _, rec := range cached {
		img, exists := services[rec.ServiceName]
		if !exists || img != rec.Image {
			changed = true
			continue
		}
		kept = append(kept, rec)
	}
	if changed {
		_ = s.Store.ReplaceStackImageUpdates(ctx, envID, stackName, kept)
	}
}

func (s *Server) handleComposerize(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	yamlOut, err := stacks.Composerize(req.Command)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"composeYaml": yamlOut})
}
