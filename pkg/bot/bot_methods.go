package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3" // SQLite driver
)

// sendMonospaceMessageWithRefresh sends a text message formatted as monospace/code block with refresh button
func (b *Bot) sendMonospaceMessageWithRefresh(chatID int64, text, jobPath, buildNumber string) {
	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("```\n%s\n```", text))
	msg.ParseMode = tgbotapi.ModeMarkdown

	// Add refresh button
	refreshButton := tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", fmt.Sprintf("refresh_console:%s:%s", jobPath, buildNumber))
	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(refreshButton),
	)
	msg.ReplyMarkup = keyboard

	_, err := b.api.Send(msg)
	if err != nil {
		// If there's a Markdown parsing error, try sending as plain text
		if strings.Contains(err.Error(), "can't parse entities") ||
			strings.Contains(err.Error(), "Bad Request") {
			log.Printf("Markdown parsing error, sending as plain text: %v", err)
			msg.ParseMode = ""
			msg.Text = text
			_, plainErr := b.api.Send(msg)
			if plainErr != nil {
				log.Printf("Error sending plain text message: %v", plainErr)
			}
		} else {
			log.Printf("Error sending message: %v", err)
		}
	}
}

// sendMonospaceMessage sends a text message formatted as monospace/code block
func (b *Bot) sendMonospaceMessage(chatID int64, text string) {
	b.sendMessage(chatID, fmt.Sprintf("```\n%s\n```", text))
}

// splitStringByMaxLength splits a string into chunks of maximum length
func splitStringByMaxLength(s string, maxLength int) []string {
	if len(s) <= maxLength {
		return []string{s}
	}

	var chunks []string
	runes := []rune(s)

	for i := 0; i < len(runes); i += maxLength {
		end := i + maxLength
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[i:end]))
	}

	return chunks
}

// isUserAllowed checks if a user is allowed to use the bot
func (b *Bot) isUserAllowed(username string) bool {
	return b.allowedUsers[username]
}

// sendMessage sends a message to the specified chat
func (b *Bot) sendMessage(chatID int64, text string) {
	// Всегда вызываем метод с клавиатурой истории вместо прямой отправки
	b.sendMessageWithHistoryKeyboardInternal(chatID, text)
}

// getParentPath returns the parent path of a given path
func getParentPath(path string) string {
	path = strings.TrimRight(path, "/")
	lastSlash := strings.LastIndex(path, "/")
	if lastSlash == -1 {
		return "" // Return root if no slashes found
	}
	return path[:lastSlash]
}

// filterConsoleOutput filters console output to only include lines containing any of the specified keywords
func (b *Bot) filterConsoleOutput(output string, keywords []string) string {
	if len(keywords) == 0 {
		return output
	}

	var filteredLines []string
	lines := strings.Split(output, "\n")

	for _, line := range lines {
		for _, keyword := range keywords {
			if strings.Contains(strings.ToLower(line), strings.ToLower(keyword)) {
				filteredLines = append(filteredLines, line)
				break // Move on to the next line once we found a match
			}
		}
	}

	return strings.Join(filteredLines, "\n")
}

// sendGroupTopicText sends a notification to a specific group topic
func (b *Bot) sendGroupTopicText(chatID int, topicId int, text string) {

	// Create the URL for Telegram's sendMessage API endpoint
	baseURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", b.config.TelegramToken)

	// Create the request body
	payload := map[string]interface{}{
		"chat_id":           chatID,
		"message_thread_id": topicId,
		"text":              text,
	}

	// Convert payload to JSON
	jsonData, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Error marshaling JSON for topic notification: %v", err)
		return
	}

	// Create HTTP request
	req, err := http.NewRequest("POST", baseURL, bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error creating request for topic notification: %v", err)
		return
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Error sending topic notification: %v", err)
		return
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("Error from Telegram API (status %d): %s", resp.StatusCode, string(body))
		return
	}

	log.Printf("Successfully sent notification to chat %d, topic %d", chatID, topicId)

}

