package config

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

var (
	globalConfig *Config
	configMutex  sync.RWMutex
)

// Config represents the application configuration
type Config struct {
	JenkinsToken              string      `json:"jenkins_token"`
	TelegramToken             string      `json:"telegram_token"`
	JenkinsURL                string      `json:"jenkins_url"`
	JenkinsUser               string      `json:"jenkins_user"`
	JenkinsJarPath            string      `json:"jenkins_jar_path"`
	FallbackChatId            int64       `json:"fallback_chat_id"`
	Initialized               bool        `json:"-"` // Flag to track if bot is initialized
	AllowedUsers              []string    `json:"allowed_users"`
	GroupTopics               map[int]int `json:"-"`               // Map of group topic names to their IDs
	PullRequestApprovalTopics map[int]int `json:"-"`               // Map of pull request approval topics to their IDs
	PullRequestQueueTopics    map[int]int `json:"-"`               // Map of pull request queue notification topics to their IDs
	LogsTopics                map[int]int `json:"-"`               // Map of logs notification topics to their IDs
	CodexTopics               map[int]int `json:"-"`               // Map of codex command topics to their IDs
	MentionedUsers            []string    `json:"mentioned_users"` // Users to mention in pull request notifications
	// SSH configuration for Docker logs
	SSHKeyData    string            `json:"ssh_key_data"`
	SSHPassphrase string            `json:"ssh_passphrase"`
	SSHServers    map[string]string `json:"ssh_servers"` // Map of server aliases to actual addresses
	SSHTunnelHost       string `json:"ssh_tunnel_host"`        // SSH server host for reverse tunneling
	SSHTunnelPort       int    `json:"ssh_tunnel_port"`        // SSH server port
	SSHTunnelUser       string `json:"ssh_tunnel_user"`        // SSH username
	SSHTunnelKeyContent string `json:"ssh_tunnel_key_content"` // SSH private key content
	SSHTunnelPassword   string `json:"ssh_tunnel_password"`    // SSH password (alternative to key)
	// TFS API configuration
	TFSUsername string `json:"tfs_username"`
	TFSPassword string `json:"tfs_password"`
	TFSURL      string `json:"tfs_url"`
	// OpenAI API configuration
	OpenAIAPIKey string `json:"openai_api_key"`
	// Database configuration
	DBPath string `json:"db_path"`
}

