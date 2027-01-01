package main

import (
	"errors"
	"log"
	"sync"

	"github.com/bwmarrin/discordgo"
)

var (
	errWebhooksFull = errors.New("channel webhooks are full")

	threadParents  sync.Map
	webhookEntries sync.Map
)

type webhookEntry struct {
	guildID string
	mu      sync.Mutex
	webhook *discordgo.Webhook
}

type webhookDestination struct {
	guildID   string
	channelID string
	threadID  string
}

func webhooksUpdate(bot *discordgo.Session, update *discordgo.WebhooksUpdate) {
	webhookEntries.Range(func(channelID, entry any) bool {
		if entry.(*webhookEntry).guildID == update.GuildID {
			webhookEntries.Delete(channelID)
		}
		return true
	})
}

func resolveDestination(bot *discordgo.Session, guildID string, channelID string) webhookDestination {
	parentID, err := threadParent(bot, channelID)
	if err != nil {
		log.Printf("Error getting channel: %v", err)
	}
	if parentID == "" {
		return webhookDestination{guildID: guildID, channelID: channelID}
	}
	return webhookDestination{guildID: guildID, channelID: parentID, threadID: channelID}
}

func threadParent(bot *discordgo.Session, channelID string) (string, error) {
	if parentID, ok := threadParents.Load(channelID); ok {
		return parentID.(string), nil
	}

	channel, err := bot.Channel(channelID)
	if err != nil {
		return "", err
	}
	var parentID string
	if channel.IsThread() {
		parentID = channel.ParentID
	}
	threadParents.Store(channelID, parentID)
	return parentID, nil
}

func getWebhook(bot *discordgo.Session, destination webhookDestination) (*discordgo.Webhook, error) {
	value, _ := webhookEntries.LoadOrStore(destination.channelID, &webhookEntry{guildID: destination.guildID})
	entry := value.(*webhookEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.webhook != nil {
		return entry.webhook, nil
	}

	webhooks, err := bot.ChannelWebhooks(destination.channelID)
	if err != nil {
		return nil, err
	}
	for _, webhook := range webhooks {
		if webhook.User != nil && webhook.User.ID == bot.State.User.ID {
			entry.webhook = webhook
			return webhook, nil
		}
	}
	if len(webhooks) >= 10 {
		return nil, errWebhooksFull
	}

	webhook, err := bot.WebhookCreate(destination.channelID, "Tails SUS Golang", "")
	if err != nil {
		return nil, err
	}
	entry.webhook = webhook
	return webhook, nil
}

func executeWebhook(bot *discordgo.Session, destination webhookDestination, webhook *discordgo.Webhook, params *discordgo.WebhookParams) error {
	_, err := bot.WebhookThreadExecute(webhook.ID, webhook.Token, true, destination.threadID, params)
	if !isWebhookGone(err) {
		return err
	}

	webhookEntries.Delete(destination.channelID)
	webhook, err = getWebhook(bot, destination)
	if err != nil {
		return err
	}
	if err := rewindFiles(params.Files); err != nil {
		return err
	}
	_, err = bot.WebhookThreadExecute(webhook.ID, webhook.Token, true, destination.threadID, params)
	return err
}

func isWebhookGone(err error) bool {
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Message == nil {
		return false
	}
	return restErr.Message.Code == discordgo.ErrCodeUnknownWebhook ||
		restErr.Message.Code == discordgo.ErrCodeInvalidWebhookTokenProvided
}

func webhookErrorReply(err error) string {
	if errors.Is(err, errWebhooksFull) {
		return "此頻道的Webhooks已經滿了，無法再創建，請刪除一些"
	}
	return "無法使用此頻道的Webhook，請確認機器人有「管理 Webhook」的權限"
}
