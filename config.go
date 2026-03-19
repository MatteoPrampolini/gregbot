package main

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultRequestTimeout = 15 * time.Second

type DiscordConfig struct {
	Token         string
	AllowedRoleID string
	TrelloURL     string
}

type PterodactylConfig struct {
	PanelURL       string
	APIKey         string
	ServerID       string
	ServerIp       string
	RequestTimeout time.Duration
}

type AppConfig struct {
	Discord     DiscordConfig
	Pterodactyl PterodactylConfig
	GameVersion string
}

func loadAppConfig() AppConfig {
	return AppConfig{
		Discord: DiscordConfig{
			Token:         mustEnv("DISCORD_TOKEN"),
			AllowedRoleID: mustEnv("ALLOWED_ROLE_ID"),
			TrelloURL:     strings.TrimSpace(os.Getenv("TRELLO_URL")),
		},
		Pterodactyl: PterodactylConfig{
			PanelURL:       strings.TrimRight(mustEnv("PTERODACTYL_PANEL_URL"), "/"),
			APIKey:         mustEnv("PTERODACTYL_API_KEY"),
			ServerID:       mustEnv("PTERODACTYL_SERVER_ID"),
			ServerIp:       strings.TrimSpace(firstNonEmptyEnv("SERVER_IP")),
			RequestTimeout: envDurationSeconds("PTERODACTYL_TIMEOUT_SECONDS", int(defaultRequestTimeout/time.Second)),
		},
		GameVersion: strings.TrimSpace(os.Getenv("GAME_VERSION")),
	}
}

func mustEnv(key string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		log.Fatalf("missing env: %s", key)
	}
	return value
}

func firstNonEmptyEnv(keys ...string) string {
	for _, key := range keys {
		value := strings.TrimSpace(os.Getenv(key))
		if value != "" {
			return value
		}
	}
	return ""
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func envDurationSeconds(key string, fallbackSeconds int) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return time.Duration(fallbackSeconds) * time.Second
	}

	seconds, err := strconv.Atoi(value)
	if err != nil || seconds <= 0 {
		return time.Duration(fallbackSeconds) * time.Second
	}

	return time.Duration(seconds) * time.Second
}

func effectiveRequestTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return defaultRequestTimeout
	}
	return timeout
}
