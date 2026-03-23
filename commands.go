package main

import (
	"context"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

func buildCommands(appCfg AppConfig) []Command {
	var commands []Command

	commands = []Command{
		{
			Name:        "help",
			Description: "Show the available commands",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				respond(session, event, buildHelpMessage(commands), true)
			},
		},
		{
			Name:        "info",
			Description: "Show server information",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				if err := deferResponse(session, event, false); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				editOriginal(session, event, buildInfoMessage(ctx, appCfg, ptero))
			},
		},
		{
			Name:        "list",
			Description: "Show online players",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				if err := deferResponse(session, event, true); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				out, _, _, err := ptero.ListPlayers(ctx)
				if err != nil {
					editOriginal(session, event, "**Unable to read online players:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				editOriginal(session, event, "**Online players**\n*"+strings.ReplaceAll(strings.TrimSpace(out), "online:", "online: ")+"*")
			},
		},
		{
			Name:        "backup",
			Description: "Trigger a Minecraft server backup",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				if err := deferResponse(session, event, false); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				_, err := ptero.CreateBackup(ctx)
				if err != nil {
					editOriginal(session, event, "**Unable to trigger the Minecraft backup:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				editOriginal(session, event, "backup lanciato")
			},
		},
		{
			Name:        "chat",
			Description: "Send a message to the Minecraft chat",
			Usage:       "<message>",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "message",
					Description: "Plain text message to send",
					Required:    true,
				},
			},
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				message, err := requiredStringOption(event, "message")
				if err != nil {
					respond(session, event, "**Missing message:** *"+truncateForDiscord(err.Error(), 1500)+"*", true)
					return
				}

				message, err = sanitizeChatMessage(message)
				if err != nil {
					respond(session, event, "**Invalid message:** *"+truncateForDiscord(err.Error(), 1500)+"*", true)
					return
				}

				username, err := sanitizeChatUsername(interactionUsername(event))
				if err != nil {
					respond(session, event, "**Invalid username:** *"+truncateForDiscord(err.Error(), 1500)+"*", true)
					return
				}

				commandMessage, err := buildConsoleChatMessage(message, username)
				if err != nil {
					respond(session, event, "**Invalid message:** *"+truncateForDiscord(err.Error(), 1500)+"*", true)
					return
				}

				if err := deferResponse(session, event, true); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				if err := ptero.SendConsoleCommand(ctx, "/say "+commandMessage); err != nil {
					editOriginal(session, event, "**Unable to send the chat message:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				editOriginal(session, event, "**Chat message sent.**")
			},
		},
		{
			Name:        "stop",
			Description: "Stop the server",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				userID := interactionUserID(event)
				if userID == "" {
					respond(session, event, "Unable to determine the user for confirmation.", false)
					return
				}

				components := []discordgo.MessageComponent{
					discordgo.ActionsRow{
						Components: []discordgo.MessageComponent{
							discordgo.Button{
								Label:    "Confirm STOP",
								Style:    discordgo.DangerButton,
								CustomID: stopConfirmPrefix + userID,
							},
							discordgo.Button{
								Label:    "Cancel",
								Style:    discordgo.SecondaryButton,
								CustomID: stopCancelPrefix + userID,
							},
						},
					},
				}

				respondWithComponents(session, event, "**Do you want to stop the Minecraft server?**", false, components)
			},
		},
		{
			Name:        "health",
			Description: "Show server health",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				if err := deferResponse(session, event, false); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				editOriginal(session, event, healthStatusMsg(ctx, ptero))
			},
		},
		{
			Name:        "start",
			Description: "Start the server",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				if err := deferResponse(session, event, false); err != nil {
					return
				}

				ctx, cancel := newCommandContext(appCfg)
				defer cancel()

				resources, err := ptero.GetServerResources(ctx)
				if err != nil {
					editOriginal(session, event, "**Unable to verify server state:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				if blockedMsg := startBlockedMessage(resources.Attributes.CurrentState); blockedMsg != "" {
					editOriginal(session, event, blockedMsg)
					return
				}

				if err := ptero.SetPowerState(ctx, "start"); err != nil {
					editOriginal(session, event, "**Unable to start the server:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				if err := recordStartNow(); err != nil {
					editOriginal(session, event, "**Server started, but I could not save the start time:** *"+truncateForDiscord(err.Error(), 1500)+"*")
					return
				}

				editOriginal(session, event, "**Start signal sent.** *Wait a few minutes.*")
			},
		},
	}

	if strings.TrimSpace(appCfg.Discord.TrelloURL) != "" {
		commands = append(commands, Command{
			Name:        "trello",
			Description: "Show the Trello board link",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				respond(session, event, "**Trello board:**\n"+appCfg.Discord.TrelloURL, false)
			},
		})
	}

	return commands
}

