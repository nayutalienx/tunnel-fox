package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tunnel-fox/tunnel-fox/config"
	"github.com/tunnel-fox/tunnel-fox/pkg/jenkins"
	"github.com/tunnel-fox/tunnel-fox/pkg/proxy"
	"github.com/tunnel-fox/tunnel-fox/pkg/proxy3"
	"github.com/tunnel-fox/tunnel-fox/pkg/tunnel"
	"github.com/tunnel-fox/tunnel-fox/pkg/v2ray"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3" // SQLite driver
	"golang.org/x/crypto/ssh"
)

// Custom extension for tgbotapi.MessageConfig to support thread IDs
type MessageConfigWithThread struct {
	tgbotapi.MessageConfig
	ThreadID int64
}

// Bot represents the Telegram bot
type Bot struct {
	api          *tgbotapi.BotAPI
	jenkins      *jenkins.JenkinsClient
	config       *config.Config
	allowedUsers map[string]bool
	// Database manager for storing pull requests
	db *DBManager
	// TFS client for TFS API operations
	tfs         *TFSClient
	sshTunnel   *tunnel.SSHTunnel
	tunnelMutex sync.Mutex
	// V2Ray server management
	v2rayServer *v2ray.V2RayServer
	// HTTP Proxy server management
	proxyServer *proxy.ProxyServer
	// 3proxy server management
	proxy3Server *proxy3.Proxy3Server
}

// NewBot creates a new Telegram bot
func NewBot(cfg *config.Config, jenkinsClient *jenkins.JenkinsClient) (*Bot, error) {
	botAPI, err := tgbotapi.NewBotAPI(cfg.TelegramToken)
	if err != nil {
		return nil, fmt.Errorf("failed to create Telegram bot API: %w", err)
	}

	// Отключаем логирование библиотеки Telegram Bot API
	botAPI.Debug = false

	// Create a map for efficient username lookup
	allowedUsers := make(map[string]bool)
	for _, username := range cfg.AllowedUsers {
		allowedUsers[username] = true
	}

	// Initialize database manager
	dbManager, err := NewDBManager(cfg.DBPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create database manager: %w", err)
	}

	// Initialize TFS client
	tfsClient := NewTFSClient(cfg.TFSUsername, cfg.TFSPassword, cfg.TFSURL)

	// Initialize V2Ray server
	v2rayServer := v2ray.NewV2RayServer()

	// Initialize HTTP Proxy server
	proxyServer := proxy.NewProxyServer()

	// Initialize 3proxy server
	proxy3Server := proxy3.NewProxy3Server()

	bot := &Bot{
		api:          botAPI,
		jenkins:      jenkinsClient,
		config:       cfg,
		allowedUsers: allowedUsers,
		db:           dbManager,
		tfs:          tfsClient,
		v2rayServer:  v2rayServer,
		proxyServer:  proxyServer,
		proxy3Server: proxy3Server,
	}

	return bot, nil
}

// Start starts the Telegram bot
func (b *Bot) Start() error {
	log.Printf("Authorized on account %s", b.api.Self.UserName)

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := b.api.GetUpdatesChan(u)

	for update := range updates {

		// Handle callback queries (inline button presses)
		if update.CallbackQuery != nil {
			b.handleCallbackQuery(update.CallbackQuery)
			continue
		}

		if update.Message == nil {
			continue
		}

		msg := update.Message
		chatID := msg.Chat.ID

		// Check if message is from a group chat in LogsTopics
		isLoggingGroupChat := false
		for _, loggingChatID := range b.config.LogsTopics {
			if chatID == int64(loggingChatID) {
				isLoggingGroupChat = true
				break
			}
		}
		// Check if this is a dockerlogs command in a logging group chat
		if isLoggingGroupChat && strings.HasPrefix(msg.Text, "/dockerlogs") {
			args := update.Message.CommandArguments()
			for topic, loggingChatID := range b.config.LogsTopics {
				if args == "" {
					b.sendGroupTopicText(loggingChatID, topic, "Пожалуйста, укажите имя контейнера: /dockerlogs <container_name>")
					continue
				}
				b.getDockerLogsForTopic(int64(loggingChatID), int64(topic), args)
			}
			continue
		}
		// Check if this is a codex command in a codex group chat
		isCodexGroupChat := false
		for _, codexChatID := range b.config.CodexTopics {
			if chatID == int64(codexChatID) {
				isCodexGroupChat = true
				break
			}
		}

		if isCodexGroupChat && strings.HasPrefix(msg.Text, "/codex") {
			args := update.Message.CommandArguments()
			for topic, codexChatID := range b.config.CodexTopics {
				if args == "" {
					b.sendGroupTopicText(codexChatID, topic, "Пожалуйста, укажите параметры: /codex [project_name] [base_branch] текстовый_промпт\nПример: /codex paygine-integration develop обнови либу common")
					continue
				}
				b.handleCodexCommandForTopic(int64(codexChatID), int64(topic), args)
			}
			continue
		}

		// Check if message is from a group chat in PullRequestQueueTopics
		isMonitoredGroupChat := false
		for _, monitoredChatID := range b.config.PullRequestQueueTopics {
			if chatID == int64(monitoredChatID) {
				isMonitoredGroupChat = true
				break
			}
		}

		// Check if this is a pull request mention in a group chat
		if isMonitoredGroupChat {
			// Extract potential pull request URLs from message text
			prURLs := extractPRURLs(msg.Text)
			for _, prURL := range prURLs {
				go b.aiReviewPullRequest(chatID, msg.MessageID, prURL)
			}
			continue
		}

		// Check if user is allowed
		if !b.isUserAllowed(update.Message.From.UserName) {
			log.Printf("Unauthorized access attempt by @%s", update.Message.From.UserName)
			b.sendMessage(
				update.Message.Chat.ID,
				"Извините, у вас нет доступа к этому боту. Обратитесь к администратору для получения доступа.",
			)
			continue
		}

		go b.handleUpdate(update)
	}

	return nil
}

// Helper function to extract PR URLs from text
func extractPRURLs(text string) []string {
	// Pattern to match TFS pull request URLs - using generic pattern
	prPattern := regexp.MustCompile(`https://[^/]+/DefaultCollection/[^/]+/_git/[^/]+/pullrequest/\d+`)
	return prPattern.FindAllString(text, -1)
}

// handleUpdate processes a single Telegram update
func (b *Bot) handleUpdate(update tgbotapi.Update) {
	msg := update.Message
	chatID := msg.Chat.ID

	// If wizard active and expecting free text param BEFORE command check (allow /cancel_build to interrupt later)
	if st, ok := userBuildWizard[chatID]; ok && !msg.IsCommand() {
		if st.Stage == "params" && st.Cursor < len(st.Definitions) {
			pd := st.Definitions[st.Cursor]
			if len(pd.Choices) == 0 { // free text param
				val := strings.TrimSpace(msg.Text)
				if val != "" {
					st.Params[pd.Name] = val
				} else if pd.DefaultValue != "" {
					st.Params[pd.Name] = pd.DefaultValue
				}
				st.Cursor++
				if st.Cursor >= len(st.Definitions) {
					st.Stage = "confirm"
					b.sendBuildWizardConfirm(chatID)
				} else {
					b.askNextParam(chatID)
				}
				return
			}
		}
		// Custom parameter input flow when Jenkins params are unavailable
		if st.Stage == "custom_input" {
			val := strings.TrimSpace(msg.Text)
			if st.PendingKey != "" && val != "" {
				st.Params[st.PendingKey] = val
			}
			st.PendingKey = ""
			st.Stage = "custom"
			userBuildWizard[chatID] = st
			b.sendCustomParamsMenu(chatID)
			return
		}
		if st.Stage == "custom" {
			line := strings.TrimSpace(msg.Text)
			if idx := strings.Index(line, "="); idx > 0 {
				key := strings.TrimSpace(line[:idx])
				val := strings.TrimSpace(line[idx+1:])
				if key != "" {
					st.Params[key] = val
					userBuildWizard[chatID] = st
					b.sendMessage(chatID, fmt.Sprintf("Добавлен параметр: %s=%s", key, val))
					b.sendCustomParamsMenu(chatID)
					return
				}
			}
			// If message isn't key=value, ignore here to avoid interfering with other flows
			return
		}
	}

	// Handle commands
	if msg.IsCommand() {
		b.handleCommand(msg, update)
		return
	}

	// Default response for non-command messages
	b.sendMessageWithHistoryKeyboard(chatID, "Используйте /help для просмотра списка команд.")
}

