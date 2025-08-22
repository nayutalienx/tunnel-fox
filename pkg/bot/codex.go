package bot

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Constants
const (
	// Telegram message length limit (4096 characters)
	telegramMessageLimit = 4096
	// Leave some margin for formatting
	maxMessageLength = 4000
)

// ProjectConfig represents configuration for a project
type ProjectConfig struct {
	Name   string
	GitURL string
}

// sendLongMessage sends a potentially long message by creating a file if too long
func (b *Bot) sendLongMessage(chatID int64, text string) {
	// If message is too long, send as file instead of splitting
	if len(text) > maxMessageLength {
		// Generate filename with timestamp
		timestamp := time.Now().Format("2006-01-02_15-04-05")
		filename := fmt.Sprintf("codex_response_%s.md", timestamp)

		// Send as file
		b.sendLogsAsFile(chatID, text, filename)
		return
	}

	// Send as regular message if it fits
	b.sendMessage(chatID, text)
}

// sendLongGroupTopicMessage sends a potentially long message to a group topic by creating a file if too long
func (b *Bot) sendLongGroupTopicMessage(chatID int, topicId int, text string) {
	// If message is too long, send as file instead of splitting
	if len(text) > maxMessageLength {
		// Generate filename with timestamp
		timestamp := time.Now().Format("2006-01-02_15-04-05")
		filename := fmt.Sprintf("codex_response_%s.md", timestamp)

		// Send as file to group topic
		b.sendGroupTopicFile(chatID, topicId, text, filename)
		return
	}

	// Send as regular message if it fits
	b.sendGroupTopicText(chatID, topicId, text)
}

// buildProjectGitURL builds the git URL for a project using TFS configuration
func (b *Bot) buildProjectGitURL(projectName string) string {
	// Use configured TFS URL and credentials
	if b.config.TFSURL == "" || b.config.TFSUsername == "" || b.config.TFSPassword == "" {
		return ""
	}

	// Build URL using configuration
	return fmt.Sprintf("https://%s:%s@%s/_git/%s",
		b.config.TFSUsername,
		b.config.TFSPassword,
		strings.TrimPrefix(b.config.TFSURL, "https://"),
		projectName)
}

// handleCodexCommand handles the /codex command
func (b *Bot) handleCodexCommand(chatID int64, args string) {
	// Parse arguments: /codex [project_name] [base_branch] [--silent] текстовый_промпт
	parts := strings.Fields(args)
	if len(parts) < 3 {
		b.sendMessage(chatID, "Неправильный формат команды. Используйте: /codex [project_name] [base_branch] [--silent] текстовый_промпт\nПример: /codex paygine-integration develop обнови либу common\nИли: /codex paygine-integration develop --silent опиши что на странице")
		return
	}

	projectName := parts[0]
	baseBranch := parts[1]

	// Check for --silent flag (output is shown by default, --silent suppresses it)
	showOutput := true
	promptStartIndex := 2
	if len(parts) > 2 && parts[2] == "--silent" {
		showOutput = false
		promptStartIndex = 3
	}

	if len(parts) < promptStartIndex+1 {
		b.sendMessage(chatID, "Неправильный формат команды. Укажите текстовый промпт после параметров.")
		return
	}

	prompt := strings.Join(parts[promptStartIndex:], " ")
	// Check if codex command exists
	if _, err := exec.LookPath("codex"); err != nil {
		b.sendMessage(chatID, "❌ Команда 'codex' не найдена в системе. Убедитесь, что codex установлен и доступен в PATH.")
		return
	}
	// Check if OpenAI API key is configured
	if b.config.OpenAIAPIKey == "" {
		b.sendMessage(chatID, "❌ OpenAI API ключ не настроен. Обратитесь к администратору.")
		return
	}

	// Check if TFS credentials are configured
	if b.config.TFSUsername == "" || b.config.TFSPassword == "" {
		b.sendMessage(chatID, "❌ TFS credentials не настроены. Обратитесь к администратору.")
		return
	} // Build project configuration using template
	projectGitURL := b.buildProjectGitURL(projectName)
	project := ProjectConfig{
		Name:   projectName,
		GitURL: projectGitURL,
	}

	b.sendMessage(chatID, fmt.Sprintf("🚀 Запускаю codex для проекта %s на ветке %s...\n📝 Промпт: %s", projectName, baseBranch, prompt)) // Execute codex operation asynchronously
	go func() {
		branchName, output, err := b.executeCodexOperation(project, baseBranch, prompt, showOutput, chatID, 0)
		if err != nil {
			b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка при выполнении codex: %v", err))
			return
		}

		if showOutput && output != "" {
			// Send formatted output using long message function
			outputMessage := fmt.Sprintf("🤖 Результат codex:\n\n%s", output)
			b.sendLongMessage(chatID, outputMessage)
		}

		if branchName != "" {
			// Changes were made and branch was created
			b.sendMessage(chatID, fmt.Sprintf(`✅ Codex завершён! Создана ветка: %s
🔗 Можете создать Pull Request в TFS для этой ветки.`, branchName))
		}
	}()
}

