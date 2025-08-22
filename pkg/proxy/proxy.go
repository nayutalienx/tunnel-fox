package proxy

import (
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"
)

// ProxyServer represents the HTTP proxy server
type ProxyServer struct {
	server   *http.Server
	config   *ProxyConfig
	mutex    sync.RWMutex
	running  bool
	listener net.Listener
	proxy    *goproxy.ProxyHttpServer
}

// ProxyConfig holds the configuration for proxy server
type ProxyConfig struct {
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	Host     string `json:"host"`
}

// NewProxyServer creates a new HTTP proxy server instance
func NewProxyServer() *ProxyServer {
	return &ProxyServer{
		config: &ProxyConfig{
			Port:     1080,
			Username: "admin",
			Password: "password",
			Host:     "0.0.0.0",
		},
	}
}

// authenticate checks HTTP Basic Authentication for proxy
func (p *ProxyServer) authenticate(r *http.Request) bool {
	auth := r.Header.Get("Proxy-Authorization")
	if auth == "" {
		return false
	}

	if !strings.HasPrefix(auth, "Basic ") {
		return false
	}

	payload, err := base64.StdEncoding.DecodeString(auth[6:])
	if err != nil {
		return false
	}

	pair := strings.SplitN(string(payload), ":", 2)
	if len(pair) != 2 {
		return false
	}

	return pair[0] == p.config.Username && pair[1] == p.config.Password
}

// Start starts the HTTP proxy server
func (p *ProxyServer) Start(username, password string, port int) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.running {
		return fmt.Errorf("proxy server is already running")
	}

	// Update configuration
	if username != "" {
		p.config.Username = username
	}
	if password != "" {
		p.config.Password = password
	}
	if port > 0 {
		p.config.Port = port
	}

	// Create goproxy instance
	p.proxy = goproxy.NewProxyHttpServer()
	p.proxy.Verbose = false // Отключаем verbose логирование

	// Add authentication middleware
	p.proxy.OnRequest().DoFunc(func(r *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		if !p.authenticate(r) {
			resp := &http.Response{
				StatusCode: http.StatusProxyAuthRequired,
				Header:     make(http.Header),
				Body:       http.NoBody,
			}
			resp.Header.Set("Proxy-Authenticate", "Basic realm=\"Proxy\"")
			return r, resp
		}
		return r, nil
	})

	// Create HTTP server
	p.server = &http.Server{
		Addr:    fmt.Sprintf("%s:%d", p.config.Host, p.config.Port),
		Handler: p.proxy,
		// Настройки таймаутов для proxy
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Create listener
	listener, err := net.Listen("tcp", p.server.Addr)
	if err != nil {
		return fmt.Errorf("failed to create listener: %v", err)
	}
	p.listener = listener

	// Start server in background
	go func() {
		log.Printf("HTTP Proxy server starting on %s", p.server.Addr)
		if err := p.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP Proxy server error: %v", err)
		}
	}()

	p.running = true
	return nil
}

// Stop stops the HTTP proxy server
func (p *ProxyServer) Stop() error {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if !p.running {
		return fmt.Errorf("proxy server is not running")
	}

	if p.server != nil {
		if err := p.server.Close(); err != nil {
			return fmt.Errorf("failed to stop server: %v", err)
		}
	}

	if p.listener != nil {
		p.listener.Close()
	}

	p.running = false
	log.Println("HTTP Proxy server stopped")
	return nil
}

// IsRunning returns true if the proxy server is running
func (p *ProxyServer) IsRunning() bool {
	p.mutex.RLock()
	defer p.mutex.RUnlock()
	return p.running
}

// GetConfig returns the current proxy configuration
func (p *ProxyServer) GetConfig() *ProxyConfig {
	p.mutex.RLock()
	defer p.mutex.RUnlock()
	return p.config
}

// GetProxyURL returns the proxy URL for client configuration
func (p *ProxyServer) GetProxyURL() string {
	config := p.GetConfig()
	if config.Username != "" && config.Password != "" {
		return fmt.Sprintf("http://%s:%s@%s:%d",
			url.QueryEscape(config.Username),
			url.QueryEscape(config.Password),
			config.Host,
			config.Port)
	}
	return fmt.Sprintf("http://%s:%d", config.Host, config.Port)
}

// TestProxy tests the proxy server by making a simple request
func (p *ProxyServer) TestProxy() error {
	if !p.IsRunning() {
		return fmt.Errorf("proxy server is not running")
	}

	// Create HTTP client with proxy
	proxyURL, err := url.Parse(p.GetProxyURL())
	if err != nil {
		return fmt.Errorf("invalid proxy URL: %v", err)
	}

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		Timeout: 10 * time.Second,
	}

	// Make test request to a simple HTTP endpoint
	resp, err := client.Get("http://httpbin.org/ip")
	if err != nil {
		return fmt.Errorf("test request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("test request returned status: %d", resp.StatusCode)
	}

	return nil
}

// GetStats returns proxy server statistics
func (p *ProxyServer) GetStats() map[string]interface{} {
	p.mutex.RLock()
	defer p.mutex.RUnlock()

	return map[string]interface{}{
		"running": p.running,
		"config":  p.config,
		"address": fmt.Sprintf("%s:%d", p.config.Host, p.config.Port),
	}
}
