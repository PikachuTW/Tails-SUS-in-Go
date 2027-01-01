package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode"

	"github.com/bwmarrin/discordgo"
	"github.com/joho/godotenv"
)

const (
	prefix             = "s?"
	maxAttachmentBytes = 10 << 20
	supportServerURL   = "https://discord.gg/HswZaneNjQ"
	invitePermissions  = discordgo.PermissionViewChannel |
		discordgo.PermissionSendMessages |
		discordgo.PermissionSendMessagesInThreads |
		discordgo.PermissionManageMessages |
		discordgo.PermissionEmbedLinks |
		discordgo.PermissionManageWebhooks
)

var (
	errAttachmentsTooLarge = errors.New("attachments too large")
	errWebhooksFull        = errors.New("channel webhooks are full")

	userMention = regexp.MustCompile(`^<@!?(\d+)>$`)
	userID      = regexp.MustCompile(`^\d{17,20}$`)

	threadParents  sync.Map
	webhookEntries sync.Map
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

type webhookEntry struct {
	guildID string
	mu      sync.Mutex
	webhook *discordgo.Webhook
}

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
	discord.AddHandler(webhooksUpdate)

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
	webhookEntries.Clear()

	if err := bot.UpdateGameStatus(0, "s?help | Made By Tails"); err != nil {
		log.Printf("Error updating status: %v", err)
	}
}

func webhooksUpdate(bot *discordgo.Session, update *discordgo.WebhooksUpdate) {
	webhookEntries.Range(func(channelID, entry any) bool {
		if entry.(*webhookEntry).guildID == update.GuildID {
			webhookEntries.Delete(channelID)
		}
		return true
	})
}

