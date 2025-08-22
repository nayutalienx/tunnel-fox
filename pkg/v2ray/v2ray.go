package v2ray

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// V2RayServer represents the V2Ray server
type V2RayServer struct {
	cmd        *exec.Cmd
	config     *V2RayConfig
	mutex      sync.RWMutex
	running    bool
	configFile string
}

// V2RayConfig holds the configuration for V2Ray server
type V2RayConfig struct {
	Port       int    `json:"port"`
	UUID       string `json:"uuid"`
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
	ShortID    string `json:"short_id"`
	ServerName string `json:"server_name"`
	SpiderX    string `json:"spider_x"`
	Flow       string `json:"flow"`
}

// XrayConfig represents the full Xray configuration
type XrayConfig struct {
	Log struct {
		Access string `json:"access,omitempty"`
		Error  string `json:"error,omitempty"`
		Level  string `json:"loglevel"`
	} `json:"log"`

	Inbounds []struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
		Settings struct {
			Clients []struct {
				ID   string `json:"id"`
				Flow string `json:"flow"`
			} `json:"clients"`
			Decryption string `json:"decryption"`
		} `json:"settings"`
		StreamSettings struct {
			Network         string `json:"network"`
			Security        string `json:"security"`
			RealitySettings struct {
				Show         bool     `json:"show"`
				Dest         string   `json:"dest"`
				Xver         int      `json:"xver"`
				ServerNames  []string `json:"serverNames"`
				PrivateKey   string   `json:"privateKey"`
				MinClientVer string   `json:"minClientVer"`
				MaxClientVer string   `json:"maxClientVer"`
				MaxTimeDiff  int      `json:"maxTimeDiff"`
				ShortIds     []string `json:"shortIds"`
				SpiderX      string   `json:"spiderX"`
			} `json:"realitySettings"`
		} `json:"streamSettings"`
	} `json:"inbounds"`

	Outbounds []struct {
		Protocol string   `json:"protocol"`
		Settings struct{} `json:"settings"`
		Tag      string   `json:"tag"`
	} `json:"outbounds"`

	Routing struct {
		DomainStrategy string `json:"domainStrategy"`
		Rules []struct {
			Type        string   `json:"type"`
			IP          []string `json:"ip,omitempty"`
			Domain      []string `json:"domain,omitempty"`
			Network     string   `json:"network,omitempty"`
			OutboundTag string   `json:"outboundTag"`
		} `json:"rules"`
	} `json:"routing"`
}

 // NewV2RayServer creates a new V2Ray server instance
func NewV2RayServer() *V2RayServer {
	srv := &V2RayServer{
		config: &V2RayConfig{
			Port:       443,
			Flow:       "xtls-rprx-vision",
			ServerName: "www.microsoft.com",
			SpiderX:    "/",
		},
		configFile: "config.json",
	}

	// Allow runtime overrides via environment variables
	if p := os.Getenv("XRAY_PORT"); p != "" {
		if port, err := strconv.Atoi(p); err == nil && port > 0 && port <= 65535 {
			srv.config.Port = port
		}
	}
	if sni := os.Getenv("XRAY_SERVER_NAME"); sni != "" {
		srv.config.ServerName = sni
	}
	if flow := os.Getenv("XRAY_FLOW"); flow != "" {
		srv.config.Flow = flow
	}
	if spx := os.Getenv("XRAY_SPIDER_X"); spx != "" {
		srv.config.SpiderX = spx
	}

	return srv
}

// generateKeys generates Reality private and public keys using xray command
func generateKeys() (string, string, error) {
	cmd := exec.Command("xray", "x25519")
	output, err := cmd.Output()
	if err != nil {
		// Fallback to manual generation if xray is not available
		return generateX25519Keys()
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) >= 2 {
		privateKey := strings.TrimPrefix(lines[0], "Private key: ")
		publicKey := strings.TrimPrefix(lines[1], "Public key: ")
		return privateKey, publicKey, nil
	}

	return generateX25519Keys()
}

// generateX25519Keys manually generates X25519 keys
func generateX25519Keys() (string, string, error) {
	// Generate random 32-byte keys
	privateBytes := make([]byte, 32)
	_, err := rand.Read(privateBytes)
	if err != nil {
		return "", "", err
	}

	publicBytes := make([]byte, 32)
	_, err = rand.Read(publicBytes)
	if err != nil {
		return "", "", err
	}

	privateKey := hex.EncodeToString(privateBytes)
	publicKey := hex.EncodeToString(publicBytes)

	return privateKey, publicKey, nil
}

// generateUUID generates a random UUID
func generateUUID() string {
	bytes := make([]byte, 16)
	rand.Read(bytes)

	bytes[6] = (bytes[6] & 0x0f) | 0x40 // Version 4
	bytes[8] = (bytes[8] & 0x3f) | 0x80 // Variant 10

	return fmt.Sprintf("%x-%x-%x-%x-%x",
		bytes[0:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16])
}

