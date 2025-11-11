package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	logLevel = os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "INFO" // デフォルト
	}
	log.Printf("[INFO] Log level: %s", logLevel)

	botToken = os.Getenv("SLACK_BOT_TOKEN")
	signingSecret := os.Getenv("SLACK_SIGNING_SECRET")
	if botToken == "" || signingSecret == "" {
		log.Fatal("[FATAL] Environment variables SLACK_BOT_TOKEN and SLACK_SIGNING_SECRET are required")
	}

    var err error
    routesPath := os.Getenv("ROUTES_PATH")
    if routesPath == "" {
        routesPath = "routes.yaml"
    }
    cfg, err = loadRoutes(routesPath)
    if err != nil {
        log.Fatalf("[FATAL] Failed to load routes file %q: %v", routesPath, err)
    }
    logInfo("Loaded %d link entries from %s", len(cfg.Links), routesPath)

	eventIDCache = NewEventIDCache(eventIDCacheSize)

	// 定期的に期限切れエントリをクリーンアップ
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			eventIDCache.CleanExpired()
		}
	}()

	// Slack API用の専用クライアント（コネクションプール最適化 + TLS調整）
	slackClient = &http.Client{
		Timeout: slackAPITimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          maxIdleConns,
			MaxIdleConnsPerHost:   maxIdleConnsPerHost,
			IdleConnTimeout:       idleConnTimeout,
			TLSHandshakeTimeout:   tlsHandshakeTimeout,
			ExpectContinueTimeout: expectContinueTimeout,
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/events", eventsHandler)
	mux.HandleFunc("/health", healthHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      recoverMiddleware(mux), // パニックリカバリーミドルウェア適用
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
		IdleTimeout:  idleTimeout,
	}

	// シグナルチャネル（SIGTERM, SIGINT, SIGHUP を受け取る）
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// サーバーをGoroutineで起動
	go func() {
		logInfo("Server starting on port %s...", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[FATAL] Server failed: %v", err)
		}
	}()

	// シグナル待機ループ
	for {
		sig := <-sigChan

		switch sig {
        case syscall.SIGHUP:
            // SIGHUP: ルート定義をホットリロード
            logInfo("Received SIGHUP, reloading %s...", routesPath)
            if newCfg, err := loadRoutes(routesPath); err != nil {
                logError("Failed to reload routes file %q: %v", routesPath, err)
			} else {
				cfgMu.Lock()
				cfg = newCfg
				cfgMu.Unlock()
                logInfo("Successfully reloaded %d link entries from %s", len(newCfg.Links), routesPath)
			}

		case syscall.SIGTERM, syscall.SIGINT:
			// SIGTERM/SIGINT: グレースフルシャットダウン
			logInfo("Received signal: %v", sig)
			logInfo("Shutting down gracefully...")

			// シャットダウン処理（既存リクエストの完了を待つ）
			ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()

			if err := server.Shutdown(ctx); err != nil {
				logError("Server shutdown failed: %v", err)
			} else {
				logInfo("Server shutdown completed")
			}
			return
		}
	}
}