func newCommandContext(appCfg AppConfig) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), effectiveRequestTimeout(appCfg.Pterodactyl.RequestTimeout))
}

func buildHelpMessage(commands []Command) string {
	var b strings.Builder
	b.WriteString("**Available commands:**\n")
	for _, cmd := range commands {
		name := "/" + cmd.Name
		if cmd.Usage != "" {
			name += " " + cmd.Usage
		}
		b.WriteString("- **" + name + "**: *" + cmd.Description + "*\n")
	}
	return b.String()
}

func buildInfoMessage(ctx context.Context, appCfg AppConfig, ptero *PterodactylClient) string {
	details, detailsErr := ptero.GetServerDetails(ctx)
	resources, resourcesErr := ptero.GetServerResources(ctx)

	serverName := appCfg.Pterodactyl.ServerID
	address := appCfg.Pterodactyl.ServerIp
	state := ""

	if detailsErr == nil {
		if strings.TrimSpace(details.Attributes.Name) != "" {
			serverName = details.Attributes.Name
		}
		address = buildPublicAddress(address, details.DefaultAllocation())
	}

	if resourcesErr == nil {
		state = formatStateLabel(resources.Attributes.CurrentState)
	}

	lines := []string{fmt.Sprintf("**Server:** **%s**", serverName)}

	if version := strings.TrimSpace(appCfg.GameVersion); version != "" {
		lines = append(lines, "**Version:** *"+version+"*")
	}

	if address = strings.TrimSpace(address); address != "" {
		lines = append(lines, "**Address:** *"+address+"*")
	}

	if state != "" {
		lines = append(lines, "**State:** *"+state+"*")
	}

	lines = append(lines, "**Latest event:** *"+formatLastPowerEventForUser()+"*")

	return strings.Join(lines, "\n")
}

func healthStatusMsg(ctx context.Context, ptero *PterodactylClient) string {
	resources, err := ptero.GetServerResources(ctx)
	if err != nil {
		return "**Unable to query Pterodactyl:** *" + truncateForDiscord(err.Error(), 1500) + "*"
	}

	stats := resources.Attributes.Resources
	state := formatStateLabel(resources.Attributes.CurrentState)
	lines := []string{}

	if state != "" {
		lines = append(lines, fmt.Sprintf("**State:** *%s*", state))
	}

	if !math.IsNaN(stats.CPUAbsolute) && !math.IsInf(stats.CPUAbsolute, 0) {
		lines = append(lines, fmt.Sprintf("**CPU:** %.2f%%", stats.CPUAbsolute))
	}

	if ptero.cfg.APIVersion == "0.7" {
		if stats.MemoryBytes > 0 {
			lines = append(lines, fmt.Sprintf("**RAM:** *%s used*", formatBytes(stats.MemoryBytes)))
		}
	} else {
		limitBytes := resolvedMemoryLimitBytes(stats)
		if limitBytes > 0 {
			ramPercentage := (float64(stats.MemoryBytes) / float64(limitBytes)) * 100
			if !math.IsNaN(ramPercentage) && !math.IsInf(ramPercentage, 0) {
				lines = append(lines, fmt.Sprintf("**RAM:** %.2f%% *(%s / %s)*", ramPercentage, formatBytes(stats.MemoryBytes), formatBytes(limitBytes)))
			}
		} else if stats.MemoryBytes > 0 {
			lines = append(lines, fmt.Sprintf("**RAM:** *%s used*", formatBytes(stats.MemoryBytes)))
		}
	}

	if stats.Uptime > 0 {
		lines = append(lines, "**Uptime:** "+formatUptime(stats.Uptime))
	}

	if resources.Attributes.IsSuspended {
		lines = append(lines, "*The server is suspended.*")
	}

	return strings.Join(lines, "\n")
}

func resolvedMemoryLimitBytes(stats ServerResourceValues) int64 {
	if stats.MemoryLimitBytes > 0 {
		return stats.MemoryLimitBytes
	}

	if stats.MemoryLimit > 0 {
		return stats.MemoryLimit * 1024 * 1024
	}

	return 0
}

func buildPublicAddress(override string, allocation *AllocationAttributes) string {
	override = strings.TrimSpace(override)
	if override != "" {
		if allocation == nil || allocation.Port <= 0 || hasExplicitPort(override) {
			return override
		}
		return net.JoinHostPort(override, strconv.Itoa(allocation.Port))
	}

	if allocation == nil {
		return ""
	}

	host := strings.TrimSpace(allocation.IPAlias)
	if host == "" {
		host = strings.TrimSpace(allocation.IP)
	}
	if host == "" || allocation.Port <= 0 {
		return host
	}

	return net.JoinHostPort(host, strconv.Itoa(allocation.Port))
}