// handleCommand processes a Telegram command
func (b *Bot) handleCommand(msg *tgbotapi.Message, update tgbotapi.Update) {
	chatID := msg.Chat.ID
	command := msg.Command()
	args := msg.CommandArguments()

	// Собираем полную команду для сохранения в историю
	fullCommand := "/" + command
	if args != "" {
		fullCommand += " " + args
	}

	switch command {
	case "build_command", "bc":
		if _, exists := userBuildWizard[chatID]; exists {
			b.sendMessage(chatID, "Уже запущен мастер сборки. Используйте /cancel_build для отмены.")
			return
		}
		b.startBuildWizard(chatID, args)
		return
	case "cancel_build", "cb":
		if _, exists := userBuildWizard[chatID]; exists {
			delete(userBuildWizard, chatID)
			b.sendMessage(chatID, "Мастер сборки отменен.")
		} else {
			b.sendMessage(chatID, "Нет активного мастера сборки.")
		}
		return
	case "start", "help":
		b.sendHelpMessage(chatID)
	case "jobs", "list":
		// If there are arguments, treat them as a folder path
		if args != "" {
			b.listJobsInFolder(chatID, args)
		} else {
			// Default to root folder
			b.listJobsInFolder(chatID, "")
		}

	case "alljobs":
		b.listAllJobs(chatID)

	case "run":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите имя джобы: /run <job_name>")
			return
		}
		b.startJobWithParams(chatID, args)

	case "console":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите имя джобы: /console <job_name> [build_number]")
			return
		}
		b.getJobConsole(chatID, args)

	case "dockerlogs":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите имя контейнера: /dockerlogs <container_name>")
			return
		}
		b.getDockerLogs(chatID, args)

	case "approve_pr":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите URL пулл-реквеста: /approve_pr <url>")
			return
		}
		b.approvePullRequest(chatID, args)

	case "queue_pr":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите URL пулл-реквеста: /queue_pr <url>")
			return
		}
		b.queuePullRequest(chatID, args)

	case "remove_pr":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите URL пулл-реквеста: /remove_pr <url>")
			return
		}
		b.removePullRequest(chatID, args)

	case "remove_duplicate_prs":
		b.removeDuplicatePRs(chatID)

	case "my_prs":
		b.listUserPRs(chatID)

	case "ai_review":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите URL пулл-реквеста: /ai_review <url>")
			return
		}
		b.aiReviewPullRequest(chatID, msg.MessageID, args)

	case "ai_delete":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите ID записи для удаления: /ai_delete <id>")
			return
		}
		b.deleteAIReview(chatID, args)
	case "manual_notify_prs":
		b.sendMessage(chatID, "Запуск проверки статуса пулл-реквестов вручную...")
		go b.checkPendingPRs()
		b.sendMessage(chatID, "Проверка запущена. Результаты будут отправлены соответствующим пользователям.")

	case "react":
		b.handleReactCommand(chatID, args, msg)

	case "codex":
		if args == "" {
			b.sendMessageWithHistoryKeyboard(chatID, "Пожалуйста, укажите параметры: /codex [project_name] [base_branch] текстовый_промпт\nПример: /codex paygine-integration develop обнови либу common")
			return
		}
		b.handleCodexCommand(chatID, args)

	case "print_id":
		log.Printf("chatId: %d", chatID)
	case "clear_cache":
		b.jenkins.ClearCache()
		b.sendMessage(chatID, "Кэш списка джоб очищен.")
	case "tunnel_start":
		b.startSSHTunnel(chatID, args)
	case "tunnel_yaml":
		b.startSSHTunnelWithYAML(chatID, args)
	case "tunnel_stop":
		b.stopSSHTunnel(chatID)
	case "tunnel_status":
		b.getSSHTunnelStatus(chatID)
	case "tunnel_logs":
		b.getSSHTunnelLogs(chatID)
	case "tunnel_clear_logs":
		b.clearSSHTunnelLogsCommand(chatID)
	case "v2ray_start":
		b.startV2RayServer(chatID)
	case "v2ray_stop":
		b.stopV2RayServer(chatID)
	case "v2ray_status":
		b.getV2RayStatus(chatID)
	case "v2ray_url":
		b.getV2RayConnectionURL(chatID)
	case "v2ray_config":
		b.getV2RayConfig(chatID)
	case "v2ray_logs":
		b.getV2RayLogs(chatID)
	case "v2ray_config_file":
		b.getV2RayConfigFile(chatID)
	case "proxy_start":
		b.startProxyServer(chatID, args)
	case "proxy_stop":
		b.stopProxyServer(chatID)
	case "proxy_status":
		b.getProxyStatus(chatID)
	case "proxy_url":
		b.getProxyURL(chatID)
	case "proxy_test":
		b.testProxyServer(chatID)
	case "3proxy_start":
		b.start3ProxyServer(chatID)
	case "3proxy_stop":
		b.stop3ProxyServer(chatID)
	case "3proxy_status":
		b.get3ProxyStatus(chatID)
	case "3proxy_logs":
		b.get3ProxyLogs(chatID)
	case "3proxy_config":
		b.get3ProxyConfig(chatID)
	case "3proxy_clear_logs":
		b.clear3ProxyLogs(chatID)
	default:
		b.sendMessageWithHistoryKeyboard(chatID, "Неизвестная команда. Используйте /help для списка доступных команд.")
	}
}

// handleCallbackQuery processes callback queries from inline buttons
func (b *Bot) handleCallbackQuery(callback *tgbotapi.CallbackQuery) {
	// Check if user is allowed to use the bot
	if !b.isUserAllowed(callback.From.UserName) {
		log.Printf("Unauthorized callback query attempt by @%s", callback.From.UserName)
		// Answer the callback query with an error message
		answerCallback := tgbotapi.NewCallbackWithAlert(callback.ID, "У вас нет доступа к этому боту. Обратитесь к администратору.")
		if _, err := b.api.Request(answerCallback); err != nil {
			log.Printf("Error answering unauthorized callback query: %v", err)
		}
		return
	}

	// Answer the callback query to remove the loading state
	answerCallback := tgbotapi.NewCallback(callback.ID, "")
	if _, err := b.api.Request(answerCallback); err != nil {
		log.Printf("Error answering callback query: %v", err)
	}

	// Parse callback data to determine action
	data := callback.Data
	if strings.HasPrefix(data, "help_") {
		// Handle help menu callbacks
		b.handleHelpCallback(callback)
	} else if strings.HasPrefix(data, "refresh_console:") {
		// Extract job path and build number from callback data
		parts := strings.Split(data, ":")
		if len(parts) >= 2 {
			jobPath := parts[1]
			buildNumber := ""
			if len(parts) >= 3 {
				buildNumber = parts[2]
			}

			// Refresh the console output
			b.refreshConsoleOutput(callback.Message.Chat.ID, callback.Message.MessageID, jobPath, buildNumber)
		}
	} else if strings.HasPrefix(data, "exec_cmd:") {
		// Выполнение команды из истории
		parts := strings.SplitN(data, ":", 2)
		if len(parts) >= 2 {
			fullCommand := parts[1]

			// Имитируем сообщение от пользователя с этой командой
			msg := tgbotapi.Message{
				From: callback.From,
				Chat: &tgbotapi.Chat{
					ID: callback.Message.Chat.ID,
				},
				Text: fullCommand,
			}

			// Разбираем команду на имя и аргументы
			cmdParts := strings.SplitN(fullCommand, " ", 2)

			// Устанавливаем поля для имитации команды
			msg.Entities = []tgbotapi.MessageEntity{
				{
					Type:   "bot_command",
					Offset: 0,
					Length: len(cmdParts[0]),
				},
			}

			// Создаём фейковый update
			update := tgbotapi.Update{
				Message: &msg,
			}

			// Вызываем обработчик команд напрямую
			go b.handleCommand(&msg, update)
		}
	} else if strings.HasPrefix(data, "bw:") { // build wizard callbacks
		b.handleBuildWizardCallback(callback)
	}
}

// Re-add refreshConsoleOutput function (was removed during edit)
func (b *Bot) refreshConsoleOutput(chatID int64, messageID int, jobPath, buildNumber string) {
	consoleOutput, err := b.jenkins.GetConsoleOutput(jobPath, buildNumber)
	if err != nil {
		log.Printf("Error getting console output for job %s: %v", jobPath, err)
		editMsg := tgbotapi.NewEditMessageText(chatID, messageID, fmt.Sprintf("❌ Ошибка при обновлении консольного вывода: %v", err))
		editMsg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(editMsg)
		return
	}
	if len(strings.TrimSpace(consoleOutput)) == 0 {
		editMsg := tgbotapi.NewEditMessageText(chatID, messageID, "Консольный вывод пуст.")
		editMsg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(editMsg)
		return
	}
	defaultKeywords := []string{"Commit message", "Finished:", "docker"}
	filteredOutput := b.filterConsoleOutput(consoleOutput, defaultKeywords)
	if len(strings.TrimSpace(filteredOutput)) == 0 {
		editMsg := tgbotapi.NewEditMessageText(chatID, messageID, fmt.Sprintf("После фильтрации по словам (%s) ничего не найдено.", strings.Join(defaultKeywords, ", ")))
		editMsg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(editMsg)
		return
	}
	maxChunkSize := 3800
	if len(filteredOutput) <= maxChunkSize {
		updatedText := fmt.Sprintf("🔄 Обновлено %s\n\n```\n%s\n```", time.Now().Format("15:04:05"), filteredOutput)
		editMsg := tgbotapi.NewEditMessageText(chatID, messageID, updatedText)
		editMsg.ParseMode = tgbotapi.ModeMarkdown
		refreshButton := tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", fmt.Sprintf("refresh_console:%s:%s", jobPath, buildNumber))
		keyboard := tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(refreshButton))
		editMsg.ReplyMarkup = &keyboard
		b.api.Send(editMsg)
	} else {
		editMsg := tgbotapi.NewEditMessageText(chatID, messageID, fmt.Sprintf("🔄 Консольный вывод обновлен %s, но слишком большой для отображения. Повторите команду.", time.Now().Format("15:04:05")))
		editMsg.ParseMode = tgbotapi.ModeMarkdown
		b.api.Send(editMsg)
	}
}

// --- Build Wizard Types ---
type buildWizardState struct {
	Stage       string // job|params|confirm|custom|custom_input
	JobPath     string
	Params      map[string]string
	Definitions []jenkins.ParameterDefinition
	Cursor      int // index into Definitions for param entry
	PendingKey  string
}

// In-memory user wizard states (ephemeral per chat)
var userBuildWizard = make(map[int64]*buildWizardState)

// --- Build Wizard Implementation ---
func (b *Bot) startBuildWizard(chatID int64, initial string) {
	// If user provided part of job path, pre-filter list later
	jobs, err := b.jenkins.GetAllJobsInFolders([]string{"folder1", "folder2", "folder3"})
	if err != nil {
		b.sendMessage(chatID, fmt.Sprintf("Ошибка получения списка джоб: %v", err))
		return
	}
	// Filter only buildable non-folder jobs
	var names []string
	for _, j := range jobs {
		if j.IsFolder {
			continue
		}
		if initial != "" && !strings.Contains(strings.ToLower(j.Path), strings.ToLower(initial)) {
			continue
		}
		names = append(names, j.Path)
	}
	if len(names) == 0 {
		b.sendMessage(chatID, "Джобы не найдены по указанному фильтру.")
		return
	}
	sort.Strings(names)
	// Limit to first 100 to avoid huge keyboards
	if len(names) > 100 {
		names = names[:100]
	}

	// Build inline keyboard with job paths (paginate if needed)
	rows := [][]tgbotapi.InlineKeyboardButton{}
	for _, name := range names {
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(name, "bw:job:"+name),
		))
		if len(rows) == 50 { // Telegram limit safeguard per message
			break
		}
	}
	kb := tgbotapi.NewInlineKeyboardMarkup(rows...)
	msg := tgbotapi.NewMessage(chatID, "Выберите джобу для сборки (ищем только в folder1, folder2, folder3; можно указать фильтр: /build_command <filter>):")
	msg.ReplyMarkup = kb
	b.api.Send(msg)
}