// sendGroupTopicFile sends a file to a specific group topic
func (b *Bot) sendGroupTopicFile(chatID int, topicId int, content string, filename string) {
	// Create a temporary file
	tempFile, err := ioutil.TempFile("", "telegram-file-*.txt")
	if err != nil {
		log.Printf("Error creating temporary file: %v", err)
		return
	}
	defer func() {
		tempFile.Close()
		os.Remove(tempFile.Name()) // Clean up the temporary file
	}()

	// Write the content to the file
	if _, err := tempFile.WriteString(content); err != nil {
		log.Printf("Error writing to temporary file: %v", err)
		return
	}

	// Close the file to ensure all data is written
	if err := tempFile.Close(); err != nil {
		log.Printf("Error closing temporary file: %v", err)
		return
	}

	// Reopen the file for reading
	fileToSend, err := os.Open(tempFile.Name())
	if err != nil {
		log.Printf("Error reopening temporary file: %v", err)
		return
	}
	defer fileToSend.Close()

	// Create the URL for Telegram's sendDocument API endpoint
	baseURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendDocument", b.config.TelegramToken)

	// Create a multipart form data request
	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)

	// Add chat_id field
	err = writer.WriteField("chat_id", fmt.Sprintf("%d", chatID))
	if err != nil {
		log.Printf("Error adding chat_id to form: %v", err)
		return
	}

	// Add message_thread_id field
	err = writer.WriteField("message_thread_id", fmt.Sprintf("%d", topicId))
	if err != nil {
		log.Printf("Error adding message_thread_id to form: %v", err)
		return
	}

	// Add caption field (optional)
	caption := fmt.Sprintf("Файл (размер: %.2f KB)", float64(len(content))/1024)
	err = writer.WriteField("caption", caption)
	if err != nil {
		log.Printf("Error adding caption to form: %v", err)
		return
	}

	// Add the file
	part, err := writer.CreateFormFile("document", filename)
	if err != nil {
		log.Printf("Error creating form file: %v", err)
		return
	}

	_, err = io.Copy(part, fileToSend)
	if err != nil {
		log.Printf("Error copying file to form: %v", err)
		return
	}

	// Close the writer
	err = writer.Close()
	if err != nil {
		log.Printf("Error closing multipart writer: %v", err)
		return
	}

	// Create HTTP request
	req, err := http.NewRequest("POST", baseURL, &requestBody)
	if err != nil {
		log.Printf("Error creating request for topic file: %v", err)
		return
	}

	// Set headers
	req.Header.Set("Content-Type", writer.FormDataContentType())

	// Send the request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Error sending topic file: %v", err)
		return
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		log.Printf("Error from Telegram API (status %d): %s", resp.StatusCode, string(body))
		return
	}

	log.Printf("Successfully sent file to chat %d, topic %d", chatID, topicId)
}

// sendJobSuccessNotifications sends notifications about successful job start to all configured group topics
func (b *Bot) sendJobSuccessNotifications(jobPath string, params map[string]string) {
	// Check if any group topics are configured
	if len(b.config.GroupTopics) == 0 {
		log.Println("No group topics configured for notifications")
		return
	}

	// Build the notification message
	var message strings.Builder
	message.WriteString(fmt.Sprintf("🚀 Джоба запущена: %s\n", jobPath))

	if len(params) > 0 {
		message.WriteString("\nПараметры:\n")
		for name, value := range params {
			message.WriteString(fmt.Sprintf("• %s: %s\n", name, value))
		}
	}

	// Try to get commit information
	serviceName, branch := extractServiceAndBranch(jobPath, params)
	if serviceName != "" && branch != "" {
		// Try to get last commit info from TFS
		commitInfo, err := b.tfs.GetLastCommit("PROJECT", serviceName, branch)
		if err == nil && commitInfo != nil {
			message.WriteString(fmt.Sprintf("\n📝 Последний коммит:\n"))
			message.WriteString(fmt.Sprintf("• Сообщение: %s\n", commitInfo.Comment))
		} else {
			log.Printf("Could not get commit info for %s/%s: %v", serviceName, branch, err)
		}
	}

	// Send to each configured topic
	for topicId, chatID := range b.config.GroupTopics {
		log.Printf("Sending notification to topic %d (chat ID: %d)", topicId, chatID)
		// The chat ID is also the group ID where the topic belongs
		// The topic ID is stored as the value in the GroupTopics map
		b.sendGroupTopicText(chatID, topicId, message.String())
	}
}

