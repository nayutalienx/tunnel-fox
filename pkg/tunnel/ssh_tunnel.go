package tunnel

import (
	"fmt"
	"sync"
	"time"

	"github.com/ferama/rospo/pkg/sshc"
	"github.com/ferama/rospo/pkg/tun"
)

type SSHTunnel struct {
	Host       string
	Port       int
	User       string
	Password   string
	LocalPort  int
	RemotePort int
	IsRunning  bool
	sshConn    *sshc.SshConnection
	tunnel     *tun.Tunnel
	mutex      sync.Mutex
	logs       []string
	tunnelURL  string
}

type TunnelConfig struct {
	Host       string
	Port       int
	User       string
	KeyContent string // SSH private key content (не используется, только пароль)
	Password   string
}

// NewSSHTunnel creates a new SSH tunnel instance
func NewSSHTunnel() *SSHTunnel {
	return &SSHTunnel{
		IsRunning: false,
		logs:      make([]string, 0),
	}
}

// NewSSHTunnelFromLegacy creates a new SSH tunnel instance from legacy config
func NewSSHTunnelFromLegacy(config TunnelConfig) *SSHTunnel {
	tunnel := &SSHTunnel{
		Host:      config.Host,
		Port:      config.Port,
		User:      config.User,
		Password:  config.Password,
		IsRunning: false,
		logs:      make([]string, 0),
	}

	tunnel.addLog(fmt.Sprintf("Created tunnel for %s@%s:%d", config.User, config.Host, config.Port))
	return tunnel
}

// Start starts the SSH reverse tunnel using rospo CLI
func (t *SSHTunnel) Start() error {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	if t.IsRunning {
		return fmt.Errorf("tunnel is already running")
	}

	return t.startTunnel()
}

// StartLegacy starts the SSH reverse tunnel with legacy parameters
func (t *SSHTunnel) StartLegacy(localPort int, remotePort int) error {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	if t.IsRunning {
		return fmt.Errorf("tunnel is already running")
	}

	t.LocalPort = localPort
	t.RemotePort = remotePort

	return t.startTunnel()
}

// startTunnel internal method to start the tunnel
func (t *SSHTunnel) startTunnel() error {
	// Clear previous logs
	t.logs = []string{}
	t.tunnelURL = ""

	t.addLog("Starting SSH reverse tunnel with rospo library")
	t.addLog(fmt.Sprintf("Server: %s@%s:%d", t.User, t.Host, t.Port))
	t.addLog(fmt.Sprintf("Ports: local=%d -> remote=%d", t.LocalPort, t.RemotePort))

	// Create SSH client configuration
	sshClientConf := &sshc.SshClientConf{
		ServerURI: fmt.Sprintf("%s@%s:%d", t.User, t.Host, t.Port),
		Password:  t.Password,
		Insecure:  true, // Skip host key verification for simplicity
		Quiet:     true, // Reduce verbose output
		JumpHosts: make([]*sshc.JumpHostConf, 0),
	}

	t.addLog("Creating SSH connection...")

	// Create SSH connection
	t.sshConn = sshc.NewSshConnection(sshClientConf)

	// Start SSH connection in background
	go t.sshConn.Start()

	// Wait for connection to be established with timeout
	connectionEstablished := make(chan bool, 1)
	go func() {
		t.sshConn.ReadyWait()
		connectionEstablished <- true
	}()

	select {
	case <-connectionEstablished:
		t.addLog("SSH connection established successfully")
	case <-time.After(30 * time.Second):
		t.addLog("SSH connection timeout after 30 seconds")
		return fmt.Errorf("SSH connection timeout")
	}

	// Create tunnel configuration for reverse tunnel
	tunnelConf := &tun.TunnelConf{
		Remote:  fmt.Sprintf(":%d", t.RemotePort),
		Local:   fmt.Sprintf(":%d", t.LocalPort),
		Forward: false, // false for reverse tunnel
	}

	t.addLog("Creating reverse tunnel...")

	// Create tunnel
	t.tunnel = tun.NewTunnel(t.sshConn, tunnelConf, true)

	// Start tunnel in background
	go t.tunnel.Start()

	// Wait a bit for tunnel to start
	time.Sleep(2 * time.Second)

	// Check if tunnel is active
	if t.tunnel.GetListenerAddr() != nil {
		t.IsRunning = true
		t.tunnelURL = fmt.Sprintf("http://%s:%d", t.Host, t.RemotePort)
		t.addLog("SSH reverse tunnel started successfully")
		t.addLog(fmt.Sprintf("Tunnel URL: %s", t.tunnelURL))
		t.addLog(fmt.Sprintf("Listener address: %s", t.tunnel.GetListenerAddr().String()))
	} else {
		t.addLog("Failed to start tunnel - no listener address")
		return fmt.Errorf("failed to start tunnel")
	}

	return nil
}

