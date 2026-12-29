package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

func TestHandleHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	handleHealth(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w.Body.String() != "OK" {
		t.Errorf("body = %q, want %q", w.Body.String(), "OK")
	}
}

func TestAuthMiddleware(t *testing.T) {
	srv := &Server{
		config: &ServerConfig{
			BaseURL: "https://drive.mcp.example.com",
		},
		oauth2: newTestOAuth2Server(),
	}

	innerCalled := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		innerCalled = true
		w.WriteHeader(http.StatusOK)
	})
	handler := srv.authMiddleware(inner)

	t.Run("no auth header returns 401", func(t *testing.T) {
		innerCalled = false
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
		if innerCalled {
			t.Error("inner handler should not be called")
		}

		wwwAuth := w.Header().Get("WWW-Authenticate")
		wantWWWAuth := `Bearer resource_metadata="https://drive.mcp.example.com/.well-known/oauth-protected-resource/mcp"`
		if wwwAuth != wantWWWAuth {
			t.Errorf("WWW-Authenticate = %q, want %q", wwwAuth, wantWWWAuth)
		}
	})

	t.Run("invalid auth scheme returns 401", func(t *testing.T) {
		innerCalled = false
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("valid Bearer token passes through", func(t *testing.T) {
		innerCalled = false
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer valid-test-token")
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !innerCalled {
			t.Error("inner handler should be called")
		}
	})

	t.Run("empty Bearer token returns 401", func(t *testing.T) {
		innerCalled = false
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer ")
		w := httptest.NewRecorder()

		handler.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
		wantWWWAuth := `Bearer error="invalid_token", resource_metadata="https://drive.mcp.example.com/.well-known/oauth-protected-resource/mcp"`
		if got := w.Header().Get("WWW-Authenticate"); got != wantWWWAuth {
			t.Errorf("WWW-Authenticate = %q, want %q", got, wantWWWAuth)
		}
	})
}

func TestMuxProtectedResourceDiscovery(t *testing.T) {
	srv := &Server{
		config: &ServerConfig{
			BaseURL: "https://drive.mcp.example.com",
		},
		mcpServer: server.NewMCPServer("gdrive-mcp-server", "1.0.0"),
		oauth2:    newTestOAuth2Server(),
	}
	mux := srv.newMux()

	t.Run("unauthenticated POST /mcp returns 401 with /mcp resource metadata", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
		want := `Bearer resource_metadata="https://drive.mcp.example.com/.well-known/oauth-protected-resource/mcp"`
		if got := w.Header().Get("WWW-Authenticate"); got != want {
			t.Errorf("WWW-Authenticate = %q, want %q", got, want)
		}
	})

	t.Run("GET /.well-known/oauth-protected-resource/mcp is unauthenticated and advertises /mcp", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		var meta map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
			t.Fatalf("decode metadata: %v", err)
		}
		if meta["resource"] != "https://drive.mcp.example.com/mcp" {
			t.Errorf("resource = %v, want https://drive.mcp.example.com/mcp", meta["resource"])
		}
	})

	t.Run("GET /.well-known/oauth-protected-resource stays compatible for existing clients", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		var meta map[string]interface{}
		if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
			t.Fatalf("decode metadata: %v", err)
		}
		if meta["resource"] != "https://drive.mcp.example.com" {
			t.Errorf("resource = %v, want https://drive.mcp.example.com", meta["resource"])
		}
	})
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"debug", "DEBUG"},
		{"info", "INFO"},
		{"warn", "WARN"},
		{"warning", "WARN"},
		{"error", "ERROR"},
		{"", "INFO"},
		{"unknown", "INFO"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			level := parseLogLevel(tt.input)
			if level.String() != tt.want {
				t.Errorf("parseLogLevel(%q) = %s, want %s", tt.input, level.String(), tt.want)
			}
		})
	}
}

func TestSetupLogging(t *testing.T) {
	// Just verify it doesn't panic
	origEnv := os.Getenv("ENVIRONMENT")
	origLevel := os.Getenv("LOG_LEVEL")
	defer func() {
		os.Setenv("ENVIRONMENT", origEnv)
		os.Setenv("LOG_LEVEL", origLevel)
	}()

	os.Setenv("ENVIRONMENT", "prd")
	os.Setenv("LOG_LEVEL", "debug")
	setupLogging()

	os.Setenv("ENVIRONMENT", "dev")
	os.Setenv("LOG_LEVEL", "")
	setupLogging()
}

func TestNewServer(t *testing.T) {
	// Write a temporary credentials file
	tmpDir := t.TempDir()
	credFile := tmpDir + "/creds.json"
	os.WriteFile(credFile, []byte(`{"client_id":"test-id","client_secret":"test-secret"}`), 0600)

	cfg := &ServerConfig{
		Host:           "127.0.0.1",
		Port:           0,
		BaseURL:        "http://localhost:8080",
		CredentialFile: credFile,
	}

	srv, err := NewServer(t.Context(), cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if srv.mcpServer == nil {
		t.Error("mcpServer should not be nil")
	}
	if srv.oauth2 == nil {
		t.Error("oauth2 should not be nil")
	}
}

func TestNewServerMissingCredentials(t *testing.T) {
	cfg := &ServerConfig{
		Host:    "127.0.0.1",
		Port:    0,
		BaseURL: "http://localhost:8080",
	}

	_, err := NewServer(t.Context(), cfg)
	if err == nil {
		t.Error("expected error for missing credentials")
	}
}
