package main

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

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
					editOriginal(session, event, "Unable to read online players: "+truncateForDiscord(err.Error(), 1500))
					return
				}

				editOriginal(session, event, strings.ReplaceAll(strings.TrimSpace(out), "online:", "online: "))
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

				if err := ptero.CreateBackup(ctx); err != nil {
					editOriginal(session, event, "Unable to trigger the Minecraft backup: "+truncateForDiscord(err.Error(), 1500))
					return
				}

				editOriginal(session, event, "Minecraft backup command sent.")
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

				respondWithComponents(session, event, "Do you want to stop the Minecraft server?", false, components)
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

				if err := ptero.SetPowerState(ctx, "start"); err != nil {
					editOriginal(session, event, "Unable to start the server: "+truncateForDiscord(err.Error(), 1500))
					return
				}

				if err := recordStartNow(); err != nil {
					editOriginal(session, event, "Server started, but I could not save the start time: "+truncateForDiscord(err.Error(), 1500))
					return
				}

				editOriginal(session, event, "Start signal sent. Wait a few minutes.")
			},
		},
	}

	if strings.TrimSpace(appCfg.Discord.TrelloURL) != "" {
		commands = append(commands, Command{
			Name:        "trello",
			Description: "Show the Trello board link",
			Handler: func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient) {
				respond(session, event, appCfg.Discord.TrelloURL, false)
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
	b.WriteString("Available commands:\n")
	for _, cmd := range commands {
		name := "/" + cmd.Name
		if cmd.Usage != "" {
			name += " " + cmd.Usage
		}
		b.WriteString("- **" + name + "**: " + cmd.Description + "\n")
	}
	return b.String()
}

func buildInfoMessage(ctx context.Context, appCfg AppConfig, ptero *PterodactylClient) string {
	details, detailsErr := ptero.GetServerDetails(ctx)
	resources, resourcesErr := ptero.GetServerResources(ctx)

	serverName := appCfg.Pterodactyl.ServerID
	address := appCfg.Pterodactyl.ServerIp
	state := "unknown"

	if detailsErr == nil {
		if strings.TrimSpace(details.Attributes.Name) != "" {
			serverName = details.Attributes.Name
		}
		address = buildPublicAddress(address, details.DefaultAllocation())
	}

	if resourcesErr == nil {
		state = formatStateLabel(resources.Attributes.CurrentState)
	}

	var extra []string
	if detailsErr != nil {
		extra = append(extra, "Panel details unavailable.")
	}
	if resourcesErr != nil {
		extra = append(extra, "Live status unavailable.")
	}

	message := fmt.Sprintf(
		"**Server:** %s\n**Version:** %s\n**Address:** %s\n**State:** %s\n**Latest event:** %s",
		serverName,
		fallbackString(appCfg.GameVersion, "unknown"),
		fallbackString(address, "not available"),
		state,
		formatLastPowerEventForUser(),
	)

	if len(extra) > 0 {
		message += "\n" + strings.Join(extra, " ")
	}

	return message
}

func healthStatusMsg(ctx context.Context, ptero *PterodactylClient) string {
	resources, err := ptero.GetServerResources(ctx)
	if err != nil {
		return "Unable to query Pterodactyl: " + truncateForDiscord(err.Error(), 1500)
	}

	stats := resources.Attributes.Resources
	lines := []string{
		"State: " + formatStateLabel(resources.Attributes.CurrentState),
		fmt.Sprintf("CPU: %.2f%%", stats.CPUAbsolute),
		fmt.Sprintf("RAM: %s / %s", formatBytes(stats.MemoryBytes), formatBytes(stats.MemoryLimitBytes)),
		fmt.Sprintf("Disk: %s", formatBytes(stats.DiskBytes)),
		fmt.Sprintf("RX/TX traffic: %s / %s", formatBytes(stats.NetworkRXBytes), formatBytes(stats.NetworkTXBytes)),
		"Uptime: " + formatUptime(stats.Uptime),
	}

	if resources.Attributes.IsSuspended {
		lines = append(lines, "The server is suspended.")
	}

	return strings.Join(lines, "\n")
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

func fallbackString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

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
		if state == "" {
			return "unknown"
		}
		return state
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