func (b *Bot) handleBuildWizardCallback(cb *tgbotapi.CallbackQuery) {
	parts := strings.Split(cb.Data, ":")
	if len(parts) < 2 {
		return
	}
	action := parts[1]
	chatID := cb.Message.Chat.ID

	state := userBuildWizard[chatID]

	switch action {
	case "job":
		if len(parts) < 3 {
			return
		}
		jobPath := strings.Join(parts[2:], ":") // in case job path contains ':' (unlikely)
		state = &buildWizardState{Stage: "params", JobPath: jobPath, Params: map[string]string{}}
		userBuildWizard[chatID] = state
		state.Definitions = make([]jenkins.ParameterDefinition, 0)
		state.Stage = "custom"
		userBuildWizard[chatID] = state
		b.sendCustomParamsMenu(chatID)
		return
	case "skip":
		if state == nil {
			return
		}
		state.Cursor++
		if state.Cursor >= len(state.Definitions) {
			state.Stage = "confirm"
			b.sendBuildWizardConfirm(chatID)
			return
		}
		b.askNextParam(chatID)
	case "choice":
		if state == nil || len(parts) < 4 {
			return
		}
		choiceVal := parts[3]
		if state.Cursor < len(state.Definitions) {
			pd := state.Definitions[state.Cursor]
			state.Params[pd.Name] = choiceVal
			state.Cursor++
			if state.Cursor >= len(state.Definitions) {
				state.Stage = "confirm"
				b.sendBuildWizardConfirm(chatID)
				return
			}
		}
		b.askNextParam(chatID)
	case "confirm":
		if state == nil {
			return
		}
		b.sendMessage(chatID, fmt.Sprintf("Запускаю %s...", state.JobPath))
		err := b.jenkins.BuildJob(state.JobPath, state.Params)
		if err != nil {
			b.sendMessage(chatID, fmt.Sprintf("Ошибка запуска: %v", err))
		} else {
			b.sendMessage(chatID, "Джоба запущена.")
			b.sendJobSuccessNotifications(state.JobPath, state.Params)
		}
		delete(userBuildWizard, chatID)
	case "cancel":
		delete(userBuildWizard, chatID)
		b.sendMessage(chatID, "Отменено.")
	case "custom":
		if state == nil {
			return
		}
		if len(parts) < 3 {
			return
		}
		sub := parts[2]
		switch sub {
		case "menu":
			b.sendCustomParamsMenu(chatID)
		case "ask":
			if len(parts) < 4 {
				return
			}
			keyEnc := parts[3]
			key, _ := url.QueryUnescape(keyEnc)
			state.PendingKey = key
			state.Stage = "custom_input"
			userBuildWizard[chatID] = state
			b.sendMessage(chatID, fmt.Sprintf("Введите значение для параметра '%s' сообщением в чат.", key))
		case "setkv":
			if len(parts) < 5 {
				return
			}
			keyEnc := parts[3]
			valEnc := parts[4]
			key, _ := url.QueryUnescape(keyEnc)
			val, _ := url.QueryUnescape(valEnc)
			state.Params[key] = val
			userBuildWizard[chatID] = state
			b.sendCustomParamsMenu(chatID)
		}
	}
}

func (b *Bot) askNextParam(chatID int64) {
	state := userBuildWizard[chatID]
	if state == nil || state.Cursor >= len(state.Definitions) {
		return
	}
	pd := state.Definitions[state.Cursor]
	text := fmt.Sprintf("Параметр %d/%d: %s (%s)\nОписание: %s\nЗначение по умолчанию: %s",
		state.Cursor+1, len(state.Definitions), pd.Name, pd.Type, truncate(pd.Description, 200), pd.DefaultValue)

	var rows [][]tgbotapi.InlineKeyboardButton
	if len(pd.Choices) > 0 { // choices variant
		for _, c := range pd.Choices {
			rows = append(rows, tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData(c, fmt.Sprintf("bw:choice:%d:%s", state.Cursor, c)),
			))
		}
	} else { // free text param -> instruct user to send manual value
		text += "\n\nОтправьте значение текстом или нажмите Пропустить (используется default)."
		rows = append(rows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Пропустить", "bw:skip"),
		))
	}
	// Add cancel button
	rows = append(rows, tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Отмена", "bw:cancel")))
	kb := tgbotapi.NewInlineKeyboardMarkup(rows...)
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = kb
	b.api.Send(msg)
}

func (b *Bot) sendBuildWizardConfirm(chatID int64) {
	st := userBuildWizard[chatID]
	if st == nil {
		return
	}
	var sb strings.Builder
	sb.WriteString("Подтвердите запуск:\n")
	sb.WriteString(st.JobPath + "\n")
	if len(st.Params) > 0 {
		sb.WriteString("Параметры:\n")
		for k, v := range st.Params {
			sb.WriteString(fmt.Sprintf(" • %s=%s\n", k, v))
		}
	} else {
		sb.WriteString("(без параметров)\n")
	}
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Запустить", "bw:confirm"),
			tgbotapi.NewInlineKeyboardButtonData("Отмена", "bw:cancel"),
		),
	)
	msg := tgbotapi.NewMessage(chatID, sb.String())
	msg.ReplyMarkup = kb
	b.api.Send(msg)
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