func messageCreate(bot *discordgo.Session, message *discordgo.MessageCreate) {
	if message.Author.Bot || message.WebhookID != "" {
		return
	}

	if message.Content == "" || !strings.HasPrefix(strings.ToLower(message.Content), "s?") {
		return
	}

	args := strings.Fields(message.Content)
	command := strings.ToLower(args[0])
	if len(command) >= len(prefix) {
		command = command[len(prefix):]
	}

	isSay := command == "s" || command == "say"
	hasAttachments := isSay && len(message.Attachments) > 0
	if !hasAttachments {
		go deleteMessage(bot, message)
	}

	if command == "ping" {
		replyContent := "機器人延遲: " + strconv.FormatInt(bot.HeartbeatLatency().Milliseconds(), 10) + "ms"
		_, err := bot.ChannelMessageSend(message.ChannelID, replyContent)
		if err != nil {
			log.Printf("Error sending message: %v", err)
			return
		}
	} else if command == "help" {
		_, err := bot.ChannelMessageSendEmbed(message.ChannelID, helpEmbed)
		if err != nil {
			log.Printf("Error sending message: %v", err)
			return
		}
	} else if command == "invite" {
		_, err := bot.ChannelMessageSendEmbed(message.ChannelID, inviteEmbed(bot.State.User.ID))
		if err != nil {
			log.Printf("Error sending message: %v", err)
			return
		}
	} else if isSay {
		if len(args) < 2 || (len(args) == 2 && !hasAttachments) {
			return
		}

		var target *discordgo.User
		var targetID string
		if match := userMention.FindStringSubmatch(args[1]); match != nil {
			targetID = match[1]
		} else if userID.MatchString(args[1]) {
			targetID = args[1]
		}
		for _, user := range message.Mentions {
			if user.ID == targetID {
				target = user
				break
			}
		}
		if target == nil && targetID != "" {
			user, err := bot.User(targetID)
			if err != nil {
				log.Printf("Error getting target user: %v", err)
			} else {
				target = user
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
		webhookChannelID, threadID := resolveWebhookChannel(bot, message.ChannelID)
		webhook, err := getWebhook(bot, message.GuildID, webhookChannelID)
		if err != nil {
			log.Printf("Error getting webhook: %v", err)
			if errors.Is(err, errWebhooksFull) {
				sendMessage(bot, message.ChannelID, "此頻道的Webhooks已經滿了，無法再創建，請刪除一些")
			} else {
				sendMessage(bot, message.ChannelID, "無法使用此頻道的Webhook，請確認機器人有「管理 Webhook」的權限")
			}
			return
		}
		var files []*discordgo.File
		if hasAttachments {
			files, err = downloadAttachments(bot, message.Attachments)
			if err != nil {
				log.Printf("Error downloading attachments: %v", err)
				reply := "附件下載失敗，請再試一次"
				if errors.Is(err, errAttachmentsTooLarge) {
					reply = "附件太大了，總共最多 " + strconv.Itoa(maxAttachmentBytes>>20) + " MB"
				}
				sendMessage(bot, message.ChannelID, reply)
				return
			}
			deleteMessage(bot, message)
		}
		params := &discordgo.WebhookParams{
			Content:   content,
			Username:  userName,
			AvatarURL: avatarURL,
			Files:     files,
			AllowedMentions: &discordgo.MessageAllowedMentions{
				Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers},
			},
		}
		_, err = bot.WebhookThreadExecute(webhook.ID, webhook.Token, true, threadID, params)
		if isWebhookGone(err) {
			webhookEntries.Delete(webhookChannelID)
			webhook, err = getWebhook(bot, message.GuildID, webhookChannelID)
			if err == nil {
				err = rewindFiles(files)
			}
			if err == nil {
				_, err = bot.WebhookThreadExecute(webhook.ID, webhook.Token, true, threadID, params)
			}
		}
		if err != nil {
			log.Printf("Error sending webhook: %v", err)
			sendMessage(bot, message.ChannelID, sendFailureReply(err, hasAttachments))
			return
		}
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

func resolveWebhookChannel(bot *discordgo.Session, channelID string) (webhookChannelID string, threadID string) {
	parentID, ok := threadParents.Load(channelID)
	if !ok {
		channel, err := bot.Channel(channelID)
		if err != nil {
			log.Printf("Error getting channel: %v", err)
			return channelID, ""
		}
		parentID = ""
		if channel.IsThread() {
			parentID = channel.ParentID
		}
		threadParents.Store(channelID, parentID)
	}
	if parentID == "" {
		return channelID, ""
	}
	return parentID.(string), channelID
}

func getWebhook(bot *discordgo.Session, guildID string, channelID string) (*discordgo.Webhook, error) {
	value, _ := webhookEntries.LoadOrStore(channelID, &webhookEntry{guildID: guildID})
	entry := value.(*webhookEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.webhook != nil {
		return entry.webhook, nil
	}

	webhooks, err := bot.ChannelWebhooks(channelID)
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

	webhook, err := bot.WebhookCreate(channelID, "Tails SUS Golang", "")
	if err != nil {
		return nil, err
	}
	entry.webhook = webhook
	return webhook, nil
}

func isWebhookGone(err error) bool {
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Message == nil {
		return false
	}
	return restErr.Message.Code == discordgo.ErrCodeUnknownWebhook ||
		restErr.Message.Code == discordgo.ErrCodeInvalidWebhookTokenProvided
}

func rewindFiles(files []*discordgo.File) error {
	for _, file := range files {
		if seeker, ok := file.Reader.(io.Seeker); ok {
			if _, err := seeker.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
	}
	return nil
}

func sendFailureReply(err error, hasAttachments bool) string {
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Response != nil && restErr.Response.StatusCode == http.StatusBadRequest {
		return "訊息傳送失敗，可能是內容超過2000字，或名稱含有Discord不允許的字"
	}
	if hasAttachments {
		return "附件傳送失敗，請重新傳一次"
	}
	return "訊息傳送失敗，請再試一次"
}

func sendMessage(bot *discordgo.Session, channelID string, content string) {
	_, err := bot.ChannelMessageSend(channelID, content)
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

func downloadAttachments(bot *discordgo.Session, attachments []*discordgo.MessageAttachment) ([]*discordgo.File, error) {
	total := 0
	for _, attachment := range attachments {
		total += attachment.Size
	}
	if total > maxAttachmentBytes {
		return nil, errAttachmentsTooLarge
	}

	files := make([]*discordgo.File, 0, len(attachments))
	for _, attachment := range attachments {
		data, err := download(bot.Client, attachment.URL)
		if err != nil {
			return nil, err
		}
		files = append(files, &discordgo.File{
			Name:        attachment.Filename,
			ContentType: attachment.ContentType,
			Reader:      bytes.NewReader(data),
		})
	}
	return files, nil
}

func download(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAttachmentBytes {
		return nil, errAttachmentsTooLarge
	}
	return data, nil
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