// handleCodexCommandForTopic handles the /codex command for specific topics in group chats
func (b *Bot) handleCodexCommandForTopic(chatID, topic int64, args string) {
	// Parse arguments: /codex [project_name] [base_branch] [--silent] текстовый_промпт
	parts := strings.Fields(args)
	if len(parts) < 3 {
		b.sendGroupTopicText(int(chatID), int(topic), "Неправильный формат команды. Используйте: /codex [project_name] [base_branch] [--silent] текстовый_промпт\nПример: /codex paygine-integration develop обнови либу common\nИли: /codex paygine-integration develop --silent опиши что на странице")
		return
	}

	projectName := parts[0]
	baseBranch := parts[1]

	// Check for --silent flag (output is shown by default, --silent suppresses it)
	showOutput := true
	promptStartIndex := 2
	if len(parts) > 2 && parts[2] == "--silent" {
		showOutput = false
		promptStartIndex = 3
	}

	if len(parts) < promptStartIndex+1 {
		b.sendGroupTopicText(int(chatID), int(topic), "Неправильный формат команды. Укажите текстовый промпт после параметров.")
		return
	}

	prompt := strings.Join(parts[promptStartIndex:], " ")

	// Check if codex command exists
	if _, err := exec.LookPath("codex"); err != nil {
		b.sendGroupTopicText(int(chatID), int(topic), "❌ Команда 'codex' не найдена в системе. Убедитесь, что codex установлен и доступен в PATH.")
		return
	}

	// Check if OpenAI API key is configured
	if b.config.OpenAIAPIKey == "" {
		b.sendGroupTopicText(int(chatID), int(topic), "❌ OpenAI API ключ не настроен. Обратитесь к администратору.")
		return
	}

	// Check if TFS credentials are configured
	if b.config.TFSUsername == "" || b.config.TFSPassword == "" {
		b.sendGroupTopicText(int(chatID), int(topic), "❌ TFS credentials не настроены. Обратитесь к администратору.")
		return
	} // Build project configuration using template
	projectGitURL := b.buildProjectGitURL(projectName)
	project := ProjectConfig{
		Name:   projectName,
		GitURL: projectGitURL,
	}

	b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("🚀 Запускаю codex для проекта %s на ветке %s...\n📝 Промпт: %s", projectName, baseBranch, prompt)) // Execute codex operation asynchronously
	go func() {
		branchName, output, err := b.executeCodexOperation(project, baseBranch, prompt, showOutput, chatID, topic)
		if err != nil {
			b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf("❌ Ошибка при выполнении codex: %v", err))
			return
		}

		if showOutput && output != "" {
			// Send formatted output using long message function
			outputMessage := fmt.Sprintf("🤖 Результат codex:\n\n%s", output)
			b.sendLongGroupTopicMessage(int(chatID), int(topic), outputMessage)
		}

		if branchName != "" {
			// Changes were made and branch was created
			b.sendGroupTopicText(int(chatID), int(topic), fmt.Sprintf(`✅ Codex завершён! Создана ветка: %s
🔗 Можете создать Pull Request в TFS для этой ветки.`, branchName))
		}
	}()
}