// GetConfig returns the configuration with environment variables support
func GetConfig() *Config {
	// telegramToken will be set during initialization via HTTP request
	telegramToken := ""

	config := &Config{
		TelegramToken:             string(telegramToken),
		JenkinsURL:                "http://localhost:8080", // Default value, can be overridden by env var
		JenkinsUser:               "",                      // Will be set via environment variables
		JenkinsToken:              "",                      // Will be set via environment variables
		JenkinsJarPath:            "./jenkins-cli.jar",     // Default relative path
		AllowedUsers:              []string{},              // Will be set via environment variables
		Initialized:               false,                   // Bot starts uninitialized
		GroupTopics:               make(map[int]int, 0),
		PullRequestApprovalTopics: make(map[int]int, 0),
		PullRequestQueueTopics:    make(map[int]int, 0),
		LogsTopics:                make(map[int]int, 0),
		CodexTopics:               make(map[int]int, 0),
		MentionedUsers:            []string{}, // Default mentioned users
		SSHKeyData:                "",         // Will be set via environment variables
		SSHPassphrase:             "",         // Will be set via environment variables
		SSHServers:                make(map[string]string),
		SSHTunnelHost:             "", // Will be set via environment variables or command args
		SSHTunnelPort:             22,
		SSHTunnelUser:             "",
		SSHTunnelKeyContent:       "",
		SSHTunnelPassword:         "",
		TFSUsername:               "", // Will be set via environment variables
		TFSPassword:               "", // Will be set via environment variables
		TFSURL:                    "", // Will be set via environment variables
		OpenAIAPIKey:              "",
		DBPath:                    "./data/tunnel-fox.db",
		FallbackChatId:            0, // Will be set via environment variables
	}

	// Default server configurations
	config.SSHServers["stable"] = "admin@localhost:22"
	config.SSHServers["test"] = "admin@localhost:22"
	config.SSHServers["dev"] = "admin@localhost:22"

	// Load basic configuration from environment variables
	if jenkinsURL := os.Getenv("JENKINS_URL"); jenkinsURL != "" {
		config.JenkinsURL = jenkinsURL
	}
	if jenkinsUser := os.Getenv("JENKINS_USER"); jenkinsUser != "" {
		config.JenkinsUser = jenkinsUser
	}
	if jenkinsToken := os.Getenv("JENKINS_TOKEN"); jenkinsToken != "" {
		config.JenkinsToken = jenkinsToken
	}
	if allowedUsers := os.Getenv("ALLOWED_USERS"); allowedUsers != "" {
		config.AllowedUsers = strings.Split(allowedUsers, ",")
	}
	if tfsUsername := os.Getenv("TFS_USERNAME"); tfsUsername != "" {
		config.TFSUsername = tfsUsername
	}
	if tfsPassword := os.Getenv("TFS_PASSWORD"); tfsPassword != "" {
		config.TFSPassword = tfsPassword
	}
	if tfsURL := os.Getenv("TFS_URL"); tfsURL != "" {
		config.TFSURL = tfsURL
	}
	if sshKeyData := os.Getenv("SSH_KEY_DATA"); sshKeyData != "" {
		config.SSHKeyData = sshKeyData
	}
	if sshPassphrase := os.Getenv("SSH_PASSPHRASE"); sshPassphrase != "" {
		config.SSHPassphrase = sshPassphrase
	}
	if fallbackChatId := os.Getenv("FALLBACK_CHAT_ID"); fallbackChatId != "" {
		if chatId, err := strconv.ParseInt(fallbackChatId, 10, 64); err == nil {
			config.FallbackChatId = chatId
		}
	}

	overrideJenkinsPath := os.Getenv("JENKINS_JAR_PATH")
	if overrideJenkinsPath != "" {
		config.JenkinsJarPath = overrideJenkinsPath
	}

	// Load SSH servers from environment variables
	if sshServersEnv := os.Getenv("SSH_SERVERS"); sshServersEnv != "" {
		serverPairs := strings.Split(sshServersEnv, ",")
		for _, pair := range serverPairs {
			parts := strings.Split(pair, "=")
			if len(parts) != 2 {
				continue
			}
			alias := strings.TrimSpace(parts[0])
			address := strings.TrimSpace(parts[1])
			config.SSHServers[alias] = address
		}
	}

	// Load group topics from environment variables
	// Format: GROUP_TOPICS=topic1:chatId1,topic2:chatId2
	if topicsEnv := os.Getenv("GROUP_TOPICS"); topicsEnv != "" {
		topicPairs := strings.Split(topicsEnv, ",")
		for _, topic := range topicPairs {

			parts := strings.Split(topic, ":")
			if len(parts) != 2 {
				continue // Skip invalid format
			}
			topicName := strings.TrimSpace(parts[0])
			chatIDStr := strings.TrimSpace(parts[1])

			topicId, _ := strconv.Atoi(topicName)
			chatId, _ := strconv.Atoi(chatIDStr)

			config.GroupTopics[topicId] = chatId
		}
	}

	// Load pull request approval topics from environment variables
	// Format: PR_APPROVAL_TOPICS=topic1:chatId1,topic2:chatId2
	if prTopicsEnv := os.Getenv("PR_APPROVAL_TOPICS"); prTopicsEnv != "" {
		topicPairs := strings.Split(prTopicsEnv, ",")
		for _, topic := range topicPairs {
			parts := strings.Split(topic, ":")
			if len(parts) != 2 {
				continue // Skip invalid format
			}
			topicName := strings.TrimSpace(parts[0])
			chatIDStr := strings.TrimSpace(parts[1])

			topicId, _ := strconv.Atoi(topicName)
			chatId, _ := strconv.Atoi(chatIDStr)

			config.PullRequestApprovalTopics[topicId] = chatId
		}
	}

	// Load pull request queue notification topics from environment variables
	// Format: PR_QUEUE_TOPICS=topic1:chatId1,topic2:chatId2
	if prQueueTopicsEnv := os.Getenv("PR_QUEUE_TOPICS"); prQueueTopicsEnv != "" {
		topicPairs := strings.Split(prQueueTopicsEnv, ",")
		for _, topic := range topicPairs {
			parts := strings.Split(topic, ":")
			if len(parts) != 2 {
				continue // Skip invalid format
			}
			topicName := strings.TrimSpace(parts[0])
			chatIDStr := strings.TrimSpace(parts[1])

			topicId, _ := strconv.Atoi(topicName)
			chatId, _ := strconv.Atoi(chatIDStr)

			config.PullRequestQueueTopics[topicId] = chatId
		}
	}
	// Load mentioned users from environment variables
	// Format: MENTIONED_USERS=@user1,@user2,@user3
	if mentionedUsersEnv := os.Getenv("MENTIONED_USERS"); mentionedUsersEnv != "" {
		config.MentionedUsers = strings.Split(mentionedUsersEnv, ",")
	}
	// Load logs notification topics from environment variables
	// Format: LOGS_TOPICS=topic1:chatId1,topic2:chatId2
	if logsTopicsEnv := os.Getenv("LOGS_TOPICS"); logsTopicsEnv != "" {
		topicPairs := strings.Split(logsTopicsEnv, ",")
		for _, topic := range topicPairs {
			parts := strings.Split(topic, ":")
			if len(parts) != 2 {
				continue // Skip invalid format
			}
			topicName := strings.TrimSpace(parts[0])
			chatIDStr := strings.TrimSpace(parts[1])

			topicId, _ := strconv.Atoi(topicName)
			chatId, _ := strconv.Atoi(chatIDStr)

			config.LogsTopics[topicId] = chatId
		}
	}

	// Load codex command topics from environment variables
	// Format: CODEX_TOPICS=topic1:chatId1,topic2:chatId2
	if codexTopicsEnv := os.Getenv("CODEX_TOPICS"); codexTopicsEnv != "" {
		topicPairs := strings.Split(codexTopicsEnv, ",")
		for _, topic := range topicPairs {
			parts := strings.Split(topic, ":")
			if len(parts) != 2 {
				continue // Skip invalid format
			}
			topicName := strings.TrimSpace(parts[0])
			chatIDStr := strings.TrimSpace(parts[1])

			topicId, _ := strconv.Atoi(topicName)
			chatId, _ := strconv.Atoi(chatIDStr)

			config.CodexTopics[topicId] = chatId
		}
	}

	// Override DB Path from environment
	if dbPath := os.Getenv("DB_PATH"); dbPath != "" {
		config.DBPath = dbPath
	}

	// Load OpenAI API Key from environment variables
	if openAIAPIKey := os.Getenv("OPENAI_API_KEY"); openAIAPIKey != "" {
		config.OpenAIAPIKey = openAIAPIKey
	}

	// Load SSH Tunnel configuration from environment variables
	if sshTunnelHost := os.Getenv("SSH_TUNNEL_HOST"); sshTunnelHost != "" {
		config.SSHTunnelHost = sshTunnelHost
	}
	if sshTunnelUser := os.Getenv("SSH_TUNNEL_USER"); sshTunnelUser != "" {
		config.SSHTunnelUser = sshTunnelUser
	}
	if sshTunnelPort := os.Getenv("SSH_TUNNEL_PORT"); sshTunnelPort != "" {
		if port, err := strconv.Atoi(sshTunnelPort); err == nil && port > 0 && port <= 65535 {
			config.SSHTunnelPort = port
		}
	}
	if sshTunnelKeyContent := os.Getenv("SSH_TUNNEL_KEY_CONTENT"); sshTunnelKeyContent != "" {
		config.SSHTunnelKeyContent = sshTunnelKeyContent
	}
	if sshTunnelPassword := os.Getenv("SSH_TUNNEL_PASSWORD"); sshTunnelPassword != "" {
		config.SSHTunnelPassword = sshTunnelPassword
	}

	// Set global config
	configMutex.Lock()
	globalConfig = config
	configMutex.Unlock()

	return config
}

// Initialize sets the telegram token and marks the config as initialized
func (c *Config) Initialize(telegramToken string) {
	configMutex.Lock()
	defer configMutex.Unlock()
	c.TelegramToken = telegramToken
	c.Initialized = true
}

// IsInitialized returns whether the config has been initialized
func (c *Config) IsInitialized() bool {
	configMutex.RLock()
	defer configMutex.RUnlock()
	return c.Initialized
}

// GetGlobalConfig returns the global config instance
func GetGlobalConfig() *Config {
	configMutex.RLock()
	defer configMutex.RUnlock()
	return globalConfig
}