// checkPendingPRs checks all pending PRs and sends notifications
func (b *Bot) checkPendingPRs() {
	log.Println("Checking pending pull requests")

	// Get all pending PRs
	prs, err := b.db.GetPendingPullRequests()
	if err != nil {
		log.Printf("Error getting pending PRs: %v", err)
		return
	}

	log.Printf("Found %d pending pull requests", len(prs))

	for _, pr := range prs {

		// Check if PR is approved
		isApproved, err := b.tfs.CheckPullRequestApproved(pr.ProjectName, pr.RepoName, pr.PRID)
		if err != nil {
			log.Printf("Error checking PR approval status: %v", err)
			continue
		}

		// If approved, update status and notify user
		if isApproved {
			log.Printf("PR %s is now approved", pr.PRID)

			// Update PR status in the database
			err = b.db.UpdatePullRequestStatus(pr.ID, PR_STATUS_APPROVED)
			if err != nil {
				log.Printf("Error updating PR status: %v", err)
				continue
			}

			// Send notification to the user who queued the PR
			approvalMessage := fmt.Sprintf("✅ Ваш пулл-реквест одобрен!\n\n📎 %s\n\n🔗 %s", pr.Title, pr.URL)
			b.sendMessage(pr.ChatID, approvalMessage)
		} else {

			// Only check PRs that haven't been checked in the last hour
			timeSinceLastCheck := time.Since(pr.LastChecked)
			if timeSinceLastCheck < 1*time.Hour {
				log.Printf("Skipping PR %s, last checked %s ago (less than 1 hour)",
					pr.PRID, formatDuration(timeSinceLastCheck))
				continue
			}

			log.Printf("Checking PR %s, last checked %s ago", pr.PRID, formatDuration(timeSinceLastCheck))

			// Always update the LastChecked time
			pr.LastChecked = time.Now()

			// PR is still pending, update LastChecked time in db
			err = b.db.UpdatePullRequestLastChecked(pr.ID, time.Now())
			if err != nil {
				log.Printf("Error updating PR last checked time: %v", err)
				continue
			}

			// Check for unresolved comments in the PR
			comments, err := b.tfs.GetPullRequestComments(pr.ProjectName, pr.RepoName, pr.PRID)
			if err != nil {
				log.Printf("Error getting PR comments: %v", err)
				// Continue with normal flow if we can't get comments
			} else {
				// Check if there are any unresolved comments
				hasUnresolvedComments := false
				for _, thread := range comments {
					if !thread.IsResolved {
						hasUnresolvedComments = true
						break
					}
				}

				// If there are unresolved comments, notify the user instead of sending reminders
				if hasUnresolvedComments {
					log.Printf("PR %s has unresolved comments, notifying user instead of sending reminders", pr.PRID)
					unresolvedMessage := fmt.Sprintf("❗ В вашем пулл-реквесте есть незарезолвленные комментарии\n\n📎 %s\n\n💬 Пожалуйста, зарезолвьте все комментарии в ПР\n\n🔗 %s", pr.Title, pr.URL)
					b.sendMessage(pr.ChatID, unresolvedMessage)
					continue // Skip sending reminders to queue topics
				}
			}

			// Send reminder notification
			waitingTime := time.Since(pr.CreatedAt).Round(time.Minute)
			log.Printf("PR %s still pending, waiting for %s", pr.PRID, formatDuration(waitingTime))

			// Send notification to reminder topics if PR has been waiting for more than 2 hours
			if waitingTime > 2*time.Hour {
				for topicId, chatID := range b.config.PullRequestQueueTopics {
					reminderMessage := fmt.Sprintf("%s\n\n⏳ Напоминание о пулл-реквесте\n\n📎 %s\n\n👤 Ожидает рассмотрения уже %s\n\n🔗 %s",
						strings.Join(b.config.MentionedUsers, " "),
						pr.Title,
						formatDuration(waitingTime),
						pr.URL)
					b.sendGroupTopicText(chatID, topicId, reminderMessage)
				}
			}
		}
	}
}