// executeCodexOperation performs the actual codex operation
func (b *Bot) executeCodexOperation(project ProjectConfig, baseBranch, prompt string, showOutput bool, chatID int64, topicID int64) (string, string, error) { // Create temporary directory
	tempDir, err := os.MkdirTemp("", fmt.Sprintf("codex_%s_", project.Name))
	if err != nil {
		return "", "", fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer func() {
		log.Printf("Cleaning up temporary directory: %s", tempDir)
		os.RemoveAll(tempDir) // Clean up
	}()

	log.Printf("Using temporary directory: %s for project %s", tempDir, project.Name) // Clone repository with single branch (faster than full clone but includes all commits for the branch)
	log.Printf("Cloning repository %s to %s (single branch: %s)", project.Name, tempDir, baseBranch)
	cloneStartTime := time.Now()
	if err := b.runGitCommand(tempDir, "clone", "--single-branch", "--branch", baseBranch, project.GitURL, "."); err != nil {
		return "", "", fmt.Errorf("failed to clone repository with branch %s: %w", baseBranch, err)
	}
	cloneDuration := time.Since(cloneStartTime)

	// Calculate and report repository size with download duration
	repoSize, err := b.calculateDirectorySizeMB(tempDir)
	if err != nil {
		log.Printf("Warning: failed to calculate repository size: %v", err)
	} else {
		sizeMessage := fmt.Sprintf("📊 Размер склонированного репозитория %s: %.2f МБ\n⏱️ Время загрузки: %.2f сек",
			project.Name, repoSize, cloneDuration.Seconds())
		log.Printf("Repository size: %.2f MB, Clone duration: %.2f seconds", repoSize, cloneDuration.Seconds())

		// Send size information to chat
		if topicID > 0 {
			// Group chat with topic
			b.sendGroupTopicText(int(chatID), int(topicID), sizeMessage)
		} else {
			// Private chat or group without topic
			b.sendMessage(chatID, sizeMessage)
		}
	}

	// Setup git credentials after cloning
	if err := b.setupGitCredentials(tempDir); err != nil {
		return "", "", fmt.Errorf("failed to setup git credentials: %w", err)
	}

	// Branch should already be checked out since we cloned with --branch
	log.Printf("Repository cloned and checked out to branch: %s", baseBranch)

	// Set up environment and run codex
	log.Printf("Setting up environment and running codex with prompt: %s", prompt)
	codexOutput, err := b.runCodex(tempDir, prompt, showOutput)
	if err != nil {
		return "", "", fmt.Errorf("failed to run codex: %w", err)
	}

	// Add all changes
	log.Printf("Adding changes to git")
	if err := b.runGitCommand(tempDir, "add", "."); err != nil {
		return "", "", fmt.Errorf("failed to add changes: %w", err)
	}

	// Check if there are any changes to commit
	statusOutput, err := b.runGitCommandWithOutput(tempDir, "status", "--porcelain")
	if err != nil {
		return "", "", fmt.Errorf("failed to check git status: %w", err)
	}
	if strings.TrimSpace(statusOutput) == "" {
		// No changes were made, return the output without creating a branch
		log.Printf("No changes were made by codex")
		return "", codexOutput, nil
	}

	// Create new branch with timestamp only if there are changes
	timestamp := time.Now().Unix()
	newBranchName := fmt.Sprintf("codex/%d", timestamp)
	log.Printf("Creating new branch: %s", newBranchName)
	if err := b.runGitCommand(tempDir, "checkout", "-b", newBranchName); err != nil {
		return "", "", fmt.Errorf("failed to create new branch: %w", err)
	}

	// Commit changes
	commitMessage := fmt.Sprintf("Codex prompt: %s", prompt)
	log.Printf("Committing changes with message: %s", commitMessage)
	if err := b.runGitCommand(tempDir, "commit", "-m", commitMessage); err != nil {
		return "", "", fmt.Errorf("failed to commit changes: %w", err)
	}

	// Push new branch
	log.Printf("Pushing branch %s to origin", newBranchName)
	if err := b.runGitCommand(tempDir, "push", "origin", newBranchName); err != nil {
		return "", "", fmt.Errorf("failed to push branch: %w", err)
	}

	log.Printf("Successfully completed codex operation. Created branch: %s", newBranchName)
	return newBranchName, codexOutput, nil
}

// runGitCommand runs a git command in the specified directory
func (b *Bot) runGitCommand(workDir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = workDir
	cmd.Env = os.Environ()

	log.Printf("Running git command: git %s in %s", strings.Join(args, " "), workDir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("Git command failed: git %s\nOutput: %s\nError: %v", strings.Join(args, " "), string(output), err)
		return fmt.Errorf("git command failed: %w", err)
	}

	log.Printf("Git command success: git %s", strings.Join(args, " "))
	return nil
}

// runGitCommandWithOutput runs a git command and returns its output
func (b *Bot) runGitCommandWithOutput(workDir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = workDir
	cmd.Env = os.Environ()

	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("Git command failed: git %s\nOutput: %s\nError: %v", strings.Join(args, " "), string(output), err)
		return "", fmt.Errorf("git command failed: %w", err)
	}

	return string(output), nil
}