// sendHelpMessage sends the help message with interactive menu
func (b *Bot) sendHelpMessage(chatID int64) {
	helpText := `Справка по боту Jenkins

Выберите категорию команд для получения подробной информации:`

	// Create inline keyboard with categories
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🏗️ Jenkins", "help_jenkins"),
			tgbotapi.NewInlineKeyboardButtonData("📋 Pull Requests", "help_pr"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🐳 Docker", "help_docker"),
			tgbotapi.NewInlineKeyboardButtonData("🤖 AI & Codex", "help_ai"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔧 Утилиты", "help_utils"),
			tgbotapi.NewInlineKeyboardButtonData("🌐 V2Ray", "help_v2ray"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🌍 HTTP Proxy", "help_proxy"),
			tgbotapi.NewInlineKeyboardButtonData("🌐 3proxy", "help_3proxy"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📝 Примеры", "help_examples"),
		),
	)

	msg := tgbotapi.NewMessage(chatID, helpText)
	msg.ReplyMarkup = keyboard
	b.api.Send(msg)
}

// handleHelpCallback handles callback queries for help menu
func (b *Bot) handleHelpCallback(callback *tgbotapi.CallbackQuery) {
	data := callback.Data
	chatID := callback.Message.Chat.ID

	var helpText string
	var backButton = tgbotapi.NewInlineKeyboardButtonData("🔙 Назад", "help_main")

	switch data {
	case "help_main":
		b.sendHelpMessage(chatID)
		return
	case "help_jenkins":
		helpText = "🏗️ **Jenkins команды:**\n\n```\n" +
			"/jobs [path] - Показать список доступных джоб в указанном пути или в корне\n" +
			"/alljobs - Показать все джобы рекурсивно (только в folder1, folder2, folder3)\n" +
			"/run <job_name> [param1=value1 param2=value2 ...] - Запустить джобу с указанными параметрами\n" +
			"/build_command [filter] - Интерактивный выбор джобы и параметров\n" +
			"/cancel_build - Отменить активный мастер сборки\n" +
			"/console <job_name> [build_number] [-full | -grep word1,word2] - Показать консольный вывод джобы\n" +
			"/clear_cache - Очистить кэш списка джоб Jenkins\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/jobs - показать джобы в корне\n" +
			"/jobs folder1 - показать джобы в папке folder1\n" +
			"/run folder1/job_name buildBranch=develop param2=value2\n" +
			"```"

	case "help_pr":
		helpText = "📋 **Pull Requests команды:**\n\n```\n" +
			"/approve_pr <url> - Одобрить пулл-реквест в TFS используя учетную запись Jenkins\n" +
			"/queue_pr <url> - Добавить пулл-реквест в очередь на автоматическое одобрение\n" +
			"/my_prs - Показать список ваших пулл-реквестов\n" +
			"/manual_notify_prs - Запустить проверку статуса пулл-реквестов вручную\n" +
			"/remove_pr <url> - Принудительно убрать пулл-реквест из очереди\n" +
			"/remove_duplicate_prs - Удалить дубликаты пулл-реквестов по pr_id\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/approve_pr https://your-tfs.example.com/DefaultCollection/YourProject/_git/repo/pullrequest/123\n" +
			"/queue_pr https://your-tfs.example.com/DefaultCollection/YourProject/_git/repo/pullrequest/123\n" +
			"```"

	case "help_docker":
		helpText = "🐳 **Docker команды:**\n\n```\n" +
			"/dockerlogs [server_alias] <container_name> - Показать логи Docker контейнера\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/dockerlogs container_name - показать логи Docker контейнера\n" +
			"/dockerlogs prod container_name - показать логи контейнера с указанного сервера\n" +
			"/dockerlogs container_name -file - скачать логи контейнера как файл\n" +
			"```\n\n**Примечания:**\n" +
			"- Команда /dockerlogs работает в групповых чатах, настроенных в LOGS_TOPICS"

	case "help_ai":
		helpText = "🤖 **AI & Codex команды:**\n\n```\n" +
			"/ai_review <url> - Провести автоматический код-ревью PR с помощью GPT\n" +
			"/codex <project_name> <base_branch> <prompt> - Запустить ИИ агента для модификации кода\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/ai_review https://your-tfs.example.com/DefaultCollection/YourProject/_git/repo/pullrequest/123\n" +
			"/codex my-project develop обнови либу common\n" +
			"/codex my-app main исправь баги в логике авторизации\n" +
			"/codex common feature/new-api добавь метод валидации JSON\n" +
			"```\n\n**Примечания:**\n" +
			"- Команда /codex работает в групповых чатах, настроенных в CODEX_TOPICS\n" +
			"- Работает с любым проектом из настроенного TFS"

	case "help_utils":
		helpText = "🔧 **Утилиты:**\n\n```\n" +
			"/command_history - Показать историю команд по категориям\n" +
			"/delete_messages - Удалить последние сообщения\n" +
			"/tunnel_start [host] [ssh_port] [user] [localport] [remoteport] [auth_type] [auth_value] - Запустить SSH туннель\n" +
			"  Параметры:\n" +
			"    host - SSH сервер (server.example.com)\n" +
			"    ssh_port - SSH порт (22, 2222)\n" +
			"    user - SSH пользователь\n" +
			"    localport - локальный порт (8080)\n" +
			"    remoteport - удаленный порт (80)\n" +
			"    auth_type - тип аутентификации (key/password)\n" +
			"    auth_value - путь к ключу или пароль\n" +
			"  Примеры:\n" +
			"    /tunnel_start server.example.com user 8080 80 key /path/to/key\n" +
			"    /tunnel_start server.example.com user 8080 80 password mypass\n" +
			"    /tunnel_start server.example.com user 8080 80\n" +
			"/tunnel_yaml [config_path] - Запустить SSH туннели из YAML конфигурации\n" +
			"  Примеры:\n" +
			"    /tunnel_yaml - Использовать config/ssh_tunnel_config.yaml\n" +
			"    /tunnel_yaml /path/to/custom_config.yaml\n" +
			"/tunnel_stop - Остановить SSH туннель\n" +
			"/tunnel_status - Показать статус SSH туннеля\n" +
			"/tunnel_logs - Показать логи SSH туннеля\n" +
			"/tunnel_clear_logs - Очистить логи SSH туннеля\n" +
			"/react <emoji> - Добавить реакцию на сообщение (ответьте на сообщение этой командой)\n" +
			"/help - Показать это сообщение\n" +
			"```"

	case "help_v2ray":
		helpText = "🌐 **V2Ray VPN команды:**\n\n```\n" +
			"/v2ray_start - Запустить V2Ray сервер с VLESS + Reality\n" +
			"/v2ray_stop - Остановить V2Ray сервер\n" +
			"/v2ray_status - Показать статус сервера\n" +
			"/v2ray_url - Получить URL для подключения клиента\n" +
			"/v2ray_config - Показать детальную конфигурацию\n" +
			"```\n\n" +
			"**Описание:**\n" +
			"• V2Ray сервер работает на порту 443 с протоколом VLESS\n" +
			"• Использует технологию Reality для маскировки трафика\n" +
			"• Поддерживает клиенты: v2rayNG, Clash, Shadowrocket\n" +
			"• Требует установленный xray-core на сервере"

	case "help_proxy":
		helpText = "🌍 **HTTP Proxy команды:**\n\n```\n" +
			"/proxy_start <username> <password> [port] - Запустить HTTP прокси сервер\n" +
			"/proxy_stop - Остановить HTTP прокси сервер\n" +
			"/proxy_status - Показать статус прокси сервера\n" +
			"/proxy_url - Получить настройки подключения к прокси\n" +
			"/proxy_test - Протестировать работу прокси сервера\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/proxy_start myuser mypass - запустить на порту 1080\n" +
			"/proxy_start admin secret123 8080 - запустить на порту 8080\n" +
			"```\n\n" +
			"**Описание:**\n" +
			"• HTTP прокси сервер с базовой аутентификацией\n" +
			"• Поддержка HTTP и HTTPS трафика (через CONNECT)\n" +
			"• Работает с любыми приложениями и браузерами\n" +
			"• По умолчанию запускается на порту 1080"

	case "help_3proxy":
		helpText = "🌐 **3proxy команды:**\n\n```\n" +
			"/3proxy_start - Запустить 3proxy сервер\n" +
			"/3proxy_stop - Остановить 3proxy сервер\n" +
			"/3proxy_status - Показать статус 3proxy сервера\n" +
			"/3proxy_logs - Показать логи 3proxy сервера\n" +
			"/3proxy_config - Показать конфигурацию 3proxy\n" +
			"/3proxy_clear_logs - Очистить логи 3proxy\n" +
			"```\n\n**Примеры:**\n```\n" +
			"/3proxy_start - запустить сервер с конфигурацией по умолчанию\n" +
			"/3proxy_status - проверить статус и получить информацию о подключении\n" +
			"/3proxy_logs - посмотреть логи работы сервера\n" +
			"```\n\n" +
			"**Описание:**\n" +
			"• Универсальный прокси сервер 3proxy\n" +
			"• Поддержка HTTP/HTTPS прокси\n" +
			"• Настроенная аутентификация: proxyuser:ProxyPass\n" +
			"• Порт по умолчанию: 3128\n" +
			"• Автоматическое создание конфигурации при первом запуске"

	case "help_examples":
		helpText = "📝 **Примеры сценариев:**\n\n**Сборка библиотеки:**\n```\n" +
			"/run folder1/common-service\n" +
			"/console folder1/common-service\n" +
			"```\n\n**Сборка приложения:**\n```\n" +
			"/run folder2/service buildBranch=develop \"Image Tag: Dev=true\"\n" +
			"/console folder2/service\n" +
			"/run folder3/service deployStand=test-stand\n" +
			"```\n\n**Ревью кода:**\n```\n" +
			"/ai_review https://your-tfs-server.com/DefaultCollection/PROJECT/_git/repo/pullrequest/12345\n" +
			"```\n\n**Автоматическая модификация кода:**\n```\n" +
			"/codex repository main исправь баги в логике авторизации\n" +
			"/codex another-repo develop оптимизируй производительность\n" +
			"```\n\n**V2Ray VPN:**\n```\n" +
			"/v2ray_start\n" +
			"/v2ray_url\n" +
			"# Скопировать URL в клиент\n" +
			"```"

	default:
		return
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(backButton),
	)

	editMsg := tgbotapi.NewEditMessageText(chatID, callback.Message.MessageID, helpText)
	editMsg.ParseMode = tgbotapi.ModeMarkdown
	editMsg.ReplyMarkup = &keyboard
	b.api.Send(editMsg)
}

// listJobsInFolder lists jobs in a specific folder with navigation
func (b *Bot) listJobsInFolder(chatID int64, folderPath string) {
	// Use plain text for path display to avoid Markdown parsing errors
	b.sendMessage(chatID, fmt.Sprintf("Получение списка джоб в папке: %s...", folderPath))

	jobs, err := b.jenkins.GetJobsInFolder(folderPath)
	if err != nil {
		log.Printf("Error getting jobs in folder %s: %v", folderPath, err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при получении списка джоб: %v", err))
		return
	}

	if len(jobs) == 0 {
		b.sendMessage(chatID, "Список джоб пуст.")
		return
	}

	var jobList strings.Builder
	currentPath := folderPath
	if currentPath == "" {
		currentPath = "корневой директории"
	}

	jobList.WriteString(fmt.Sprintf("Джобы в %s:\n\n", currentPath))

	// Add hint about navigation commands
	if folderPath != "" {
		jobList.WriteString("Используйте /up для перехода в родительскую директорию\n\n")
	}

	for i, job := range jobs {
		if job.IsFolder {
			jobList.WriteString(fmt.Sprintf("%d. 📁 %s \n", i+1, job.Path))
		} else {
			jobList.WriteString(fmt.Sprintf("%d. 🔧 %s \n", i+1, job.Path))
		}
	}

	b.sendMessage(chatID, jobList.String())
}

// listAllJobs lists all jobs recursively in all folders
func (b *Bot) listAllJobs(chatID int64) {
	b.sendMessage(chatID, "Получение списка джоб в папках: folder1, folder2, folder3...")

	jobs, err := b.jenkins.GetAllJobsInFolders([]string{"folder1", "folder2", "folder3"})
	if err != nil {
		log.Printf("Error getting all jobs: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при получении списка джоб: %v", err))
		return
	}

	if len(jobs) == 0 {
		b.sendMessage(chatID, "Список джоб пуст.")
		return
	}

	var jobList strings.Builder
	jobList.WriteString("Все доступные джобы (только в folder1, folder2, folder3):\n\n")

	// Group jobs by folder for easier reading
	jobsByFolder := make(map[string][]jenkins.JobInfo)
	for _, job := range jobs {
		folderPath := getParentPath(job.Path)
		jobsByFolder[folderPath] = append(jobsByFolder[folderPath], job)
	}

	// Display jobs sorted by folder
	for folder, folderJobs := range jobsByFolder {
		displayFolder := folder
		if displayFolder == "" {
			displayFolder = "Корневая директория"
		}

		jobList.WriteString(fmt.Sprintf("📁 %s:\n", displayFolder))
		for _, job := range folderJobs {
			if job.IsFolder {
				continue // Skip folders, we're organizing by them
			}
			jobList.WriteString(fmt.Sprintf("    🔧 %s\n", job.Name))
		}
		jobList.WriteString("\n")

		// Check if we need to split message due to Telegram's limit
		if jobList.Len() > 3500 {
			// Use plain text for this message
			b.sendMessage(chatID, jobList.String())
			jobList.Reset()
		}
	}

	// Send any remaining content
	if jobList.Len() > 0 {
		b.sendMessage(chatID, jobList.String())
	}
}

// extractServiceAndBranch extracts service name and branch from job path and parameters
func extractServiceAndBranch(jobPath string, params map[string]string) (string, string) {
	// Extract service name from job path
	// Format: "folder2/service-name" -> "service-name"
	var serviceName string
	if strings.Contains(jobPath, "/") {
		parts := strings.Split(jobPath, "/")
		if len(parts) >= 2 {
			serviceName = parts[1]
		}
	}

	// Extract branch from parameters
	// Look for common branch parameter names
	branch := ""
	for key, value := range params {
		lowerKey := strings.ToLower(key)
		if lowerKey == "buildbranch" || lowerKey == "branch" || lowerKey == "gitbranch" {
			branch = value
			break
		}
	}

	return serviceName, branch
}

// startJobWithParams runs a Jenkins job with parameters
func (b *Bot) startJobWithParams(chatID int64, jobName string) {
	// Process command arguments for parameters: /run jobName param1=value1 param2=value2
	// Parse quoted parameters allowing spaces in parameter values
	var args []string
	var currentArg strings.Builder
	inQuotes := false

	// Custom parsing to handle quoted parameters
	for i := 0; i < len(jobName); i++ {
		switch jobName[i] {
		case '\'', '"': // Support both single and double quotes
			if inQuotes {
				inQuotes = false
				if currentArg.Len() > 0 {
					args = append(args, currentArg.String())
					currentArg.Reset()
				}
			} else {
				inQuotes = true
				// If we have content before the quote, treat it as separate arg
				if currentArg.Len() > 0 {
					args = append(args, currentArg.String())
					currentArg.Reset()
				}
			}
		case ' ':
			if inQuotes {
				currentArg.WriteByte(jobName[i])
			} else if currentArg.Len() > 0 {
				args = append(args, currentArg.String())
				currentArg.Reset()
			}
		default:
			currentArg.WriteByte(jobName[i])
		}
	}

	// Add the last argument if there is one
	if currentArg.Len() > 0 {
		args = append(args, currentArg.String())
	}

	// The first argument is always the job path
	jobPath := args[0]
	params := make(map[string]string)

	if len(args) > 1 {
		// Extract parameters from arguments
		for _, param := range args[1:] {
			if strings.Contains(param, "=") {
				parts := strings.SplitN(param, "=", 2)
				if len(parts) == 2 {
					paramName := strings.TrimSpace(parts[0])
					paramValue := strings.TrimSpace(parts[1])
					params[paramName] = paramValue
				}
			}
		}
	}

	// Build a summary of the parameters
	var summary strings.Builder
	summary.WriteString(fmt.Sprintf("Запуск джобы %s", jobPath))

	if len(params) > 0 {
		summary.WriteString(" со следующими параметрами:\n\n")
		for paramName, paramValue := range params {
			summary.WriteString(fmt.Sprintf("• %s: %s\n", paramName, paramValue))
		}
	} else {
		summary.WriteString(" без параметров.\n")
	}

	// Send with plain text to avoid Markdown parsing issues
	b.sendMessage(chatID, summary.String())

	// Run the job
	err := b.jenkins.BuildJob(jobPath, params)
	if err != nil {
		log.Printf("Error building job %s: %v", jobPath, err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при запуске джобы: %v", err))
	} else {
		successMsg := fmt.Sprintf("Джоба %s запущена успешно!", jobPath)
		b.sendMessage(chatID, successMsg)

		// Send notifications to configured group topics
		b.sendJobSuccessNotifications(jobPath, params)
	}
}

// getJobConsole fetches and displays console output for a specified job
func (b *Bot) getJobConsole(chatID int64, args string) {
	// Parse job name, optional build number, and flags
	argParts := strings.Fields(args)
	jobPath := argParts[0]
	buildNumber := ""

	// Default filters (if no flags are provided)
	defaultKeywords := []string{"Commit message", "Finished:", "docker"}
	filterMode := "default" // Possible values: "default", "full", "custom"
	var grepKeywords []string

	// Parse arguments after the job name
	for i := 1; i < len(argParts); i++ {
		arg := argParts[i]
		// Check if this is a flag or build number
		if strings.HasPrefix(arg, "-") {
			switch arg {
			case "-full":
				filterMode = "full"
			case "-grep":
				// The next argument should be comma-separated keywords
				if i+1 < len(argParts) {
					filterMode = "custom"
					grepKeywords = strings.Split(argParts[i+1], ",")
					i++ // Skip the next argument since we've processed it
				}
			}
		} else if buildNumber == "" {
			// If not a flag and build number is not set, treat as build number
			buildNumber = arg
		}
	}

	// Report what we're doing
	var filterDescription string
	switch filterMode {
	case "full":
		filterDescription = "без фильтрации"
	case "custom":
		filterDescription = fmt.Sprintf("с фильтрацией по словам: %s", strings.Join(grepKeywords, ", "))
	default:
		filterDescription = fmt.Sprintf("с фильтрацией по словам по умолчанию: %s", strings.Join(defaultKeywords, ", "))
	}

	b.sendMessage(chatID, fmt.Sprintf("Получение консольного вывода для джобы %s %s (%s)...",
		jobPath,
		func() string {
			if buildNumber != "" {
				return fmt.Sprintf("(билд #%s)", buildNumber)
			}
			return "(последний билд)"
		}(),
		filterDescription,
	))

	// Get the console output
	consoleOutput, err := b.jenkins.GetConsoleOutput(jobPath, buildNumber)
	if err != nil {
		log.Printf("Error getting console output for job %s: %v", jobPath, err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при получении консольного вывода: %v", err))
		return
	}

	// Handle empty output
	if len(strings.TrimSpace(consoleOutput)) == 0 {
		b.sendMessage(chatID, "Консольный вывод пуст.")
		return
	}

	// Apply filtering
	if filterMode != "full" {
		// Determine which keywords to use
		keywords := defaultKeywords
		if filterMode == "custom" {
			keywords = grepKeywords
		}

		// Filter the output
		filteredOutput := b.filterConsoleOutput(consoleOutput, keywords)

		// Check if we have any output after filtering
		if len(strings.TrimSpace(filteredOutput)) == 0 {
			b.sendMessage(chatID, fmt.Sprintf("После фильтрации по словам (%s) в консольном выводе ничего не найдено.",
				strings.Join(keywords, ", ")))
			return
		}

		consoleOutput = filteredOutput
	}

	// Split long console output into chunks to avoid Telegram message size limits
	// Telegram has a limit of 4096 characters per message
	maxChunkSize := 3800 // Leave some room for formatting
	if len(consoleOutput) <= maxChunkSize {
		// Send as one message if it's small enough with refresh button
		b.sendMonospaceMessageWithRefresh(chatID, consoleOutput, jobPath, buildNumber)
	} else {
		// Split into multiple messages
		chunks := splitStringByMaxLength(consoleOutput, maxChunkSize)
		for i, chunk := range chunks {
			b.sendMonospaceMessage(chatID, fmt.Sprintf("Часть %d/%d:\n%s", i+1, len(chunks), chunk))
		}
	}
}

// sendMessageWithHistoryKeyboard отправляет сообщение с клавиатурой, содержащей историю команд
func (b *Bot) sendMessageWithHistoryKeyboard(chatID int64, text string) {
	b.sendMessageWithHistoryKeyboardInternal(chatID, text)
}

// sendMessageWithHistoryKeyboardInternal внутренний метод для отправки сообщения с клавиатурой
func (b *Bot) sendMessageWithHistoryKeyboardInternal(chatID int64, text string) {
	if strings.HasPrefix(fmt.Sprintf("%d", chatID), "-100") {
		log.Printf("Ignore chatId of group, not supported.: %v", chatID)
		return
	}

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = tgbotapi.ModeMarkdown

	// Создаем клавиатуру с историей команд
	var keyboard [][]tgbotapi.KeyboardButton

	// Добавляем первую строку с основными командами
	firstRow := []tgbotapi.KeyboardButton{
		tgbotapi.NewKeyboardButton("/command_history"),
		tgbotapi.NewKeyboardButton("/help"),
	}
	keyboard = append(keyboard, firstRow)

	// Создаем клавиатуру с опцией resize_keyboard для компактного отображения
	kb := tgbotapi.NewReplyKeyboard(keyboard...)
	kb.ResizeKeyboard = true
	msg.ReplyMarkup = kb

	_, err := b.api.Send(msg)
	if err != nil {
		// Если возникает ошибка форматирования Markdown, отправляем в виде обычного текста
		if strings.Contains(err.Error(), "can't parse entities") ||
			strings.Contains(err.Error(), "Bad Request") {
			log.Printf("Markdown parsing error, sending as plain text: %v", err)
			msg.ParseMode = "" // Пустая строка означает обычный текст
			_, plainErr := b.api.Send(msg)
			if plainErr != nil {
				log.Printf("Error sending plain text message: %v", plainErr)
			}
		} else {
			log.Printf("Error sending message: %v", err)
		}
	}
}

// setMessageReaction sets a reaction on a message using the Telegram Bot API
func (b *Bot) setMessageReaction(chatID int64, messageID int, reaction string) error {
	// Create the URL for Telegram's setMessageReaction API endpoint
	baseURL := fmt.Sprintf("https://api.telegram.org/bot%s/setMessageReaction", b.config.TelegramToken)

	// Create the request body
	payload := map[string]interface{}{
		"chat_id":    chatID,
		"message_id": messageID,
		"reaction": []map[string]interface{}{
			{
				"type":  "emoji",
				"emoji": reaction,
			},
		},
	}

	// Convert payload to JSON
	jsonData, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Error marshaling JSON for message reaction: %v", err)
		return fmt.Errorf("failed to marshal reaction payload: %w", err)
	}

	// Create HTTP request
	req, err := http.NewRequest("POST", baseURL, bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error creating request for message reaction: %v", err)
		return fmt.Errorf("failed to create reaction request: %w", err)
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Error sending message reaction: %v", err)
		return fmt.Errorf("failed to send reaction request: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("Error from Telegram API (status %d): %s", resp.StatusCode, string(body))
		return fmt.Errorf("telegram API error (status %d): %s", resp.StatusCode, string(body))
	}

	log.Printf("Successfully set reaction '%s' on message %d in chat %d", reaction, messageID, chatID)
	return nil
}

// removeMessageReaction removes a reaction from a message
func (b *Bot) removeMessageReaction(chatID int64, messageID int) error {
	// Create the URL for Telegram's setMessageReaction API endpoint
	baseURL := fmt.Sprintf("https://api.telegram.org/bot%s/setMessageReaction", b.config.TelegramToken)

	// Create the request body with empty reaction array to remove all reactions
	payload := map[string]interface{}{
		"chat_id":    chatID,
		"message_id": messageID,
		"reaction":   []interface{}{}, // Empty array removes all reactions
	}

	// Convert payload to JSON
	jsonData, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Error marshaling JSON for removing message reaction: %v", err)
		return fmt.Errorf("failed to marshal remove reaction payload: %w", err)
	}

	// Create HTTP request
	req, err := http.NewRequest("POST", baseURL, bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error creating request for removing message reaction: %v", err)
		return fmt.Errorf("failed to create remove reaction request: %w", err)
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Error removing message reaction: %v", err)
		return fmt.Errorf("failed to send remove reaction request: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("Error from Telegram API (status %d): %s", resp.StatusCode, string(body))
		return fmt.Errorf("telegram API error (status %d): %s", resp.StatusCode, string(body))
	}

	log.Printf("Successfully removed reactions from message %d in chat %d", messageID, chatID)
	return nil
}

// getDockerLogs fetches and displays Docker container logs from a remote server via SSH
func (b *Bot) getDockerLogs(chatID int64, args string) {
	// Parse arguments: [server_alias] container_name
	argParts := strings.Fields(args)
	if len(argParts) == 0 {
		b.sendMessage(chatID, "Пожалуйста, укажите имя контейнера: /dockerlogs [server_alias] <container_name>")
		return
	}

	var serverAlias, containerName string

	if len(argParts) >= 2 {
		serverAlias = argParts[0]
		containerName = argParts[1]
	} else {
		// Default to "prod" server if only container name is provided
		serverAlias = "prod"
		containerName = argParts[0]
	}

	// Get server address from config
	serverAddr, ok := b.config.SSHServers[serverAlias]
	if !ok {
		b.sendMessage(chatID, fmt.Sprintf("Сервер с алиасом '%s' не найден в конфигурации", serverAlias))
		return
	}

	b.sendMessage(chatID, fmt.Sprintf("Получение логов контейнера '%s' с сервера '%s'...", containerName, serverAlias))

	// Parse the SSH key with passphrase
	signer, err := parsePrivateKeyWithPassphrase([]byte(b.config.SSHKeyData), []byte(b.config.SSHPassphrase))
	if err != nil {
		log.Printf("Error parsing SSH key: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при чтении SSH ключа: %v", err))
		return
	}

	// Setup SSH client configuration
	sshConfig := &ssh.ClientConfig{
		User: strings.Split(serverAddr, "@")[0], // Extract username from server address
		Auth: []ssh.AuthMethod{
			ssh.PublicKeys(signer),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // For simplicity; consider using known hosts in production
		Timeout:         30 * time.Second,
	}

	// Extract host:port from server address
	hostPort := serverAddr
	if strings.Contains(serverAddr, "@") {
		hostPort = strings.Split(serverAddr, "@")[1]
	}

	// Add default port if not specified
	if !strings.Contains(hostPort, ":") {
		hostPort += ":22"
	}

	// Connect to the SSH server
	conn, err := ssh.Dial("tcp", hostPort, sshConfig)
	if err != nil {
		log.Printf("Error connecting to SSH server: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при подключении к SSH серверу: %v", err))
		return
	}
	defer conn.Close()

	// Create a new SSH session
	session, err := conn.NewSession()
	if err != nil {
		log.Printf("Error creating SSH session: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при создании SSH сессии: %v", err))
		return
	}
	defer session.Close()

	// err = session.Shell()
	// if err != nil {
	// 	log.Printf("Error creating SSH session: %v", err)
	// 	b.sendMessage(chatID, fmt.Sprintf("Ошибка при создании SSH сессии: %v", err))
	// 	return;
	// }

	// Prepare to capture command output
	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf

	// Run the Docker logs command with the specified parameters
	dockerCmd := fmt.Sprintf("docker logs --tail 100000 %s", containerName)
	err = session.Run(dockerCmd)

	// Check for errors
	if err != nil {
		log.Printf("Error running Docker logs command: %v", err)
		errorMsg := stderrBuf.String()
		if errorMsg == "" {
			errorMsg = err.Error()
		}
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при выполнении команды Docker logs: %v", errorMsg))
		return
	}

	// Get the logs from stdout
	logs := stdoutBuf.String()
	if len(logs) == 0 {
		b.sendMessage(chatID, "Логи контейнера пусты.")
		return
	}

	timeStr := time.Now().Format("02.01.06_15:04:05")
	b.sendLogsAsFile(chatID, logs, fmt.Sprintf("%s_%s.log", timeStr, containerName))
}

// getDockerLogs fetches and displays Docker container logs from a remote server via SSH
func (b *Bot) getDockerLogsForTopic(chatID, topic int64, args string) {
	// Parse arguments: [server_alias] container_name
	argParts := strings.Fields(args)
	if len(argParts) == 0 {
		b.sendGroupTopicText(int(chatID), int(topic), "Пожалуйста, укажите имя контейнера: /dockerlogs <server_alias> <container_name>")
		return
	}

	var serverAlias, containerName string

	if len(argParts) >= 2 {
		serverAlias = argParts[0]
		containerName = argParts[1]
	} else {
		// Default to "prod" server if only container name is provided
		serverAlias = "test"
		containerName = argParts[0]
	}

	// Get server address from config
	serverAddr, ok := b.config.SSHServers[serverAlias]
	if !ok {
		b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Сервер с алиасом '%s' не найден в конфигурации", serverAlias))
		return
	}

	b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Получение логов контейнера '%s' с сервера '%s'...", containerName, serverAlias))

	// Parse the SSH key with passphrase
	signer, err := parsePrivateKeyWithPassphrase([]byte(b.config.SSHKeyData), []byte(b.config.SSHPassphrase))
	if err != nil {
		log.Printf("Error parsing SSH key: %v", err)
		b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Ошибка при чтении SSH ключа: %v", err))
		return
	}

	// Setup SSH client configuration
	sshConfig := &ssh.ClientConfig{
		User: strings.Split(serverAddr, "@")[0], // Extract username from server address
		Auth: []ssh.AuthMethod{
			ssh.PublicKeys(signer),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // For simplicity; consider using known hosts in production
		Timeout:         30 * time.Second,
	}

	// Extract host:port from server address
	hostPort := serverAddr
	if strings.Contains(serverAddr, "@") {
		hostPort = strings.Split(serverAddr, "@")[1]
	}

	// Add default port if not specified
	if !strings.Contains(hostPort, ":") {
		hostPort += ":22"
	}

	// Connect to the SSH server
	conn, err := ssh.Dial("tcp", hostPort, sshConfig)
	if err != nil {
		log.Printf("Error connecting to SSH server: %v", err)
		b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Ошибка при подключении к SSH серверу: %v", err))
		return
	}
	defer conn.Close()

	// Create a new SSH session
	session, err := conn.NewSession()
	if err != nil {
		log.Printf("Error creating SSH session: %v", err)
		b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Ошибка при создании SSH сессии: %v", err))
		return
	}
	defer session.Close()

	// err = session.Shell()
	// if err != nil {
	// 	log.Printf("Error creating SSH session: %v", err)
	// 	b.sendMessage(chatID, fmt.Sprintf("Ошибка при создании SSH сессии: %v", err))
	// 	return;
	// }

	// Prepare to capture command output
	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf

	// Run the Docker logs command with the specified parameters
	dockerCmd := fmt.Sprintf("docker logs --tail 100000 %s", containerName)
	err = session.Run(dockerCmd)

	// Check for errors
	if err != nil {
		log.Printf("Error running Docker logs command: %v", err)
		errorMsg := stderrBuf.String()
		if errorMsg == "" {
			errorMsg = err.Error()
		}
		b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("Ошибка при выполнении команды Docker logs: %v", errorMsg))
		return
	}

	// Get the logs from stdout
	logs := stdoutBuf.String()
	if len(logs) == 0 {
		b.sendGroupTopicText(int(chatID), int(topic), "Логи контейнера пусты.")
		return
	}

	timeStr := time.Now().Format("02.01.06_15:04:05")
	b.sendGroupTopicFile(int(chatID), int(topic), logs, fmt.Sprintf("%s_%s_%s.log", timeStr, serverAlias, containerName))
}

// parsePrivateKeyWithPassphrase parses an SSH private key with a passphrase
func parsePrivateKeyWithPassphrase(keyData []byte, passphrase []byte) (ssh.Signer, error) {
	return ssh.ParsePrivateKeyWithPassphrase(keyData, passphrase)
}

// sendLogsAsFile sends logs as a text file attachment
func (b *Bot) sendLogsAsFile(chatID int64, content string, filename string) {
	// Create a temporary file
	tempFile, err := os.CreateTemp("", "docker-logs-*.txt")
	if err != nil {
		log.Printf("Error creating temporary file: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при создании временного файла: %v", err))
		return
	}
	defer func() {
		tempFile.Close()
		os.Remove(tempFile.Name()) // Clean up the temporary file
	}()

	// Write the logs to the file
	if _, err := tempFile.WriteString(content); err != nil {
		log.Printf("Error writing to temporary file: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при записи в файл: %v", err))
		return
	}

	// Close the file to ensure all data is written
	if err := tempFile.Close(); err != nil {
		log.Printf("Error closing temporary file: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при закрытии файла: %v", err))
		return
	}

	// Reopen the file for reading
	fileToSend, err := os.Open(tempFile.Name())
	if err != nil {
		log.Printf("Error reopening temporary file: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при открытии файла: %v", err))
		return
	}
	defer fileToSend.Close()

	// Create the file upload object
	fileMsg := tgbotapi.NewDocument(chatID, tgbotapi.FileReader{
		Name:   filename,
		Reader: fileToSend,
	})
	fileMsg.Caption = fmt.Sprintf("Логи контейнера (размер: %.2f KB)", float64(len(content))/1024)

	// Send the file
	_, err = b.api.Send(fileMsg)
	if err != nil {
		log.Printf("Error sending file via Telegram: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при отправке файла: %v", err))
	} else {
		b.sendMessageWithHistoryKeyboard(chatID, "Файл с логами успешно отправлен.")
	}
}

