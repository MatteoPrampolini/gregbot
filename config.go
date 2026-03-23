package main

import (
	"log"
	"net/url"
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
	APIVersion     string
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
			PanelURL:       normalizePterodactylPanelURL(mustEnv("PTERODACTYL_PANEL_URL")),
			APIKey:         mustEnv("PTERODACTYL_API_KEY"),
			APIVersion:     mustPterodactylAPIVersion("API_VERSION"),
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

// func envOrDefault(key, fallback string) string {
// 	value := strings.TrimSpace(os.Getenv(key))
// 	if value == "" {
// 		return fallback
// 	}
// 	return value
// }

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

func mustPterodactylAPIVersion(key string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		log.Fatalf("missing env: %s (allowed values: 0.7, 1+)", key)
	}

	switch value {
	case "0.7", "1+":
		return value
	default:
		log.Fatalf("invalid env %s=%q (allowed values: 0.7, 1+)", key, value)
		return ""
	}
}

func normalizePterodactylPanelURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return trimmed
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}

	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) == 0 || segments[0] == "" {
		return strings.TrimRight(parsed.String(), "/")
	}

	for i, segment := range segments {
		if !strings.EqualFold(segment, "server") {
			continue
		}

		// Accept panel URLs copied from browser pages like /server or /server/<id>.
		if i == len(segments)-1 || i == len(segments)-2 {
			segments = segments[:i]
			break
		}
	}

	if len(segments) == 0 {
		parsed.Path = ""
	} else {
		parsed.Path = "/" + strings.Join(segments, "/")
	}

	return strings.TrimRight(parsed.String(), "/")
}
