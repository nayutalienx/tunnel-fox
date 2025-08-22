package proxy3

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Proxy3Server represents a 3proxy server instance
type Proxy3Server struct {
	configPath string
	executable string
	cmd        *exec.Cmd
	isRunning  bool
	logs       []string
	logsMutex  sync.RWMutex
	stopChan   chan struct{}
	port       int
}

// DefaultConfig contains the default 3proxy configuration
const DefaultConfig = `users proxyuser:CL:ProxyPass
auth strong
allow proxyuser
external 0.0.0.0
proxy`

// NewProxy3Server creates a new 3proxy server instance
func NewProxy3Server() *Proxy3Server {
	configDir := "config"
	if _, err := os.Stat(configDir); os.IsNotExist(err) {
		os.MkdirAll(configDir, 0755)
	}

	configPath := filepath.Join(configDir, "3proxy.cfg")
	executable := "3proxy"

	// On Windows, use .exe extension
	if runtime.GOOS == "windows" {
		executable = "3proxy.exe"
	}

	return &Proxy3Server{
		configPath: configPath,
		executable: executable,
		isRunning:  false,
		logs:       make([]string, 0),
		stopChan:   make(chan struct{}),
		port:       3128, // Default proxy port
	}
}

// CreateDefaultConfig creates the default 3proxy configuration file
func (p *Proxy3Server) CreateDefaultConfig() error {
	config := DefaultConfig

	// Add logging to file if PROXY3_LOG_FILE environment variable is set
	if logFile := os.Getenv("PROXY3_LOG_FILE"); logFile != "" {
		// Create logs directory if it doesn't exist
		logDir := filepath.Dir(logFile)
		if err := os.MkdirAll(logDir, 0755); err != nil {
			return fmt.Errorf("failed to create log directory: %v", err)
		}
		config = "log " + logFile + "\n" + config
	}

	return os.WriteFile(p.configPath, []byte(config), 0644)
}

// Start starts the 3proxy server
func (p *Proxy3Server) Start() error {
	if p.isRunning {
		return fmt.Errorf("3proxy server is already running")
	}

	// Create default config if it doesn't exist
	if _, err := os.Stat(p.configPath); os.IsNotExist(err) {
		if err := p.CreateDefaultConfig(); err != nil {
			return fmt.Errorf("failed to create default config: %v", err)
		}
	}

	// Check if 3proxy executable exists
	if _, err := exec.LookPath(p.executable); err != nil {
		return fmt.Errorf("3proxy executable not found in PATH. Please install 3proxy")
	}

	p.cmd = exec.Command(p.executable, p.configPath)

	// Create pipes for stdout and stderr
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %v", err)
	}

	stderr, err := p.cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to create stderr pipe: %v", err)
	}

	// Start the process
	if err := p.cmd.Start(); err != nil {
		return fmt.Errorf("failed to start 3proxy: %v", err)
	}

	p.isRunning = true
	p.addLog(fmt.Sprintf("3proxy server started with PID: %d", p.cmd.Process.Pid))

	// Start goroutines to capture output
	go p.captureOutput(stdout, "STDOUT")
	go p.captureOutput(stderr, "STDERR")

	// Start goroutine to wait for process completion
	go func() {
		err := p.cmd.Wait()
		p.isRunning = false
		if err != nil {
			p.addLog(fmt.Sprintf("3proxy process exited with error: %v", err))
		} else {
			p.addLog("3proxy process exited normally")
		}
	}()

	return nil
}

// Stop stops the 3proxy server
func (p *Proxy3Server) Stop() error {
	if !p.isRunning {
		return fmt.Errorf("3proxy server is not running")
	}

	if p.cmd != nil && p.cmd.Process != nil {
		// Send termination signal
		if err := p.cmd.Process.Kill(); err != nil {
			return fmt.Errorf("failed to stop 3proxy: %v", err)
		}

		p.addLog("3proxy server stopped")
		p.isRunning = false
	}

	return nil
}

// IsRunning returns true if the server is running
func (p *Proxy3Server) IsRunning() bool {
	return p.isRunning
}

// GetStatus returns the current status of the server
func (p *Proxy3Server) GetStatus() string {
	if p.isRunning {
		return fmt.Sprintf("🟢 3proxy server is running\nPID: %d\nConfig: %s\nPort: %d",
			p.cmd.Process.Pid, p.configPath, p.port)
	}
	return "🔴 3proxy server is not running"
}

// GetLogs returns the recent logs
func (p *Proxy3Server) GetLogs() []string {
	p.logsMutex.RLock()
	defer p.logsMutex.RUnlock()

	// Return last 50 log entries
	if len(p.logs) > 50 {
		return p.logs[len(p.logs)-50:]
	}
	return p.logs
}

// ClearLogs clears all logs
func (p *Proxy3Server) ClearLogs() {
	p.logsMutex.Lock()
	defer p.logsMutex.Unlock()
	p.logs = make([]string, 0)
}

// addLog adds a new log entry with timestamp
func (p *Proxy3Server) addLog(message string) {
	p.logsMutex.Lock()
	defer p.logsMutex.Unlock()

	timestamp := time.Now().Format("2006-01-02 15:04:05")
	logEntry := fmt.Sprintf("[%s] %s", timestamp, message)
	p.logs = append(p.logs, logEntry)

	// Keep only last 100 log entries to prevent memory issues
	if len(p.logs) > 100 {
		p.logs = p.logs[len(p.logs)-100:]
	}

	// Always log to console, file logging is controlled by 3proxy config
	log.Printf("3proxy: %s", message)
}

// captureOutput captures output from stdout/stderr
func (p *Proxy3Server) captureOutput(reader io.ReadCloser, source string) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			p.addLog(fmt.Sprintf("[%s] %s", source, line))
		}
	}
	reader.Close()
}

// GetConfig returns the current configuration
func (p *Proxy3Server) GetConfig() (string, error) {
	content, err := os.ReadFile(p.configPath)
	if err != nil {
		return "", fmt.Errorf("failed to read config file: %v", err)
	}
	return string(content), nil
}

// SetConfig sets a new configuration
func (p *Proxy3Server) SetConfig(config string) error {
	return os.WriteFile(p.configPath, []byte(config), 0644)
}

// GetConnectionInfo returns connection information for the proxy
func (p *Proxy3Server) GetConnectionInfo() string {
	if !p.isRunning {
		return "Сервер не запущен"
	}

	return fmt.Sprintf(`🔗 Информация для подключения к 3proxy:

Тип прокси: HTTP/HTTPS
Адрес: localhost (или IP сервера)
Порт: %d
Логин: proxyuser
Пароль: ProxyPass

Настройки для браузера/приложений:
HTTP Proxy: localhost:%d
HTTPS Proxy: localhost:%d
SOCKS Proxy: не поддерживается в данной конфигурации

Пример использования в curl:
curl --proxy http://proxyuser:ProxyPass@localhost:%d https://httpbin.org/ip`,
		p.port, p.port, p.port, p.port)
}