// approvePullRequest approves a pull request in TFS
func (b *Bot) approvePullRequest(chatID int64, url string) {
	// Get credentials from config
	cfg := config.GetConfig()
	username := cfg.TFSUsername
	password := cfg.TFSPassword

	// Check if URL is provided
	if url == "" {
		b.sendMessage(chatID, "Пожалуйста, укажите URL пулл-реквеста: /approve_pr <url>")
		return
	}

	b.sendMessage(chatID, fmt.Sprintf("Обработка запроса на аппрув пулл-реквеста: %s", url))

	// Extract pull request ID from URL
	prID := extractPullRequestID(url)
	if prID == "" {
		b.sendMessage(chatID, "Не удалось извлечь ID пулл-реквеста из URL. Убедитесь, что URL имеет правильный формат TFS")
		return
	}

	// Extract repo info from URL
	project, repoInfo := extractRepoInfo(url)
	if repoInfo == "" {
		b.sendMessage(chatID, "Не удалось извлечь информацию о репозитории из URL.")
		return
	}

	// parse from insomnia
	reviewerId := "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" // Replace with your reviewer ID

	// Create the API URL for approving the pull request
	apiURL := fmt.Sprintf("https://your-tfs-server.com/DefaultCollection/%s/_apis/git/repositories/%s/pullRequests/%s/reviewers/%s?api-version=6.0",
		project, repoInfo, prID, reviewerId)

	// Create JSON payload for approval
	payload := map[string]interface{}{
		"vote": 10, // 10 means "Approved", 5 is "Approved with suggestions", 0 is "No vote", -5 is "Waiting for author", -10 is "Rejected"
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Error marshaling JSON for PR approval: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при формировании запроса: %v", err))
		return
	}

	// Create HTTP request with authentication
	req, err := http.NewRequest("PUT", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error creating request for PR approval: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при создании запроса: %v", err))
		return
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(username, password)

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Error sending PR approval request: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при отправке запроса: %v", err))
		return
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		b.sendMessage(chatID, fmt.Sprintf("✅ Пулл-реквест %s успешно одобрен!", prID))

		// Send to each configured topic
		for topicId, chatID := range b.config.PullRequestApprovalTopics {
			log.Printf("Sending notification to topic %d (chat ID: %d)", topicId, chatID)
			// The chat ID is also the group ID where the topic belongs
			// The topic ID is stored as the value in the GroupTopics map
			b.sendGroupTopicText(chatID, topicId, fmt.Sprintf("✅ Автоматическое одобрение пулл-реквеста\n\nПрошло более 2 часов ожидания. Скоро изменения будут слиты.\n\n🔗 %s", url))
		}
	} else {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("Error from TFS API (status %d): %s", resp.StatusCode, string(body))
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка при одобрении пулл-реквеста (код %d)", resp.StatusCode))
	}
}

