package api

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/rahbut/docking/internal/db"
)

var (
	sharedRemoteTransportsOnce sync.Once
	remoteTransportStrict      *http.Transport
	remoteTransportInsecure    *http.Transport
)

func getRemoteTransport(tlsSkipVerify bool) *http.Transport {
	sharedRemoteTransportsOnce.Do(func() {
		remoteTransportStrict = newRemoteTransport(false)
		remoteTransportInsecure = newRemoteTransport(true)
	})
	if tlsSkipVerify {
		return remoteTransportInsecure
	}
	return remoteTransportStrict
}

var wsProxyUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

// proxyRemoteEnv intercepts /api/v1/environments/{envId}/* for remote hosts
// and transparently forwards REST, SSE, and WebSocket PTY traffic to the
// remote Docking instance's /api/v1/environments/local/* API.
func (s *Server) proxyRemoteEnv(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envID := chi.URLParam(r, "envId")
		if envID == "" || envID == "local" {
			next.ServeHTTP(w, r)
			return
		}
		if _, isLocal := s.Providers[envID]; isLocal {
			next.ServeHTTP(w, r)
			return
		}

		env, err := s.getRemoteEnv(r.Context(), envID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "environment not found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		target, err := url.Parse(env.Endpoint)
		if err != nil {
			writeError(w, http.StatusBadGateway, "invalid remote environment endpoint")
			return
		}

		escapedPrefix := "/api/v1/environments/" + url.PathEscape(envID)
		rawPath := r.URL.EscapedPath()
		var subPath string
		if strings.HasPrefix(rawPath, escapedPrefix) {
			subPath = strings.TrimPrefix(rawPath, escapedPrefix)
		} else {
			subPath = strings.TrimPrefix(rawPath, "/api/v1/environments/"+envID)
		}
		if subPath != "" && !strings.HasPrefix(subPath, "/") {
			subPath = "/" + subPath
		}

		basePath := strings.TrimRight(target.Path, "/")
		upstreamRawPath := basePath + "/api/v1/environments/local" + subPath
		upstreamDecodedPath, err := url.PathUnescape(upstreamRawPath)
		if err != nil {
			upstreamDecodedPath = upstreamRawPath
		}

		if websocket.IsWebSocketUpgrade(r) {
			s.proxyRemoteWebSocket(w, r, env, target, upstreamDecodedPath, upstreamRawPath, subPath)
			return
		}

		actor := ""
		if u := currentUser(r.Context()); u != nil {
			actor = u.Username
		}

		proxy := &httputil.ReverseProxy{
			Transport:     getRemoteTransport(env.TLSSkipVerify),
			FlushInterval: -1, // Immediate flushing for SSE (/events, /logs, /operations/{id}/stream)
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Scheme = target.Scheme
				pr.Out.URL.Host = target.Host
				pr.Out.Host = target.Host
				pr.Out.URL.Path = upstreamDecodedPath
				if upstreamRawPath != upstreamDecodedPath {
					pr.Out.URL.RawPath = upstreamRawPath
				} else {
					pr.Out.URL.RawPath = ""
				}
				pr.Out.URL.RawQuery = r.URL.RawQuery

				// Never leak Primary's session cookies or browser auth headers to remote hosts.
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
				if env.APIToken != "" {
					pr.Out.Header.Set("Authorization", "Bearer "+env.APIToken)
				}
				if actor != "" {
					pr.Out.Header.Set("X-Docking-Actor", actor)
				}
			},
			ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
				if errors.Is(proxyErr, context.Canceled) {
					return
				}
				writeError(rw, http.StatusBadGateway, "remote host unreachable: "+friendlyConnectError(proxyErr))
			},
		}

		rec := &proxyStatusRecorder{ResponseWriter: w, status: http.StatusOK}
		proxy.ServeHTTP(rec, r)

		// Record Primary-side audit trail for remote mutations
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			resType, resID, action := classifyProxiedAudit(r.Method, subPath)
			outcome := "ok"
			if rec.status >= 400 {
				outcome = "error"
			}
			s.recordAudit(r.Context(), r, envID, resType, resID, action, outcome)
		}
	})
}