func hasExplicitPort(address string) bool {
	_, _, err := net.SplitHostPort(address)
	return err == nil
}

// func fallbackString(value, fallback string) string {
// 	if strings.TrimSpace(value) == "" {
// 		return fallback
// 	}
// 	return value
// }

func formatStateLabel(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running":
		return "running"
	case "offline":
		return "offline"
	case "starting":
		return "starting"
	case "stopping":
		return "stopping"
	default:
		return strings.TrimSpace(state)
	}
}

func startBlockedMessage(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running":
		return "**Server already running.**"
	case "starting":
		return "**Server is already starting.**"
	default:
		return ""
	}
}

func stopBlockedMessage(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "offline":
		return "**Server already offline.**"
	case "stopping":
		return "**Server is already stopping.**"
	default:
		return ""
	}
}

func formatBytes(value int64) string {
	if value <= 0 {
		return "0 B"
	}

	units := []string{"B", "KB", "MB", "GB", "TB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}

	if unit == 0 {
		return fmt.Sprintf("%d %s", value, units[unit])
	}
	return fmt.Sprintf("%.2f %s", size, units[unit])
}

func formatUptime(milliseconds int64) string {
	if milliseconds <= 0 {
		return "0s"
	}

	duration := time.Duration(milliseconds) * time.Millisecond
	duration = duration.Round(time.Second)

	days := duration / (24 * time.Hour)
	duration -= days * 24 * time.Hour
	hours := duration / time.Hour
	duration -= hours * time.Hour
	minutes := duration / time.Minute
	duration -= minutes * time.Minute
	seconds := duration / time.Second

	parts := make([]string, 0, 4)
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if seconds > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", seconds))
	}

	return strings.Join(parts, " ")
}

func truncateForDiscord(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "\n...[truncated]"
}

func requiredStringOption(event *discordgo.InteractionCreate, name string) (string, error) {
	for _, option := range event.ApplicationCommandData().Options {
		if option.Name != name {
			continue
		}

		value := strings.TrimSpace(option.StringValue())
		if value == "" {
			return "", fmt.Errorf("option %q is empty", name)
		}

		return value, nil
	}

	return "", fmt.Errorf("option %q is required", name)
}

func sanitizeChatMessage(raw string) (string, error) {
	return sanitizeChatText(raw, 256, "message")
}

func sanitizeChatUsername(raw string) (string, error) {
	return sanitizeChatText(raw, 32, "username")
}

func sanitizeChatText(raw string, maxLen int, field string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%s cannot be empty", field)
	}

	var b strings.Builder
	prevSpace := false

	for _, r := range raw {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			if b.Len() > 0 && !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		case unicode.IsSpace(r):
			if b.Len() > 0 && !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		case !unicode.IsPrint(r):
			continue
		case isDisallowedChatRune(r):
			continue
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}

	value := strings.TrimSpace(b.String())
	if value == "" {
		return "", fmt.Errorf("%s is empty after sanitization", field)
	}

	if utf8.RuneCountInString(value) > maxLen {
		return "", fmt.Errorf("%s is too long (max %d characters)", field, maxLen)
	}

	return value, nil
}

func buildConsoleChatMessage(message, username string) (string, error) {
	message = strings.TrimSpace(message)
	username = strings.TrimSpace(username)
	if message == "" {
		return "", fmt.Errorf("message cannot be empty")
	}
	if username == "" {
		return "", fmt.Errorf("username cannot be empty")
	}

	suffix := " -" + username
	if len(message) >= 2 {
		first := message[0]
		last := message[len(message)-1]
		if (first == '"' || first == '\'') && first == last {
			composed := message[:len(message)-1] + suffix + message[len(message)-1:]
			if utf8.RuneCountInString(composed) > 256 {
				return "", fmt.Errorf("message is too long (max 256 characters)")
			}
			return composed, nil
		}
	}

	composed := message + suffix
	if utf8.RuneCountInString(composed) > 256 {
		return "", fmt.Errorf("message is too long (max 256 characters)")
	}

	return composed, nil
}

func isDisallowedChatRune(r rune) bool {
	switch {
	case r == utf8.RuneError:
		return true
	case r == 0x200D || r == 0x20E3:
		return true
	case r >= 0xFE00 && r <= 0xFE0F:
		return true
	case r >= 0x1F1E6 && r <= 0x1F1FF:
		return true
	case r >= 0x1F300 && r <= 0x1FAFF:
		return true
	case r >= 0xE0020 && r <= 0xE007F:
		return true
	default:
		return false
	}
}