// sendCustomParamsMenu displays UI for adding custom parameters and templates
func (b *Bot) sendCustomParamsMenu(chatID int64) {
	st := userBuildWizard[chatID]
	if st == nil {
		return
	}

	var sb strings.Builder
	sb.WriteString("Добавьте параметры для запуска джобы\n")
	sb.WriteString(fmt.Sprintf("Джоба: %s\n\n", st.JobPath))
	if len(st.Params) > 0 {
		sb.WriteString("Текущие параметры:\n")
		for k, v := range st.Params {
			sb.WriteString(fmt.Sprintf(" • %s=%s\n", k, v))
		}
		sb.WriteString("\n")
	}
	sb.WriteString("Вы можете:\n")
	sb.WriteString(" • Ввести параметр сообщением в формате key=value\n")
	sb.WriteString(" • Нажать на шаблонные кнопки ниже\n")

	// Build keyboard
	buildBranchBtn := tgbotapi.NewInlineKeyboardButtonData("buildBranch", "bw:custom:ask:"+url.QueryEscape("buildBranch"))
	deployStandBtn := tgbotapi.NewInlineKeyboardButtonData("deployStand", "bw:custom:ask:"+url.QueryEscape("deployStand"))
	row1 := tgbotapi.NewInlineKeyboardRow(buildBranchBtn, deployStandBtn)

	devBtn := tgbotapi.NewInlineKeyboardButtonData("Image Tag: Dev=true", "bw:custom:setkv:"+url.QueryEscape("Image Tag: Dev")+":"+url.QueryEscape("true"))
	testBtn := tgbotapi.NewInlineKeyboardButtonData("Image Tag: Test=true", "bw:custom:setkv:"+url.QueryEscape("Image Tag: Test")+":"+url.QueryEscape("true"))
	releaseBtn := tgbotapi.NewInlineKeyboardButtonData("Image Tag: Release=true", "bw:custom:setkv:"+url.QueryEscape("Image Tag: Release")+":"+url.QueryEscape("true"))
	row2 := tgbotapi.NewInlineKeyboardRow(devBtn, testBtn, releaseBtn)

	confirmBtn := tgbotapi.NewInlineKeyboardButtonData("Запустить", "bw:confirm")
	cancelBtn := tgbotapi.NewInlineKeyboardButtonData("Отмена", "bw:cancel")
	row3 := tgbotapi.NewInlineKeyboardRow(confirmBtn, cancelBtn)

	kb := tgbotapi.NewInlineKeyboardMarkup(row1, row2, row3)

	msg := tgbotapi.NewMessage(chatID, sb.String())
	msg.ReplyMarkup = kb
	b.api.Send(msg)
}

// startSSHTunnelWithYAML starts SSH tunnels using YAML configuration
func (b *Bot) startSSHTunnelWithYAML(chatID int64, configPath string) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	// Check if tunnel is already running
	if b.sshTunnel != nil && b.sshTunnel.IsRunning {
		b.sendMessage(chatID, "🔴 SSH туннель уже запущен!")
		urls := b.sshTunnel.GetURLs()
		if len(urls) > 0 {
			var urlList []string
			for name, url := range urls {
				urlList = append(urlList, fmt.Sprintf("🔗 %s: %s", name, url))
			}
			b.sendMessage(chatID, fmt.Sprintf("Активные туннели:\n%s", strings.Join(urlList, "\n")))
		}
		return
	}

	// Use default config path if not specified
	if configPath == "" {
		configPath = "config/ssh_tunnel_config.yaml"
	}

	b.sendMessage(chatID, "❌ SSH туннель с YAML конфигурацией больше не поддерживается. Используйте команду /ssh_start с параметрами.")
}