// aiReviewPullRequest performs an AI-powered review of a pull request using
func (b *Bot) aiReviewPullRequest(chatID int64, messageId int, url string) {
	// Check if URL is provided
	if url == "" {
		log.Println("No URL provided for AI review")
		return
	}

	// Check if the pull request has already been AI reviewed
	exists, err := b.db.CheckAIReviewExists(url)
	if err != nil {
		log.Printf("Error checking if PR exists in AI reviews database: %v", err)
		return
	}

	if exists {
		log.Printf("PR %s has already been AI reviewed", url)
		return
	}

	b.setMessageReaction(chatID, messageId, "👀")

	// Extract pull request ID from URL
	prID := extractPullRequestID(url)
	if prID == "" {
		log.Printf("Не удалось извлечь ID пулл-реквеста из URL: %s", url)
		return
	}

	// Extract repo info from URL
	project, repoName := extractRepoInfo(url)
	if repoName == "" {
		log.Printf("Не удалось извлечь информацию о репозитории из URL: %s", url)
		return
	}

	// Add this PR to the AI reviews database to track that it has been reviewed
	prInfo, err := b.tfs.GetPullRequestInfo(project, repoName, prID)
	if err != nil {
		log.Printf("Error getting PR info for database: %v", err)
		return
	} else {
		// Create AI review record
		review := &AIReview{
			URL:         url,
			Title:       prInfo.Title,
			ProjectName: project,
			RepoName:    repoName,
			PRID:        prID,
			ChatID:      chatID,
			ReviewedAt:  time.Now(),
		}

		// Save to AI reviews database
		err = b.db.SaveAIReview(review)
		if err != nil {
			log.Printf("Error saving reviewed PR to AI reviews database: %v", err)
			return
		}
	}

	// 1. Get pull request details including files changed
	fileChanges, err := b.tfs.GetPullRequestChanges(project, repoName, prID)
	if err != nil {
		log.Printf("Error getting PR changes: %v", err)
		return
	}

	// Check if there are any changes
	if len(fileChanges) == 0 {
		log.Printf("No file changes found for PR %s", prID)
		return
	}

	// 2. Analyze changes using OpenAI
	wasReview, _, err := b.analyzeChangesWithGPT(project, repoName, prID, fileChanges)
	if err != nil {
		log.Printf("Error analyzing changes with OpenAI: %v", err)
		return
	}

	if !wasReview {
		log.Printf("No review comments were made for PR %s", prID)
		return
	}

	b.setMessageReaction(chatID, messageId, "✍")

	// for topicId, chatID := range b.config.PullRequestQueueTopics {
	// 	b.sendGroupTopicText(chatID, topicId, fmt.Sprintf("✅ AI ревью успешно завершено!\n\n💬 Комментарии добавлены в пулл-реквест\n\n🔗 %s", url))
	// }
}

// analyzeChangesWithGPT sends code changes to OpenAI API for review
func (b *Bot) analyzeChangesWithGPT(project, repoName, prID string, changes []PullRequestChange) (bool, string, error) {

	reviewWas := false

	prompt := ""

	// Add each file change to the context
	for _, change := range changes {
		if strings.TrimSpace(change.Content) == "" {
			continue // Skip empty changes
		}

		prompt += "\nфайл: " + change.Item.Path + "\n" + change.Content
	}

	response, err := b.callOpenAIAPI(prompt)
	if err != nil {
		fmt.Println("gpt error: " + err.Error())
	} else {
		_, err = b.tfs.AddPullRequestComment(project, repoName, prID, response)
		if err != nil {
			log.Printf("Error posting comment to PR: %v", err)
		}
		reviewWas = true
	}

	return reviewWas, "", nil
}