// Stop stops the SSH tunnel
func (t *SSHTunnel) Stop() error {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	if !t.IsRunning {
		return fmt.Errorf("tunnel is not running")
	}

	t.addLog("Stopping SSH tunnel...")

	// Stop tunnel if it exists
	if t.tunnel != nil && t.tunnel.IsStoppable() {
		t.tunnel.Stop()
		t.addLog("Tunnel stopped")
	}

	// Stop SSH connection if it exists
	if t.sshConn != nil {
		t.sshConn.Stop()
		t.addLog("SSH connection stopped")
	}

	t.IsRunning = false
	t.tunnelURL = ""
	t.tunnel = nil
	t.sshConn = nil

	t.addLog("SSH tunnel stopped successfully")

	return nil
}

// GetURL returns the tunnel URL
func (t *SSHTunnel) GetURL() string {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.tunnelURL
}

// GetURLs returns tunnel URLs (for compatibility)
func (t *SSHTunnel) GetURLs() map[string]string {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	if t.tunnelURL != "" {
		return map[string]string{"main": t.tunnelURL}
	}
	return map[string]string{}
}

// GetStatus returns the current tunnel status
func (t *SSHTunnel) GetStatus() string {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	if t.IsRunning && t.tunnelURL != "" {
		return fmt.Sprintf("🟢 SSH Tunnel Active\n🔗 URL: %s", t.tunnelURL)
	}
	return "🔴 SSH Tunnel Inactive"
}

// GetLogs returns the tunnel logs
func (t *SSHTunnel) GetLogs() []string {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	// Return copy of logs
	logsCopy := make([]string, len(t.logs))
	copy(logsCopy, t.logs)

	// Add tunnel statistics if available
	if t.tunnel != nil {
		if listenerAddr := t.tunnel.GetListenerAddr(); listenerAddr != nil {
			logsCopy = append(logsCopy, fmt.Sprintf("Tunnel listener: %s", listenerAddr.String()))
		}
		logsCopy = append(logsCopy, fmt.Sprintf("Active clients: %d", t.tunnel.GetActiveClientsCount()))
		if throughput := t.tunnel.GetCurrentBytesPerSecond(); throughput > 0 {
			logsCopy = append(logsCopy, fmt.Sprintf("Throughput: %d bytes/sec", throughput))
		}
	}

	// Add SSH connection status if available
	if t.sshConn != nil {
		status := t.sshConn.GetConnectionStatus()
		logsCopy = append(logsCopy, fmt.Sprintf("SSH Status: %s", status))
	}

	return logsCopy
}

// ClearLogs clears the tunnel logs
func (t *SSHTunnel) ClearLogs() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.logs = []string{}
}

// SetCredentials updates SSH credentials
func (t *SSHTunnel) SetCredentials(host, user string, port int) {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	t.Host = host
	t.User = user
	t.Port = port
	t.addLog(fmt.Sprintf("Credentials updated: %s@%s:%d", user, host, port))
}

// SetAuthentication sets password authentication
func (t *SSHTunnel) SetAuthentication(keyContent, password string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()

	t.Password = password
	t.addLog("Password authentication updated")
}

// addLog adds a log entry with timestamp
func (t *SSHTunnel) addLog(message string) {
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	logEntry := fmt.Sprintf("[%s] %s", timestamp, message)
	t.logs = append(t.logs, logEntry)
}
