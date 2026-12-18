// Package stacks manages file-first /opt/stacks Docker Compose projects,
// docker run -> compose.yaml conversion, and OCI registry digest checking.
// Registry logic harvested from dockge/backend/stack/registry.go.
package stacks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

var registryHTTPClient = &http.Client{Timeout: 30 * time.Second}

// ParseImageRef splits an image reference into registry, repository, and tag.
func ParseImageRef(image string) (registry, repository, tag string) {
	registry = "registry-1.docker.io"
	repository = image
	tag = "latest"

	// Strip digest if present (e.g. nginx@sha256:...)
	if atIdx := strings.Index(repository, "@"); atIdx >= 0 {
		repository = repository[:atIdx]
	}

	// Split off tag (last colon that comes after the last slash).
	colonIdx := strings.LastIndex(repository, ":")
	slashIdx := strings.LastIndex(repository, "/")
	if colonIdx > slashIdx {
		tag = repository[colonIdx+1:]
		repository = repository[:colonIdx]
	}

	// Detect custom registry (prefix before first slash contains '.' or ':').
	firstSlash := strings.Index(repository, "/")
	if firstSlash > 0 {
		prefix := repository[:firstSlash]
		if strings.Contains(prefix, ".") || strings.Contains(prefix, ":") {
			registry = prefix
			repository = repository[firstSlash+1:]
		}
	}

	// Normalize Docker Hub aliases to the canonical registry endpoint.
	if registry == "docker.io" || registry == "index.docker.io" {
		registry = "registry-1.docker.io"
	}

	// Docker Hub official images: "nginx" -> "library/nginx".
	if registry == "registry-1.docker.io" && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	return
}

// manifestAccept is the Accept header value sent for all manifest requests.
var manifestAccept = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

// GetRegistryDigest fetches the current manifest digest for the given image
// tag from its registry using the OCI Distribution HTTP API.
func GetRegistryDigest(ctx context.Context, registry, repository, tag string) (string, error) {
	registryURL := registry
	if !strings.Contains(registryURL, "://") {
		registryURL = "https://" + registryURL
	}
	manifestURL := fmt.Sprintf("%s/v2/%s/manifests/%s", registryURL, repository, tag)

	token, _ := getAuthToken(ctx, registry, repository)
	if token == "" {
		token, _ = authViaChallenge(ctx, manifestURL)
	}

	digest, err := fetchDigestHEAD(ctx, manifestURL, token)
	if err != nil {
		log.Debug().Err(err).Str("image", repository).Msg("HEAD manifest failed, falling back to GET")
	}
	if digest != "" {
		return digest, nil
	}

	digest, err = fetchDigestGET(ctx, manifestURL, token)
	if err != nil {
		return "", fmt.Errorf("registry GET: %w", err)
	}
	return digest, nil
}

func fetchDigestHEAD(ctx context.Context, manifestURL, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, manifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", manifestAccept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HEAD returned status %d", resp.StatusCode)
	}
	return resp.Header.Get("docker-content-digest"), nil
}

func fetchDigestGET(ctx context.Context, manifestURL, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", manifestAccept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", fmt.Errorf("GET returned status %d", resp.StatusCode)
	}
	if d := resp.Header.Get("docker-content-digest"); d != "" {
		_, _ = io.Copy(io.Discard, resp.Body)
		return d, nil
	}
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "text/html") {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", fmt.Errorf("unexpected HTML response from registry (possible misconfigured registry URL)")
	}
	h := sha256.New()
	if _, err := io.Copy(h, resp.Body); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func getAuthToken(ctx context.Context, registry, repository string) (string, error) {
	var authURL string
	switch registry {
	case "registry-1.docker.io":
		authURL = fmt.Sprintf(
			"https://auth.docker.io/token?service=registry.docker.io&scope=repository:%s:pull",
			repository)
	case "ghcr.io":
		authURL = fmt.Sprintf(
			"https://ghcr.io/token?scope=repository:%s:pull",
			repository)
	default:
		return "", nil
	}
	return fetchBearerToken(ctx, authURL)
}

func authViaChallenge(ctx context.Context, manifestURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, manifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", manifestAccept)
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode != http.StatusUnauthorized {
		return "", nil
	}

	wwwAuth := resp.Header.Get("WWW-Authenticate")
	if !strings.HasPrefix(strings.ToLower(wwwAuth), "bearer ") {
		return "", fmt.Errorf("unsupported WWW-Authenticate: %s", wwwAuth)
	}

	params := parseBearerParams(wwwAuth)
	realm := params["realm"]
	if realm == "" {
		return "", fmt.Errorf("no realm in WWW-Authenticate")
	}

	tokenURL := realm
	var qparts []string
	if svc := params["service"]; svc != "" {
		qparts = append(qparts, "service="+svc)
	}
	if scope := params["scope"]; scope != "" {
		qparts = append(qparts, "scope="+scope)
	}
	if len(qparts) > 0 {
		sep := "?"
		if strings.Contains(tokenURL, "?") {
			sep = "&"
		}
		tokenURL += sep + strings.Join(qparts, "&")
	}

	log.Debug().Str("tokenURL", tokenURL).Msg("registry auth via challenge")
	return fetchBearerToken(ctx, tokenURL)
}

func parseBearerParams(header string) map[string]string {
	out := make(map[string]string)
	idx := strings.Index(header, " ")
	if idx < 0 {
		return out
	}
	for _, part := range strings.Split(header[idx+1:], ",") {
		part = strings.TrimSpace(part)
		eq := strings.Index(part, "=")
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(part[:eq])
		val := strings.Trim(strings.TrimSpace(part[eq+1:]), `"`)
		out[key] = val
	}
	return out
}

func fetchBearerToken(ctx context.Context, authURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var result struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("parse auth token: %w", err)
	}
	if result.Token != "" {
		return result.Token, nil
	}
	return result.AccessToken, nil
}