// callOpenAIAPI makes a request to OpenAI API using gpt-5-nano model in flex mode
func (b *Bot) callOpenAIAPI(prompt string) (string, error) {
	// Check if OpenAI API credentials are configured
	if b.config.OpenAIAPIKey == "" {
		return "", fmt.Errorf("не настроен OpenAI API Key (отсутствует API_KEY)")
	}

	// OpenAI API endpoint
	apiURL := "https://api.openai.com/v1/chat/completions"

	hint := `
Проанализируй изменения в этом Pull Request.  

Требования к ответу:  
1. Формат: только в Markdown, с читаемыми списками, подзаголовками и выделениями.  
2. Объем: максимум 2000 символов.  
3. Стиль: лаконично, по делу, без лишних слов.  

Структура ответа:  
1. **Краткая оценка изменений** – что сделано, в двух-трёх предложениях.  
2. **Критические замечания** – укажи только действительно важные проблемы, которые могут сломать логику, безопасность или производительность.  
   - Не комментируй мелочи, тривиальные стилистические вещи и конфигурационные файлы.  
   - Если проблем нет, явно напиши: *"Критических проблем не обнаружено."*  
3. **Итоговая оценка PR** – одна из трёх:  
   - ✅ Одобрено  
   - ⚠️ Требует доработки  
   - ❌ Серьёзные проблемы  
	`

	// Prepare the request body
	requestBody := map[string]interface{}{
		"model": "gpt-5-mini",
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": hint,
			},
			{
				"role":    "user",
				"content": prompt,
			},
		},
		"max_completion_tokens": 2000,
		"reasoning_effort":      "low",
	}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return "", fmt.Errorf("error marshaling request body: %w", err)
	}

	// Create HTTP client with timeout (no hardcoded proxy)
	client := &http.Client{
		Timeout: 120 * time.Second, // Longer timeout for LLM processing
	}

	// Create the HTTP request
	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("error creating request: %w", err)
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", b.config.OpenAIAPIKey))

	// Send the request
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("error sending request to OpenAI API: %w", err)
	}
	defer resp.Body.Close()

	// Check response status
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("OpenAI API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse the response
	var responseBody struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&responseBody); err != nil {
		return "", fmt.Errorf("error parsing response: %w", err)
	}

	// Check if we have choices in the response
	if len(responseBody.Choices) == 0 {
		return "", fmt.Errorf("no response choices from OpenAI API")
	}

	// Return the content from the first choice
	return responseBody.Choices[0].Message.Content, nil
}

// Helper functions for time formatting
func formatTime(t time.Time) string {
	return t.Format("02.01.2006 15:04")
}

func formatDuration(d time.Duration) string {
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60

	if hours > 0 {
		return fmt.Sprintf("%d ч %d мин", hours, minutes)
	}
	return fmt.Sprintf("%d мин", minutes)
}

// extractPullRequestID extracts the pull request ID from a TFS URL
func extractPullRequestID(url string) string {
	// Example URL: https://your-tfs-server.com/DefaultCollection/PROJECT/_git/repo/pullrequest/12345
	parts := strings.Split(url, "/pullrequest/")
	if len(parts) != 2 {
		return ""
	}

	// Remove any query parameters
	idPart := strings.Split(parts[1], "?")[0]
	return idPart
}

// extractRepoInfo extracts the repository information from a TFS URL
func extractRepoInfo(url string) (string, string) {
	// Example URL: https://your-tfs-server.com/DefaultCollection/PROJECT/_git/repo/pullrequest/12345
	repoPattern := regexp.MustCompile(`/DefaultCollection/([^/]+)/_git/([^/]+)/`)
	matches := repoPattern.FindStringSubmatch(url)

	if len(matches) >= 3 {
		project := matches[1]  // e.g., "PROJECT"
		repoName := matches[2] // e.g., "repository"
		return project, repoName
	}

	return "", ""
}

// deleteAIReview deletes an AI review record by ID
func (b *Bot) deleteAIReview(chatID int64, args string) {
	// Try to parse the ID from arguments
	id, err := strconv.ParseInt(strings.TrimSpace(args), 10, 64)
	if err != nil {
		log.Printf("Error parsing AI review ID: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка: ID должен быть числом. Пример: /ai_delete 123"))
		return
	}

	// Delete the record from the database
	err = b.db.DeleteAIReview(id)
	if err != nil {
		log.Printf("Error deleting AI review from database: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("❌ Ошибка при удалении записи из базы данных: %v", err))
		return
	}

	// Send success message
	b.sendMessage(chatID, fmt.Sprintf("✅ Запись AI ревью с ID %d успешно удалена из базы данных.", id))
}

