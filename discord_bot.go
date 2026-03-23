package main

import (
	"log"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const ephemeralFlag = 1 << 6

const (
	stopConfirmPrefix = "stop_confirm:"
	stopCancelPrefix  = "stop_cancel:"
)

type CommandHandler func(session *discordgo.Session, event *discordgo.InteractionCreate, appCfg AppConfig, ptero *PterodactylClient)

type Command struct {
	Name        string
	Description string
	Usage       string
	Options     []*discordgo.ApplicationCommandOption
	Handler     CommandHandler
}

type DiscordBot struct {
	session    *discordgo.Session
	appCfg     AppConfig
	ptero      *PterodactylClient
	commands   []Command
	commandMap map[string]CommandHandler
}

func NewDiscordBot(appCfg AppConfig, ptero *PterodactylClient) (*DiscordBot, error) {
	session, err := discordgo.New("Bot " + appCfg.Discord.Token)
	if err != nil {
		return nil, err
	}

	session.Identify.Intents = discordgo.IntentsGuilds

	bot := &DiscordBot{
		session:    session,
		appCfg:     appCfg,
		ptero:      ptero,
		commands:   buildCommands(appCfg),
		commandMap: map[string]CommandHandler{},
	}

	for _, cmd := range bot.commands {
		bot.commandMap[cmd.Name] = cmd.Handler
	}

	session.AddHandler(bot.onReady)
	session.AddHandler(bot.onInteractionCreate)

	return bot, nil
}

func (b *DiscordBot) Open() error {
	if err := b.session.Open(); err != nil {
		return err
	}

	return nil
}

func (b *DiscordBot) Close() error {
	if b.session != nil {
		return b.session.Close()
	}

	return nil
}

func (b *DiscordBot) onReady(session *discordgo.Session, ready *discordgo.Ready) {
	for _, guild := range ready.Guilds {
		for _, cmd := range b.commands {
			upsertGuildCommand(session, guild.ID, &discordgo.ApplicationCommand{
				Name:        cmd.Name,
				Description: cmd.Description,
				Options:     cmd.Options,
			})
		}
	}
}

func (b *DiscordBot) onInteractionCreate(session *discordgo.Session, event *discordgo.InteractionCreate) {
	switch event.Type {
	case discordgo.InteractionApplicationCommand:
		b.handleApplicationCommand(session, event)
	case discordgo.InteractionMessageComponent:
		b.handleMessageComponent(session, event)
	}
}

func (b *DiscordBot) handleApplicationCommand(session *discordgo.Session, event *discordgo.InteractionCreate) {
	cmdName := event.ApplicationCommandData().Name

	handler, ok := b.commandMap[cmdName]
	if !ok {
		respond(session, event, "**Unknown command.**", true)
		return
	}

	if cmdName != "help" && !hasRole(event, b.appCfg.Discord.AllowedRoleID) {
		respond(session, event, "*You are not greg enough.*", true)
		return
	}

	handler(session, event, b.appCfg, b.ptero)
}

func (b *DiscordBot) handleMessageComponent(session *discordgo.Session, event *discordgo.InteractionCreate) {
	customID := event.MessageComponentData().CustomID
	if !strings.HasPrefix(customID, stopConfirmPrefix) && !strings.HasPrefix(customID, stopCancelPrefix) {
		return
	}

	if !hasRole(event, b.appCfg.Discord.AllowedRoleID) {
		respond(session, event, "*You are not greg enough.*", true)
		return
	}

	clickerID := interactionUserID(event)
	ownerID := strings.TrimPrefix(strings.TrimPrefix(customID, stopConfirmPrefix), stopCancelPrefix)
	if ownerID == "" || clickerID == "" || clickerID != ownerID {
		respond(session, event, "*This button is not for you.*", true)
		return
	}

	if strings.HasPrefix(customID, stopCancelPrefix) {
		updateMessage(session, event, "*Operation cancelled.*", []discordgo.MessageComponent{})
		return
	}

	if err := deferMessageUpdate(session, event); err != nil {
		log.Printf("[discord] defer stop update failed: %v", err)
		return
	}

	ctx, cancel := newCommandContext(b.appCfg)
	defer cancel()

	resources, err := b.ptero.GetServerResources(ctx)
	if err != nil {
		editOriginalWithComponents(session, event, "**Unable to verify server state:** *"+truncateForDiscord(err.Error(), 1500)+"*", []discordgo.MessageComponent{})
		return
	}

	if blockedMsg := stopBlockedMessage(resources.Attributes.CurrentState); blockedMsg != "" {
		editOriginalWithComponents(session, event, blockedMsg, []discordgo.MessageComponent{})
		return
	}

	if err := b.ptero.SetPowerState(ctx, "stop"); err != nil {
		editOriginalWithComponents(session, event, "**Unable to stop the server:** *"+truncateForDiscord(err.Error(), 1500)+"*", []discordgo.MessageComponent{})
		return
	}

	if err := recordStopNow(); err != nil {
		log.Printf("[state] failed to persist manual stop: %v", err)
	}

	editOriginalWithComponents(session, event, "**Stop signal sent to the server.**", []discordgo.MessageComponent{})
}

func hasRole(event *discordgo.InteractionCreate, roleID string) bool {
	if event.Member == nil {
		return false
	}

	for _, currentRoleID := range event.Member.Roles {
		if currentRoleID == roleID {
			return true
		}
	}

	return false
}

func interactionUserID(event *discordgo.InteractionCreate) string {
	if event.Member != nil && event.Member.User != nil {
		return event.Member.User.ID
	}
	if event.User != nil {
		return event.User.ID
	}
	return ""
}

func interactionUsername(event *discordgo.InteractionCreate) string {
	if event.Member != nil && event.Member.User != nil {
		if name := strings.TrimSpace(event.Member.User.Username); name != "" {
			return name
		}
		if name := strings.TrimSpace(event.Member.User.GlobalName); name != "" {
			return name
		}
	}
	if event.User != nil {
		if name := strings.TrimSpace(event.User.Username); name != "" {
			return name
		}
		if name := strings.TrimSpace(event.User.GlobalName); name != "" {
			return name
		}
	}
	if event.Member != nil {
		if name := strings.TrimSpace(event.Member.Nick); name != "" {
			return name
		}
	}
	return "unknown"
}

func respond(session *discordgo.Session, event *discordgo.InteractionCreate, content string, ephemeral bool) {
	data := &discordgo.InteractionResponseData{Content: content}
	if ephemeral {
		data.Flags = ephemeralFlag
	}

	_ = session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: data,
	})
}

