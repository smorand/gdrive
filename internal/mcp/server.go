package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gdrive/internal/auth"
	"gdrive/internal/telemetry"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"go.opentelemetry.io/otel/attribute"
)

// ServerConfig holds the MCP server configuration.
type ServerConfig struct {
	Host            string
	Port            int
	BaseURL         string
	SecretName      string
	SecretProject   string
	VaultAddr       string
	VaultToken      string
	VaultSecretPath string
	CredentialFile  string
}

// Server is the MCP HTTP Streamable server for Google Drive.
type Server struct {
	config     *ServerConfig
	mcpServer  *server.MCPServer
	oauth2     *OAuth2Server
	httpServer *http.Server
}

// NewServer creates and configures the MCP server.
func NewServer(ctx context.Context, cfg *ServerConfig) (*Server, error) {
	setupLogging()

	// Load OAuth credentials
	creds, err := LoadOAuthCredentials(ctx, cfg.SecretName, cfg.SecretProject, cfg.VaultAddr, cfg.VaultToken, cfg.VaultSecretPath, cfg.CredentialFile)
	if err != nil {
		return nil, fmt.Errorf("load OAuth credentials: %w", err)
	}

	// Create OAuth2 server
	oauth2Srv := NewOAuth2Server(cfg.BaseURL, creds)

	// Create MCP server
	mcpSrv := server.NewMCPServer(
		"gdrive-mcp-server",
		"1.0.0",
		server.WithToolCapabilities(true),
	)

	s := &Server{
		config:    cfg,
		mcpServer: mcpSrv,
		oauth2:    oauth2Srv,
	}

	// Register tools
	s.registerPingTool()
	RegisterReadTools(s)
	RegisterWriteTools(s)

	return s, nil
}

// GetMCPServer returns the underlying MCP server for tool registration.
func (s *Server) GetMCPServer() *server.MCPServer {
	return s.mcpServer
}

// GetOAuth2Server returns the OAuth2 server for token validation.
func (s *Server) GetOAuth2Server() *OAuth2Server {
	return s.oauth2
}

// Start starts the MCP server with graceful shutdown.
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)

	s.httpServer = &http.Server{
		Addr:    addr,
		Handler: s.newMux(),
	}

	// Graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		slog.Info("shutdown signal received, shutting down gracefully")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.httpServer.Shutdown(ctx); err != nil {
			slog.Error("server shutdown error", "error", err)
		}
	}()

	slog.Info("starting MCP server", "addr", addr, "base_url", s.config.BaseURL)
	if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("server error: %w", err)
	}

	slog.Info("server stopped")
	return nil
}

// newMux builds the HTTP handler mux with health, OAuth, and MCP routes.
func (s *Server) newMux() *http.ServeMux {
	// Create the StreamableHTTP server with auth context injection
	streamableServer := server.NewStreamableHTTPServer(s.mcpServer,
		server.WithEndpointPath("/mcp"),
		server.WithHTTPContextFunc(s.httpContextFunc),
	)

	mux := http.NewServeMux()

	// Health endpoint (no auth)
	mux.HandleFunc("GET /health", handleHealth)

	// OAuth endpoints (no auth)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.oauth2.HandleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.oauth2.HandleMCPProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.oauth2.HandleAuthorizationServerMetadata)
	mux.HandleFunc("POST /oauth/register", s.oauth2.HandleClientRegistration)
	mux.HandleFunc("GET /oauth/authorize", s.oauth2.HandleAuthorize)
	mux.HandleFunc("GET /oauth/callback", s.oauth2.HandleCallback)
	mux.HandleFunc("POST /oauth/token", s.oauth2.HandleToken)

	// MCP endpoint: tracing wraps auth wraps the streamable server.
	mux.Handle("/mcp", tracingMiddleware(s.authMiddleware(streamableServer)))

	return mux
}

// httpContextFunc injects auth context from the HTTP request into the MCP context.
// This is called by the mcp-go SDK for each request to the /mcp endpoint.
// Tracing is handled by tracingMiddleware around the HTTP handler, so the
// request-scoped span is already started by the time this runs.
func (s *Server) httpContextFunc(ctx context.Context, r *http.Request) context.Context {
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return ctx
	}

	accessToken := strings.TrimPrefix(authHeader, "Bearer ")

	// Validate and get OAuth config + token
	oauthConfig, token, err := s.oauth2.ValidateAccessToken(accessToken)
	if err != nil {
		slog.Warn("invalid access token", "error", err)
		return ctx
	}

	// Inject into context using the auth package functions
	ctx = auth.WithOAuthConfig(ctx, oauthConfig)
	ctx = auth.WithAccessToken(ctx, token)

	return ctx
}

// tracingMiddleware wraps an HTTP handler in a tracing span. The span name
// is "mcp.request"; attributes capture method and path (not query/body, no
// secrets). The span is ended when the wrapped handler returns.
func tracingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := telemetry.StartSpan(r.Context(), "mcp.request",
			attribute.String("http.method", r.Method),
			attribute.String("http.path", r.URL.Path),
		)
		defer telemetry.EndSpan(span, nil)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authMiddleware wraps an HTTP handler to enforce Bearer token authentication.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resourceMetadata := fmt.Sprintf("%s/.well-known/oauth-protected-resource/mcp", strings.TrimRight(s.config.BaseURL, "/"))
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, resourceMetadata))
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}

		accessToken := strings.TrimPrefix(authHeader, "Bearer ")
		if _, _, err := s.oauth2.ValidateAccessToken(accessToken); err != nil {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="invalid_token", resource_metadata="%s"`, resourceMetadata))
			http.Error(w, "Invalid token", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// registerPingTool registers the ping tool for connectivity testing.
func (s *Server) registerPingTool() {
	tool := mcp.NewTool("ping",
		mcp.WithTitleAnnotation("ping"),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithDescription("Test MCP connectivity. Returns pong with current server time."),
	)

	s.mcpServer.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		result := mcp.NewToolResultText(fmt.Sprintf(`{"message":"pong","time":"%s"}`, time.Now().Format(time.RFC3339)))
		slog.Info("tool call", "tool", "ping", "duration", time.Since(start))
		return result, nil
	})
}

// handleHealth handles the /health endpoint.
func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "OK")
}

// setupLogging configures slog based on environment.
func setupLogging() {
	var handler slog.Handler

	if os.Getenv("ENVIRONMENT") == "prd" {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: parseLogLevel(os.Getenv("LOG_LEVEL")),
		})
	} else {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			Level: parseLogLevel(os.Getenv("LOG_LEVEL")),
		})
	}

	slog.SetDefault(slog.New(handler))
}

// parseLogLevel parses a log level string.
func parseLogLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
