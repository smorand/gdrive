package mcp

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func newTestOAuth2Server() *OAuth2Server {
	creds := &OAuthCredentials{
		ClientID:     "test-google-client-id",
		ClientSecret: "test-google-client-secret",
	}
	return NewOAuth2Server("https://drive.mcp.example.com", creds)
}

func TestHandleProtectedResourceMetadata(t *testing.T) {
	srv := newTestOAuth2Server()

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	w := httptest.NewRecorder()

	srv.HandleProtectedResourceMetadata(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var meta map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if meta["resource"] != "https://drive.mcp.example.com" {
		t.Errorf("resource = %q, want %q", meta["resource"], "https://drive.mcp.example.com")
	}

	servers, ok := meta["authorization_servers"].([]interface{})
	if !ok || len(servers) == 0 {
		t.Fatal("expected authorization_servers to be non-empty array")
	}
	if servers[0] != "https://drive.mcp.example.com" {
		t.Errorf("authorization_servers[0] = %q, want %q", servers[0], "https://drive.mcp.example.com")
	}

	methods, ok := meta["bearer_methods_supported"].([]interface{})
	if !ok || len(methods) != 1 || methods[0] != "header" {
		t.Errorf("bearer_methods_supported = %v, want [header]", meta["bearer_methods_supported"])
	}
}

func TestHandleMCPProtectedResourceMetadata(t *testing.T) {
	srv := newTestOAuth2Server()

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil)
	w := httptest.NewRecorder()

	srv.HandleMCPProtectedResourceMetadata(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var meta map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if meta["resource"] != "https://drive.mcp.example.com/mcp" {
		t.Errorf("resource = %q, want %q", meta["resource"], "https://drive.mcp.example.com/mcp")
	}

	servers, ok := meta["authorization_servers"].([]interface{})
	if !ok || len(servers) != 1 || servers[0] != "https://drive.mcp.example.com" {
		t.Errorf("authorization_servers = %v, want [https://drive.mcp.example.com]", meta["authorization_servers"])
	}

	methods, ok := meta["bearer_methods_supported"].([]interface{})
	if !ok || len(methods) != 1 || methods[0] != "header" {
		t.Errorf("bearer_methods_supported = %v, want [header]", meta["bearer_methods_supported"])
	}
}

func TestHandleAuthorizationServerMetadata(t *testing.T) {
	srv := newTestOAuth2Server()

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	w := httptest.NewRecorder()

	srv.HandleAuthorizationServerMetadata(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var meta map[string]interface{}
	if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if meta["issuer"] != "https://drive.mcp.example.com" {
		t.Errorf("issuer = %q, want %q", meta["issuer"], "https://drive.mcp.example.com")
	}
	if meta["authorization_endpoint"] != "https://drive.mcp.example.com/oauth/authorize" {
		t.Errorf("authorization_endpoint = %q", meta["authorization_endpoint"])
	}
	if meta["token_endpoint"] != "https://drive.mcp.example.com/oauth/token" {
		t.Errorf("token_endpoint = %q", meta["token_endpoint"])
	}
	if meta["registration_endpoint"] != "https://drive.mcp.example.com/oauth/register" {
		t.Errorf("registration_endpoint = %q", meta["registration_endpoint"])
	}

	methods, ok := meta["code_challenge_methods_supported"].([]interface{})
	if !ok || len(methods) == 0 || methods[0] != "S256" {
		t.Errorf("expected code_challenge_methods_supported to include S256")
	}
}

func TestHandleClientRegistration(t *testing.T) {
	srv := newTestOAuth2Server()

	t.Run("successful registration", func(t *testing.T) {
		body := `{"redirect_uris": ["http://localhost:3000/callback"]}`
		req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		srv.HandleClientRegistration(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}

		var resp map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if resp["client_id"] == "" {
			t.Error("expected non-empty client_id")
		}
		if resp["client_secret"] == "" {
			t.Error("expected non-empty client_secret")
		}
	})

	t.Run("method not allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/register", nil)
		w := httptest.NewRecorder()

		srv.HandleClientRegistration(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", w.Code)
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader("{bad}"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		srv.HandleClientRegistration(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})
}

func TestHandleAuthorize(t *testing.T) {
	srv := newTestOAuth2Server()

	t.Run("missing client_id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?redirect_uri=http://localhost", nil)
		w := httptest.NewRecorder()

		srv.HandleAuthorize(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("missing redirect_uri", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?client_id=test", nil)
		w := httptest.NewRecorder()

		srv.HandleAuthorize(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("redirects to Google", func(t *testing.T) {
		params := url.Values{
			"client_id":             {"test-client"},
			"redirect_uri":          {"http://localhost:3000/callback"},
			"code_challenge":        {"challenge123"},
			"code_challenge_method": {"S256"},
			"state":                 {"client-state-abc"},
		}
		req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+params.Encode(), nil)
		w := httptest.NewRecorder()

		srv.HandleAuthorize(w, req)

		if w.Code != http.StatusFound {
			t.Fatalf("expected 302, got %d", w.Code)
		}

		location := w.Header().Get("Location")
		if !strings.Contains(location, "accounts.google.com") {
			t.Errorf("expected redirect to Google, got: %s", location)
		}

		parsedLoc, err := url.Parse(location)
		if err != nil {
			t.Fatalf("failed to parse Location URL %q: %v", location, err)
		}
		if got := parsedLoc.Query().Get("prompt"); got != "select_account consent" {
			t.Errorf("prompt = %q, want %q", got, "select_account consent")
		}
		if got := parsedLoc.Query().Get("access_type"); got != "offline" {
			t.Errorf("access_type = %q, want %q", got, "offline")
		}
		if got := parsedLoc.Query().Get("redirect_uri"); got != "https://drive.mcp.example.com/oauth/callback" {
			t.Errorf("redirect_uri = %q, want %q", got, "https://drive.mcp.example.com/oauth/callback")
		}

		// Verify client was auto-registered
		srv.mu.RLock()
		_, exists := srv.clients["test-client"]
		srv.mu.RUnlock()
		if !exists {
			t.Error("expected client to be auto-registered")
		}
	})
}

func TestHandleToken(t *testing.T) {
	srv := newTestOAuth2Server()

	t.Run("method not allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/token", nil)
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", w.Code)
		}
	})

	t.Run("unsupported grant type", func(t *testing.T) {
		form := url.Values{"grant_type": {"implicit"}}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}

		var resp map[string]string
		json.NewDecoder(w.Body).Decode(&resp)
		if resp["error"] != "unsupported_grant_type" {
			t.Errorf("error = %q, want unsupported_grant_type", resp["error"])
		}
	})

	t.Run("invalid authorization code", func(t *testing.T) {
		form := url.Values{
			"grant_type": {"authorization_code"},
			"code":       {"invalid-code"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}

		var resp map[string]string
		json.NewDecoder(w.Body).Decode(&resp)
		if resp["error"] != "invalid_grant" {
			t.Errorf("error = %q, want invalid_grant", resp["error"])
		}
	})

	t.Run("missing code", func(t *testing.T) {
		form := url.Values{"grant_type": {"authorization_code"}}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("missing refresh_token", func(t *testing.T) {
		form := url.Values{"grant_type": {"refresh_token"}}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("authorization_code exchange with rchat parameters and PKCE", func(t *testing.T) {
		verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		sum := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])

		srv.mu.Lock()
		srv.codes["code-rchat-1"] = &authCode{
			Code:          "code-rchat-1",
			ClientID:      "rchat-client",
			RedirectURI:   "https://rchat.example.com/app/oauth/callback",
			CodeChallenge: challenge,
			CodeMethod:    "S256",
			GoogleToken: &oauth2.Token{
				AccessToken:  "google-access-1",
				RefreshToken: "google-refresh-1",
				TokenType:    "Bearer",
				Expiry:       time.Now().Add(time.Hour),
			},
			CreatedAt: time.Now(),
		}
		srv.mu.Unlock()

		form := url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {"code-rchat-1"},
			"redirect_uri":  {"https://rchat.example.com/app/oauth/callback"},
			"code_verifier": {verifier},
			"resource":      {"https://drive.mcp.example.com/mcp"},
			"client_id":     {"rchat-client"},
			"client_secret": {"optional-secret"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		var resp map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["access_token"] != "google-access-1" {
			t.Errorf("access_token = %v, want google-access-1", resp["access_token"])
		}
		if resp["refresh_token"] != "google-refresh-1" {
			t.Errorf("refresh_token = %v, want google-refresh-1", resp["refresh_token"])
		}
		if resp["token_type"] != "Bearer" {
			t.Errorf("token_type = %v, want Bearer", resp["token_type"])
		}
		if exp, ok := resp["expires_in"].(float64); !ok || exp <= 0 {
			t.Errorf("expires_in = %v, want positive number", resp["expires_in"])
		}
	})
}

func TestHandleRefreshTokenAfterFreshServerStart(t *testing.T) {
	// Fake Google token endpoint.
	fakeGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.FormValue("grant_type") != "refresh_token" {
			http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
			return
		}
		switch r.FormValue("refresh_token") {
		case "valid-refresh-token":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": "fresh-google-access-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case "revoked-refresh-token":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{
				"error":             "invalid_grant",
				"error_description": "Token has been expired or revoked.",
			})
		case "upstream-down-token":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{
				"error": "temporarily_unavailable",
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer fakeGoogle.Close()

	// Fresh OAuth2Server instance with an empty clients map (simulating a container restart).
	newFreshServer := func() *OAuth2Server {
		srv := newTestOAuth2Server()
		srv.oauthConfig.Endpoint = oauth2.Endpoint{
			AuthURL:  fakeGoogle.URL + "/auth",
			TokenURL: fakeGoogle.URL + "/token",
		}
		return srv
	}

	t.Run("refresh succeeds with form client_id/client_secret and resource on empty clients map", func(t *testing.T) {
		srv := newFreshServer()
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {"valid-refresh-token"},
			"resource":      {"https://drive.mcp.example.com/mcp"},
			"client_id":     {"rchat-client-before-restart"},
			"client_secret": {"rchat-secret-before-restart"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		var resp map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["access_token"] != "fresh-google-access-token" {
			t.Errorf("access_token = %v, want fresh-google-access-token", resp["access_token"])
		}
		if resp["refresh_token"] != "valid-refresh-token" {
			t.Errorf("refresh_token = %v, want valid-refresh-token", resp["refresh_token"])
		}
		if resp["token_type"] != "Bearer" {
			t.Errorf("token_type = %v, want Bearer", resp["token_type"])
		}
		if exp, ok := resp["expires_in"].(float64); !ok || exp <= 0 {
			t.Errorf("expires_in = %v, want positive number", resp["expires_in"])
		}
	})

	t.Run("refresh succeeds with Basic auth client credentials on empty clients map", func(t *testing.T) {
		srv := newFreshServer()
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {"valid-refresh-token"},
			"resource":      {"https://drive.mcp.example.com/mcp"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth("rchat-client-before-restart", "rchat-secret-before-restart")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["access_token"] != "fresh-google-access-token" {
			t.Errorf("access_token = %v, want fresh-google-access-token", resp["access_token"])
		}
	})

	t.Run("revoked upstream token returns 400 invalid_grant", func(t *testing.T) {
		srv := newFreshServer()
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {"revoked-refresh-token"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]string
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["error"] != "invalid_grant" {
			t.Errorf("error = %q, want invalid_grant", resp["error"])
		}
	})

	t.Run("upstream 503 returns 502 temporarily_unavailable so client keeps refresh token", func(t *testing.T) {
		srv := newFreshServer()
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {"upstream-down-token"},
		}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		srv.HandleToken(w, req)

		if w.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]string
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp["error"] != "temporarily_unavailable" {
			t.Errorf("error = %q, want temporarily_unavailable", resp["error"])
		}
	})
}

func TestValidatePKCE(t *testing.T) {
	tests := []struct {
		name      string
		verifier  string
		challenge string
		method    string
		want      bool
	}{
		{
			name:      "valid S256",
			verifier:  "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk",
			challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
			method:    "S256",
			want:      true,
		},
		{
			name:      "invalid verifier",
			verifier:  "wrong-verifier",
			challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
			method:    "S256",
			want:      false,
		},
		{
			name:      "unsupported method",
			verifier:  "test",
			challenge: "test",
			method:    "plain",
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validatePKCE(tt.verifier, tt.challenge, tt.method)
			if got != tt.want {
				t.Errorf("validatePKCE() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidateAccessToken(t *testing.T) {
	srv := newTestOAuth2Server()

	t.Run("valid token", func(t *testing.T) {
		config, token, err := srv.ValidateAccessToken("test-access-token")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if config.ClientID != "test-google-client-id" {
			t.Errorf("ClientID = %q, want %q", config.ClientID, "test-google-client-id")
		}
		if token.AccessToken != "test-access-token" {
			t.Errorf("AccessToken = %q, want %q", token.AccessToken, "test-access-token")
		}
	})

	t.Run("empty token", func(t *testing.T) {
		_, _, err := srv.ValidateAccessToken("")
		if err == nil {
			t.Error("expected error for empty token")
		}
	})
}

func TestParseCredentials(t *testing.T) {
	t.Run("web format", func(t *testing.T) {
		data := []byte(`{"web":{"client_id":"web-id","client_secret":"web-secret"}}`)
		creds, err := parseCredentials(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if creds.ClientID != "web-id" {
			t.Errorf("ClientID = %q, want %q", creds.ClientID, "web-id")
		}
		if creds.ClientSecret != "web-secret" {
			t.Errorf("ClientSecret = %q, want %q", creds.ClientSecret, "web-secret")
		}
	})

	t.Run("installed format", func(t *testing.T) {
		data := []byte(`{"installed":{"client_id":"inst-id","client_secret":"inst-secret"}}`)
		creds, err := parseCredentials(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if creds.ClientID != "inst-id" {
			t.Errorf("ClientID = %q, want %q", creds.ClientID, "inst-id")
		}
	})

	t.Run("flat format", func(t *testing.T) {
		data := []byte(`{"client_id":"flat-id","client_secret":"flat-secret"}`)
		creds, err := parseCredentials(data)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if creds.ClientID != "flat-id" {
			t.Errorf("ClientID = %q, want %q", creds.ClientID, "flat-id")
		}
	})

	t.Run("missing fields", func(t *testing.T) {
		data := []byte(`{"client_id":"only-id"}`)
		_, err := parseCredentials(data)
		if err == nil {
			t.Error("expected error for missing client_secret")
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		data := []byte(`{bad json}`)
		_, err := parseCredentials(data)
		if err == nil {
			t.Error("expected error for invalid JSON")
		}
	})
}

func TestGenerateToken(t *testing.T) {
	token1 := generateToken()
	token2 := generateToken()

	if len(token1) != 64 { // 32 bytes = 64 hex chars
		t.Errorf("token length = %d, want 64", len(token1))
	}
	if token1 == token2 {
		t.Error("expected unique tokens")
	}
}

func TestWriteOAuthError(t *testing.T) {
	w := httptest.NewRecorder()
	writeOAuthError(w, http.StatusBadRequest, "invalid_request", "test description")

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}

	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["error"] != "invalid_request" {
		t.Errorf("error = %q, want invalid_request", resp["error"])
	}
	if resp["error_description"] != "test description" {
		t.Errorf("error_description = %q, want %q", resp["error_description"], "test description")
	}
}

func TestHandleCallbackError(t *testing.T) {
	srv := newTestOAuth2Server()

	t.Run("Google error parameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/callback?error=access_denied", nil)
		w := httptest.NewRecorder()

		srv.HandleCallback(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("missing code", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=abc", nil)
		w := httptest.NewRecorder()

		srv.HandleCallback(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("invalid state", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/callback?code=abc&state=invalid", nil)
		w := httptest.NewRecorder()

		srv.HandleCallback(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})
}