func respondWithComponents(session *discordgo.Session, event *discordgo.InteractionCreate, content string, ephemeral bool, components []discordgo.MessageComponent) {
	data := &discordgo.InteractionResponseData{
		Content:    content,
		Components: components,
	}
	if ephemeral {
		data.Flags = ephemeralFlag
	}

	_ = session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: data,
	})
}

func updateMessage(session *discordgo.Session, event *discordgo.InteractionCreate, content string, components []discordgo.MessageComponent) {
	_ = session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseUpdateMessage,
		Data: &discordgo.InteractionResponseData{
			Content:    content,
			Components: components,
		},
	})
}

func deferResponse(session *discordgo.Session, event *discordgo.InteractionCreate, ephemeral bool) error {
	data := &discordgo.InteractionResponseData{}
	if ephemeral {
		data.Flags = ephemeralFlag
	}

	return session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: data,
	})
}

func deferMessageUpdate(session *discordgo.Session, event *discordgo.InteractionCreate) error {
	return session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	})
}

func editOriginal(session *discordgo.Session, event *discordgo.InteractionCreate, content string) {
	_, _ = session.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content: &content,
	})
}

func editOriginalWithComponents(session *discordgo.Session, event *discordgo.InteractionCreate, content string, components []discordgo.MessageComponent) {
	_, _ = session.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:    &content,
		Components: &components,
	})
}

func upsertGuildCommand(session *discordgo.Session, guildID string, cmd *discordgo.ApplicationCommand) {
	appID := session.State.User.ID

	existing, err := session.ApplicationCommands(appID, guildID)
	if err != nil {
		log.Printf("[discord] list commands failed for guild=%s: %v", guildID, err)
		return
	}

	for _, current := range existing {
		if current.Name != cmd.Name {
			continue
		}

		if _, err := session.ApplicationCommandEdit(appID, guildID, current.ID, cmd); err != nil {
			log.Printf("[discord] update command /%s failed for guild=%s: %v", cmd.Name, guildID, err)
		}
		return
	}

	if _, err := session.ApplicationCommandCreate(appID, guildID, cmd); err != nil {
		log.Printf("[discord] create command /%s failed for guild=%s: %v", cmd.Name, guildID, err)
	}
}