// startSSHTunnel starts an SSH tunnel for the specified parameters
func (b *Bot) startSSHTunnel(chatID int64, args string) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	// Check if tunnel is already running
	if b.sshTunnel != nil && b.sshTunnel.IsRunning {
		b.sendMessage(chatID, "SSH туннель уже запущен!")
		if url := b.sshTunnel.GetURL(); url != "" {
			b.sendMessage(chatID, fmt.Sprintf("URL туннеля: %s", url))
		}
		return
	}

	// Parse arguments: [host] [ssh_port] [user] [localport] [remoteport] [auth_type] [auth_value]
	// Examples:
	// /tunnel_start server.example.com 22 user 8080 80 key "-----BEGIN OPENSSH PRIVATE KEY-----..."
	// /tunnel_start server.example.com 2222 user 8080 80 password mypassword
	parts := strings.Fields(args)

	// Default values
	host := b.config.SSHTunnelHost
	sshPort := b.config.SSHTunnelPort
	user := b.config.SSHTunnelUser
	localPort := 8080 // Local port to forward
	remotePort := 80  // Remote port on SSH server
	authType := ""    // key or password
	authValue := ""   // SSH key content or password

	// Parse arguments - handle quoted SSH keys
	if len(parts) >= 1 && parts[0] != "" {
		host = parts[0]
	}
	if len(parts) >= 2 {
		if port, err := strconv.Atoi(parts[1]); err == nil && port > 0 && port <= 65535 {
			sshPort = port
		}
	}
	if len(parts) >= 3 && parts[2] != "" {
		user = parts[2]
	}
	if len(parts) >= 4 {
		if port, err := strconv.Atoi(parts[3]); err == nil && port > 0 && port <= 65535 {
			localPort = port
		}
	}
	if len(parts) >= 5 {
		if port, err := strconv.Atoi(parts[4]); err == nil && port > 0 && port <= 65535 {
			remotePort = port
		}
	}
	if len(parts) >= 6 {
		authType = strings.ToLower(parts[5])
	}
	if len(parts) >= 7 {
		// Join remaining parts for SSH key or password (might contain spaces)
		authValue = strings.Join(parts[6:], " ")
		// Remove quotes if present
		authValue = strings.Trim(authValue, "\"'")
	}

	// Validate required parameters
	if host == "" || user == "" {
		b.sendMessage(chatID, "❌ Не настроены параметры SSH туннеля!\n\n"+
			"Использование: /tunnel_start [host] [ssh_port] [user] [localport] [remoteport] [auth_type] [auth_value]\n"+
			"Примеры:\n"+
			"  /tunnel_start server.example.com 22 myuser 8080 80 key \"-----BEGIN OPENSSH PRIVATE KEY-----\\n...\"\n"+
			"  /tunnel_start server.example.com 2222 myuser 8080 80 password mypassword\n"+
			"  /tunnel_start server.example.com 22 myuser 8080 80\n\n"+
			"Или настройте параметры по умолчанию через переменные окружения:\n"+
			"SSH_TUNNEL_HOST, SSH_TUNNEL_PORT, SSH_TUNNEL_USER, SSH_TUNNEL_KEY_CONTENT, SSH_TUNNEL_PASSWORD")
		return
	}

	b.sendMessage(chatID, fmt.Sprintf("🔄 Запускаю SSH туннель...\n"+
		"🖥️  Хост: %s:%d\n"+
		"👤 Пользователь: %s\n"+
		"📡 Локальный порт: %d\n"+
		"🌐 Удаленный порт: %d", host, sshPort, user, localPort, remotePort))

	// Create SSH tunnel configuration
	tunnelConfig := tunnel.TunnelConfig{
		Host:       host,
		Port:       sshPort,
		User:       user,
		KeyContent: b.config.SSHTunnelKeyContent,
		Password:   b.config.SSHTunnelPassword,
	}

	// Override authentication if provided in command
	if authType != "" && authValue != "" {
		if authType == "key" {
			tunnelConfig.KeyContent = authValue
			tunnelConfig.Password = ""
			b.sendMessage(chatID, "🔑 Использую SSH ключ")
		} else if authType == "password" {
			tunnelConfig.Password = authValue
			tunnelConfig.KeyContent = ""
			b.sendMessage(chatID, "🔐 Использую аутентификацию по паролю")
		} else {
			b.sendMessage(chatID, "❌ Неверный тип аутентификации. Используйте 'key' или 'password'")
			return
		}
	} else if tunnelConfig.KeyContent != "" {
		b.sendMessage(chatID, "🔑 Использую SSH ключ из конфигурации")
	} else if tunnelConfig.Password != "" {
		b.sendMessage(chatID, "🔐 Использую пароль из конфигурации")
	}

	// Create tunnel instance
	sshTunnel := tunnel.NewSSHTunnelFromLegacy(tunnelConfig)

	// Start the tunnel (legacy method with separate ports)
	if err := sshTunnel.StartLegacy(localPort, remotePort); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка запуска SSH туннеля: %v", err))
		return
	}

	b.sshTunnel = sshTunnel

	// Get tunnel URL
	tunnelURL := sshTunnel.GetURL()

	b.sendMessage(chatID, fmt.Sprintf("✅ SSH туннель успешно запущен!\n"+
		"🔗 URL: %s\n"+
		"📍 Локальный порт: %d\n"+
		"🌐 Удаленный порт: %d", tunnelURL, localPort, remotePort))
}

// stopSSHTunnel stops the running SSH tunnel
func (b *Bot) stopSSHTunnel(chatID int64) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	if b.sshTunnel == nil || !b.sshTunnel.IsRunning {
		b.sendMessage(chatID, "🔴 SSH туннель не запущен")
		return
	}

	b.sendMessage(chatID, "🔄 Останавливаю SSH туннель...")

	// Stop the tunnel
	if err := b.sshTunnel.Stop(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка остановки SSH туннеля: %v", err))
		return
	}

	b.sendMessage(chatID, "✅ SSH туннель остановлен")
}

// getSSHTunnelStatus returns current SSH tunnel status
func (b *Bot) getSSHTunnelStatus(chatID int64) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	if b.sshTunnel == nil || !b.sshTunnel.IsRunning {
		b.sendMessage(chatID, "🔴 SSH туннель не запущен")
		return
	}

	status := b.sshTunnel.GetStatus()
	b.sendMessage(chatID, status)
}

// getSSHTunnelLogs returns SSH tunnel logs
func (b *Bot) getSSHTunnelLogs(chatID int64) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	if b.sshTunnel == nil {
		b.sendMessage(chatID, "🔴 SSH туннель не инициализирован")
		return
	}

	logs := b.sshTunnel.GetLogs()

	if len(logs) == 0 {
		b.sendMessage(chatID, "� Логи SSH туннеля пусты")
		return
	}

	// Prepare logs message
	logsMessage := "📋 **Логи SSH туннеля:**\n\n```\n"

	// Show last 30 log entries to avoid message length limits
	startIndex := 0
	if len(logs) > 30 {
		startIndex = len(logs) - 30
		logsMessage += "... (показаны последние 30 записей)\n\n"
	}

	for i := startIndex; i < len(logs); i++ {
		logsMessage += logs[i] + "\n"
	}

	logsMessage += "```"

	// Check message length limit (Telegram limit is 4096 characters)
	if len(logsMessage) > 4000 {
		// If too long, show only last 15 entries
		logsMessage = "📋 **Логи SSH туннеля (последние записи):**\n\n```\n"
		startIndex = len(logs) - 15
		if startIndex < 0 {
			startIndex = 0
		}

		for i := startIndex; i < len(logs); i++ {
			logsMessage += logs[i] + "\n"
		}
		logsMessage += "```"
	}

	b.sendMessage(chatID, logsMessage)
}

// Stop gracefully stops the bot and cleans up resources
func (b *Bot) Stop() {
	log.Println("Stopping bot...")

	// Stop SSH tunnel if running
	b.tunnelMutex.Lock()
	if b.sshTunnel != nil && b.sshTunnel.IsRunning {
		log.Println("Stopping SSH tunnel...")
		if err := b.sshTunnel.Stop(); err != nil {
			log.Printf("Error stopping SSH tunnel: %v", err)
		}
	}
	b.tunnelMutex.Unlock()

	// Stop V2Ray server if running
	if b.v2rayServer != nil && b.v2rayServer.IsRunning() {
		log.Println("Stopping V2Ray server...")
		if err := b.v2rayServer.Stop(); err != nil {
			log.Printf("Error stopping V2Ray server: %v", err)
		}
	}

	log.Println("Bot stopped gracefully")
}

// clearSSHTunnelLogs clears SSH tunnel logs
func (b *Bot) clearSSHTunnelLogs() {
	if b.sshTunnel != nil {
		b.sshTunnel.ClearLogs()
	}
}

// V2Ray server methods

// startV2RayServer starts the V2Ray server
func (b *Bot) startV2RayServer(chatID int64) {
	if b.v2rayServer.IsRunning() {
		b.sendMessage(chatID, "🟢 V2Ray сервер уже запущен")
		return
	}

	b.sendMessage(chatID, "🔄 Инициализация V2Ray сервера...")

	// Initialize the server configuration
	if err := b.v2rayServer.Initialize(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка инициализации V2Ray: %v", err))
		return
	}

	// Start the server
	if err := b.v2rayServer.Start(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка запуска V2Ray: %v", err))
		return
	}

	config := b.v2rayServer.GetConfig()
	message := fmt.Sprintf("✅ V2Ray сервер запущен!\n\n"+
		"📡 Порт: %d\n"+
		"🔐 UUID: %s\n"+
		"🌐 SNI: %s\n"+
		"🔗 Для получения URL подключения используйте /v2ray_url",
		config.Port, config.UUID, config.ServerName)

	b.sendMessage(chatID, message)
}

// stopV2RayServer stops the V2Ray server
func (b *Bot) stopV2RayServer(chatID int64) {
	if !b.v2rayServer.IsRunning() {
		b.sendMessage(chatID, "🔴 V2Ray сервер не запущен")
		return
	}

	if err := b.v2rayServer.Stop(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка остановки V2Ray: %v", err))
		return
	}

	b.sendMessage(chatID, "🛑 V2Ray сервер остановлен")
}

// getV2RayStatus returns the current V2Ray server status
func (b *Bot) getV2RayStatus(chatID int64) {
	status := "🔴 Остановлен"
	if b.v2rayServer.IsRunning() {
		status = "🟢 Запущен"
	}

	config := b.v2rayServer.GetConfig()
	message := fmt.Sprintf("📊 Статус V2Ray сервера: %s\n\n"+
		"📡 Порт: %d\n"+
		"🔐 UUID: %s\n"+
		"🌐 SNI: %s\n"+
		"🔄 Flow: %s",
		status, config.Port, config.UUID, config.ServerName, config.Flow)

	b.sendMessage(chatID, message)
}

