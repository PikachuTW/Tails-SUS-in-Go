package main

import (
	"log"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/bwmarrin/discordgo"
	"github.com/joho/godotenv"
)

const (
	prefix = "s?"
)

var userMention = regexp.MustCompile(`^<@!?(\d+)>$`)

func main() {
	if env := os.Getenv("ENV"); env != "production" {
		if err := godotenv.Load(); err != nil {
			log.Fatalf("Error loading .env file: %v", err)
		}
	}
	var token = os.Getenv("DISCORD_TOKEN")
	if token == "" {
		log.Fatal("DISCORD_TOKEN is not in env")
	}

	discord, err := discordgo.New("Bot " + token)
	if err != nil {
		log.Fatalf("error create discord client: %v", err)
	}

	discord.Identify.Intents = discordgo.IntentsGuildMessages | discordgo.IntentsGuildWebhooks

	discord.AddHandler(messageCreate)
	discord.AddHandler(OnReady)

	if err := discord.Open(); err != nil {
		log.Fatalf("error opening socket connection: %v", err)
	}

	log.Println("bot running")

	sc := make(chan os.Signal, 1)
	signal.Notify(sc, syscall.SIGINT, syscall.SIGTERM, os.Interrupt)
	<-sc

	err = discord.Close()
	if err != nil {
		log.Fatalf("error closing discord: %v", err)
	}
}

func OnReady(bot *discordgo.Session, ready *discordgo.Ready) {
	println("[READY] ", bot.State.User.Username)
}

func messageCreate(bot *discordgo.Session, message *discordgo.MessageCreate) {
	if message.Author.Bot || message.WebhookID != "" {
		return
	}

	if message.Content == "" || !strings.HasPrefix(strings.ToLower(message.Content), "s?") {
		return
	}

	var err = bot.ChannelMessageDelete(message.ChannelID, message.ID)
	if err != nil {
		log.Println("Error deleting message: ", err)
	}

	args := strings.Fields(message.Content)
	command := strings.ToLower(args[0])
	if len(command) >= len(prefix) {
		command = command[len(prefix):]
	}

	if command == "ping" {
		replyContent := "機器人延遲: " + strconv.FormatInt(bot.HeartbeatLatency().Milliseconds(), 10) + "ms"
		_, err := bot.ChannelMessageSend(message.ChannelID, replyContent)
		if err != nil {
			log.Printf("Error sending message: %v", err)
			return
		}
	} else if command == "s" || command == "say" {
		if len(args) <= 2 {
			return
		}

		var target *discordgo.User
		targetID := args[1]
		if match := userMention.FindStringSubmatch(args[1]); match != nil {
			targetID = match[1]
		}
		for _, user := range message.Mentions {
			if user.ID == targetID {
				target = user
				break
			}
		}
		if target == nil {
			target, err = bot.User(targetID)
			if err != nil {
				log.Printf("Error getting target user: %v", err)
			}
		}
		var userName string
		var avatarURL string
		if target == nil {
			userName = args[1]
		} else {
			userName = target.DisplayName()
			avatarURL = target.AvatarURL("")
			if message.GuildID != "" {
				member, err := bot.GuildMember(message.GuildID, target.ID)
				if err != nil {
					log.Printf("Error getting guild member, ignoring guild nickname and avatar: %v", err)
				} else {
					userName = member.DisplayName()
					avatarURL = member.AvatarURL("")
				}
			}
		}
		var content = skipFields(message.Content, 2)
		webhooks, err := bot.ChannelWebhooks(message.ChannelID)
		if err != nil {
			log.Printf("Error getting channel webhooks: %v", err)
			sendWebhookError(bot, message.ChannelID)
			return
		}
		var webhook *discordgo.Webhook
		for i := 0; i < len(webhooks); i++ {
			if webhooks[i].User != nil && webhooks[i].User.ID == bot.State.User.ID {
				webhook = webhooks[i]
				break
			}
		}
		if webhook == nil {
			if len(webhooks) >= 10 {
				_, err := bot.ChannelMessageSend(message.ChannelID, "此頻道的Webhooks已經滿了，無法再創建，請刪除一些")
				if err != nil {
					log.Print("Error sending message: ", err)
				}
				return
			}
			webhook, err = bot.WebhookCreate(message.ChannelID, "Tails SUS Golang", "")
			if err != nil {
				log.Printf("Error creating webhook: %v", err)
				sendWebhookError(bot, message.ChannelID)
				return
			}
		}
		_, err = bot.WebhookExecute(webhook.ID, webhook.Token, true, &discordgo.WebhookParams{
			Content:   content,
			Username:  userName,
			AvatarURL: avatarURL,
			AllowedMentions: &discordgo.MessageAllowedMentions{
				Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers},
			},
		})
		if err != nil {
			log.Printf("Error sending webhook: %v", err)
			return
		}
	}
}

func sendWebhookError(bot *discordgo.Session, channelID string) {
	_, err := bot.ChannelMessageSend(channelID, "無法使用此頻道的Webhook，請確認機器人有「管理 Webhook」的權限")
	if err != nil {
		log.Printf("Error sending message: %v", err)
	}
}

func skipFields(s string, n int) string {
	s = strings.TrimSpace(s)
	for i := 0; i < n; i++ {
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end == -1 {
			return ""
		}
		s = strings.TrimLeftFunc(s[end:], unicode.IsSpace)
	}
	return s
}