// runCodex sets up environment and runs codex command
func (b *Bot) runCodex(workDir, prompt string, showOutput bool) (string, error) {
	// Set up environment
	env := os.Environ()
	// Add OpenAI API key from config
	openaiKey := b.config.OpenAIAPIKey
	if openaiKey == "" {
		return "", fmt.Errorf("OpenAI API key not configured")
	}
	env = append(env, fmt.Sprintf("OPENAI_API_KEY=%s", openaiKey))

	// Add HTTPS_PROXY if configured in environment
	if httpsProxy := os.Getenv("HTTPS_PROXY"); httpsProxy != "" {
		env = append(env, fmt.Sprintf("HTTPS_PROXY=%s", httpsProxy))
	}

	// Check if codex command exists
	_, err := exec.LookPath("codex")
	if err != nil {
		return "", fmt.Errorf("codex command not found in PATH: %w", err)
	}
	// Add instruction to save final answer to file
	enhancedPrompt := fmt.Sprintf("%s\n\nВ конце выполнения обязательно сохрани свой финальный ответ по промпту в файл answer.md в корне проекта.", prompt)

	// Run codex command
	cmd := exec.Command("codex", "--full-auto", "--flex-mode", "--dangerously-auto-approve-everything", "-q", enhancedPrompt)
	cmd.Dir = workDir
	cmd.Env = env

	log.Printf("Running codex in %s with prompt: %s", workDir, enhancedPrompt)

	output, err := cmd.Output()
	if err != nil {
		log.Printf("Codex command failed.\nOutput: %s\nError: %v", string(output), err)
		return "", fmt.Errorf("codex command failed: %w", err)
	}
	log.Printf("Codex command completed successfully")
	log.Printf("Codex output: %s", string(output))

	// Read the answer from answer.md file
	processedOutput, err := b.readAndDeleteAnswerFile(workDir)
	if err != nil {
		log.Printf("Failed to read answer file: %v", err)
		// Fallback to raw output if answer file is not available
		processedOutput = "Не удалось прочитать файл answer.md."
	}

	return processedOutput, nil
}

// readAndDeleteAnswerFile reads the answer from answer.md file and deletes it
func (b *Bot) readAndDeleteAnswerFile(workDir string) (string, error) {
	answerFilePath := filepath.Join(workDir, "answer.md")

	// Check if answer.md file exists
	if _, err := os.Stat(answerFilePath); os.IsNotExist(err) {
		return "", fmt.Errorf("answer.md file not found")
	}

	// Read the file content
	content, err := os.ReadFile(answerFilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read answer.md: %w", err)
	}

	// Delete the file
	if err := os.Remove(answerFilePath); err != nil {
		log.Printf("Warning: failed to delete answer.md file: %v", err)
	} else {
		log.Printf("Successfully read and deleted answer.md file")
	}

	return string(content), nil
}

// CodexMessage represents a single message from codex output
type CodexMessage struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	Arguments  string `json:"arguments"`
	CallID     string `json:"call_id"`
	Name       string `json:"name"`
	Summary    []any  `json:"summary"`
	DurationMs int    `json:"duration_ms"`
	Content    []struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Annotations []any  `json:"annotations"`
	} `json:"content"`
	Role   string `json:"role"`
	Output string `json:"output"`
}

// setupGitCredentials configures git credentials for TFS authentication
func (b *Bot) setupGitCredentials(workDir string) error {
	// Configure git credentials for TFS
	tfsUsername := b.config.TFSUsername
	tfsPassword := b.config.TFSPassword

	if tfsUsername == "" || tfsPassword == "" {
		return fmt.Errorf("TFS credentials not configured")
	}

	// Configure git user for commits
	if err := b.runGitCommand(workDir, "config", "user.name", "Tunnel Fox Bot"); err != nil {
		return fmt.Errorf("failed to set git user name: %w", err)
	}

	if err := b.runGitCommand(workDir, "config", "user.email", "tunnel-fox-bot@users.noreply.github.com"); err != nil {
		return fmt.Errorf("failed to set git user email: %w", err)
	}

	// Setup credential helper to store credentials
	if err := b.runGitCommand(workDir, "config", "credential.helper", "store"); err != nil {
		return fmt.Errorf("failed to set credential helper: %w", err)
	}

	return nil
}

// calculateDirectorySizeMB calculates the total size of a directory in megabytes
func (b *Bot) calculateDirectorySizeMB(dirPath string) (float64, error) {
	var totalSize int64

	err := filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			// Skip files that can't be accessed
			return nil
		}
		if !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})

	if err != nil {
		return 0, fmt.Errorf("failed to calculate directory size: %w", err)
	}

	// Convert bytes to megabytes
	sizeMB := float64(totalSize) / (1024 * 1024)
	return sizeMB, nil
}