// generateShortID generates a random short ID
func generateShortID() string {
	bytes := make([]byte, 8)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// getXrayBinary returns the path/name of the xray executable.
// Priority: env XRAY_BINARY -> "xray" in PATH -> "xray.exe" in PATH -> "xray"
func getXrayBinary() string {
	if p := os.Getenv("XRAY_BINARY"); p != "" {
		return p
	}
	if _, err := exec.LookPath("xray"); err == nil {
		return "xray"
	}
	if _, err := exec.LookPath("xray.exe"); err == nil {
		return "xray.exe"
	}
	return "xray"
}

// Initialize sets up the V2Ray configuration
func (v *V2RayServer) Initialize() error {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	// Generate keys and IDs
	privateKey, publicKey, err := generateKeys()
	if err != nil {
		return fmt.Errorf("failed to generate keys: %v", err)
	}

	v.config.UUID = generateUUID()
	v.config.PrivateKey = privateKey
	v.config.PublicKey = publicKey
	v.config.ShortID = generateShortID()

	// Create configuration file
	err = v.createConfigFile()
	if err != nil {
		return fmt.Errorf("failed to create config file: %v", err)
	}

	return nil
}

// Start starts the V2Ray server
func (v *V2RayServer) Start() error {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	if v.running {
		return fmt.Errorf("server is already running")
	}

	// Start xray with configuration file
	binary := getXrayBinary()

	// Preflight: validate config and write validator output to file
	testCmd := exec.Command(binary, "-test", "-config", v.configFile)
	testOut, testErr := testCmd.CombinedOutput()
	_ = os.WriteFile("xray_test.log", testOut, 0644)
	if testErr != nil {
		return fmt.Errorf("xray preflight failed (see xray_test.log): %v", testErr)
	}

	// Prepare log file for runtime logs
	logFile, lfErr := os.OpenFile("xray.log", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if lfErr != nil {
		return fmt.Errorf("failed to open xray.log: %v", lfErr)
	}

	v.cmd = exec.Command(binary, "run", "-config", v.configFile)
	// Pipe xray stdout/stderr to both console and file
	mw := io.MultiWriter(os.Stdout, logFile)
	v.cmd.Stdout = mw
	v.cmd.Stderr = mw

	err := v.cmd.Start()
	if err != nil {
		return fmt.Errorf("failed to start xray: %v", err)
	}

	v.running = true

	// Monitor the process in a goroutine
	go func() {
		waitErr := v.cmd.Wait()
		_ = os.Stderr.Sync()
		_ = os.Stdout.Sync()
		_ = logFile.Close()
		v.mutex.Lock()
		v.running = false
		v.mutex.Unlock()
		if waitErr != nil {
			log.Printf("Xray process has stopped with error: %v", waitErr)
		} else {
			log.Println("Xray process has stopped")
		}
	}()

	log.Printf("V2Ray server started on port %d", v.config.Port)
	return nil
}

// Stop stops the V2Ray server
func (v *V2RayServer) Stop() error {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	if !v.running {
		return nil
	}

	if v.cmd != nil && v.cmd.Process != nil {
		err := v.cmd.Process.Kill()
		if err != nil {
			return fmt.Errorf("failed to stop xray process: %v", err)
		}
		v.cmd.Wait()
	}

	v.running = false
	v.cmd = nil

	log.Println("V2Ray server stopped")
	return nil
}

// GetConnectionURL returns the connection URL for the client
func (v *V2RayServer) GetConnectionURL() string {
	v.mutex.RLock()
	defer v.mutex.RUnlock()

	if !v.running {
		return "Server is not running"
	}

	publicIP := getPublicIP()

	// Create VLESS URL
	vlessURL := fmt.Sprintf("vless://%s@%s:%d?encryption=none&flow=%s&security=reality&sni=%s&fp=chrome&pbk=%s&sid=%s&spx=%s&type=tcp&headerType=none#V2Ray-Reality-Server",
		v.config.UUID,
		publicIP,
		v.config.Port,
		v.config.Flow,
		v.config.ServerName,
		v.config.PublicKey,
		v.config.ShortID,
		v.config.SpiderX,
	)

	return vlessURL
}

// GetConfig returns the current configuration
func (v *V2RayServer) GetConfig() *V2RayConfig {
	v.mutex.RLock()
	defer v.mutex.RUnlock()

	return v.config
}

// IsRunning returns whether the server is running
func (v *V2RayServer) IsRunning() bool {
	v.mutex.RLock()
	defer v.mutex.RUnlock()

	return v.running
}

// createConfigFile creates the Xray configuration file
func (v *V2RayServer) createConfigFile() error {
	config := XrayConfig{}

	// Log configuration
	config.Log.Access = "xray_access.log"
	config.Log.Error = "xray_error.log"
	config.Log.Level = "info"

	// Inbound configuration
	config.Inbounds = []struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
		Settings struct {
			Clients []struct {
				ID   string `json:"id"`
				Flow string `json:"flow"`
			} `json:"clients"`
			Decryption string `json:"decryption"`
		} `json:"settings"`
		StreamSettings struct {
			Network         string `json:"network"`
			Security        string `json:"security"`
			RealitySettings struct {
				Show         bool     `json:"show"`
				Dest         string   `json:"dest"`
				Xver         int      `json:"xver"`
				ServerNames  []string `json:"serverNames"`
				PrivateKey   string   `json:"privateKey"`
				MinClientVer string   `json:"minClientVer"`
				MaxClientVer string   `json:"maxClientVer"`
				MaxTimeDiff  int      `json:"maxTimeDiff"`
				ShortIds     []string `json:"shortIds"`
				SpiderX      string   `json:"spiderX"`
			} `json:"realitySettings"`
		} `json:"streamSettings"`
	}{{
		Port:     v.config.Port,
		Protocol: "vless",
		Settings: struct {
			Clients []struct {
				ID   string `json:"id"`
				Flow string `json:"flow"`
			} `json:"clients"`
			Decryption string `json:"decryption"`
		}{
			Clients: []struct {
				ID   string `json:"id"`
				Flow string `json:"flow"`
			}{{
				ID:   v.config.UUID,
				Flow: v.config.Flow,
			}},
			Decryption: "none",
		},
		StreamSettings: struct {
			Network         string `json:"network"`
			Security        string `json:"security"`
			RealitySettings struct {
				Show         bool     `json:"show"`
				Dest         string   `json:"dest"`
				Xver         int      `json:"xver"`
				ServerNames  []string `json:"serverNames"`
				PrivateKey   string   `json:"privateKey"`
				MinClientVer string   `json:"minClientVer"`
				MaxClientVer string   `json:"maxClientVer"`
				MaxTimeDiff  int      `json:"maxTimeDiff"`
				ShortIds     []string `json:"shortIds"`
				SpiderX      string   `json:"spiderX"`
			} `json:"realitySettings"`
		}{
			Network:  "tcp",
			Security: "reality",
			RealitySettings: struct {
				Show         bool     `json:"show"`
				Dest         string   `json:"dest"`
				Xver         int      `json:"xver"`
				ServerNames  []string `json:"serverNames"`
				PrivateKey   string   `json:"privateKey"`
				MinClientVer string   `json:"minClientVer"`
				MaxClientVer string   `json:"maxClientVer"`
				MaxTimeDiff  int      `json:"maxTimeDiff"`
				ShortIds     []string `json:"shortIds"`
				SpiderX      string   `json:"spiderX"`
			}{
				Show:         false,
				Dest:         fmt.Sprintf("%s:443", v.config.ServerName),
				Xver:         0,
				ServerNames:  []string{v.config.ServerName},
				PrivateKey:   v.config.PrivateKey,
				MinClientVer: "",
				MaxClientVer: "",
				MaxTimeDiff:  0,
				ShortIds:     []string{v.config.ShortID},
				SpiderX:      v.config.SpiderX,
			},
		},
	}}

	// Outbound configuration
	config.Outbounds = []struct {
		Protocol string   `json:"protocol"`
		Settings struct{} `json:"settings"`
		Tag      string   `json:"tag"`
	}{{
		Protocol: "freedom",
		Settings: struct{}{},
		Tag:      "direct",
	}}

	// Routing configuration: ensure IP-based targets (e.g., private subnets) are handled
	config.Routing.DomainStrategy = "IPOnDemand"
	config.Routing.Rules = []struct {
		Type        string   `json:"type"`
		IP          []string `json:"ip,omitempty"`
		Domain      []string `json:"domain,omitempty"`
		Network     string   `json:"network,omitempty"`
		OutboundTag string   `json:"outboundTag"`
	}{{
		Type:        "field",
		IP:          []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8", "::1/128", "fc00::/7", "fe80::/10"},
		OutboundTag: "direct",
	}}

	// Save configuration to file
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(v.configFile, data, 0644)
}

// getPublicIP returns the public IP address
func getPublicIP() string {
	// Try to get public IP from external service
	resp, err := http.Get("https://api.ipify.org?format=text")
	if err != nil {
		// Fallback to localhost if can't get public IP
		return "127.0.0.1"
	}
	defer resp.Body.Close()

	ip, err := io.ReadAll(resp.Body)
	if err != nil {
		return "127.0.0.1"
	}

	return strings.TrimSpace(string(ip))
}

// SaveConfig saves the configuration to a file
func (v *V2RayServer) SaveConfig(filename string) error {
	v.mutex.RLock()
	defer v.mutex.RUnlock()

	data, err := json.MarshalIndent(v.config, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(filename, data, 0644)
}

// LoadConfig loads the configuration from a file
func (v *V2RayServer) LoadConfig(filename string) error {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, v.config)
}