// getV2RayConnectionURL returns the connection URL for the client
func (b *Bot) getV2RayConnectionURL(chatID int64) {
	if !b.v2rayServer.IsRunning() {
		b.sendMessage(chatID, "❌ V2Ray сервер не запущен. Используйте /v2ray_start для запуска")
		return
	}

	url := b.v2rayServer.GetConnectionURL()
	message := fmt.Sprintf("🔗 URL подключения к V2Ray:\n\n`%s`\n\n"+
		"📋 Скопируйте эту ссылку и импортируйте в ваш V2Ray клиент\n"+
		"📱 Поддерживаемые клиенты: v2rayNG, Clash, Shadowrocket, и другие",
		url)

	b.sendMessage(chatID, message)
}

// getV2RayConfig returns the detailed V2Ray configuration
func (b *Bot) getV2RayConfig(chatID int64) {
	config := b.v2rayServer.GetConfig()

	status := "🔴 Остановлен"
	if b.v2rayServer.IsRunning() {
		status = "🟢 Запущен"
	}

	message := fmt.Sprintf("⚙️ Конфигурация V2Ray сервера:\n\n"+
		"📊 Статус: %s\n"+
		"📡 Порт: %d\n"+
		"🔐 UUID: %s\n"+
		"🔑 Private Key: %s\n"+
		"🔓 Public Key: %s\n"+
		"🆔 Short ID: %s\n"+
		"🌐 Server Name: %s\n"+
		"🕷️ Spider X: %s\n"+
		"🔄 Flow: %s",
		status, config.Port, config.UUID, config.PrivateKey,
		config.PublicKey, config.ShortID, config.ServerName,
		config.SpiderX, config.Flow)

	b.sendMessage(chatID, message)
}

func (b *Bot) getV2RayLogs(chatID int64) {
	// Read access/error logs and preflight/runtime logs generated by v2ray.Start()
	var sent bool

	if data, err := os.ReadFile("xray_access.log"); err == nil && len(data) > 0 {
		b.sendLogsAsFile(chatID, string(data), "xray_access.log")
		sent = true
	}

	if data, err := os.ReadFile("xray_error.log"); err == nil && len(data) > 0 {
		b.sendLogsAsFile(chatID, string(data), "xray_error.log")
		sent = true
	}

	if data, err := os.ReadFile("xray_test.log"); err == nil && len(data) > 0 {
		b.sendLogsAsFile(chatID, string(data), "xray_test.log")
		sent = true
	}

	if data, err := os.ReadFile("xray.log"); err == nil && len(data) > 0 {
		b.sendLogsAsFile(chatID, string(data), "xray.log")
		sent = true
	}

	if !sent {
		b.sendMessage(chatID, "📭 Логи V2Ray отсутствуют. Запустите /v2ray_start и повторите команду /v2ray_logs.")
	}
}

func (b *Bot) getV2RayConfigFile(chatID int64) {
	// Send the raw generated Xray config.json
	if data, err := os.ReadFile("config.json"); err == nil && len(data) > 0 {
		b.sendLogsAsFile(chatID, string(data), "xray_config.json")
	} else if err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Не удалось прочитать config.json: %v", err))
	} else {
		b.sendMessage(chatID, "📭 Файл config.json не найден. Сначала выполните /v2ray_start (он создает конфигурацию).")
	}
}

// HTTP Proxy server methods

// startProxyServer starts the HTTP proxy server
func (b *Bot) startProxyServer(chatID int64, args string) {
	if b.proxyServer.IsRunning() {
		b.sendMessage(chatID, "🟢 HTTP Proxy сервер уже запущен")
		return
	}

	// Parse arguments: username password [port]
	parts := strings.Fields(args)

	username := "user"
	password := "pass"
	port := 1080

	if len(parts) >= 2 {
		username = parts[0]
		password = parts[1]
	}

	if len(parts) >= 3 {
		if parsedPort, err := strconv.Atoi(parts[2]); err == nil && parsedPort > 0 && parsedPort <= 65535 {
			port = parsedPort
		} else {
			b.sendMessage(chatID, "❌ Неверный формат порта. Используйте: /proxy_start username password [port]")
			return
		}
	}

	if len(parts) == 0 {
		b.sendMessage(chatID, "📋 Использование: /proxy_start username password [port]\n\n"+
			"Пример: /proxy_start myuser mypass 1080\n"+
			"Если не указать порт, будет использован 1080")
		return
	}

	if len(parts) == 1 {
		b.sendMessage(chatID, "❌ Необходимо указать пароль. Используйте: /proxy_start username password [port]")
		return
	}

	b.sendMessage(chatID, "🔄 Запуск HTTP Proxy сервера...")

	// Start the proxy server
	if err := b.proxyServer.Start(username, password, port); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка запуска HTTP Proxy: %v", err))
		return
	}

	config := b.proxyServer.GetConfig()
	message := fmt.Sprintf("✅ HTTP Proxy сервер запущен!\n\n"+
		"📡 Адрес: %s:%d\n"+
		"👤 Логин: %s\n"+
		"🔑 Пароль: %s\n\n"+
		"🔗 Для получения URL подключения используйте /proxy_url",
		config.Host, config.Port, config.Username, config.Password)

	b.sendMessage(chatID, message)
}

// stopProxyServer stops the HTTP proxy server
func (b *Bot) stopProxyServer(chatID int64) {
	if !b.proxyServer.IsRunning() {
		b.sendMessage(chatID, "🔴 HTTP Proxy сервер не запущен")
		return
	}

	if err := b.proxyServer.Stop(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка остановки HTTP Proxy: %v", err))
		return
	}

	b.sendMessage(chatID, "🛑 HTTP Proxy сервер остановлен")
}

// getProxyStatus returns the current HTTP proxy server status
func (b *Bot) getProxyStatus(chatID int64) {
	status := "🔴 Остановлен"
	if b.proxyServer.IsRunning() {
		status = "🟢 Запущен"
	}

	config := b.proxyServer.GetConfig()
	message := fmt.Sprintf("📊 Статус HTTP Proxy сервера: %s\n\n"+
		"📡 Адрес: %s:%d\n"+
		"👤 Логин: %s\n"+
		"🔑 Пароль: %s",
		status, config.Host, config.Port, config.Username, config.Password)

	b.sendMessage(chatID, message)
}

// getProxyURL returns the proxy URL for client configuration
func (b *Bot) getProxyURL(chatID int64) {
	if !b.proxyServer.IsRunning() {
		b.sendMessage(chatID, "❌ HTTP Proxy сервер не запущен. Используйте /proxy_start для запуска")
		return
	}

	proxyURL := b.proxyServer.GetProxyURL()
	config := b.proxyServer.GetConfig()

	message := fmt.Sprintf("🔗 Настройки подключения к HTTP Proxy:\n\n"+
		"📋 URL: `%s`\n\n"+
		"🌐 Сервер: %s\n"+
		"📡 Порт: %d\n"+
		"👤 Логин: %s\n"+
		"🔑 Пароль: %s\n\n"+
		"📱 Вы можете использовать эти данные для настройки прокси в браузере или приложениях",
		proxyURL, config.Host, config.Port, config.Username, config.Password)

	b.sendMessage(chatID, message)
}

// testProxyServer tests the HTTP proxy server
func (b *Bot) testProxyServer(chatID int64) {
	if !b.proxyServer.IsRunning() {
		b.sendMessage(chatID, "❌ HTTP Proxy сервер не запущен. Используйте /proxy_start для запуска")
		return
	}

	b.sendMessage(chatID, "🔄 Тестирование HTTP Proxy сервера...")

	if err := b.proxyServer.TestProxy(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Тест не пройден: %v", err))
		return
	}

	b.sendMessage(chatID, "✅ HTTP Proxy сервер работает корректно!")
}

// clearSSHTunnelLogsCommand handles command to clear SSH tunnel logs
func (b *Bot) clearSSHTunnelLogsCommand(chatID int64) {
	b.tunnelMutex.Lock()
	defer b.tunnelMutex.Unlock()

	b.clearSSHTunnelLogs()
	b.sendMessage(chatID, "🗑️ Логи SSH туннеля очищены")
}

// start3ProxyServer starts the 3proxy server
func (b *Bot) start3ProxyServer(chatID int64) {
	if b.proxy3Server.IsRunning() {
		b.sendMessage(chatID, "❌ 3proxy сервер уже запущен")
		return
	}

	b.sendMessage(chatID, "🚀 Запуск 3proxy сервера...")

	if err := b.proxy3Server.Start(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка запуска 3proxy: %v", err))
		return
	}

	b.sendMessage(chatID, "✅ 3proxy сервер успешно запущен!")
	b.sendMessage(chatID, b.proxy3Server.GetConnectionInfo())
}

// stop3ProxyServer stops the 3proxy server
func (b *Bot) stop3ProxyServer(chatID int64) {
	if !b.proxy3Server.IsRunning() {
		b.sendMessage(chatID, "❌ 3proxy сервер не запущен")
		return
	}

	if err := b.proxy3Server.Stop(); err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка остановки 3proxy: %v", err))
		return
	}

	b.sendMessage(chatID, "✅ 3proxy сервер остановлен")
}

// get3ProxyStatus returns the status of the 3proxy server
func (b *Bot) get3ProxyStatus(chatID int64) {
	status := b.proxy3Server.GetStatus()
	b.sendMessage(chatID, status)

	if b.proxy3Server.IsRunning() {
		b.sendMessage(chatID, b.proxy3Server.GetConnectionInfo())
	}
}

// get3ProxyLogs returns the logs of the 3proxy server
func (b *Bot) get3ProxyLogs(chatID int64) {
	logs := b.proxy3Server.GetLogs()

	if len(logs) == 0 {
		b.sendMessage(chatID, "📝 Логи 3proxy пусты")
		return
	}

	logsText := strings.Join(logs, "\n")

	// Split logs if they're too long
	const maxMessageLength = 4000
	if len(logsText) > maxMessageLength {
		chunks := splitStringByMaxLength(logsText, maxMessageLength)
		for i, chunk := range chunks {
			if i == 0 {
				b.sendMonospaceMessage(chatID, fmt.Sprintf("📝 Логи 3proxy (часть %d/%d):\n%s", i+1, len(chunks), chunk))
			} else {
				b.sendMonospaceMessage(chatID, fmt.Sprintf("📝 Логи 3proxy (часть %d/%d):\n%s", i+1, len(chunks), chunk))
			}
		}
	} else {
		b.sendMonospaceMessage(chatID, fmt.Sprintf("📝 Логи 3proxy:\n%s", logsText))
	}
}

// get3ProxyConfig returns the configuration of the 3proxy server
func (b *Bot) get3ProxyConfig(chatID int64) {
	config, err := b.proxy3Server.GetConfig()
	if err != nil {
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка получения конфигурации: %v", err))
		return
	}

	b.sendMonospaceMessage(chatID, fmt.Sprintf("📋 Конфигурация 3proxy:\n%s", config))
}

// clear3ProxyLogs clears the logs of the 3proxy server
func (b *Bot) clear3ProxyLogs(chatID int64) {
	b.proxy3Server.ClearLogs()
	b.sendMessage(chatID, "🗑️ Логи 3proxy очищены")
}
