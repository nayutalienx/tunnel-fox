package main

import (
	"encoding/json"
	"io/ioutil"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tunnel-fox/tunnel-fox/config"
	"github.com/tunnel-fox/tunnel-fox/pkg/bot"
	"github.com/tunnel-fox/tunnel-fox/pkg/jenkins"
)

type InitRequest struct {
	TelegramToken string `json:"telegram_token"`
}

type InitResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func main() {
	// Получаем конфигурацию прямо из кода
	cfg := config.GetConfig()

	// Полностью отключаем логи
	log.SetOutput(ioutil.Discard)

	// Создаем HTTP сервер для инициализации
	http.HandleFunc("/init", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "", http.StatusMethodNotAllowed)
			return
		}

		var req InitRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			response := InitResponse{Success: false, Message: "1"}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(response)
			return
		}

		if req.TelegramToken == "" {
			response := InitResponse{Success: false, Message: "0"}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(response)
			return
		}

		// Инициализируем конфигурацию
		cfg.Initialize(req.TelegramToken)

		response := InitResponse{Success: true, Message: "OK"}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	})

	http.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		status := map[string]interface{}{
			"initialized": cfg.IsInitialized(),
			"timestamp":   time.Now().Unix(),
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(status)
	})

	// Запускаем HTTP сервер в отдельной goroutine
	go func() {
		if err := http.ListenAndServe(":8081", nil); err != nil {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Ждем инициализации перед запуском бота
	for !cfg.IsInitialized() {
		time.Sleep(1 * time.Second)
	}

	// Create Jenkins client
	jenkinsClient := jenkins.NewJenkinsClient(cfg)

	// Create and start Telegram bot
	telegramBot, err := bot.NewBot(cfg, jenkinsClient)
	if err != nil {
		log.Fatalf("Failed to create Telegram bot: %v", err)
	}

	// Initialize V2Ray server configuration
	log.Println("Initializing V2Ray server...")
	// V2Ray server will be started manually through bot commands

	// Start the PR scheduler to periodically check pending pull requests
	telegramBot.StartPRScheduler()
	log.Println("PR scheduler started")

	// Handle graceful shutdown
	go func() {
		// Set up channel to listen for termination signals
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

		// Wait for termination signal
		<-sigChan
		log.Println("Received termination signal, shutting down...")

		// Gracefully stop the bot and cleanup resources
		telegramBot.Stop()

		os.Exit(0)
	}()

	log.Println("Jenkins Telegram Bot is starting...")
	if err := telegramBot.Start(); err != nil {
		log.Fatalf("Bot error: %v", err)
	}
}