// handleReactCommand handles the /react command for setting reactions on messages
func (b *Bot) handleReactCommand(chatID int64, args string, msg *tgbotapi.Message) {
	if args == "" {
		b.sendMessageWithHistoryKeyboard(chatID, "Использование: /react <emoji> - добавить реакцию на предыдущее сообщение\nПример: /react 👍\nИли ответьте на сообщение командой /react <emoji>")
		return
	}

	// Проверяем, является ли это ответом на сообщение
	if msg.ReplyToMessage != nil {
		// Если это ответ на сообщение, ставим реакцию на то сообщение
		err := b.setMessageReaction(chatID, msg.ReplyToMessage.MessageID, args)
		if err != nil {
			b.sendMessage(chatID, fmt.Sprintf("Ошибка при установке реакции: %v", err))
			return
		}
		b.sendMessage(chatID, fmt.Sprintf("Реакция %s добавлена!", args))
	} else {
		// Если это не ответ, пытаемся поставить реакцию на предыдущее сообщение
		// Для этого можно использовать MessageID текущего сообщения минус 1
		// Но это не всегда работает, так как ID могут быть не последовательными
		b.sendMessage(chatID, "Для установки реакции ответьте на сообщение командой /react <emoji>")
	}
}

// queuePullRequest adds a pull request to the database for monitoring
func (b *Bot) queuePullRequest(chatID int64, url string) {
	// Check if URL is provided
	if url == "" {
		b.sendMessage(chatID, "Пожалуйста, укажите URL пулл-реквеста: /queue_pr <url>")
		return
	}

	b.sendMessage(chatID, fmt.Sprintf("Обработка запроса на добавление пулл-реквеста в очередь: %s", url))

	// Extract pull request ID from URL
	prID := extractPullRequestID(url)
	if prID == "" {
		b.sendMessage(chatID, "Не удалось извлечь ID пулл-реквеста из URL. Убедитесь, что URL имеет правильный формат TFS")
		return
	}

	// Extract repo info from URL
	project, repoName := extractRepoInfo(url)
	if repoName == "" {
		b.sendMessage(chatID, "Не удалось извлечь информацию о репозитории из URL.")
		return
	}

	// Get pull request information from TFS
	prInfo, err := b.tfs.GetPullRequestInfo(project, repoName, prID)
	if err != nil {
		log.Printf("Error getting PR info: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при получении информации о пулл-реквесте: %v", err))
		return
	}

	// Create a new PullRequest record
	creationTime, err := time.Parse(time.RFC3339, prInfo.CreationDate)
	if err != nil {
		creationTime = time.Now() // Fallback to current time if parsing fails
	}

	pr := &PullRequest{
		URL:         url,
		Title:       prInfo.Title,
		ProjectName: project,
		RepoName:    repoName,
		PRID:        prID,
		Status:      PR_STATUS_PENDING,
		ChatID:      chatID,
		CreatedAt:   creationTime,
		LastChecked: time.Now(),
	}

	// Save to database
	err = b.db.SavePullRequest(pr)
	if err != nil {
		log.Printf("Error saving PR to database: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при сохранении пулл-реквеста в базу данных: %v", err))
		return
	}

	b.sendMessage(chatID, fmt.Sprintf("✅ Пулл-реквест добавлен в очередь для автоматического мониторинга!\n\nТекущий статус: PENDING\nНазвание: %s\nСоздан: %s",
		prInfo.Title,
		formatTime(creationTime)))

	// Send notification about the queued PR to appropriate topics
	waitingTime := time.Since(creationTime).Round(time.Minute)
	for topicId, chatID := range b.config.PullRequestQueueTopics {
		notificationMessage := fmt.Sprintf("%s\n\n🔄 Пулл-реквест добавлен в очередь на одобрение\n\n📎 %s\n\n👤 Ожидает рассмотрения уже %s\n\n🔗 %s",
			strings.Join(b.config.MentionedUsers, " "),
			prInfo.Title,
			formatDuration(waitingTime),
			url)
		b.sendGroupTopicText(chatID, topicId, notificationMessage)
	}
}

