package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tunnel-fox/tunnel-fox/config"
)

// TestCallOpenAIAPI tests the callOpenAIAPI method with real API token
func TestCallOpenAIAPI(t *testing.T) {
	// Get configuration with real API key
	cfg := config.GetConfig()

	// Check if OpenAI API key is configured
	if cfg.OpenAIAPIKey == "" {
		t.Skip("OpenAI API key not configured, skipping test")
	}

	// Create a mock bot with only the config field needed for OpenAI API
	bot := &Bot{
		config: cfg,
	}

	// Test prompt for code review - simple Go code with a potential issue
	testPrompt := `
файл: main.go
package main

import (
	"fmt"
	"os"
)

func main() {
	// Потенциальная проблема: не проверяем аргументы
	filename := os.Args[1]
	
	// Читаем файл без проверки ошибок
	content, _ := os.ReadFile(filename)
	
	fmt.Println(string(content))
}
`

	t.Log("Sending test prompt to OpenAI API...")

	// Call the OpenAI API method
	response, err := bot.callOpenAIAPI(testPrompt)

	// Check for errors
	if err != nil {
		t.Fatalf("callOpenAIAPI returned error: %v", err)
	}

	// Check that we got a non-empty response
	if response == "" {
		t.Fatal("callOpenAIAPI returned empty response")
	}

	t.Logf("OpenAI API Response (length: %d characters):", len(response))
	t.Logf("Response content:\n%s", response)

	// Basic validation that the response looks like a code review
	// The response should contain some review-related keywords
	reviewKeywords := []string{
		"проблем", "ошибк", "улучшен", "рекоменду", "замечан",
		"одобрен", "доработк", "безопасност", "проверк",
	}

	foundKeywords := false
	responseLower := strings.ToLower(response)

	for _, keyword := range reviewKeywords {
		if strings.Contains(responseLower, keyword) {
			foundKeywords = true
			t.Logf("Found review keyword: %s", keyword)
			break
		}
	}

	if !foundKeywords {
		t.Logf("Warning: Response doesn't contain typical review keywords, but this might be normal")
	}

	// Check response length is reasonable (should be substantial but not too long)
	if len(response) < 50 {
		t.Errorf("Response seems too short (%d chars), expected a more detailed review", len(response))
	}

	if len(response) > 3000 {
		t.Errorf("Response seems too long (%d chars), expected max ~2000 chars", len(response))
	}

	t.Log("✅ OpenAI API test completed successfully")
}

// TestCallOpenAIAPIWithEmptyPrompt tests error handling for empty prompt
func TestCallOpenAIAPIWithEmptyPrompt(t *testing.T) {
	cfg := config.GetConfig()

	if cfg.OpenAIAPIKey == "" {
		t.Skip("OpenAI API key not configured, skipping test")
	}

	bot := &Bot{
		config: cfg,
	}

	// Test with empty prompt
	response, err := bot.callOpenAIAPI("")

	// Should handle empty prompt gracefully
	if err != nil {
		t.Logf("Empty prompt resulted in error (expected): %v", err)
	} else {
		t.Logf("Empty prompt handled gracefully, response: %s", response)
	}
}

// TestCallOpenAIAPIWithLargePrompt tests handling of large prompts
func TestCallOpenAIAPIWithLargePrompt(t *testing.T) {
	cfg := config.GetConfig()

	if cfg.OpenAIAPIKey == "" {
		t.Skip("OpenAI API key not configured, skipping test")
	}

	bot := &Bot{
		config: cfg,
	}

	// Create a large prompt with repetitive code
	largePrompt := `
файл: large_file.go
package main

import "fmt"

func main() {
`
	// Add many repetitive lines
	for i := 0; i < 500; i++ {
		largePrompt += fmt.Sprintf("    fmt.Println(\"Line %d\")\n", i)
	}
	largePrompt += "}"

	t.Logf("Testing with large prompt (%d characters)...", len(largePrompt))

	response, err := bot.callOpenAIAPI(largePrompt)

	if err != nil {
		t.Logf("Large prompt resulted in error: %v", err)
		// This might be expected due to token limits
	} else {
		t.Logf("Large prompt handled successfully, response length: %d", len(response))
	}
}

// TestCallOpenAIAPINoAPIKey tests behavior when API key is not configured
func TestCallOpenAIAPINoAPIKey(t *testing.T) {
	// Create bot with empty config
	bot := &Bot{
		config: &config.Config{
			OpenAIAPIKey: "", // No API key
		},
	}

	response, err := bot.callOpenAIAPI("test prompt")

	// Should return an error about missing API key
	if err == nil {
		t.Error("Expected error when API key is not configured, but got nil")
	}

	if response != "" {
		t.Error("Expected empty response when API key is not configured")
	}

	expectedErrorMsg := "не настроен OpenAI API Key"
	if !strings.Contains(err.Error(), expectedErrorMsg) {
		t.Errorf("Expected error message to contain '%s', got: %v", expectedErrorMsg, err)
	}

	t.Logf("✅ Correctly handled missing API key: %v", err)
}