func (s *Server) proxyRemoteWebSocket(
	w http.ResponseWriter,
	r *http.Request,
	env *db.Environment,
	target *url.URL,
	upstreamPath, upstreamRawPath, subPath string,
) {
	wsScheme := "ws"
	if target.Scheme == "https" {
		wsScheme = "wss"
	}
	u := url.URL{
		Scheme:   wsScheme,
		Host:     target.Host,
		Path:     upstreamPath,
		RawQuery: r.URL.RawQuery,
	}
	if upstreamRawPath != upstreamPath {
		u.RawPath = upstreamRawPath
	}

	reqHeaders := http.Header{}
	if env.APIToken != "" {
		reqHeaders.Set("Authorization", "Bearer "+env.APIToken)
	}
	if actor := currentUser(r.Context()); actor != nil {
		reqHeaders.Set("X-Docking-Actor", actor.Username)
	}

	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 10 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: env.TLSSkipVerify, //nolint:gosec
		},
	}

	upstreamConn, resp, err := dialer.DialContext(r.Context(), u.String(), reqHeaders)
	if err != nil {
		status := http.StatusBadGateway
		msg := "remote exec connection failed: " + friendlyConnectError(err)
		if resp != nil {
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				status = http.StatusBadGateway
				msg = "remote host rejected authentication"
			}
			_ = resp.Body.Close()
		}
		s.recordAudit(r.Context(), r, env.ID, "container", extractSecondSegment(subPath), "exec", "error")
		writeError(w, status, msg)
		return
	}
	defer upstreamConn.Close()

	clientConn, err := wsProxyUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer clientConn.Close()

	s.recordAudit(r.Context(), r, env.ID, "container", extractSecondSegment(subPath), "exec", "ok")

	done := make(chan struct{}, 2)
	// Upstream -> Client
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			msgType, data, rerr := upstreamConn.ReadMessage()
			if rerr != nil {
				return
			}
			if werr := clientConn.WriteMessage(msgType, data); werr != nil {
				return
			}
		}
	}()

	// Client -> Upstream
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			msgType, data, rerr := clientConn.ReadMessage()
			if rerr != nil {
				return
			}
			if werr := upstreamConn.WriteMessage(msgType, data); werr != nil {
				return
			}
		}
	}()

	<-done
}

type proxyStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *proxyStatusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *proxyStatusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *proxyStatusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func extractSecondSegment(subPath string) string {
	parts := strings.Split(strings.Trim(subPath, "/"), "/")
	if len(parts) >= 2 {
		if decoded, err := url.PathUnescape(parts[1]); err == nil {
			return decoded
		}
		return parts[1]
	}
	return ""
}

func classifyProxiedAudit(method, subPath string) (resourceType, resourceID, action string) {
	parts := strings.Split(strings.Trim(subPath, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return "remote", "", strings.ToLower(method)
	}
	switch parts[0] {
	case "stacks":
		resourceType = "stack"
	case "containers":
		resourceType = "container"
	case "images":
		resourceType = "image"
	case "volumes":
		resourceType = "volume"
	case "networks":
		resourceType = "network"
	case "security":
		resourceType = "security"
	default:
		resourceType = parts[0]
	}

	if len(parts) >= 2 {
		if dec, err := url.PathUnescape(parts[1]); err == nil {
			resourceID = dec
		} else {
			resourceID = parts[1]
		}
	}
	if len(parts) >= 3 {
		action = parts[2]
	} else {
		switch method {
		case http.MethodPost:
			if resourceID == "prune" || resourceID == "pull" || resourceID == "check-all-updates" || resourceID == "scan-all" {
				action = resourceID
				resourceID = ""
			} else {
				action = "create"
			}
		case http.MethodPut, http.MethodPatch:
			action = "update"
		case http.MethodDelete:
			action = "delete"
		default:
			action = strings.ToLower(method)
		}
	}
	return resourceType, resourceID, action
}
