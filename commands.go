package main

import (
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const (
	prefix            = "s?"
	supportServerURL  = "https://discord.gg/HswZaneNjQ"
	invitePermissions = discordgo.PermissionViewChannel |
		discordgo.PermissionSendMessages |
		discordgo.PermissionSendMessagesInThreads |
		discordgo.PermissionManageMessages |
		discordgo.PermissionEmbedLinks |
		discordgo.PermissionManageWebhooks
)

var embedFooter = &discordgo.MessageEmbedFooter{
	Text:    "Tails SUS | Made By Tails",
	IconURL: "https://i.imgur.com/z7hotb4.jpg",
}

var helpEmbed = &discordgo.MessageEmbed{
	Title: "**幫助頁面**",
	Color: 0xffae00,
	Fields: []*discordgo.MessageEmbedField{
		{Name: "s?say [@用戶] [訊息]", Value: "模仿任何人說話"},
		{Name: "s?invite", Value: "邀請我到你的伺服器"},
		{Name: "s?ping", Value: "查看機器人延遲"},
	},
	Footer: embedFooter,
}

func messageCreate(bot *discordgo.Session, message *discordgo.MessageCreate) {
	if message.Author.Bot || message.WebhookID != "" {
		return
	}

	if !strings.HasPrefix(strings.ToLower(message.Content), prefix) {
		return
	}

	args := strings.Fields(message.Content)
	command := strings.TrimPrefix(strings.ToLower(args[0]), prefix)

	if command == "s" || command == "say" {
		handleSay(bot, message, args)
		return
	}

	go deleteMessage(bot, message)

	switch command {
	case "ping":
		sendMessage(bot, message.ChannelID, "機器人延遲: "+strconv.FormatInt(bot.HeartbeatLatency().Milliseconds(), 10)+"ms")
	case "help":
		sendEmbed(bot, message.ChannelID, helpEmbed)
	case "invite":
		sendEmbed(bot, message.ChannelID, inviteEmbed(bot.State.User.ID))
	}
}

func inviteEmbed(clientID string) *discordgo.MessageEmbed {
	inviteURL := fmt.Sprintf("https://discord.com/api/oauth2/authorize?client_id=%s&permissions=%d&scope=bot", clientID, int64(invitePermissions))
	return &discordgo.MessageEmbed{
		Title:       "**邀請我**",
		Color:       0xffae00,
		Description: fmt.Sprintf("[邀請我到你的伺服器](%s)\n\n[機器人支援伺服器](%s)", inviteURL, supportServerURL),
		Footer:      embedFooter,
	}
}

func sendMessage(bot *discordgo.Session, channelID string, content string) {
	_, err := bot.ChannelMessageSend(channelID, content)
	if err != nil {
		log.Printf("Error sending message: %v", err)
	}
}

func sendEmbed(bot *discordgo.Session, channelID string, embed *discordgo.MessageEmbed) {
	_, err := bot.ChannelMessageSendEmbed(channelID, embed)
	if err != nil {
		log.Printf("Error sending message: %v", err)
	}
}

func deleteMessage(bot *discordgo.Session, message *discordgo.MessageCreate) {
	err := bot.ChannelMessageDelete(message.ChannelID, message.ID)
	if err != nil {
		log.Println("Error deleting message: ", err)
	}
}