// removePullRequest removes a pull request from the queue by URL
func (b *Bot) removePullRequest(chatID int64, url string) {
	if url == "" {
		b.sendMessage(chatID, "Пожалуйста, укажите URL пулл-реквеста: /remove_pr <url>")
		return
	}

	prID := extractPullRequestID(url)
	if prID == "" {
		b.sendMessage(chatID, "Не удалось извлечь ID пулл-реквеста из URL. Убедитесь, что URL имеет правильный формат TFS")
		return
	}

	err := b.db.DeletePullRequestByPRID(prID)
	if err != nil {
		b.sendMessage(chatID, "Ошибка при удалении пулл-реквеста из очереди: "+err.Error())
		return
	}
	b.sendMessage(chatID, "✅ Пулл-реквест удалён из очереди!")
}

// removeDuplicatePRs removes duplicate pull requests by pr_id
func (b *Bot) removeDuplicatePRs(chatID int64) {
	b.sendMessage(chatID, "🔍 Поиск дубликатов пулл-реквестов...")

	deletedCount, err := b.db.RemoveDuplicatePRs()
	if err != nil {
		b.sendMessage(chatID, "❌ Ошибка при удалении дубликатов: "+err.Error())
		return
	}

	if deletedCount == 0 {
		b.sendMessage(chatID, "✅ Дубликаты не найдены. База данных чистая!")
	} else {
		b.sendMessage(chatID, fmt.Sprintf("✅ Удалено %d дубликатов пулл-реквестов", deletedCount))
	}
}

// listUserPRs lists all pull requests for the current user
func (b *Bot) listUserPRs(chatID int64) {
	b.sendMessage(chatID, "Получение списка ваших пулл-реквестов из базы данных...")

	// Get pending pull requests for this chat
	prs, err := b.db.GetPendingPullRequestsByChat(chatID)
	if err != nil {
		log.Printf("Error getting PRs from database: %v", err)
		b.sendMessage(chatID, fmt.Sprintf("Ошибка при получении данных из базы: %v", err))
		return
	}

	if len(prs) == 0 {
		b.sendMessage(chatID, "У вас пока нет отслеживаемых пулл-реквестов.")
		return
	}

	var sb strings.Builder
	sb.WriteString("📋 Ваши пулл-реквесты в статусе PENDING:\n\n")

	for i, pr := range prs {
		waitingTime := time.Since(pr.CreatedAt).Round(time.Minute)
		sb.WriteString(fmt.Sprintf("%d. 📎 %s\n", i+1, pr.Title))
		sb.WriteString(fmt.Sprintf("   👤 Ожидает рассмотрения: %s\n", formatDuration(waitingTime)))
		sb.WriteString(fmt.Sprintf("   🔗 %s\n\n", pr.URL))
	}

	b.sendMessage(chatID, sb.String())
}

// StartPRScheduler starts a scheduler that periodically checks pending PRs
func (b *Bot) StartPRScheduler() {
	// Start the scheduler in a new goroutine
	go func() {
		log.Println("Starting PR scheduler")

		// Check every 10 minutes to reduce delay, but only notify if an hour has passed
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()

		// Run the check immediately when starting
		b.checkPendingPRs()

		for range ticker.C {
			// Load Moscow timezone
			moscowLocation, err := time.LoadLocation("Europe/Moscow")
			if err != nil {
				log.Printf("Error loading Moscow timezone: %v, using local time", err)
				moscowLocation = time.Local
			}

			// Get current time in Moscow
			nowMoscow := time.Now().In(moscowLocation)

			// Check if it's a weekday
			isWeekday := nowMoscow.Weekday() != time.Saturday && nowMoscow.Weekday() != time.Sunday

			// Check if it's between 8:00 and 21:00 (9 PM)
			hour := nowMoscow.Hour()
			isBusinessHours := hour >= 8 && hour < 21

			// Only run the check during business hours on weekdays
			if isWeekday && isBusinessHours {
				log.Printf("Running scheduled PR check at %s Moscow time", nowMoscow.Format("15:04"))
				b.checkPendingPRs()
			} else {
				log.Printf("Skipping PR check - outside of business hours (Moscow time: %s, Weekday: %v)",
					nowMoscow.Format("15:04 Mon"),
					nowMoscow.Weekday())
			}
		}
	}()
}
